package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/tricknotes/merry-desktop/internal/atomicfile"
	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Link says that the project From needs the project To (F-41). Compose cannot
// express this: each repository has a project of its own.
type Link struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Need is a project that another one is linked to.
type Need struct {
	Project string `json:"project"`
	// Progress is as for a service: ready, waiting, trouble or broken.
	Progress Progress `json:"progress"`
	Reason   string   `json:"reason"`
	// Loop: the two need each other, directly or not, and this link does not
	// decide which one starts first.
	Loop bool `json:"loop"`
}

// LinkStore keeps the links of each engine in a JSON file. It reads the file
// each time: the app and the merry command share it.
type LinkStore struct {
	Path string

	mu sync.Mutex
}

func (s *LinkStore) load() (map[string][]Link, error) {
	all := map[string][]Link{}
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, errors.New(s.Path + i18n.T(" を読めません: ", " cannot be read: ") + err.Error())
	}
	return all, nil
}

// Get returns the links between the projects of an engine.
func (s *LinkStore) Get(engine string) ([]Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	return all[engine], err
}

func (s *LinkStore) update(engine string, change func([]Link) ([]Link, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return err
	}
	links, err := change(all[engine])
	if err != nil {
		return err
	}
	if all[engine] = links; len(links) == 0 {
		delete(all, engine)
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(s.Path, data)
}

func (s *LinkStore) add(engine string, l Link) error {
	return s.update(engine, func(links []Link) ([]Link, error) {
		switch {
		case l.From == l.To:
			return nil, errors.New(i18n.T("同じプロジェクトどうしはつなげません", "A project cannot be linked to itself"))
		case slices.Contains(links, l):
			return links, nil
		}
		return append(links, l), nil
	})
}

func (s *LinkStore) remove(engine string, l Link) error {
	return s.update(engine, func(links []Link) ([]Link, error) {
		if !slices.Contains(links, l) {
			return nil, fmt.Errorf(i18n.T("%s と %s はつながっていません", "%s and %s are not linked"), l.From, l.To)
		}
		return slices.DeleteFunc(links, func(x Link) bool { return x == l }), nil
	})
}

// Ordering returns the links that decide what starts first. Projects may need
// each other once they run (one calls the API of the other, which calls back);
// then the earlier link counts, and the one that would close the circle does not.
func Ordering(links []Link) []Link {
	var out []Link
	for _, l := range links {
		if !slices.Contains(visit(out, l.To), l.From) {
			out = append(out, l)
		}
	}
	return out
}

// StartOrder returns the project and all it needs, directly or not, in the
// order to start them: the project itself is the last.
func StartOrder(links []Link, project string) []string {
	return visit(Ordering(links), project)
}

func visit(links []Link, project string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(string)
	walk = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, l := range links {
			if l.From == name {
				walk(l.To)
			}
		}
		out = append(out, name)
	}
	walk(project)
	return out
}

// Workspace returns all projects connected with one, in the order to start them.
func Workspace(links []Link, project string) []string {
	members := []string{project}
	for i := 0; i < len(members); i++ {
		for _, l := range links {
			if l.From == members[i] {
				members = with(members, l.To)
			}
			if l.To == members[i] {
				members = with(members, l.From)
			}
		}
	}
	sort.Strings(members)
	var out []string
	for _, m := range members {
		for _, n := range StartOrder(links, m) {
			out = with(out, n)
		}
	}
	return out
}

