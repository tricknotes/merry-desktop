package inventory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/endpoint"
	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/snapshots"
)

// Manager holds the connection to one engine and works on what is in it.
type Manager struct {
	// Find lists the engines that can be reached.
	Find func(ctx context.Context) []endpoint.Endpoint
	// Look tells what is known about project folders.
	Look func(ctx context.Context, e folders.Engine, dirs []string) map[string]folders.Info
	// Places searches folders by Compose project name. nil: no search.
	Places func(ctx context.Context) *Places
	// Declared reads the services from the Compose files of a project. nil or
	// an error: only what has containers is known.
	Declared func(ctx context.Context, p Project) ([]Declared, error)
	Known    *KnownStore
	// Links are the needs between projects. nil: there are none.
	Links *LinkStore
	// Ports are those that containers usually listen on. nil: nobody looks.
	Ports *PortStore
	// Snapshots keeps copies of volumes. nil: they cannot be saved.
	Snapshots *snapshots.Store
	Log       *slog.Logger
	Now       func() time.Time

	connecting   sync.Mutex // one search for an engine at a time
	snapshotting sync.Mutex // one copy of volumes at a time
	mu           sync.Mutex
	preferred    string // endpoint ID the user picked, "" for automatic
	current      *connection
}

type connection struct {
	endpoint endpoint.Endpoint
	client   *dockerapi.Client
	info     dockerapi.Info
	version  dockerapi.Version
}

// Engine describes the connection for the windows.
type Engine struct {
	Connected bool              `json:"connected"`
	ID        string            `json:"id"` // as docker info says
	Endpoint  endpoint.Endpoint `json:"endpoint"`
	Version   string            `json:"version"`
	OS        string            `json:"os"`
	CPUs      int               `json:"cpus"`
	Memory    int64             `json:"memory"`
	// Preferred is the endpoint the user picked, "" for automatic.
	Preferred string `json:"preferred"`
	// Error says why there is no connection.
	Error string `json:"error"`
}

const connectTimeout = 8 * time.Second

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) log() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}

// Prefer picks the endpoint to use; "" goes back to automatic. The next
// request connects.
func (m *Manager) Prefer(id string) {
	m.mu.Lock()
	m.preferred = id
	old := m.current
	m.current = nil
	m.mu.Unlock()
	if old != nil {
		old.client.Close()
	}
}

// Disconnect forgets the connection, so that the next request looks again.
func (m *Manager) Disconnect() {
	m.mu.Lock()
	old := m.current
	m.current = nil
	m.mu.Unlock()
	if old != nil {
		old.client.Close()
	}
}

// ErrNoEngine is returned when no engine answers.
var ErrNoEngine = i18n.Error("Docker Engine に接続できません", "Cannot connect to a Docker Engine")

