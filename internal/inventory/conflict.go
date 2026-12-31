package inventory

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Conflict is a port or a container name that something else has (F-40).
type Conflict struct {
	Port  int    `json:"port"`  // 0: it is about a name
	Proto string `json:"proto"` // tcp, udp or "" if the engine did not say
	Name  string `json:"name"`
	// Holder is the container that has it now, nil if none of this engine does.
	Holder *Holder `json:"holder"`
	// Outside: a program that is no container of this engine had it.
	Outside bool `json:"outside"`

	ip string
}

type Holder struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project"` // "" outside Compose
	Service string `json:"service"`
}

func (h Holder) String() string {
	if h.Project == "" {
		return i18n.T("コンテナ ", "container ") + h.Name
	}
	return i18n.T(h.Project+" の "+h.Service, h.Service+" of "+h.Project)
}

// Reason explains the conflict, for people.
func (c Conflict) Reason() string {
	what := i18n.T("コンテナ名 ", "The container name ") + c.Name
	if c.Port != 0 {
		what = fmt.Sprintf(i18n.T("ポート %d", "Port %d"), c.Port)
		if c.Proto == "udp" {
			what += "/udp"
		}
	}
	switch {
	case c.Holder != nil && c.Port == 0:
		return fmt.Sprintf(i18n.T("%s は %s が使っているので、作れません", "%s is used by %s, so it cannot be created"), what, c.Holder)
	case c.Holder != nil:
		return fmt.Sprintf(i18n.T("%s は %s が使っているので、起動できません", "%s is used by %s, so it cannot start"), what, c.Holder)
	case c.Outside:
		return what + i18n.T(" を、このエンジンのコンテナではないプログラムが使っていたので、起動できませんでした", " was in use by a program that is not a container of this engine, so it could not start")
	}
	return what + i18n.T(" が使われていたので起動できませんでした。今使っているコンテナはありません", " was in use, so it could not start. No container uses it now")
}

// What the engine says. Docker Desktop forwards ports with a program of its
// own, so its words differ.
var (
	portAllocated = regexp.MustCompile(`Bind for (\S+):(\d+) failed: port is already allocated`)
	portInUse     = []*regexp.Regexp{
		regexp.MustCompile(`failed to bind host port (?:for )?(?P<ip>\S+?):(?P<port>\d+)(?:/(?P<proto>[a-z]+)|:\S*?/(?P<proto2>[a-z]+))?: address already in use`),
		regexp.MustCompile(`listen (?P<proto>tcp|udp)[46]? (?P<ip>\S*):(?P<port>\d+): bind: (?:address already in use|Only one usage of each socket address)`),
		regexp.MustCompile(`[Pp]orts are not available: exposing port (?P<proto>TCP|UDP) (?P<ip>\S+?):(?P<port>\d+) .*(?:address already in use|Only one usage of each socket address)`),
	}
	nameInUse = regexp.MustCompile(`The container name "/?([^"]+)" is already in use`)
)

func parseConflict(message string) *Conflict {
	if m := portAllocated.FindStringSubmatch(message); m != nil {
		port, _ := strconv.Atoi(m[2])
		return &Conflict{Port: port, ip: m[1]}
	}
	for _, re := range portInUse {
		m := re.FindStringSubmatch(message)
		if m == nil {
			continue
		}
		c := &Conflict{Outside: true}
		for i, group := range re.SubexpNames() {
			switch {
			case m[i] == "":
			case group == "ip":
				c.ip = m[i]
			case group == "port":
				c.Port, _ = strconv.Atoi(m[i])
			case strings.HasPrefix(group, "proto"):
				c.Proto = strings.ToLower(m[i])
			}
		}
		return c
	}
	if m := nameInUse.FindStringSubmatch(message); m != nil {
		return &Conflict{Name: m[1]}
	}
	return nil
}

// find fills in which container has the port or the name now. The container
// self is the one that wants it.
func (c *Conflict) find(all []Container, self string) {
	for _, x := range all {
		if x.ID == self {
			continue
		}
		has := c.Port == 0 && x.Name == c.Name
		if c.Port != 0 {
			has = slices.ContainsFunc(x.Ports, func(p Port) bool {
				return p.Public == c.Port && (c.Proto == "" || c.Proto == p.Proto) && sameAddress(c.ip, p.IP)
			})
		}
		if has {
			c.Holder, c.Outside = &Holder{ID: x.ID, Name: x.Name, Project: x.Project, Service: x.Service}, false
			return
		}
	}
}

// sameAddress reports whether two addresses to listen on overlap.
func sameAddress(a, b string) bool {
	x, errA := netip.ParseAddr(strings.Trim(a, "[]"))
	y, errB := netip.ParseAddr(strings.Trim(b, "[]"))
	return errA != nil || errB != nil || x.IsUnspecified() || y.IsUnspecified() || x == y
}

// Conflicts returns what a project cannot start because of: conflicts the
// engine reported, and declared container names that others have.
func (p Project) Conflicts() []Conflict {
	var out []Conflict
	for _, s := range p.Services {
		if s.Conflict != nil {
			out = append(out, *s.Conflict)
		}
	}
	return out
}

func allContainers(snap Snapshot) []Container {
	all := slices.Clone(snap.Loose)
	for _, p := range snap.Projects {
		all = append(all, p.Containers()...)
	}
	return all
}

// NameConflicts looks for containers of others that have the names project
// declares.
func NameConflicts(snap Snapshot, project string, declared []Declared) []Conflict {
	var out []Conflict
	all := allContainers(snap)
	for _, d := range declared {
		if c := nameConflict(all, project, d); c != nil {
			out = append(out, *c)
		}
	}
	return out
}

func nameConflict(all []Container, project string, d Declared) *Conflict {
	if d.ContainerName == "" {
		return nil
	}
	c := &Conflict{Name: d.ContainerName}
	c.find(all, "")
	if c.Holder == nil || c.Holder.Project == project {
		return nil
	}
	return c
}

// Explain says who has the port or the name that made a start fail. Other
// errors stay as they are.
func (m *Manager) Explain(ctx context.Context, err error) error {
	if err == nil || !strings.Contains(err.Error(), "in use") && !strings.Contains(err.Error(), "allocated") && !strings.Contains(err.Error(), "Only one usage") {
		return err
	}
	snap, lerr := m.Load(ctx)
	if lerr != nil {
		return err
	}
	return explainWith(err, allContainers(snap))
}

func explainWith(err error, all []Container) error {
	var said, rest []string
	for line := range strings.Lines(err.Error()) {
		line = strings.TrimSpace(line)
		c := parseConflict(line)
		if c == nil {
			rest = append(rest, line)
			continue
		}
		c.find(all, "")
		if r := c.Reason(); !slices.Contains(said, r) {
			said = append(said, r)
		}
	}
	if len(said) == 0 {
		return err
	}
	// The rest is the progress of docker compose, or another failure.
	for _, l := range rest {
		if strings.Contains(strings.ToLower(l), "error") || strings.Contains(l, ": ") {
			said = append(said, l)
		}
	}
	return errors.New(strings.Join(said, "\n"))
}
