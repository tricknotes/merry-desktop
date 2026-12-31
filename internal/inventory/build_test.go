package inventory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/folders"
)

var now = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

type fake struct {
	raw Raw
}

func (f *fake) container(project, service, state, status, depends string, change ...func(*dockerapi.Container, *dockerapi.ContainerDetail)) {
	c := dockerapi.Container{
		ID: project + "-" + service + "-id", Names: []string{"/" + project + "-" + service + "-1"}, State: state, Status: status,
		Image: "alpine", ImageID: "sha256:alpine", Created: now.Add(-time.Hour).Unix(), Labels: map[string]string{},
	}
	if project != "" {
		c.Labels = map[string]string{labelProject: project, labelService: service, labelDependsOn: depends, labelDir: "/src/" + project}
	}
	var d dockerapi.ContainerDetail
	d.State.Status = state
	d.State.ExitCode = exitCode(status)
	if state == "exited" {
		d.State.FinishedAt = now.Add(-time.Minute)
	}
	for _, f := range change {
		f(&c, &d)
	}
	if f.raw.Details == nil {
		f.raw.Details = map[string]dockerapi.ContainerDetail{}
	}
	f.raw.Containers = append(f.raw.Containers, c)
	f.raw.Details[c.ID] = d
}

func (f *fake) volume(name, project string) {
	labels := map[string]string{}
	if project != "" {
		labels = map[string]string{labelProject: project, labelVolume: name}
	}
	f.raw.Volumes = append(f.raw.Volumes, dockerapi.Volume{Name: name, Labels: labels})
}

func finished(ago time.Duration) func(*dockerapi.Container, *dockerapi.ContainerDetail) {
	return func(c *dockerapi.Container, d *dockerapi.ContainerDetail) {
		d.State.FinishedAt = now.Add(-ago)
		c.Created = now.Add(-ago - time.Hour).Unix()
	}
}

func mounts(volumes ...string) func(*dockerapi.Container, *dockerapi.ContainerDetail) {
	return func(c *dockerapi.Container, _ *dockerapi.ContainerDetail) {
		for _, v := range volumes {
			c.Mounts = append(c.Mounts, dockerapi.Mount{Type: "volume", Name: v, Destination: "/" + v})
		}
	}
}

