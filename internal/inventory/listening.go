package inventory

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/atomicfile"
	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Without a healthcheck the engine only knows that the main process runs. In
// development that is often a file watcher or a shell, which stays when the
// app it started has died. So merry learns on which ports a container usually
// listens, and says when they are closed.

const (
	usualAfter   = time.Minute     // a port open this long is a usual one
	startLimit   = 5 * time.Minute // some build the app first
	reopenLimit  = 2 * time.Minute // watchers build again after a change
	forgetPorts  = 90 * 24 * time.Hour
	probeTimeout = 3 * time.Second
	// firstEphemeral is where Linux starts to pick ports for programs that do
	// not ask for one.
	firstEphemeral = 32768
)

// Usual is what is known about the ports of one container. It is kept by
// name: docker compose gives the next container of a service the same one.
type Usual struct {
	// Config changes with the settings of the service, which may change the
	// ports as well.
	Config string `json:"config"`
	Ports  []int  `json:"ports"`
	// Run is one start of one container; Open and Closed belong to it.
	Run string `json:"run"`
	// Open has since when each port is open.
	Open map[int]time.Time `json:"open,omitempty"`
	// Closed is since when none is, zero if one is or none ever was.
	Closed time.Time `json:"closed,omitzero"`
	Used   time.Time `json:"used"`
}

// verdict is what the ports say about a running container.
type verdict struct {
	health Health
	reason string
	// unchecked: nothing is known about the program in it.
	unchecked bool
	closed    []int
}

// observe takes the ports that are open now.
func (u *Usual) observe(open []int, run, config string, started, now time.Time) verdict {
	if u.Config != config {
		*u = Usual{Config: config}
	}
	if u.Run != run {
		u.Run, u.Open, u.Closed = run, nil, time.Time{}
	}
	wasOpen := len(u.Open) > 0
	next := map[int]time.Time{}
	var usual []int
	for _, p := range open {
		since, ok := u.Open[p]
		if !ok {
			since = now
		}
		next[p] = since
		if now.Sub(since) >= usualAfter {
			usual = append(usual, p)
		}
	}
	u.Open = next
	if len(usual) > 0 {
		slices.Sort(usual)
		u.Ports = usual
	}
	switch {
	case len(open) > 0:
		u.Closed = time.Time{}
		return verdict{health: OK}
	case len(u.Ports) == 0:
		return verdict{health: OK, unchecked: true}
	case wasOpen:
		u.Closed = now
	}
	since, limit := started, startLimit
	if !u.Closed.IsZero() {
		since, limit = u.Closed, reopenLimit
	}
	if now.Sub(since) < limit {
		return verdict{health: Starting, reason: fmt.Sprintf(i18n.T("いつもの %s 番のポートが開くのを待っています", "waiting for its usual ports to open: %s"), portList(u.Ports))}
	}
	return verdict{health: Warning, closed: u.Ports, reason: fmt.Sprintf(
		i18n.T("コンテナは動いていますが、いつも待ち受けている %s 番のポートが閉じています。中のアプリが止まっているかもしれません", "the container is running, but the ports it usually listens on are closed: %s. The program inside may have stopped"), portList(u.Ports))}
}

func portList(ports []int) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, i18n.T("、", ", "))
}

// PortStore keeps the usual ports of the containers of each engine in a JSON
// file. It reads the file each time: the app and the merry command share it.
type PortStore struct {
	Path string

	mu     sync.Mutex
	probes map[string]probe // by run
}

type probe struct {
	at   time.Time
	open []int
	ok   bool
}

func (s *PortStore) load() map[string]map[string]Usual {
	all := map[string]map[string]Usual{}
	if data, err := os.ReadFile(s.Path); err == nil && json.Unmarshal(data, &all) != nil {
		return map[string]map[string]Usual{} // damaged: it fills up again
	}
	return all
}

func (s *PortStore) update(engine string, change func(map[string]Usual)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.load()
	if all[engine] == nil {
		all[engine] = map[string]Usual{}
	}
	before, err := json.Marshal(all)
	if err != nil {
		return err
	}
	change(all[engine])
	after, err := json.Marshal(all)
	if err != nil || string(before) == string(after) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(s.Path, after)
}

// again is how long an answer of a probe is used. A port that is about to open
// is looked at more often.
func (p probe) again() time.Duration {
	switch {
	case !p.ok:
		return 10 * time.Minute // no cat in the image, most likely
	case len(p.open) == 0:
		return 2 * time.Second
	}
	return 15 * time.Second
}

