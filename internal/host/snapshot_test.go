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

// Saves the data of a project, changes it and goes back; also from another
// worktree of the same repository (F-44).
func TestEngineSnapshots(t *testing.T) {
	ctx := context.Background()
	e := newEngineProject(t, "merry-test-snap", map[string]string{"compose.yml": `services:
  app: {image: "alpine:3.22", command: sleep 600, init: true, depends_on: {db: {condition: service_healthy}}}
  db: {image: "alpine:3.22", command: sleep 600, init: true, volumes: ["data:/data", "cache:/cache", /anonymous], healthcheck: {test: "true", interval: 1s}}
  off: {image: "alpine:3.22", command: "true", volumes: ["data:/data"]}
volumes: {data: {}, cache: {}}
`})
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-C", e.dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "x")
	e.compose("up", "-d")
	in := func(name, script string) string {
		t.Helper()
		return e.docker("exec", name+"-db-1", "sh", "-c", script)
	}
	const look = `cd /data; ls -A | tr '\n' ' '; cat secret/file .hidden link; stat -c '%u:%g:%a' . secret secret/file | tr '\n' ' '`
	in(e.name, `cd /data; chown 70:71 .; chmod 700 .; mkdir -m 750 secret; echo one > secret/file; chown -R 1234:4321 secret; echo h > .hidden; ln -s secret/file link; echo c > /cache/c`)
	before := in(e.name, look)

	data := func(project string) inventory.ProjectData {
		t.Helper()
		d, err := e.board.ProjectData(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := data(e.name)
	if len(d.Volumes) != 2 || d.Volumes[1].Short != "data" || !slices.Equal(d.Volumes[1].Services, []string{"db", "off"}) || len(d.Others) != 1 {
		t.Errorf("volumes: %+v, others: %+v", d.Volumes, d.Others)
	}
	var steps []string
	saved, err := e.board.SaveSnapshot(ctx, e.name, "first", nil, func(s inventory.SnapshotStep) { steps = append(steps, s.Text) })
	if err != nil || len(saved.Volumes) != 2 || len(steps) < 3 {
		t.Fatalf("saved %+v, %v, steps %q", saved, err, steps)
	}
	states := func() string {
		var s []string
		for _, c := range e.load().Containers() {
			s = append(s, c.Service+" "+c.State)
		}
		return strings.Join(s, ", ")
	}
	if got := states(); got != "app running, db running, off exited" {
		t.Errorf("after saving: %s", got)
	}
	if _, err := e.board.SaveSnapshot(ctx, e.name, "first", nil, nil); err == nil {
		t.Error("the same name twice")
	}

	in(e.name, `cd /data; rm -rf secret .hidden; echo two > new; echo x > ..odd; chown 0:0 .`)
	changed := in(e.name, "ls -A /data")
	if err := e.board.RestoreSnapshot(ctx, e.name, saved.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := in(e.name, look); got != before {
		t.Errorf("after going back:\n%s\nwant\n%s", got, before)
	}
	if got := states(); got != "app running, db running, off exited" {
		t.Errorf("after going back: %s", got)
	}

	// The state before is there too, once.
	d = data(e.name)
	if len(d.Snapshots) != 2 || !d.Snapshots[0].Auto {
		t.Fatalf("snapshots: %+v", d.Snapshots)
	}
	if err := e.board.RestoreSnapshot(ctx, e.name, d.Snapshots[0].ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := in(e.name, "ls -A /data"); got != changed {
		t.Errorf("undone: %q, want %q", got, changed)
	}

	// Another worktree gets the data of the first one.
	const other = "merry-test-snap2"
	tree := filepath.Join(t.TempDir(), "tree")
	git("worktree", "add", "-q", tree)
	inTree := func(args ...string) {
		t.Helper()
		e.docker(append([]string{"compose", "-p", other, "--project-directory", tree, "-f", filepath.Join(tree, "compose.yml")}, args...)...)
	}
	t.Cleanup(func() { inTree("down", "-v", "-t", "1") })
	inTree("up", "-d")
	d = data(other)
	i := slices.IndexFunc(d.Snapshots, func(s inventory.SavedSnapshot) bool { return s.Name == "first" })
	if i < 0 || !d.Snapshots[i].Usable || len(d.Snapshots[i].Warnings) != 0 {
		t.Fatalf("from the other worktree: %+v", d.Snapshots)
	}
	if err := e.board.RestoreSnapshot(ctx, other, saved.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := in(other, look); got != before {
		t.Errorf("in the other worktree:\n%s\nwant\n%s", got, before)
	}

	// A damaged file is found before anything is touched.
	files, _ := filepath.Glob(filepath.Join(e.board.Snapshots.Dir, "*", saved.ID, "*.gz"))
	for _, f := range files {
		if err := os.Truncate(f, 40); err != nil {
			t.Fatal(err)
		}
	}
	db := e.ids("db")
	if err := e.board.RestoreSnapshot(ctx, e.name, saved.ID, nil); err == nil || !strings.Contains(err.Error(), "壊れています") {
		t.Errorf("a damaged snapshot: %v", err)
	}
	if !slices.Equal(db, e.ids("db")) || in(e.name, "ls -A /data") != changed {
		t.Error("the data changed")
	}
	if err := e.board.RemoveSnapshot(ctx, e.name, saved.ID); err != nil {
		t.Error(err)
	}
	if left := e.docker("ps", "-a", "--filter", "name=merry-snapshot-", "-q"); left != "" {
		t.Errorf("helpers are left: %s", left)
	}
}

// An image without a shell cannot empty its volume: nothing may change.
func TestEngineSnapshotWithoutShell(t *testing.T) {
	ctx := context.Background()
	e := newEngineProject(t, "merry-test-snapbare", map[string]string{
		"Dockerfile":  "FROM alpine:3.22\nRUN rm /bin/sh\n",
		"compose.yml": "services:\n  app: {build: ., command: [sleep, '600'], init: true, volumes: ['data:/data']}\nvolumes: {data: {}}\n",
	})
	e.compose("up", "-d")
	e.docker("exec", e.name+"-app-1", "touch", "/data/kept")
	saved, err := e.board.SaveSnapshot(ctx, e.name, "x", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = e.board.RestoreSnapshot(ctx, e.name, saved.ID, nil)
	if err == nil || !strings.Contains(err.Error(), "シェル") || !strings.Contains(err.Error(), "前のまま") {
		t.Errorf("restore: %v", err)
	}
	if got := e.docker("exec", e.name+"-app-1", "ls", "/data"); got != "kept" {
		t.Errorf("the data: %q", got)
	}
	if d, err := e.board.ProjectData(ctx, e.name); err != nil || len(d.Snapshots) != 1 {
		t.Errorf("snapshots: %+v, %v", d.Snapshots, err)
	}
}
