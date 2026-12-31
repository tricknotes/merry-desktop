package folders

import (
	"context"
	"path"
	"strings"
)

// Distro is a WSL distro whose folders can be looked at.
type Distro struct {
	Name    string
	Running bool
}

// WSL looks at folders inside WSL distros, from Windows or from another
// distro. The Compose labels do not say which distro a folder is in.
type WSL struct {
	// List returns the distros a user could have started a project from (not
	// the ones that only hold an engine).
	List func(ctx context.Context) ([]Distro, error)
	// Run runs a shell script in a distro, passed on its standard input (not as
	// an argument, which wsl.exe may change), and returns what it printed.
	Run func(ctx context.Context, distro, script string, args ...string) (string, error)
}

// wslScript prints one line per folder: state, closest existing parent, the
// checkout, its gitdir if it is a file, and HEAD.
const wslScript = `for dir in "$@"; do
  if [ -d "$dir" ]; then
    d="$dir"; top=""; link=""; head=""
    while :; do
      if [ -d "$d/.git" ]; then top="$d"; head=$(cat "$d/.git/HEAD" 2>/dev/null); break; fi
      if [ -f "$d/.git" ]; then
        top="$d"; link=$(sed -n 's/^gitdir: //p' "$d/.git"); g="$link"
        case "$g" in /*) ;; *) g="$d/$g";; esac
        head=$(cat "$g/HEAD" 2>/dev/null); break
      fi
      [ "$d" = / ] && break
      d=$(dirname "$d")
    done
    printf 'exists\t\t%s\t%s\t%s\n' "$top" "$link" "$head"
  else
    d=$(dirname "$dir")
    while [ ! -d "$d" ] && [ "$d" != / ]; do d=$(dirname "$d"); done
    if [ -x "$d" ]; then printf 'missing\t%s\t\t\t\n' "$d"; else printf 'unknown\t\t\t\t\n'; fi
  fi
done
`

// Look returns what is known about each folder (absolute Linux paths). A
// folder is Missing only if every distro was asked and none has it.
func (w WSL) Look(ctx context.Context, dirs []string) map[string]Info {
	out := map[string]Info{}
	for _, d := range dirs {
		out[d] = Info{State: Unknown}
	}
	distros, err := w.List(ctx)
	if err != nil || len(dirs) == 0 {
		return out
	}
	complete := len(distros) > 0
	missing := map[string]bool{}
	for _, distro := range distros {
		if !distro.Running {
			complete = false // it may have the folder; do not start it to ask
			continue
		}
		text, err := w.Run(ctx, distro.Name, wslScript, dirs...)
		lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r", ""), "\n"), "\n")
		if err != nil || len(lines) != len(dirs) {
			complete = false
			continue
		}
		for i, line := range lines {
			f := strings.Split(line, "\t")
			if len(f) != 5 {
				complete = false
				continue
			}
			switch f[0] {
			case "exists":
				info := wslInfo(f[2], f[3], f[4])
				info.Distro = distro.Name
				out[dirs[i]] = info
			case "missing":
				if p := strings.TrimSuffix(f[1], "/"); p != "" && !isMountParent(p) {
					missing[dirs[i]] = true
				}
			default:
				complete = false
			}
		}
	}
	if complete {
		for d := range missing {
			if out[d].State == Unknown {
				out[d] = Info{State: Missing}
			}
		}
	}
	return out
}

func wslInfo(top, link, head string) Info {
	info := Info{State: Exists, Top: top, Repo: top}
	if b, ok := strings.CutPrefix(head, "ref: refs/heads/"); ok {
		info.Branch = b
	}
	if link == "" {
		return info
	}
	if !path.IsAbs(link) {
		link = path.Join(top, link)
	}
	if parent := path.Dir(path.Clean(link)); path.Base(parent) == "worktrees" {
		info.Worktree = true
		info.Repo = path.Dir(parent)
		if path.Base(info.Repo) == ".git" {
			info.Repo = path.Dir(info.Repo)
		}
	}
	return info
}