func service(t *testing.T, p Project, name string) Service {
	t.Helper()
	for _, s := range p.Services {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no service %s", name)
	return Service{}
}

func TestBuildExplainsWhatIsBroken(t *testing.T) {
	var f fake
	f.container("shop", "db", "running", "Up 3 minutes (unhealthy)", "", func(_ *dockerapi.Container, d *dockerapi.ContainerDetail) {
		d.State.Health = &dockerapi.Health{Status: "unhealthy"}
		d.State.Health.Log = append(d.State.Health.Log, struct {
			Start    time.Time
			ExitCode int
			Output   string
		}{ExitCode: 1, Output: "no route\n"})
	})
	f.container("shop", "migrate", "exited", "Exited (0) 2 minutes ago", "db:service_healthy:false")
	f.container("shop", "api", "running", "Up 2 minutes", "db:service_healthy:false,migrate:service_completed_successfully:false,gone:service_started:false")
	f.container("shop", "web", "running", "Up 2 minutes (health: starting)", "api:service_started:false")
	f.container("shop", "cache", "exited", "Exited (143) 2 minutes ago", "")
	f.container("shop", "mail", "exited", "Exited (127) 2 minutes ago", "")
	snap := Build(f.raw, nil, now)
	if len(snap.Projects) != 1 {
		t.Fatalf("projects = %+v", snap.Projects)
	}
	p := snap.Projects[0]
	if p.Health != Failed || p.Dir != "/src/shop" {
		t.Errorf("project = %s %s", p.Health, p.Dir)
	}
	for name, want := range map[string]Health{"db": Failed, "migrate": Done, "api": OK, "web": Starting, "cache": Stopped, "mail": Failed} {
		if got := service(t, p, name); got.Health != want {
			t.Errorf("%s = %s (%s), want %s", name, got.Health, got.Reason, want)
		}
	}
	db := service(t, p, "db")
	if !slices.Equal(db.Affects, []string{"api", "migrate", "web"}) || db.Containers[0].Output != "no route" {
		t.Errorf("db affects %v, output %q", db.Affects, db.Containers[0].Output)
	}
	api := service(t, p, "api")
	if !slices.Equal(api.BlockedBy, []string{"db"}) {
		t.Errorf("api is blocked by %v", api.BlockedBy)
	}
	if i := slices.IndexFunc(api.DependsOn, func(d Dependency) bool { return d.Service == "gone" }); i < 0 || !api.DependsOn[i].Missing {
		t.Errorf("a dependency without a container must be marked: %+v", api.DependsOn)
	}
}

func TestAProjectThatWasStoppedIsNotBroken(t *testing.T) {
	var f fake
	f.container("a", "job", "exited", "Exited (0) 2 days ago", "", finished(48*time.Hour))
	f.container("a", "web", "exited", "Exited (1) 2 days ago", "", finished(48*time.Hour))
	f.container("b", "web", "exited", "Exited (1) 1 minute ago", "")
	snap := Build(f.raw, nil, now)
	if snap.Projects[0].Name != "b" || snap.Projects[0].Health != Failed {
		t.Errorf("a fresh crash comes first: %+v", snap.Projects[0])
	}
	if snap.Projects[1].Health != Stopped || snap.Projects[1].Services[0].Health != Stopped {
		t.Errorf("project that has been down: %+v", snap.Projects[1])
	}
}

func section(p Plan, id string) (Section, bool) {
	i := slices.IndexFunc(p.Sections, func(s Section) bool { return s.ID == id })
	if i < 0 {
		return Section{}, false
	}
	return p.Sections[i], true
}

func names(s Section) []string {
	var out []string
	for _, g := range s.Groups {
		for _, i := range g.Items {
			out = append(out, i.Name)
		}
	}
	slices.Sort(out)
	return out
}

func TestPlanCleanup(t *testing.T) {
	const anon = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var f fake
	f.container("gone", "web", "exited", "Exited (0) 1 day ago", "", mounts("gone_data", "shared", anon))
	f.container("live", "web", "running", "Up 1 day", "", mounts("live_data", "shared"))
	f.container("ghost", "web", "running", "Up 1 day", "")
	f.container("old", "web", "exited", "Exited (0) 9 days ago", "", mounts("old_data"), finished(9*24*time.Hour))
	f.container("recent", "web", "exited", "Exited (0) 1 day ago", "", finished(24*time.Hour))
	f.container("", "x", "exited", "Exited (0) 9 days ago", "", finished(9*24*time.Hour))
	f.volume("gone_data", "gone")
	f.volume("shared", "gone") // another project mounts it
	f.volume("live_data", "live")
	f.volume("old_data", "old")
	f.volume("down_data", "down") // docker compose down
	f.volume("mine", "")
	f.volume(anon, "")
	f.raw.Images = []dockerapi.Image{
		{ID: "sha256:alpine", RepoTags: []string{"alpine:3"}, Size: 5},
		{ID: "sha256:0123456789abcdef", Size: 100},
		{ID: "sha256:tagged", RepoTags: []string{"old:1"}, Size: 50},
		{ID: "sha256:built", RepoTags: []string{"gone-web"}, Size: 70, Labels: map[string]string{labelProject: "gone"}},
	}
	f.raw.Networks = []dockerapi.Network{
		{ID: "n0", Name: "bridge"},
		{ID: "n1", Name: "down_default", Labels: map[string]string{labelProject: "down"}},
	}
	snap := Build(f.raw, nil, now)
	for i, p := range snap.Projects {
		state := folders.Exists
		if p.Name == "gone" || p.Name == "ghost" {
			state = folders.Missing
		}
		snap.Projects[i].Folder.State = state
	}
	plan := PlanCleanup(snap, dockerapi.DiskUsage{}, nil, now)

	gone, _ := section(plan, SectionGone)
	if want := []string{anon, "gone-web", "gone-web-1", "gone_data"}; !gone.Preselect || !slices.Equal(names(gone), want) {
		t.Errorf("gone = %v, want %v", names(gone), want)
	}
	unused, _ := section(plan, SectionUnused)
	if want := []string{"0123456789ab", "down_default"}; !unused.Preselect || !slices.Equal(names(unused), want) {
		t.Errorf("unused = %v, want %v", names(unused), want)
	}
	run, _ := section(plan, SectionRunning)
	if want := []string{"ghost-web-1"}; run.Preselect || !slices.Equal(names(run), want) || !run.Groups[0].Items[0].Running {
		t.Errorf("running = %v, want %v", names(run), want)
	}
	review, _ := section(plan, SectionReview)
	if want := []string{"-x-1", "down_data", "mine", "old-web-1", "old:1"}; review.Preselect || !slices.Equal(names(review), want) {
		t.Errorf("review = %v, want %v", names(review), want)
	}
}

// Not having looked everywhere must not read as "there is none".
func TestAnIncompleteSearchIsNotProof(t *testing.T) {
	var f fake
	f.volume("down_data", "down")
	snap := Build(f.raw, nil, now)
	for complete, want := range map[bool]string{true: "見つかりませんでした", false: "探しきれませんでした"} {
		review, _ := section(PlanCleanup(snap, dockerapi.DiskUsage{}, &Places{Complete: complete}, now), SectionReview)
		if got := review.Groups[0].Detail; !strings.Contains(got, want) {
			t.Errorf("complete %v: %q", complete, got)
		}
	}
}

func TestPlanProject(t *testing.T) {
	var f fake
	f.container("done", "web", "running", "Up 1 day", "", mounts("done_data", "shared"))
	f.container("live", "web", "running", "Up 1 day", "", mounts("shared"))
	f.volume("done_data", "done")
	f.volume("shared", "done")
	g, ok := PlanProject(Build(f.raw, nil, now), dockerapi.DiskUsage{}, "done", now)
	if got := names(Section{Groups: []Group{g}}); !ok || !slices.Equal(got, []string{"done-web-1", "done_data"}) || !g.Items[0].Running {
		t.Errorf("project = %v, %+v", got, g)
	}
	if len(g.Kept) != 1 || g.Kept[0].Name != "shared" || !slices.Equal(g.Kept[0].UsedBy, []string{"live-web-1"}) {
		t.Errorf("kept = %+v", g.Kept)
	}
	if _, ok := PlanProject(Build(f.raw, nil, now), dockerapi.DiskUsage{}, "typo", now); ok {
		t.Error("a project that does not exist")
	}
}

// Data must never start out selected unless the folder is known to be gone.
func TestUnknownFoldersAreNotPreselected(t *testing.T) {
	var f fake
	f.container("p", "db", "exited", "Exited (0) 30 days ago", "", mounts("p_data"), finished(30*24*time.Hour))
	f.volume("p_data", "p")
	f.volume("q_data", "q")
	plan := PlanCleanup(Build(f.raw, nil, now), dockerapi.DiskUsage{}, nil, now)
	for _, s := range plan.Sections {
		if s.Preselect {
			t.Errorf("section %s is preselected: %v", s.ID, names(s))
		}
	}
}

func TestSettle(t *testing.T) {
	infos := map[string]folders.Info{
		"/a": {State: folders.Missing}, "/b": {State: folders.Exists, Branch: "b"}, "/c": {State: folders.Unknown}, "/d": {State: folders.Missing},
	}
	for _, tc := range []struct {
		dir  string
		dirs []string
		want string
		st   folders.State
	}{
		{"/a", []string{"/a"}, "/a", folders.Missing},
		{"/a", []string{"/b", "/a"}, "/b", folders.Exists}, // another worktree still has it
		{"/a", []string{"/c", "/a"}, "/a", folders.Unknown},
		{"/a", []string{"/d", "/a"}, "/a", folders.Missing},
		{"", nil, "", folders.Unknown},
	} {
		if dir, i := settle(tc.dir, tc.dirs, infos); dir != tc.want || i.State != tc.st {
			t.Errorf("settle(%s, %v) = %s %s, want %s %s", tc.dir, tc.dirs, dir, i.State, tc.want, tc.st)
		}
	}
}

func TestKnownStoreRemembersAcrossRuns(t *testing.T) {
	path := t.TempDir() + "/projects.json"
	s := &KnownStore{Path: path}
	for _, dir := range []string{"/w1", "/w2"} {
		if err := s.Remember("e", map[string]Known{"p": {Dir: dir, Dirs: []string{dir}, LastUsed: now}}, now); err != nil {
			t.Fatal(err)
		}
	}
	got := (&KnownStore{Path: path}).Get("e")["p"]
	if got.Dir != "/w2" || !slices.Equal(got.Dirs, []string{"/w1", "/w2"}) {
		t.Errorf("known = %+v", got)
	}
}

func TestStartOrder(t *testing.T) {
	dep := func(names ...string) (out []Dependency) {
		for _, n := range names {
			out = append(out, Dependency{Service: n})
		}
		return
	}
	levels := startOrder([]Service{
		{Name: "web", DependsOn: dep("api")}, {Name: "api", DependsOn: dep("db", "not-there")}, {Name: "db"}, {Name: "cache"},
	})
	var got [][]string
	for _, l := range levels {
		var n []string
		for _, s := range l {
			n = append(n, s.Name)
		}
		got = append(got, n)
	}
	if len(got) != 3 || !slices.Equal(got[0], []string{"db", "cache"}) || got[1][0] != "api" || got[2][0] != "web" {
		t.Errorf("order = %v", got)
	}
}

func networks(names ...string) func(*dockerapi.Container, *dockerapi.ContainerDetail) {
	return func(c *dockerapi.Container, _ *dockerapi.ContainerDetail) {
		if err := json.Unmarshal([]byte(`{"NetworkSettings":{"Networks":{"`+strings.Join(names, `":{},"`)+`":{}}}}`), c); err != nil {
			panic(err)
		}
	}
}

func TestBridges(t *testing.T) {
	var f fake
	f.container("idp", "web", "running", "Up 1 day", "", networks("idp_default"))
	f.container("portal", "web", "running", "Up 1 day", "", networks("portal_default", "idp_default")) // joins one: not a bridge
	f.container("zone", "proxy", "running", "Up 1 day", "", networks("zone_default", "portal_default", "idp_default"))
	f.container("", "proxy", "exited", "Exited (0) 1 day ago", "", networks("web", "portal_default", "idp_default", "bridge"))
	for _, p := range []string{"idp", "portal", "zone"} {
		f.raw.Networks = append(f.raw.Networks, dockerapi.Network{Name: p + "_default", Labels: map[string]string{labelProject: p}})
	}
	f.raw.Networks = append(f.raw.Networks, dockerapi.Network{Name: "web"}, dockerapi.Network{Name: "bridge"})
	snap := Build(f.raw, nil, now)
	if len(snap.Bridges) != 2 {
		t.Fatalf("bridges = %+v", snap.Bridges)
	}
	for i, want := range []Bridge{{Container: "-proxy-1", Health: Stopped}, {Container: "zone-proxy-1", Project: "zone", Health: OK}} {
		b := snap.Bridges[i]
		if b.Container != want.Container || b.Project != want.Project || b.Health != want.Health || !slices.Equal(b.Projects, []string{"idp", "portal"}) {
			t.Errorf("bridge = %+v", b)
		}
	}
	for _, n := range snap.Networks {
		if want := []string{"-proxy-1", "zone-proxy-1", "portal-web-1", "idp-web-1"}; n.Name == "idp_default" && !slices.Equal(n.UsedBy, want) {
			t.Errorf("used by %v, want %v", n.UsedBy, want)
		}
	}
}

// A network that a shared proxy joined cannot be removed, and the user should
// know why it stays.
func TestPlanProjectNamesWhoKeepsANetwork(t *testing.T) {
	var f fake
	f.container("shop", "web", "running", "Up 1 day", "", networks("shop_default"))
	f.container("", "proxy", "running", "Up 1 day", "", networks("shop_default"))
	f.raw.Networks = []dockerapi.Network{{ID: "n1", Name: "shop_default", Labels: map[string]string{labelProject: "shop"}}}
	g, _ := PlanProject(Build(f.raw, nil, now), dockerapi.DiskUsage{}, "shop", now)
	if len(g.Items) != 1 || len(g.Kept) != 1 || g.Kept[0].Kind != KindNetwork || !slices.Equal(g.Kept[0].UsedBy, []string{"-proxy-1"}) {
		t.Errorf("items = %+v, kept = %+v", g.Items, g.Kept)
	}
}
