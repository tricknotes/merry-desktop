package host

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tricknotes/merry-desktop/internal/inventory"
)

func TestRebuildArgs(t *testing.T) {
	got := strings.Join(RebuildArgs([]string{"api", "web"}, map[string]int{"api": 3, "web": 1, "db": 2}, true), " ")
	if want := "up -d --build --force-recreate --no-deps --renew-anon-volumes --scale api=3 api web"; got != want {
		t.Errorf("got %s", got)
	}
}

// engineProject is a Compose project of the test, removed at its end.
type engineProject struct {
	t         *testing.T
	name, dir string
	board     *inventory.Manager
	starter   Starter
}

func newEngineProject(t *testing.T, name string, files map[string]string) *engineProject {
	t.Helper()
	if os.Getenv("MERRY_TEST_ENGINE") == "" {
		t.Skip("set MERRY_TEST_ENGINE=1 to use the Docker Engine of this machine")
	}
	o := Options{DataDir: t.TempDir(), SnapshotDir: t.TempDir()}
	e := &engineProject{t: t, name: name, dir: t.TempDir(), board: NewManager(o)}
	e.starter = Starter{Board: e.board, Envs: NewEnvs(o)}
	for f, content := range files {
		e.write(f, content)
	}
	t.Cleanup(func() { e.compose("down", "-v", "--rmi", "local", "-t", "1") })
	return e
}

func (e *engineProject) write(file, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, file), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *engineProject) docker(args ...string) string {
	e.t.Helper()
	cmd := exec.Command("docker", args...)
	cmd.Dir = e.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (e *engineProject) compose(args ...string) string {
	e.t.Helper()
	return e.docker(append([]string{"compose", "-p", e.name}, args...)...)
}

func (e *engineProject) load() inventory.Project {
	e.t.Helper()
	p, err := e.board.Project(context.Background(), e.name)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *engineProject) ids(service string) []string {
	e.t.Helper()
	var ids []string
	for _, c := range e.load().Containers() {
		if c.Service == service {
			ids = append(ids, c.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func TestEngineRebuild(t *testing.T) {
	e := newEngineProject(t, "merry-test-rebuild", map[string]string{
		"Dockerfile": "FROM alpine:3.22\nCOPY version /version\n",
		"version":    "one",
		"compose.yml": `services:
  api: {build: ., command: sleep 600, init: true, volumes: [/cache], depends_on: [db]}
  db: {image: "alpine:3.22", command: sleep 600, init: true}
`})
	ctx := context.Background()
	e.compose("up", "-d", "--scale", "api=2")
	db, api := e.ids("db"), e.ids("api")
	e.docker("exec", e.name+"-api-1", "touch", "/cache/kept")

	e.write("version", "two")
	if err := e.starter.Rebuild(ctx, e.load(), "api", false); err != nil {
		t.Fatal(err)
	}
	next := e.ids("api")
	if len(next) != 2 || next[0] == api[0] || next[0] == api[1] || !slices.Equal(e.ids("db"), db) {
		t.Errorf("api %v -> %v, db %v -> %v", api, next, db, e.ids("db"))
	}
	if got := e.docker("exec", e.name+"-api-1", "sh", "-c", "cat /version; ls /cache"); got != "twokept" {
		t.Errorf("after the rebuild: %q", got)
	}

	e.write("Dockerfile", "FROM alpine:3.22\nRUN echo no such thing >&2; exit 3\n")
	err := e.starter.Rebuild(ctx, e.load(), "api", false)
	if err == nil || !strings.Contains(err.Error(), "exit code: 3") {
		t.Errorf("a failed build: %v", err)
	}
	if !slices.Equal(e.ids("api"), next) || !e.load().Active() {
		t.Error("a failed build replaced the containers")
	}

	e.write("Dockerfile", "FROM alpine:3.22\n")
	for _, c := range e.load().Containers() { // renewing leaves the old ones behind
		for _, m := range c.Mounts {
			t.Cleanup(func() { e.docker("volume", "rm", "-f", m.Name) })
		}
	}
	if err := e.starter.Rebuild(ctx, e.load(), "api", true); err != nil {
		t.Fatal(err)
	}
	if got := e.docker("exec", e.name+"-api-1", "ls", "/cache"); got != "" {
		t.Errorf("the anonymous volume was kept: %q", got)
	}
	if err := e.starter.Rebuild(ctx, e.load(), "nope", false); err == nil {
		t.Error("an unknown service was built")
	}
}
