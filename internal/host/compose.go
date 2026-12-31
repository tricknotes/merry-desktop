package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/inventory"
	"github.com/tricknotes/merry-desktop/internal/proc"
)

// composeReader reads Compose files with the user's own docker compose, where
// the project was started: on this machine or in a WSL distro.
type composeReader struct {
	wsl *folders.WSL

	mu   sync.Mutex
	kept map[string]*composeAnswer
}

type composeAnswer struct {
	done     chan struct{}
	at       time.Time
	services []inventory.Declared
	err      error
}

const (
	composeKeep    = 15 * time.Second
	composeTimeout = 10 * time.Second
	// composeWait: the state of the containers must not wait long for the
	// files; the answer is used the next time.
	composeWait = 2 * time.Second
)

var errComposeSlow = errors.New("docker compose config takes long")

func (r *composeReader) declared(ctx context.Context, p inventory.Project) ([]inventory.Declared, error) {
	// "-" is a file from standard input.
	if len(p.ConfigFiles) == 0 || slices.Contains(p.ConfigFiles, "-") {
		return nil, errors.New("the Compose files are not known")
	}
	// Without interpolation: variables may only be set in the user's shell,
	// and their values are not needed.
	args := []string{"compose", "-p", p.Name, "--project-directory", p.Dir}
	for _, f := range p.ConfigFiles {
		args = append(args, "-f", f)
	}
	args = append(args, "config", "--no-interpolate", "--format", "json")

	key := p.Folder.Distro + "\x00" + strings.Join(args, "\x00")
	r.mu.Lock()
	if r.kept == nil {
		r.kept = map[string]*composeAnswer{}
	}
	a := r.kept[key]
	if a == nil || time.Since(a.at) > composeKeep {
		a = &composeAnswer{done: make(chan struct{}), at: time.Now()}
		r.kept[key] = a
		go func() {
			defer close(a.done)
			ctx, cancel := context.WithTimeout(context.Background(), composeTimeout)
			defer cancel()
			var out []byte
			if out, a.err = r.run(ctx, p.Folder.Distro, args); a.err == nil {
				a.services, a.err = inventory.ParseConfig(out)
			}
		}()
	}
	r.mu.Unlock()
	select {
	case <-a.done:
		return a.services, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(composeWait):
		return nil, errComposeSlow
	}
}

func (r *composeReader) run(ctx context.Context, distro string, args []string) ([]byte, error) {
	if distro != "" {
		if r.wsl == nil {
			return nil, errors.New("no WSL")
		}
		out, err := r.wsl.Run(ctx, distro, `exec docker "$@" </dev/null`, args...)
		return []byte(out), err
	}
	docker, err := findDocker()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, docker, args...)
	proc.HideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, errors.New(strings.TrimSpace(err.Error() + ": " + stderr.String()))
	}
	return out, nil
}

// findDocker finds the docker CLI. An app started from the Finder has a PATH
// without the folders of Homebrew and others.
func findDocker() (string, error) {
	path, err := exec.LookPath("docker")
	if err == nil || runtime.GOOS != "darwin" {
		return path, err
	}
	for _, dir := range toolDirs() {
		if p, perr := exec.LookPath(filepath.Join(dir, "docker")); perr == nil {
			return p, nil
		}
	}
	return "", err
}

// toolDirs are the folders where macOS tools are installed.
func toolDirs() []string {
	dirs := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".rd", "bin"), filepath.Join(home, ".docker", "bin"))
	}
	return dirs
}
