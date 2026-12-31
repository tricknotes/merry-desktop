package host

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tricknotes/merry-desktop/internal/builds"
)

func TestEngineBuilds(t *testing.T) {
	ctx := context.Background()
	e := newEngineProject(t, "merry-test-builds", map[string]string{
		"Dockerfile":  "FROM alpine:3.22\n",
		"compose.yml": "services:\n  app: {build: ., command: sleep 600, init: true}\n",
	})
	e.compose("up", "-d", "--build")
	e.write("Dockerfile", "FROM alpine:3.22\nRUN echo looking && sleep 0.3 && exit 3\n")
	if err := e.starter.Rebuild(ctx, e.load(), "app", false); err == nil {
		t.Fatal("the build did not fail")
	}
	h := NewHistory(e.board)
	list, err := h.List(ctx, e.name, e.dir)
	if err == builds.ErrNoHistory {
		t.Skip(err)
	}
	if err != nil || len(list) < 2 || list[0].Status != builds.Failed || list[1].Status != builds.Completed {
		t.Fatalf("%+v, %v", list, err)
	}
	// Compose 2.38 does not tell BuildKit the service. The name, which is that
	// of the folder, is shown then.
	if list[0].Service != "app" && (list[0].Service != "" || list[0].Name != filepath.Base(e.dir)) {
		t.Errorf("service %q, name %q", list[0].Service, list[0].Name)
	}
	f := list[0].Failure
	if f == nil || f.Line != 2 || !slices.Contains(f.Logs, "looking") {
		t.Errorf("failure: %+v", f)
	}
	steps, err := h.Steps(ctx, list[0].Ref)
	i := slices.IndexFunc(steps, func(s builds.Step) bool { return f != nil && s.Name == f.Step })
	if err != nil || i < 0 || steps[i].Seconds < 0.3 || !strings.Contains(steps[i].Log, "looking") {
		t.Errorf("steps: %+v, %v", steps, err)
	}
}

func TestEngineBuildFailureHidesSecrets(t *testing.T) {
	const token = "canary-value-12345"
	e := newEngineProject(t, "merry-test-secret", map[string]string{
		"Dockerfile":  "FROM alpine:3.22\n",
		"compose.yml": "services:\n  app: {build: {context: ., args: {SHOP_TOKEN: " + token + "}}, command: sleep 600, init: true}\n",
	})
	e.compose("up", "-d", "--build")
	// BuildKit writes the address, with the value in it, in the error.
	e.write("Dockerfile", "FROM alpine:3.22\nARG SHOP_TOKEN\nADD http://registry.invalid/$SHOP_TOKEN/pkg /pkg\n")
	err := e.starter.Rebuild(context.Background(), e.load(), "app", false)
	if err == nil {
		t.Fatal("the build did not fail")
	}
	if _, herr := NewHistory(e.board).List(context.Background(), e.name, e.dir); herr == builds.ErrNoHistory {
		t.Skip(herr)
	}
	if said := err.Error(); strings.Contains(said, token) || !strings.Contains(said, "registry.invalid/xxxxx/pkg") {
		t.Errorf("the failure says:\n%s", said)
	}
}
