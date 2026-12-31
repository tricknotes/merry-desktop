package host

import (
	"context"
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
	e.compose("up", "-d")
	e.write("Dockerfile", "FROM alpine:3.22\nRUN echo looking && sleep 0.3 && exit 3\n")
	if err := e.starter.Rebuild(ctx, e.load(), "app", false); err == nil {
		t.Fatal("the build did not fail")
	}
	h := NewHistory(e.board)
	list, err := h.List(ctx, e.name, e.dir)
	if err == builds.ErrNoHistory {
		t.Skip(err)
	}
	if err != nil || len(list) < 2 || list[0].Status != builds.Failed || list[1].Status != builds.Completed || list[0].Service != "app" {
		t.Fatalf("%+v, %v", list, err)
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