func (m *Manager) connect(ctx context.Context) (*connection, error) {
	m.connecting.Lock()
	defer m.connecting.Unlock()
	m.mu.Lock()
	c, preferred := m.current, m.preferred
	m.mu.Unlock()
	if c != nil {
		return c, nil
	}

	candidates := m.Find(ctx)
	if preferred != "" {
		i := slices.IndexFunc(candidates, func(e endpoint.Endpoint) bool { return e.ID == preferred })
		if i < 0 {
			return nil, fmt.Errorf(i18n.T("%w: 選んだ接続先(%s)が見つかりません", "%w: the engine you chose (%s) was not found"), ErrNoEngine, preferred)
		}
		candidates = candidates[i : i+1]
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf(i18n.T("%w: 接続先が見つかりません", "%w: no engine was found"), ErrNoEngine)
	}
	// Ask all at once, and take the first in order that answers.
	type answer struct {
		c   *connection
		err error
	}
	answers := make([]chan answer, len(candidates))
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	for i, e := range candidates {
		answers[i] = make(chan answer, 1)
		go func() {
			c, err := open(ctx, e)
			answers[i] <- answer{c, err}
		}()
	}
	var found *connection
	var errs []error
	for i, ch := range answers {
		a := <-ch
		switch {
		case a.err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", candidates[i].Name, a.err))
		case found == nil:
			found = a.c
			cancel() // the rest are not needed
		default:
			a.c.client.Close()
		}
	}
	if found == nil {
		return nil, fmt.Errorf("%w\n%w", ErrNoEngine, errors.Join(errs...))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.preferred != preferred {
		found.client.Close()
		return nil, errors.New(i18n.T("接続先が変わりました", "The engine was switched"))
	}
	m.current = found
	m.log().Info("connected", "endpoint", found.endpoint.ID, "version", found.version.Version)
	return found, nil
}

func open(ctx context.Context, e endpoint.Endpoint) (*connection, error) {
	client := dockerapi.New(e.Dial)
	c := &connection{endpoint: e, client: client}
	var err error
	if c.version, err = client.Version(ctx); err == nil {
		c.info, err = client.Info(ctx)
	}
	if err != nil {
		client.Close()
		return nil, err
	}
	return c, nil
}

// use runs f on the engine. If the connection broke, the next call connects again.
func (m *Manager) use(ctx context.Context, f func(*connection) error) error {
	c, err := m.connect(ctx)
	if err != nil {
		return err
	}
	err = f(c)
	var answered *dockerapi.Error
	if err != nil && !errors.As(err, &answered) && ctx.Err() == nil {
		m.mu.Lock()
		if m.current == c {
			m.current = nil
		}
		m.mu.Unlock()
		c.client.Close()
	}
	return err
}

// Engine connects if needed and describes the connection.
func (m *Manager) Engine(ctx context.Context) Engine {
	m.mu.Lock()
	preferred := m.preferred
	m.mu.Unlock()
	c, err := m.connect(ctx)
	if err != nil {
		return Engine{Preferred: preferred, Error: err.Error()}
	}
	return Engine{
		Connected: true, ID: c.info.ID, Endpoint: c.endpoint.Named(), Version: c.version.Version, OS: c.info.OperatingSystem,
		CPUs: c.info.NCPU, Memory: c.info.MemTotal, Preferred: preferred,
	}
}

// Load reads the state of the engine.
func (m *Manager) Load(ctx context.Context) (Snapshot, error) {
	var snap Snapshot
	err := m.use(ctx, func(c *connection) error {
		raw, err := fetch(ctx, c.client)
		if err != nil {
			return err
		}
		raw.listening = m.listening(ctx, c, raw)
		snap = m.build(ctx, c, raw)
		return nil
	})
	return snap, err
}

func (m *Manager) build(ctx context.Context, c *connection, raw Raw) (snap Snapshot) {
	now := m.now()
	if err := m.Known.Remember(c.info.ID, seenProjects(raw, now), now); err != nil {
		m.log().Warn("remember projects", "err", err)
	}
	known := m.Known.Get(c.info.ID)
	snap = Build(raw, known, now)
	links := m.links(c)
	addLinked(&snap, links, known)
	defer func() { applyLinks(&snap, links) }()

	dirsOf := func(p Project) []string { return union([]string{}, append([]string{p.Dir}, known[p.Name].Dirs...)) }
	var ask []string
	for _, p := range snap.Projects {
		for _, d := range dirsOf(p) {
			if !slices.Contains(ask, d) {
				ask = append(ask, d)
			}
		}
	}
	if m.Look == nil || len(ask) == 0 {
		return snap
	}
	infos := m.Look(ctx, folders.Engine{
		Remote: c.endpoint.Remote(), Address: c.endpoint.Address, Host: c.info.Name, OS: c.info.OperatingSystem,
	}, ask)
	repos := map[string]Known{}
	for i := range snap.Projects {
		p := &snap.Projects[i]
		p.Dir, p.Folder = settle(p.Dir, dirsOf(*p), infos)
		k, ok := known[p.Name]
		switch {
		case !ok:
		case p.Folder.State != folders.Exists:
			p.Folder.Repo = k.Repo
		case p.Folder.Repo != k.Repo:
			k.Repo = p.Folder.Repo
			repos[p.Name] = k
		}
	}
	if m.Declared != nil && !c.endpoint.Remote() {
		var ps []*Project
		for i := range snap.Projects {
			if p := &snap.Projects[i]; len(p.Services) > 0 && p.Folder.State == folders.Exists {
				ps = append(ps, p)
			}
		}
		all := allContainers(snap)
		_ = parallel(ps, func(p *Project) error {
			declared, err := m.Declared(ctx, *p)
			if err != nil {
				m.log().Debug("read the Compose files", "project", p.Name, "err", err)
				return nil
			}
			addAbsent(p, declared, all)
			return nil
		})
	}
	if len(repos) > 0 {
		if err := m.Known.Remember(c.info.ID, repos, now); err != nil {
			m.log().Warn("remember projects", "err", err)
		}
	}
	return snap
}

// settle decides about a project that was started from several folders: one
// that exists keeps it, and it is gone only if all of them are.
func settle(dir string, dirs []string, infos map[string]folders.Info) (string, folders.Info) {
	if dir == "" && len(dirs) == 0 {
		return "", folders.Info{State: folders.Unknown}
	}
	if i := infos[dir]; i.State == folders.Exists {
		return dir, i
	}
	gone := true
	for j := len(dirs) - 1; j >= 0; j-- {
		switch i := infos[dirs[j]]; i.State {
		case folders.Exists:
			return dirs[j], i
		case folders.Missing:
		default:
			gone = false
		}
	}
	if gone {
		return dir, folders.Info{State: folders.Missing}
	}
	return dir, folders.Info{State: folders.Unknown}
}

func seenProjects(raw Raw, now time.Time) map[string]Known {
	seen := map[string]Known{}
	for _, rc := range raw.Containers {
		name, dir := rc.Labels[labelProject], rc.Labels[labelDir]
		if name == "" || dir == "" {
			continue
		}
		k := seen[name]
		used := now
		if d, ok := raw.Details[rc.ID]; ok && rc.State != "running" {
			used = d.State.FinishedAt
			if used.Year() < 2000 {
				used = time.Unix(rc.Created, 0)
			}
		}
		if k.Dir == "" || used.After(k.LastUsed) {
			k.Dir, k.ConfigFiles, k.LastUsed = dir, splitList(rc.Labels[labelConfigFiles]), used
		}
		k.Dirs = union(k.Dirs, []string{dir})
		seen[name] = k
	}
	return seen
}

// parallel runs f for each item, a few at a time, and returns the first error.
func parallel[T any](items []T, f func(T) error) error { return parallelN(8, items, f) }

func parallelN[T any](n int, items []T, f func(T) error) error {
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
		slots = make(chan struct{}, n)
	)
	for _, item := range items {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			if err := f(item); err != nil {
				once.Do(func() { first = err })
			}
		}()
	}
	wg.Wait()
	return first
}

