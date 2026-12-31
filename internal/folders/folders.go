// Package folders tells whether the folder a Compose project was started from
// still exists, and which git worktree it is (F-35). A wrong "missing" makes
// the app offer data for deletion, so every doubt is reported as Unknown.
package folders

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type State string

const (
	Exists  State = "exists"
	Missing State = "missing"
	Unknown State = "unknown"
)

// Info describes one folder.
type Info struct {
	State State `json:"state"`
	// Repo is the main checkout of the git repository the folder is in.
	Repo string `json:"repo"`
	// Top is the checkout the folder is in: Repo, or the linked worktree.
	Top string `json:"-"`
	// Worktree is true when the folder is in a linked worktree (git worktree add).
	Worktree bool `json:"worktree"`
	// Branch is the checked out branch; empty when detached or not in git.
	Branch string `json:"branch"`
	// Distro is the WSL distro the folder was found in, "" for this machine.
	Distro string `json:"-"`
}

// Local looks at a folder of this machine.
func Local(dir string) Info {
	if dir == "" || !filepath.IsAbs(dir) {
		return Info{State: Unknown}
	}
	st, err := os.Stat(dir)
	switch {
	case err == nil && st.IsDir():
		info := Info{State: Exists}
		info.Top, info.Repo, info.Worktree, info.Branch = gitInfo(dir)
		return info
	case errors.Is(err, fs.ErrNotExist) && trustMissing(existingAncestor(dir)):
		return Info{State: Missing}
	}
	return Info{State: Unknown}
}

// existingAncestor returns the closest parent folder that exists.
func existingAncestor(dir string) string {
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir
		}
		dir = parent
		if _, err := os.Stat(dir); err == nil {
			return dir
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "" // not readable: anything may be there
		}
	}
}

// trustMissing reports whether "not found" below the ancestor means deleted.
// If only the root or a folder of mount points and homes exists, the path may
// belong to another machine, a container or a drive that is not connected.
func trustMissing(ancestor string) bool {
	if ancestor == "" {
		return false
	}
	p := filepath.ToSlash(ancestor)
	if p = strings.TrimSuffix(p[len(filepath.VolumeName(ancestor)):], "/"); p == "" {
		// The root. On Windows, C:\ exists and the folder below it is gone.
		return filepath.VolumeName(ancestor) != ""
	}
	return !isMountParent(p)
}

func isMountParent(p string) bool {
	switch p {
	case "/home", "/Users", "/mnt", "/media", "/Volumes", "/run", "/run/media", "/workspaces":
		return true
	}
	// /mnt/<drive>, /Volumes/<disk>, /media/<user>: an empty mount point also exists.
	switch path.Dir(p) {
	case "/mnt", "/media", "/Volumes", "/run/media":
		return true
	}
	return false
}

// gitInfo finds the repository of dir by reading .git, without running git.
func gitInfo(dir string) (top, repo string, worktree bool, branch string) {
	for d := dir; ; d = filepath.Dir(d) {
		dot := filepath.Join(d, ".git")
		st, err := os.Lstat(dot)
		if err == nil && st.IsDir() {
			return d, d, false, readBranch(dot)
		}
		if err == nil {
			data, err := os.ReadFile(dot)
			if err != nil {
				return "", "", false, ""
			}
			gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
			if !ok {
				return "", "", false, ""
			}
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(d, gitdir)
			}
			main, linked := mainCheckout(gitdir)
			if !linked {
				return d, d, false, readBranch(gitdir) // a submodule
			}
			return d, main, true, readBranch(gitdir)
		}
		if filepath.Dir(d) == d {
			return "", "", false, ""
		}
	}
}

// mainCheckout turns <main>/.git/worktrees/<name> into <main>.
func mainCheckout(gitdir string) (string, bool) {
	parent := filepath.Dir(filepath.Clean(gitdir))
	if filepath.Base(parent) != "worktrees" {
		return "", false
	}
	common := filepath.Dir(parent)
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common), true
	}
	return common, true // a bare repository
}

func readBranch(gitdir string) string {
	data, err := os.ReadFile(filepath.Join(gitdir, "HEAD"))
	if err != nil {
		return ""
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref: refs/heads/")
	if !ok {
		return ""
	}
	return branch
}

// Shared names the folder the same for all worktrees of a repository.
func (i Info) Shared(dir string) string {
	name := dir
	if i.Repo != "" && i.Top != "" {
		if rest, ok := strings.CutPrefix(filepath.ToSlash(dir), filepath.ToSlash(i.Top)); ok {
			name = i.Repo + rest
		}
	}
	if i.Distro != "" {
		return "wsl:" + i.Distro + ":" + name
	}
	return name
}
