package inventory

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLinkStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "links.json")
	s := &LinkStore{Path: path}
	for _, l := range []Link{{"portal", "idp"}, {"web", "portal"}, {"web", "portal"}} {
		if err := s.add("e", l); err != nil {
			t.Fatal(err)
		}
	}
	if s.add("e", Link{"idp", "idp"}) == nil {
		t.Error("a project is linked to itself")
	}
	if err := s.add("other", Link{"idp", "web"}); err != nil {
		t.Errorf("links of another engine matter: %v", err)
	}
	if got, err := (&LinkStore{Path: path}).Get("e"); err != nil || len(got) != 2 {
		t.Errorf("links = %v, %v", got, err)
	}
	if err := s.remove("e", Link{"web", "portal"}); err != nil {
		t.Error(err)
	}
	if s.remove("e", Link{"web", "portal"}) == nil {
		t.Error("removed twice")
	}
}

func TestProjectStartOrder(t *testing.T) {
	links := []Link{{"web", "portal"}, {"web", "mail"}, {"portal", "idp"}, {"admin", "idp"}, {"x", "y"}}
	if got := StartOrder(links, "web"); !slices.Equal(got, []string{"idp", "portal", "mail", "web"}) {
		t.Errorf("start order = %v", got)
	}
	got := Workspace(links, "portal")
	if len(got) != 5 || slices.Contains(got, "x") {
		t.Errorf("workspace = %v", got)
	}
	for _, l := range links[:4] {
		if slices.Index(got, l.To) > slices.Index(got, l.From) {
			t.Errorf("%s comes before %s: %v", l.From, l.To, got)
		}
	}
}

func TestApplyLinks(t *testing.T) {
	project := func(name string, s ...Service) Project {
		p := Project{Name: name, Services: s}
		finishProject(&p, time.Now())
		return p
	}
	up, ended := ctr("running", OK), ctr("exited", Stopped)
	snap := Snapshot{Projects: []Project{
		project("portal", svc("web", up)), project("idp", svc("server", ended)),
		project("batch", svc("job", up)), project("mail", svc("smtp", ctr("running", Starting))),
	}}
	links := []Link{{"portal", "idp"}, {"batch", "mail"}, {"portal", "gone"}}
	addLinked(&snap, links, map[string]Known{"gone": {Dir: "/src/gone"}})
	applyLinks(&snap, links)
	find := func(name string) Project {
		return snap.Projects[slices.IndexFunc(snap.Projects, func(p Project) bool { return p.Name == name })]
	}
	portal := find("portal")
	if portal.Health != Warning || len(portal.Needs) != 2 || portal.Needs[0].Reason != "止まっています" || portal.Needs[1].Progress != Broken {
		t.Errorf("portal = %s, %+v", portal.Health, portal.Needs)
	}
	if b := find("batch"); b.Health != OK || b.Needs[0].Progress != Waiting {
		t.Errorf("batch = %s, %+v", b.Health, b.Needs)
	}
	if g := find("gone"); g.Dir != "/src/gone" || !slices.Equal(g.NeededBy, []string{"portal"}) {
		t.Errorf("gone = %+v", g)
	}
	if snap.Projects[0].Name != "portal" {
		t.Error("what needs attention is not first")
	}
}

func TestProjectsThatNeedEachOther(t *testing.T) {
	links := []Link{{"portal", "idp"}, {"web", "portal"}, {"idp", "portal"}, {"idp", "web"}}
	if got := Ordering(links); !slices.Equal(got, links[:2]) {
		t.Errorf("ordering = %v", got)
	}
	if got := StartOrder(links, "idp"); !slices.Equal(got, []string{"idp"}) {
		t.Errorf("idp waits for %v", got)
	}
	if got := StartOrder(links, "web"); !slices.Equal(got, []string{"idp", "portal", "web"}) {
		t.Errorf("start order = %v", got)
	}
	if got := Workspace(links, "idp"); !slices.Equal(got, []string{"idp", "portal", "web"}) {
		t.Errorf("workspace = %v", got)
	}
	// Without the first link, the other direction decides.
	if got := StartOrder(links[2:3], "idp"); !slices.Equal(got, []string{"portal", "idp"}) {
		t.Errorf("start order = %v", got)
	}

	snap := Snapshot{Projects: []Project{
		{Name: "portal", Services: []Service{svc("web", ctr("exited", Stopped))}},
		{Name: "idp", Services: []Service{svc("web", ctr("running", OK))}},
	}}
	for i := range snap.Projects {
		finishProject(&snap.Projects[i], now)
	}
	applyLinks(&snap, []Link{{"portal", "idp"}, {"idp", "portal"}})
	for _, p := range snap.Projects {
		if len(p.Needs) != 1 || p.Needs[0].Loop != (p.Name == "idp") || (p.Name == "idp" && p.Health != Warning) {
			t.Errorf("%s = %s, %+v", p.Name, p.Health, p.Needs)
		}
	}
}
