package wsl

import (
	"context"
	"slices"
	"testing"

	"github.com/tricknotes/merry-desktop/internal/folders"
)

type listRunner struct {
	Runner
	sockets []string
}

func (r listRunner) Run(_ context.Context, args ...string) (Result, error) {
	if args[0] == "--list" {
		return Result{Stdout: "  NAME STATE VERSION\n* Ubuntu Running 2\n  Debian Stopped 2\n  docker-desktop Running 2\n  own Running 2\n  Alpine Running 2\n"}, nil
	}
	if slices.Contains(r.sockets, args[1]) {
		return Result{}, nil
	}
	return Result{ExitCode: 1}, nil
}

func TestUserAndEngineDistros(t *testing.T) {
	r := listRunner{sockets: []string{"Ubuntu", "own"}}
	got, err := UserDistros(context.Background(), r, "own")
	want := []folders.Distro{{Name: "Ubuntu", Running: true}, {Name: "Debian"}, {Name: "Alpine", Running: true}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("user distros = %+v, %v", got, err)
	}
	if got := EngineDistros(context.Background(), r, "own"); !slices.Equal(got, []string{"own", "Ubuntu"}) {
		t.Errorf("engine distros = %v", got)
	}
}