func fetch(ctx context.Context, c *dockerapi.Client) (Raw, error) {
	raw := Raw{Details: map[string]dockerapi.ContainerDetail{}}
	err := parallel([]func() error{
		func() (err error) { raw.Containers, err = c.Containers(ctx); return },
		func() (err error) { raw.Volumes, err = c.Volumes(ctx); return },
		func() (err error) { raw.Networks, err = c.Networks(ctx); return },
		func() (err error) { raw.Images, err = c.Images(ctx); return },
	}, func(f func() error) error { return f() })
	if err != nil {
		return raw, err
	}
	var mu sync.Mutex
	err = parallel(raw.Containers, func(rc dockerapi.Container) error {
		d, err := c.Inspect(ctx, rc.ID)
		if dockerapi.IsNotFound(err) {
			return nil // removed meanwhile
		}
		if err != nil {
			return err
		}
		mu.Lock()
		raw.Details[rc.ID] = d
		mu.Unlock()
		return nil
	})
	for i := range raw.Containers {
		if d, ok := raw.Details[raw.Containers[i].ID]; ok {
			raw.Containers[i] = settled(raw.Containers[i], d)
		}
	}
	return raw, err
}

// settled takes the state from the details if the list says another one. The
// list of Docker Engine 28 still has the old state right after a container was
// stopped.
func settled(rc dockerapi.Container, d dockerapi.ContainerDetail) dockerapi.Container {
	if d.State.Status == "" || d.State.Status == rc.State {
		return rc
	}
	rc.State, rc.Status = d.State.Status, ""
	if h := d.State.Health; h != nil && rc.State == "running" {
		switch h.Status { // as the list writes it
		case "starting":
			rc.Status = "(health: starting)"
		case "unhealthy":
			rc.Status = "(unhealthy)"
		}
	}
	return rc
}

