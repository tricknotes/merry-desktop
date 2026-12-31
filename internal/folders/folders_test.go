package folders

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func mustWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLocal(t *testing.T) {
	root := t.TempDir()
	mainDir := filepath.Join(root, "app")
	mustWrite(t, filepath.Join(mainDir, ".git", "HEAD"), "ref: refs/heads/main\n")
	mustWrite(t, filepath.Join(mainDir, ".git", "worktrees", "feat", "HEAD"), "ref: refs/heads/feature/x\n")
	tree := filepath.Join(root, "app-feat")
	mustWrite(t, filepath.Join(tree, ".git"), "gitdir: "+filepath.Join(mainDir, ".git", "worktrees", "feat")+"\n")
	mustWrite(t, filepath.Join(tree, "docker", "compose.yml"), "services: {}\n")

	if got, want := Local(mainDir), (Info{State: Exists, Top: mainDir, Repo: mainDir, Branch: "main"}); got != want {
		t.Errorf("main = %+v, want %+v", got, want)
	}
	if got, want := Local(filepath.Join(tree, "docker")), (Info{State: Exists, Top: tree, Repo: mainDir, Worktree: true, Branch: "feature/x"}); got != want {
		t.Errorf("worktree = %+v, want %+v", got, want)
	}
	if got, want := Local(filepath.Join(tree, "docker")).Shared(filepath.Join(tree, "docker")), mainDir+"/docker"; got != want {
		t.Errorf("shared name = %q, want %q", got, want)
	}
	if got := Local(filepath.Join(root, "gone", "deep")); got.State != Missing {
		t.Errorf("deleted folder = %+v", got)
	}
	if got := Local("relative"); got.State != Unknown {
		t.Errorf("relative path = %+v", got)
	}
}

// Paths that may belong to a container, another machine or a drive that is not
// connected must never be called missing.
func TestLocalIsUnsureAboutForeignPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix paths")
	}
	for _, p := range []string{"/no-such-top/app", "/home/no-such-user/app", "/mnt/no-such-drive/app", "/Volumes/no-such/app"} {
		if got := Local(p); got.State != Unknown {
			t.Errorf("Local(%s) = %s, want unknown", p, got.State)
		}
	}
}

func TestWSL(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs a unix shell")
	}
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "app", ".git", "HEAD"), "ref: refs/heads/main\n")
	mustWrite(t, filepath.Join(root, "wt", ".git"), "gitdir: ../app/.git/worktrees/wt\n")
	mustWrite(t, filepath.Join(root, "app", ".git", "worktrees", "wt", "HEAD"), "ref: refs/heads/wt\n")
	dirs := []string{filepath.Join(root, "app"), filepath.Join(root, "wt"), filepath.Join(root, "gone"), "/home/no-such-user/app"}
	distros := []Distro{{Name: "Ubuntu", Running: true}}
	w := WSL{
		List: func(context.Context) ([]Distro, error) { return distros, nil },
		Run: func(ctx context.Context, distro, script string, args ...string) (string, error) {
			if distro != "Ubuntu" {
				return "", errors.New("must not be asked")
			}
			cmd := exec.CommandContext(ctx, "sh", append([]string{"-s", "--"}, args...)...)
			cmd.Stdin = strings.NewReader(script)
			out, err := cmd.Output()
			return string(out), err
		},
	}
	got := w.Look(context.Background(), dirs)
	if want := (Info{State: Exists, Top: dirs[0], Repo: dirs[0], Branch: "main", Distro: "Ubuntu"}); got[dirs[0]] != want {
		t.Errorf("app = %+v", got[dirs[0]])
	}
	if want := (Info{State: Exists, Top: dirs[1], Repo: dirs[0], Worktree: true, Branch: "wt", Distro: "Ubuntu"}); got[dirs[1]] != want {
		t.Errorf("worktree = %+v", got[dirs[1]])
	}
	if got[dirs[2]].State != Missing || got[dirs[3]].State != Unknown {
		t.Errorf("gone = %+v, foreign = %+v", got[dirs[2]], got[dirs[3]])
	}

	// A stopped distro may have the folder.
	distros = append(distros, Distro{Name: "Debian"})
	if got := w.Look(context.Background(), dirs); got[dirs[2]].State != Unknown || got[dirs[0]].State != Exists {
		t.Errorf("with a stopped distro: %+v", got)
	}
}

func TestFindProjects(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "src", "My.App", "compose.yml"), "services: {}\n")
	mustWrite(t, filepath.Join(root, "src", "koroku", "compose.yaml"), "# dev\nname: koroku-dev # fixed\nservices: {}\n")
	mustWrite(t, filepath.Join(root, "src", "x", "node_modules", "dep", "compose.yml"), "services: {}\n")
	got, complete := FindProjects(context.Background(), root)
	if !complete {
		t.Error("the search is not complete")
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, complete := FindProjects(ended, root); complete {
		t.Error("a search that was cut short must say so")
	}
	if !slices.Equal(got["myapp"], []string{filepath.Join(root, "src", "My.App")}) ||
		!slices.Equal(got["koroku-dev"], []string{filepath.Join(root, "src", "koroku")}) || got["dep"] != nil {
		t.Errorf("projects = %v", got)
	}
}
