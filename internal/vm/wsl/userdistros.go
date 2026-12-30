package wsl

import (
	"context"
	"strings"
	"sync"

	"github.com/tricknotes/merry-desktop/internal/folders"
)

// UserDistros lists the distros the user works in: not the ones that only
// hold an engine (own is the app's), and not WSL1, which runs no engine but
// can hold project folders, so it is included.
func UserDistros(ctx context.Context, r Runner, own string) ([]folders.Distro, error) {
	res, err := r.Run(ctx, "--list", "--verbose")
	if err != nil {
		return nil, err
	}
	var out []folders.Distro
	for _, d := range parseList(res.Stdout) {
		if !holdsEngine(d.Name, own) {
			out = append(out, folders.Distro{Name: d.Name, Running: d.State == stateRunning})
		}
	}
	return out, nil
}

func holdsEngine(name, own string) bool {
	n := strings.ToLower(name)
	return isOtherEngine(name) || own != "" && strings.EqualFold(name, own) ||
		n == "merry-desktop-engine" || n == "merry-dev-engine" || n == "phase0-engine"
}

// EngineDistros lists the running distros with a Docker Engine socket, the
// app's own VM first. Stopped distros are not started to ask.
func EngineDistros(ctx context.Context, r Runner, own string) []string {
	res, err := r.Run(ctx, "--list", "--verbose")
	if err != nil {
		return nil
	}
	var running []string
	for _, d := range parseList(res.Stdout) {
		if d.State != stateRunning || d.Version != "2" || isOtherEngine(d.Name) {
			continue
		}
		if own != "" && strings.EqualFold(d.Name, own) {
			running = append([]string{d.Name}, running...)
		} else {
			running = append(running, d.Name)
		}
	}
	has := make([]bool, len(running))
	var wg sync.WaitGroup
	for i, name := range running {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := r.Run(ctx, "--distribution", name, "--exec", "test", "-S", "/var/run/docker.sock")
			has[i] = err == nil && res.ExitCode == 0
		}()
	}
	wg.Wait()
	var out []string
	for i, name := range running {
		if has[i] {
			out = append(out, name)
		}
	}
	return out
}