// Cleanup measures sizes and plans what could be removed. It can take long
// with big volumes.
func (m *Manager) Cleanup(ctx context.Context) (Plan, error) {
	var plan Plan
	err := m.use(ctx, func(c *connection) error {
		var (
			raw    Raw
			usage  dockerapi.DiskUsage
			places *Places
		)
		err := parallel([]func() error{
			func() (err error) { raw, err = fetch(ctx, c.client); return },
			func() (err error) { usage, err = c.client.DiskUsage(ctx); return },
			func() error {
				if m.Places != nil && !c.endpoint.Remote() {
					places = m.Places(ctx)
				}
				return nil
			},
		}, func(f func() error) error { return f() })
		if err != nil {
			return err
		}
		plan = PlanCleanup(m.build(ctx, c, raw), usage, places, m.now())
		return nil
	})
	return plan, err
}

// ProjectItems lists everything of one project, to remove it.
func (m *Manager) ProjectItems(ctx context.Context, name string) (Group, error) {
	var group Group
	err := m.use(ctx, func(c *connection) error {
		var (
			raw   Raw
			usage dockerapi.DiskUsage
		)
		err := parallel([]func() error{
			func() (err error) { raw, err = fetch(ctx, c.client); return },
			func() (err error) { usage, err = c.client.DiskUsage(ctx); return },
		}, func(f func() error) error { return f() })
		if err != nil {
			return err
		}
		group, _ = PlanProject(m.build(ctx, c, raw), usage, name, m.now())
		return nil
	})
	if err == nil && group.Project == "" {
		err = fmt.Errorf(i18n.T("プロジェクト %s がありません", "There is no project %s"), name)
	}
	return group, err
}

// VolumeSizes measures the volumes.
func (m *Manager) VolumeSizes(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	return out, m.use(ctx, func(c *connection) error {
		usage, err := c.client.DiskUsage(ctx)
		for _, v := range usage.Volumes {
			if v.UsageData != nil && v.UsageData.Size >= 0 {
				out[v.Name] = v.UsageData.Size
			}
		}
		return err
	})
}

// Removal is one thing to remove.
type Removal struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Stop allows stopping a running container first.
	Stop bool `json:"stop"`
	// Gone: the user picked it because the folder of this project is gone.
	// It is checked once more.
	Gone string `json:"gone"`
}

