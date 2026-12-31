package inventory

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tricknotes/merry-desktop/internal/endpoint"
	"github.com/tricknotes/merry-desktop/internal/folders"
)

// These tests use a real engine. They run where MERRY_TEST_ENGINE is set and
// only touch what they create.

func docker(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("docker", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func realManager(t *testing.T) *Manager {
	t.Helper()
	if os.Getenv("MERRY_TEST_ENGINE") == "" {
		t.Skip("MERRY_TEST_ENGINE is not set")
	}
	t.Parallel()
	looker := folders.NewLooker(nil)
	looker.Host = docker(t, "", "info", "--format", "{{.Name}}") // the engine is on this machine
	return &Manager{Find: endpoint.NewFinder().Find, Look: looker.Look, Known: &KnownStore{}}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func find(t *testing.T, m *Manager, name string) Project {
	t.Helper()
	snap, err := m.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range snap.Projects {
		if p.Name == name {
			return p
		}
	}
	return Project{}
}

func TestEngineShop(t *testing.T) {
	m := realManager(t)
	const name = "merry-test-shop"
	dir, err := filepath.Abs("../../examples/shop")
	if err != nil {
		t.Fatal(err)
	}
	compose := func(args ...string) {
		cmd := exec.Command("docker", append([]string{"compose", "-p", name}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "SHOP_PORT=18099")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("compose %v: %v\n%s", args, err, out)
		}
	}
	t.Cleanup(func() { compose("down", "-v") })
	compose("up", "-d")

	eventually(t, "search gets unhealthy", func() bool {
		p := find(t, m, name)
		return p.Health == Failed && service(t, p, "search").Health == Failed
	})
	p := find(t, m, name)
	for n, want := range map[string]Health{"gateway": OK, "migrate": Done, "db": OK, "mailer": Failed, "search": Failed, "worker": OK} {
		if s := service(t, p, n); s.Health != want {
			t.Errorf("%s = %s (%s), want %s", n, s.Health, s.Reason, want)
		}
	}
	progress := map[string]Progress{}
	for _, c := range Checks(p) {
		progress[c.Service] = c.Progress
	}
	for n, want := range map[string]Progress{"gateway": Ready, "migrate": Ready, "mailer": Broken, "search": Trouble} {
		if progress[n] != want {
			t.Errorf("progress of %s = %s, want %s", n, progress[n], want)
		}
	}
	if s := service(t, p, "search"); s.Containers[0].Output != "index is missing" || !slices.Equal(s.Affects, []string{"recommend"}) {
		t.Errorf("search: output %q, affects %v", s.Containers[0].Output, s.Affects)
	}
	if s := service(t, p, "gateway"); len(s.Ports) == 0 || s.Ports[0].Public != 18099 {
		t.Errorf("gateway ports = %+v", s.Ports)
	}
	if n := len(service(t, p, "worker").Containers); n != 2 {
		t.Errorf("worker has %d containers", n)
	}

	var ids []string
	for _, c := range p.Containers() {
		ids = append(ids, c.ID)
	}
	lines, err := m.Logs(context.Background(), LogRequest{Containers: ids})
	if err != nil || !slices.ContainsFunc(lines, func(l LogLine) bool { return l.Text == "cannot reach smtp" && l.Stderr }) {
		t.Errorf("logs: %d lines, err %v", len(lines), err)
	}
	last := lines[len(lines)-1].Time
	more, err := m.Logs(context.Background(), LogRequest{Containers: ids, Since: last.Format(time.RFC3339Nano)})
	if err != nil || slices.ContainsFunc(more, func(l LogLine) bool { return !l.Time.After(last) }) {
		t.Errorf("logs since the last line repeat it (err %v)", err)
	}

	if err := m.ActOnProject(context.Background(), name, nil, ActionStop); err != nil {
		t.Fatal(err)
	}
	// The list of the engine can lag a moment behind the stop it confirmed. A
	// container that was missed would keep running, and fail this.
	eventually(t, "all containers are stopped", func() bool { p := find(t, m, name); return p.Name != "" && !p.Active() })
	if err := m.ActOnProject(context.Background(), name, []string{"db"}, ActionStart); err != nil {
		t.Fatal(err)
	}
	eventually(t, "db runs", func() bool { return service(t, find(t, m, name), "db").Containers[0].Active() })
	if p := find(t, m, name); service(t, p, "api").Containers[0].Active() {
		t.Error("only db must run")
	}
}

// The main story: a worktree is removed while its containers and volumes stay.
func TestEngineCleanupOfARemovedWorktree(t *testing.T) {
	m := realManager(t)
	root := t.TempDir()
	const name = "merry-test-worktree"
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte(`services:
  db:
    image: alpine:3.22
    command: sh -c 'echo keep > /data/file'
    volumes: ["data:/data"]
volumes:
  data:
`), 0o644); err != nil {
		t.Fatal(err)
	}
	docker(t, dir, "compose", "up")
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", name+"-db-1").Run()
		_ = exec.Command("docker", "network", "rm", name+"_default").Run()
		_ = exec.Command("docker", "volume", "rm", name+"_data").Run()
	})

	group := func(id string) *Group {
		plan, err := m.Cleanup(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		s, _ := section(plan, id)
		for _, g := range s.Groups {
			if strings.HasSuffix(g.Title, name) {
				return &g
			}
		}
		return nil
	}
	if group(SectionGone) != nil {
		t.Fatal("the folder exists, but the project is offered")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	g := group(SectionGone)
	if g == nil || len(g.Items) != 3 {
		t.Fatalf("offered: %+v", g)
	}
	var picked []Removal
	for _, i := range g.Items {
		picked = append(picked, Removal{Kind: i.Kind, ID: i.ID, Name: i.Name, Gone: name})
	}

	// The folder comes back before the user confirms: nothing is removed.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := m.Remove(context.Background(), picked, nil)
	if err != nil || slices.ContainsFunc(res, func(r Removed) bool { return r.Error == "" }) {
		t.Fatalf("removed although the folder is back: %+v, %v", res, err)
	}
	_ = os.RemoveAll(dir)

	slices.Reverse(picked) // the order does not matter
	res, err = m.Remove(context.Background(), picked, nil)
	if err != nil || slices.ContainsFunc(res, func(r Removed) bool { return r.Error != "" }) {
		t.Fatalf("remove: %+v, %v", res, err)
	}
	if p := find(t, m, name); p.Name != "" {
		t.Errorf("left over: %+v", p)
	}
}

func TestEngineRefusesWhatIsInUse(t *testing.T) {
	m := realManager(t)
	const name = "merry-test-inuse"
	docker(t, "", "volume", "create", name)
	docker(t, "", "run", "-d", "--init", "--name", name, "-v", name+":/data", "alpine:3.22", "sleep", "infinity")
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", name).Run()
		_ = exec.Command("docker", "volume", "rm", name).Run()
	})
	id := docker(t, "", "inspect", "--format", "{{.Id}}", name)
	res, err := m.Remove(context.Background(), []Removal{{Kind: KindVolume, ID: name}, {Kind: KindContainer, ID: id}}, nil)
	if err != nil || len(res) != 2 || res[0].Error == "" || res[1].Error == "" {
		t.Errorf("a running container and its volume must stay: %+v, %v", res, err)
	}
	if got := docker(t, "", "inspect", "--format", "{{.State.Running}}", name); got != "true" {
		t.Errorf("running = %s", got)
	}
}

func TestEngineShowsAStopAtOnce(t *testing.T) {
	m := realManager(t)
	const name = "merry-test-stop"
	t.Cleanup(func() { docker(t, "", "rm", "-f", name) })
	docker(t, "", "create", "--name", name, "--init", "--label", "com.docker.compose.project="+name, "--label", "com.docker.compose.service=app",
		"--health-cmd", "true", "--health-interval", "1s", "alpine:3.22", "sleep", "600")
	ctx := context.Background()
	for range 5 {
		if err := m.ActOnProject(ctx, name, nil, ActionStart); err != nil {
			t.Fatal(err)
		}
		if err := m.ActOnProject(ctx, name, nil, ActionStop); err != nil {
			t.Fatal(err)
		}
		if p := find(t, m, name); p.Active() {
			t.Fatalf("still active: %+v", p.Containers())
		}
	}
}