func with(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// Usable says whether a project can serve those who need it.
func Usable(p Project) Need {
	n := Need{Project: p.Name, Progress: Ready}
	switch {
	case !slices.ContainsFunc(p.Services, func(s Service) bool { return hasRegular(s) }):
		n.Progress, n.Reason = Broken, i18n.T("コンテナがありません", "it has no containers")
		return n
	case isDown(p):
		n.Progress, n.Reason = Broken, i18n.T("止まっています", "it is stopped")
		return n
	}
	if c := Checks(p)[0]; c.Progress != Ready { // the worst comes first
		n.Progress, n.Reason = c.Progress, c.Service+": "+c.Reason
	}
	return n
}

// addLinked adds the projects that links name and the engine has nothing of.
func addLinked(snap *Snapshot, links []Link, known map[string]Known) {
	for _, l := range links {
		for _, name := range []string{l.From, l.To} {
			if slices.ContainsFunc(snap.Projects, func(p Project) bool { return p.Name == name }) {
				continue
			}
			k := known[name]
			snap.Projects = append(snap.Projects, Project{
				Name: name, Health: Stopped, Services: []Service{}, Volumes: []string{}, Networks: []string{},
				Dir: k.Dir, ConfigFiles: append([]string{}, k.ConfigFiles...), LastUsed: k.LastUsed,
				Folder: folders.Info{State: folders.Unknown}, Needs: []Need{}, NeededBy: []string{},
			})
		}
	}
}

// applyLinks tells each project about those it needs. One that runs without
// them is not fine, even if its own containers are.
func applyLinks(snap *Snapshot, links []Link) {
	index := map[string]int{}
	for i, p := range snap.Projects {
		index[p.Name] = i
	}
	usable := map[string]Need{}
	for _, l := range links {
		usable[l.To] = Usable(snap.Projects[index[l.To]])
	}
	ordering := Ordering(links)
	for _, l := range links {
		from, to := &snap.Projects[index[l.From]], &snap.Projects[index[l.To]]
		n := usable[l.To]
		n.Loop = !slices.Contains(ordering, l)
		from.Needs = append(from.Needs, n)
		to.NeededBy = append(to.NeededBy, l.From)
		if from.Health == OK && worse(n.Progress, Waiting) {
			from.Health = Warning
		}
	}
	sortProjects(snap.Projects)
}

// Unmet returns the needs that do not work, for people.
func (p Project) Unmet() []string {
	var out []string
	for _, n := range p.Needs {
		if n.Progress != Ready {
			out = append(out, fmt.Sprintf(i18n.T("依存先の %s: %s", "depends on %s: %s"), n.Project, n.Reason))
		}
	}
	return out
}

func (m *Manager) links(c *connection) []Link {
	if m.Links == nil {
		return nil
	}
	links, err := m.Links.Get(c.info.ID)
	if err != nil {
		m.log().Warn("read the links", "err", err)
	}
	return links
}

// ProjectLinks returns the links between the projects of the engine.
func (m *Manager) ProjectLinks(ctx context.Context) ([]Link, error) {
	var out []Link
	err := m.use(ctx, func(c *connection) error {
		out = m.links(c)
		return nil
	})
	return out, err
}

// Link remembers that a project needs another one.
func (m *Manager) Link(ctx context.Context, from, to string) error {
	snap, err := m.Load(ctx)
	if err != nil {
		return err
	}
	for _, name := range []string{from, to} {
		if !slices.ContainsFunc(snap.Projects, func(p Project) bool { return p.Name == name }) {
			return fmt.Errorf(i18n.T("プロジェクト %s がありません。一度起動すると、つなげます", "There is no project %s. Start it once, and you can link it"), name)
		}
	}
	return m.use(ctx, func(c *connection) error { return m.Links.add(c.info.ID, Link{from, to}) })
}

// Unlink forgets it.
func (m *Manager) Unlink(ctx context.Context, from, to string) error {
	return m.use(ctx, func(c *connection) error { return m.Links.remove(c.info.ID, Link{from, to}) })
}

// CreateNetwork creates a network that Compose files declare as external.
func (m *Manager) CreateNetwork(ctx context.Context, name string) error {
	return m.use(ctx, func(c *connection) error { return c.client.CreateNetwork(ctx, name) })
}

// Project reads one project.
func (m *Manager) Project(ctx context.Context, name string) (Project, error) {
	snap, err := m.Load(ctx)
	if err != nil {
		return Project{}, err
	}
	for _, p := range snap.Projects {
		if p.Name == name {
			return p, nil
		}
	}
	return Project{}, fmt.Errorf(i18n.T("プロジェクト %s がありません", "There is no project %s"), strings.TrimSpace(name))
}
