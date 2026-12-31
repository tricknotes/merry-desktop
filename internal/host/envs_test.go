package host

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

const composeFile = `
services:
  app:
    image: alpine:3.22
    command: ["sleep", "600"]
    init: true
    environment:
      BASE_URL: ${BASE_URL:-http://localhost:3000}
      CLIENT_ID: ${CLIENT_ID}
      SECRET: ${SECRET:?needed}
      TOKEN:
      DSN: ${DSN}
  other:
    image: alpine:3.22
    command: ["sleep", "$$NOT_A_VARIABLE"]
    environment: ["TOKEN"]
    profiles: [never]
`

// An op that handles "op run --env-file=FILE -- COMMAND".
const fakeOp = `#!/bin/sh
file=${2#--env-file=}; shift 3
while IFS='=' read -r k v; do export "$k=resolved $v"; done < "$file"
exec "$@"
`

// A pass that prints a value for one entry.
const fakePass = `#!/bin/sh
[ "$1 $2" = "show work/shop/client-secret" ] || { echo "not in the store" >&2; exit 1; }
echo "s3cret'value"
`

func write(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

// shop makes a project, a password store and the tools, and returns its place.
func shop(t *testing.T) (*Envs, envs.Place) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("needs docker compose")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "shop")
	write(t, filepath.Join(dir, "compose.yml"), composeFile, 0o644)
	write(t, filepath.Join(dir, ".env"), "CLIENT_ID=from-dotenv\nSECRET=op://dev/shop/secret\n", 0o644)
	write(t, filepath.Join(dir, "sub", "x"), "", 0o644)
	write(t, filepath.Join(root, "bin", "op"), fakeOp, 0o755)
	write(t, filepath.Join(root, "bin", "pass"), fakePass, 0o755)
	write(t, filepath.Join(root, "store", "work", "shop", "client-secret.gpg"), "", 0o644)
	write(t, filepath.Join(root, "store", "other", "secret.gpg"), "", 0o644)
	t.Setenv("PATH", filepath.Join(root, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PASSWORD_STORE_DIR", filepath.Join(root, "store"))
	h := NewEnvs(Options{DataDir: filepath.Join(root, "data")})
	p, err := h.Dir(filepath.Join(dir, "sub"), nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Shell, p.Terminal = localShell, false
	return h, p
}

func read(t *testing.T, h *Envs, p envs.Place) (envs.Config, envs.View, map[string]envs.Variable) {
	t.Helper()
	c, err := h.Store.Get(p.Key)
	if err != nil {
		t.Fatal(err)
	}
	v, err := envs.Read(context.Background(), p, c)
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]envs.Variable{}
	for _, x := range v.Variables {
		vars[x.Name] = x
	}
	return c, v, vars
}

func TestReadEnv(t *testing.T) {
	h, p := shop(t)
	_, v, vars := read(t, h, p)
	for name, want := range map[string]envs.State{
		"BASE_URL": envs.Default, "CLIENT_ID": envs.Set, "SECRET": envs.Missing, "TOKEN": envs.Missing, "DSN": envs.Missing,
	} {
		if vars[name].State != want {
			t.Errorf("%s is %q, want %q", name, vars[name].State, want)
		}
	}
	if len(vars) != 5 {
		t.Errorf("variables = %+v", vars)
	}
	if s := vars["SECRET"]; !s.Required || !slices.Equal(s.Suggestions, []string{"pass show 'work/shop/client-secret'", "pass show 'other/secret'"}) {
		t.Errorf("SECRET = %+v", s)
	}
	if !slices.Equal(vars["SECRET"].Services, []string{"app"}) {
		t.Errorf("services = %v", vars["SECRET"].Services)
	}
	if !slices.Equal(v.WithSuggestions, []string{"op run --env-file='.env' --"}) {
		t.Errorf("suggestions = %v", v.WithSuggestions)
	}

	if data, err := json.Marshal(v); err != nil || strings.Contains(string(data), "null") {
		t.Errorf("the window needs lists, not null: %s", data)
	}

	update(t, h, p, func(c *envs.Config) {
		c.Vars["SECRET"] = envs.Source{Command: "pass show work/shop/client-secret"}
		c.Vars["DSN"] = envs.Source{Optional: true}
	})
	_, v, _ = read(t, h, p)
	if got := v.Missing(); !slices.Equal(got, []string{"TOKEN"}) {
		t.Errorf("missing = %v", got)
	}
}

func update(t *testing.T, h *Envs, p envs.Place, f func(*envs.Config)) {
	t.Helper()
	if err := h.Store.Update(p.Key, f); err != nil {
		t.Fatal(err)
	}
}

func TestRunWithValues(t *testing.T) {
	h, p := shop(t)
	out := filepath.Join(t.TempDir(), "out")
	run := func() error {
		c, v, _ := read(t, h, p)
		return envs.Run(context.Background(), p, c, v, "sh", "-c", `printf '%s|%s' "$SECRET" "$TOKEN" > "$1"`, "x", out)
	}
	set := func(name string, s envs.Source) {
		update(t, h, p, func(c *envs.Config) { c.Vars[name] = s })
	}
	expect := func(want string) {
		t.Helper()
		if err := run(); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(out); string(got) != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	fails := func(want string) {
		t.Helper()
		if err := run(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
		if _, err := os.Stat(out); err == nil {
			t.Error("the command ran")
		}
	}

	set("DSN", envs.Source{Optional: true})
	fails("SECRET TOKEN")
	set("SECRET", envs.Source{Command: "pass show nothing"})
	set("TOKEN", envs.Source{Command: "printf 'a b\\n'"})
	fails("SECRET の値を取り出せませんでした")
	set("SECRET", envs.Source{Command: "true"})
	fails("SECRET の値が空でした")
	set("SECRET", envs.Source{Command: "pass show work/shop/client-secret"})
	expect("s3cret'value|a b")

	// All at once with op. What it does not set is still found missing.
	set("SECRET", envs.Source{})
	update(t, h, p, func(c *envs.Config) { c.With = "op run --env-file=.env --" })
	expect("resolved op://dev/shop/secret|a b")
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	set("TOKEN", envs.Source{})
	fails("TOKEN")
}

func TestTryCommand(t *testing.T) {
	_, p := shop(t)
	for _, tc := range []struct {
		command     string
		ok, unknown bool
		message     string
	}{
		{"pass show work/shop/client-secret", true, false, "値を取り出せました。"},
		{"pass show nothing", false, false, "not in the store"},
		{"printf 'top-secret\\nuser: me\\n'", true, false, "2 行"},
		{"true", false, false, "空でした"},
		{"my-Secret-Value", false, true, "値を出すコマンド"},
	} {
		got, err := envs.TryCommand(context.Background(), p, tc.command)
		if err != nil {
			t.Fatal(err)
		}
		if got.OK != tc.ok || got.Unknown != tc.unknown || !strings.Contains(got.Message, tc.message) {
			t.Errorf("%s: %+v", tc.command, got)
		}
		if strings.Contains(got.Message, "s3cret") || strings.Contains(got.Message, "top-secret") {
			t.Errorf("%s: the message has the value: %s", tc.command, got.Message)
		}
	}
}

func TestWorktreesShareTheChoices(t *testing.T) {
	h, p := shop(t)
	other := filepath.Join(t.TempDir(), "login")
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "compose.yml"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"},
		{"worktree", "add", "-q", other},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = p.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	a, err := h.Dir(p.Dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.Dir(other, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Key != b.Key || a.Dir == b.Dir {
		t.Errorf("keys %q and %q, folders %q and %q", a.Key, b.Key, a.Dir, b.Dir)
	}
}

// TestEngineUp starts a real project with a value from a command.
func TestEngineUp(t *testing.T) {
	if os.Getenv("MERRY_TEST_ENGINE") == "" {
		t.Skip("set MERRY_TEST_ENGINE=1 to use the Docker Engine of this machine")
	}
	h, p := shop(t)
	p.Name = "merry-test-env"
	update(t, h, p, func(c *envs.Config) {
		c.Vars["SECRET"] = envs.Source{Command: "pass show work/shop/client-secret"}
		c.Vars["TOKEN"] = envs.Source{Command: "echo tok"}
		c.Vars["DSN"] = envs.Source{Optional: true}
	})
	c, v, _ := read(t, h, p)
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "compose", "-p", p.Name, "down", "-v", "-t", "1").CombinedOutput(); err != nil {
			t.Errorf("down: %v\n%s", err, out)
		}
	})
	if err := envs.Run(context.Background(), p, c, v, p.Compose("up", "-d")...); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("docker", "exec", p.Name+"-app-1", "printenv", "SECRET", "TOKEN", "CLIENT_ID").Output()
	if err != nil || string(out) != "s3cret'value\ntok\nfrom-dotenv\n" {
		t.Errorf("printenv: %q, %v", out, err)
	}
}

// Two projects that want the same port and container name (F-40).
func TestEngineConflicts(t *testing.T) {
	if os.Getenv("MERRY_TEST_ENGINE") == "" {
		t.Skip("set MERRY_TEST_ENGINE=1 to use the Docker Engine of this machine")
	}
	board := NewManager(Options{DataDir: t.TempDir()})
	compose := func(name string, args ...string) (string, error) {
		cmd := exec.Command("docker", append([]string{"compose", "-p", name}, args...)...)
		cmd.Dir = t.TempDir()
		file := `services:
  web: {image: "alpine:3.22", command: sleep 600, init: true, ports: ["18097:80"]}
  named: {image: "alpine:3.22", command: sleep 600, init: true, container_name: merry-test-conflict-named}
`
		if err := os.WriteFile(filepath.Join(cmd.Dir, "compose.yml"), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	const a, b = "merry-test-conflict-a", "merry-test-conflict-b"
	t.Cleanup(func() {
		for _, n := range []string{a, b} {
			if out, err := compose(n, "down", "-t", "1"); err != nil {
				t.Errorf("down: %v\n%s", err, out)
			}
		}
	})
	if out, err := compose(a, "up", "-d"); err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	for service, want := range map[string]string{
		"web":   "ポート 18097 は " + a + " の web が使っているので、起動できません",
		"named": "コンテナ名 merry-test-conflict-named は " + a + " の named が使っているので、作れません",
	} {
		out, err := compose(b, "up", "-d", service)
		if err == nil {
			t.Fatalf("%s started", service)
		}
		if got := board.Explain(context.Background(), errors.New(out)).Error(); !strings.Contains(got, want) || strings.Contains(got, "already") {
			t.Errorf("explained = %s", got)
		}
	}
	err := board.ActOnProject(context.Background(), b, nil, inventory.ActionStart)
	if err == nil || !strings.Contains(err.Error(), "ポート 18097 は") {
		t.Errorf("start: %v", err)
	}
}

// Two repositories that share an external network (F-41).
func TestEngineLinkedProjects(t *testing.T) {
	if os.Getenv("MERRY_TEST_ENGINE") == "" {
		t.Skip("set MERRY_TEST_ENGINE=1 to use the Docker Engine of this machine")
	}
	const idp, portal, network = "merry-test-link-idp", "merry-test-link-portal", "merry-test-link"
	ctx := context.Background()
	o := Options{DataDir: t.TempDir()}
	s := Starter{Board: NewManager(o), Envs: NewEnvs(o)}
	docker := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
			t.Fatalf("docker %v: %v\n%s", args, err, out)
		}
	}
	for _, name := range []string{idp, portal} {
		file := filepath.Join(t.TempDir(), "compose.yml")
		if err := os.WriteFile(file, []byte(`services:
  app: {image: "alpine:3.22", command: sleep 600, init: true, healthcheck: {test: "true", interval: 1s}, networks: [shared]}
networks: {shared: {name: `+network+`, external: true}}
`), 0o600); err != nil {
			t.Fatal(err)
		}
		if name == idp {
			docker("network", "create", network)
			t.Cleanup(func() { docker("network", "rm", network) })
		}
		t.Cleanup(func() { docker("compose", "-p", name, "down", "-t", "1") })
		docker("compose", "-p", name, "-f", file, "up", "-d")
	}
	if _, err := s.Board.Load(ctx); err != nil { // it learns the folders
		t.Fatal(err)
	}
	if err := s.Board.Link(ctx, portal, idp); err != nil {
		t.Fatal(err)
	}
	links, err := s.Board.ProjectLinks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	running := func(want string) {
		t.Helper()
		for _, name := range []string{idp, portal} {
			p, err := s.Board.Project(ctx, name)
			if err != nil || inventory.Usable(p).Progress != inventory.Ready {
				t.Errorf("%s: %s = %+v, %v", want, name, inventory.Usable(p), err)
			}
		}
	}

	if err := s.Stop(ctx, inventory.Workspace(links, portal)); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx, inventory.StartOrder(links, portal), nil); err != nil {
		t.Fatal(err)
	}
	running("stopped before")

	// Nothing is left but what the app remembers.
	for _, name := range []string{idp, portal} {
		docker("compose", "-p", name, "down", "-t", "1")
	}
	docker("network", "rm", network)
	if err := s.Start(ctx, inventory.StartOrder(links, portal), nil); err != nil {
		t.Fatal(err)
	}
	running("removed before")

	// The containers stay, but their network is another one.
	if err := s.Stop(ctx, inventory.Workspace(links, portal)); err != nil {
		t.Fatal(err)
	}
	docker("network", "rm", "-f", network)
	docker("network", "create", network)
	if err := s.Start(ctx, inventory.StartOrder(links, portal), nil); err != nil {
		t.Fatal(err)
	}
	running("network replaced")
}

// The containers may have been started by a tool that knew the values.
func TestReadForComparesWithTheContainers(t *testing.T) {
	raw := func(service, env string) (dockerapi.Container, dockerapi.ContainerDetail) {
		c := dockerapi.Container{ID: service, Names: []string{"/" + service}, State: "running", Status: "Up 1 day",
			Labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": service}}
		var d dockerapi.ContainerDetail
		if err := json.Unmarshal([]byte(`{"Config":{"Env":[`+env+`]}}`), &d); err != nil {
			t.Fatal(err)
		}
		return c, d
	}
	r := inventory.Raw{Details: map[string]dockerapi.ContainerDetail{}}
	for service, env := range map[string]string{"api": `"GIVEN=x=y","BLANK=","HALF=x"`, "web": `"PATH=/bin"`} {
		c, d := raw(service, env)
		r.Containers, r.Details[c.ID] = append(r.Containers, c), d
	}
	p := inventory.Build(r, nil, time.Now()).Projects[0]
	p.Services = append(p.Services, inventory.Service{Name: "tool", Absent: true}, inventory.Service{Name: "worker", Absent: true, DependsOn: []inventory.Dependency{{Service: "queue"}}},
		inventory.Service{Name: "queue", Absent: true})

	config := `{"services":{
"api":{"build":{"args":{"ARG":"${ARG}"}},"environment":{"GIVEN":null,"BLANK":"${BLANK}","HALF":"${HALF}"}},
"web":{"environment":{"HALF":"${HALF}"}},
"tool":{"environment":{"TOOL":"${TOOL}","STRICT":"${STRICT:?}"}},
"queue":{"environment":{"QUEUE":"${QUEUE}"}}}}`
	place := envs.Place{Shell: func(context.Context, string) (string, error) {
		return "\n@@merry variables\n{\"STRICT\":{\"Required\":true}}\n@@merry model\n" + config + "\n", nil
	}}
	check := func(services []string, want map[string]string) {
		t.Helper()
		v, err := ReadFor(context.Background(), place, envs.Config{}, p, services...)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, x := range v.Variables {
			got[x.Name] = string(x.State)
			if x.Later {
				got[x.Name] = "later"
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("%v:\n got %v\nwant %v", services, got, want)
		}
	}
	check(nil, map[string]string{"GIVEN": "later", "ARG": "later", "BLANK": "missing", "HALF": "missing", "TOOL": "unused", "STRICT": "missing", "QUEUE": "unused"})
	check([]string{"worker"}, map[string]string{"GIVEN": "unused", "ARG": "unused", "BLANK": "unused", "HALF": "unused", "TOOL": "unused", "STRICT": "missing", "QUEUE": "missing"})
}