// Removed is the result for one thing.
type Removed struct {
	Kind  Kind   `json:"kind"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Error string `json:"error"` // empty: removed
	Freed int64  `json:"freed"` // build cache only
}

// Remove removes the things in an order that works (containers, then what
// they used) and goes on after a failure. The engine refuses what is in use.
// progress is called after each one; it may be nil.
func (m *Manager) Remove(ctx context.Context, items []Removal, progress func(done, total int)) ([]Removed, error) {
	order := []Kind{KindContainer, KindNetwork, KindVolume, KindImage, KindBuildCache}
	items = slices.Clone(items)
	sort.SliceStable(items, func(i, j int) bool {
		return slices.Index(order, items[i].Kind) < slices.Index(order, items[j].Kind)
	})
	out := make([]Removed, 0, len(items))
	err := m.use(ctx, func(c *connection) error {
		stillGone := map[string]bool{}
		if slices.ContainsFunc(items, func(r Removal) bool { return r.Gone != "" }) {
			raw, err := fetch(ctx, c.client)
			if err != nil {
				return err
			}
			for _, p := range m.build(ctx, c, raw).Projects {
				stillGone[p.Name] = p.Folder.State == folders.Missing
			}
		}
		for i, r := range items {
			res := Removed{Kind: r.Kind, ID: r.ID, Name: r.Name}
			var err error
			if ok, known := stillGone[r.Gone]; r.Gone != "" && known && !ok {
				err = errors.New(i18n.T("プロジェクトのフォルダが見つかったので、消しませんでした", "It was not removed, because the folder of the project was found"))
			} else {
				res.Freed, err = removeOne(ctx, c.client, r)
			}
			if err != nil {
				res.Error = explain(err)
			}
			out = append(out, res)
			m.log().Info("remove", "kind", r.Kind, "name", r.Name, "err", res.Error)
			if progress != nil {
				progress(i+1, len(items))
			}
		}
		return nil
	})
	return out, err
}

func removeOne(ctx context.Context, c *dockerapi.Client, r Removal) (int64, error) {
	var err error
	switch r.Kind {
	case KindContainer:
		if r.Stop {
			if err := c.StopContainer(ctx, r.ID); err != nil && !dockerapi.IsNotFound(err) {
				return 0, err
			}
		}
		err = c.RemoveContainer(ctx, r.ID)
	case KindNetwork:
		err = c.RemoveNetwork(ctx, r.ID)
	case KindVolume:
		err = c.RemoveVolume(ctx, r.ID)
	case KindImage:
		err = removeImage(ctx, c, r.ID)
	case KindBuildCache:
		return c.PruneBuildCache(ctx)
	default:
		return 0, fmt.Errorf(i18n.T("消せない種類です: %s", "This kind cannot be removed: %s"), r.Kind)
	}
	if dockerapi.IsNotFound(err) {
		return 0, nil // already gone
	}
	return 0, err
}

// removeImage removes all tags of an image; removing by ID would need force
// when there are several.
func removeImage(ctx context.Context, c *dockerapi.Client, id string) error {
	images, err := c.Images(ctx)
	if err != nil {
		return err
	}
	for _, i := range images {
		if i.ID != id || len(i.RepoTags) < 2 {
			continue
		}
		var errs []error
		for _, tag := range i.RepoTags {
			errs = append(errs, c.RemoveImage(ctx, tag))
		}
		return errors.Join(errs...)
	}
	return c.RemoveImage(ctx, id)
}

func explain(err error) string {
	if dockerapi.IsConflict(err) {
		return i18n.T("使われているので、消しませんでした(", "It was not removed, because it is in use (") + err.Error() + ")"
	}
	return err.Error()
}

// Watch calls changed when something in the engine changes, and connected when
// a connection is made or lost, until ctx ends.
func (m *Manager) Watch(ctx context.Context, changed func()) {
	var (
		mu    sync.Mutex
		timer *time.Timer
	)
	soon := func() { // many events come at once
		mu.Lock()
		defer mu.Unlock()
		if timer == nil {
			timer = time.AfterFunc(300*time.Millisecond, func() {
				mu.Lock()
				timer = nil
				mu.Unlock()
				changed()
			})
		}
	}
	wait := 3 * time.Second
	for ctx.Err() == nil {
		err := m.use(ctx, func(c *connection) error {
			soon()
			wait = 3 * time.Second
			// Follow a switch to another engine.
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			go func() {
				t := time.NewTicker(500 * time.Millisecond)
				defer t.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-t.C:
						m.mu.Lock()
						same := m.current == c
						m.mu.Unlock()
						if !same {
							cancel()
							return
						}
					}
				}
			}()
			err := c.client.Events(ctx, func(e dockerapi.Event) {
				if len(e.Action) < 5 || e.Action[:5] != "exec_" { // healthchecks
					soon()
				}
			})
			if ctx.Err() != nil {
				return nil
			}
			return err
		})
		if err != nil {
			soon()
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			// Looking for an engine starts processes on Windows: get slower.
			wait = min(wait*2, 15*time.Second)
		}
	}
}
