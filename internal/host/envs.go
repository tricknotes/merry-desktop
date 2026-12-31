package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/endpoint"
	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// Envs knows where the projects are whose variables are handed over (F-38).
type Envs struct {
	Store *envs.Store
	wsl   *folders.WSL
}

func NewEnvs(o Options) *Envs {
	return &Envs{Store: &envs.Store{Path: filepath.Join(o.DataDir, "env.json")}, wsl: o.wsl()}
}

// Project returns the place of a project on the board, to start it on the
// engine e.
func (h *Envs) Project(p inventory.Project, e endpoint.Endpoint) (envs.Place, error) {
	if p.Folder.State != folders.Exists || len(p.ConfigFiles) == 0 || slices.Contains(p.ConfigFiles, "-") {
		return envs.Place{}, errors.New("Compose ファイルのあるフォルダが分からないので、docker compose を実行できません")
	}
	if e.Remote() {
		return envs.Place{}, errors.New("ほかのマシンのエンジンのプロジェクトでは、docker compose を実行できません")
	}
	place := envs.Place{Key: p.Folder.Shared(p.Dir), Dir: p.Dir, Name: p.Name, Files: p.ConfigFiles, Shell: localShell}
	if distro := p.Folder.Distro; distro != "" {
		if h.wsl == nil {
			return envs.Place{}, errors.New("WSL を使えません")
		}
		// docker in the distro uses its own engine.
		place.Shell = func(ctx context.Context, script string) (string, error) { return h.wsl.Run(ctx, distro, script) }
		return place, nil
	}
	if runtime.GOOS == "windows" {
		return envs.Place{}, errors.New("Windows のドライブにあるプロジェクトには、まだ対応していません。WSL の中のフォルダなら使えます")
	}
	if name, ok := strings.CutPrefix(e.ID, "context:"); ok {
		place.Context = name
	} else if e.ID != "env" {
		place.Host = e.Address
	}
	return place, nil
}

var composeNames = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

// Dir returns the place of the Compose project in dir or, like docker compose,
// in a parent of it. files are the -f options, if any.
func (h *Envs) Dir(dir string, files []string) (envs.Place, error) {
	if runtime.GOOS == "windows" {
		return envs.Place{}, errors.New("このコマンドは、WSL の中か macOS、Linux で使ってください")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return envs.Place{}, err
	}
	place := envs.Place{Shell: terminalShell, Terminal: true}
	if len(files) > 0 {
		for _, f := range files {
			if !filepath.IsAbs(f) {
				f = filepath.Join(dir, f)
			}
			place.Files = append(place.Files, f)
		}
		dir = filepath.Dir(place.Files[0])
	} else if os.Getenv("COMPOSE_FILE") == "" {
		if dir, err = findCompose(dir); err != nil {
			return envs.Place{}, err
		}
	}
	place.Dir = dir
	place.Key = folders.Local(dir).Shared(dir)
	return place, nil
}

func findCompose(dir string) (string, error) {
	for d := dir; ; d = filepath.Dir(d) {
		for _, n := range composeNames {
			if _, err := os.Stat(filepath.Join(d, n)); err == nil {
				return d, nil
			}
		}
		if filepath.Dir(d) == d {
			return "", fmt.Errorf("%s に Compose ファイルがありません", dir)
		}
	}
}

// ShellEnv is the environment for the user's commands. An app started from the
// Finder has a PATH without the folders of Homebrew and others.
func ShellEnv() []string {
	env := os.Environ()
	if runtime.GOOS != "darwin" {
		return env
	}
	path := os.Getenv("PATH")
	for _, dir := range toolDirs() {
		if !slices.Contains(filepath.SplitList(path), dir) {
			path += string(os.PathListSeparator) + dir
		}
	}
	return append(env, "PATH="+path)
}

// terminalShell lets the script ask the user something in the terminal.
func terminalShell(ctx context.Context, script string) (string, error) {
	return runShell(ctx, script, os.Stdin)
}

func localShell(ctx context.Context, script string) (string, error) {
	return runShell(ctx, script, nil)
}

func runShell(ctx context.Context, script string, stdin io.Reader) (string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Env, cmd.Stdin = ShellEnv(), stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			// The end has the reason. Compose puts empty lines between those of a build.
			lines := slices.DeleteFunc(strings.Split(said, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" })
			err = errors.New(strings.Join(lines[max(0, len(lines)-15):], "\n"))
		}
	}
	return stdout.String(), err
}