// listening asks the running containers without a healthcheck on which ports
// they listen, and judges them.
func (m *Manager) listening(ctx context.Context, c *connection, raw Raw) map[string]verdict {
	out := map[string]verdict{}
	if m.Ports == nil {
		return out
	}
	var ask []dockerapi.Container
	for _, rc := range raw.Containers {
		d, ok := raw.Details[rc.ID]
		if !ok || rc.State != "running" || d.State.Health != nil || rc.Labels[labelProject] == "" || strings.EqualFold(rc.Labels[labelOneOff], "true") {
			continue
		}
		out[rc.ID] = verdict{health: OK, unchecked: true}
		// These see the ports of others too.
		if n := d.HostConfig.NetworkMode; n != "host" && !strings.HasPrefix(n, "container:") {
			ask = append(ask, rc)
		}
	}
	now := m.now()
	run := func(rc dockerapi.Container) string {
		return rc.ID + " " + raw.Details[rc.ID].State.StartedAt.Format(time.RFC3339Nano)
	}
	var mu sync.Mutex
	answers := map[string]probe{}
	_ = parallel(ask, func(rc dockerapi.Container) error {
		p := m.Ports.probe(ctx, c.client, rc.ID, run(rc), now)
		mu.Lock()
		defer mu.Unlock()
		answers[rc.ID] = p
		return nil
	})
	err := m.Ports.update(c.info.ID, func(known map[string]Usual) {
		for _, rc := range ask {
			p := answers[rc.ID]
			if !p.ok {
				continue
			}
			u := known[rc.Name()]
			out[rc.ID] = u.observe(p.open, run(rc), rc.Labels[labelConfigHash], raw.Details[rc.ID].State.StartedAt, now)
			if now.Sub(u.Used) > 24*time.Hour { // not at each look: the file would change
				u.Used = now
			}
			known[rc.Name()] = u
		}
		maps.DeleteFunc(known, func(_ string, u Usual) bool { return now.Sub(u.Used) > forgetPorts })
	})
	if err != nil {
		m.log().Warn("remember the ports", "err", err)
	}
	return out
}

func (s *PortStore) probe(ctx context.Context, c *dockerapi.Client, container, run string, now time.Time) probe {
	s.mu.Lock()
	p, ok := s.probes[run]
	s.mu.Unlock()
	if ok && now.Sub(p.at) < p.again() {
		return p
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	open, err := openPorts(ctx, c, container)
	p = probe{at: now, open: open, ok: err == nil}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.probes == nil {
		s.probes = map[string]probe{}
	}
	maps.DeleteFunc(s.probes, func(_ string, p probe) bool { return now.Sub(p.at) > time.Hour })
	s.probes[run] = p
	return p
}

func openPorts(ctx context.Context, c *dockerapi.Client, container string) ([]int, error) {
	e, err := c.Exec(ctx, container, dockerapi.ExecOptions{Cmd: []string{"cat", "/proc/net/tcp", "/proc/net/tcp6"}, Cols: 200, Rows: 50})
	if err != nil {
		return nil, err
	}
	defer e.Close()
	stop := context.AfterFunc(ctx, func() { _ = e.Close() })
	defer stop()
	out, err := io.ReadAll(io.LimitReader(e, 4<<20))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !strings.Contains(string(out), "local_address") {
		return nil, cmp.Or(err, fmt.Errorf("no list of ports: %.200s", out))
	}
	return parsePorts(string(out)), nil
}

// parsePorts reads /proc/net/tcp and tcp6: the ports that wait for connections
// from outside of the container.
func parsePorts(out string) []int {
	ports := []int{}
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 4 || f[3] != "0A" { // LISTEN
			continue
		}
		address, port, _ := strings.Cut(f[1], ":")
		// 127.0.0.0/8, also as an IPv6 address, and ::1. The numbers are in the
		// byte order of the machine, which is little-endian on all that run Docker
		// Desktop, Colima or WSL. The engine's own DNS server is among them.
		if strings.HasSuffix(address, "7F") && (len(address) == 8 || strings.HasSuffix(address[:24], "FFFF0000")) || address == "00000000000000000000000001000000" {
			continue
		}
		n, err := strconv.ParseUint(port, 16, 16)
		if err == nil && n < firstEphemeral && !slices.Contains(ports, int(n)) {
			ports = append(ports, int(n))
		}
	}
	slices.Sort(ports)
	return ports
}

// ForgetPorts drops what is known about the ports of a service, for one that
// is not meant to listen any longer.
func (m *Manager) ForgetPorts(ctx context.Context, project, service string) error {
	p, err := m.Project(ctx, project)
	if err != nil || m.Ports == nil {
		return err
	}
	return m.use(ctx, func(c *connection) error {
		return m.Ports.update(c.info.ID, func(known map[string]Usual) {
			for _, x := range p.Containers() {
				if x.Service == service {
					delete(known, x.Name)
				}
			}
		})
	})
}
