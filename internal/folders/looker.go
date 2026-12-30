package folders

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Engine is what the looker needs to know about the engine whose containers
// name the folders.
type Engine struct {
	Remote  bool
	Address string
	Host    string // its host name
	OS      string // "Ubuntu 24.04", "Docker Desktop"
}

// Looker looks at folders of this machine and, with WSL, of its distros.
type Looker struct {
	WSL  *WSL // nil: this machine has no WSL
	GOOS string
	Host string // the name of this machine
}

func NewLooker(wsl *WSL) *Looker {
	host, _ := os.Hostname()
	return &Looker{WSL: wsl, GOOS: runtime.GOOS, Host: host}
}

// InWSL reports whether this program runs inside a WSL distro.
func InWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop")
	return err == nil || os.Getenv("WSL_DISTRO_NAME") != ""
}

// Look returns what is known about each folder.
func (l *Looker) Look(ctx context.Context, e Engine, dirs []string) map[string]Info {
	out := make(map[string]Info, len(dirs))
	var ask []string // folders to look for in the distros
	for _, d := range dirs {
		out[d] = Info{State: Unknown}
		if e.Remote {
			continue
		}
		windows := isDrivePath(d)
		switch {
		case l.GOOS == "windows" && windows:
			out[d] = Local(d)
		case l.GOOS == "windows" && strings.HasPrefix(d, `\\`):
			// A share or \\wsl.localhost: gone and not connected look the same.
			if i := Local(d); i.State == Exists {
				out[d] = i
			}
		case l.GOOS == "windows":
			ask = append(ask, d)
		case windows && l.WSL != nil:
			out[d] = Local("/mnt/" + strings.ToLower(d[:1]) + path.Clean("/"+strings.ReplaceAll(d[2:], `\`, "/")))
		case windows:
		case l.WSL != nil && !l.ownEngine(e):
			// The engine is shared by the distros: the folder may be in another.
			if i := Local(d); i.State == Exists {
				out[d] = i
			} else {
				ask = append(ask, d)
			}
		case l.sharesFolders(e):
			out[d] = Local(d)
		}
	}
	if l.WSL != nil && len(ask) > 0 {
		for d, i := range l.WSL.Look(ctx, ask) {
			out[d] = i
		}
	}
	return out
}

// ownEngine reports whether the engine runs in this very WSL distro. All
// distros have the host name of the machine, so the socket decides.
func (l *Looker) ownEngine(e Engine) bool {
	return e.Host == l.Host && e.OS != "Docker Desktop" && !strings.Contains(e.Address, "/mnt/wsl/")
}

// sharesFolders reports whether projects of the engine are started from
// folders of this machine: the engine runs here, or in a VM of a tool that
// runs the CLI here.
func (l *Looker) sharesFolders(e Engine) bool {
	if l.GOOS == "darwin" || e.Host == l.Host || e.OS == "Docker Desktop" {
		return true
	}
	for _, vm := range []string{"colima", "lima", "rancher"} {
		if strings.HasPrefix(e.Host, vm) {
			return true
		}
	}
	return false
}

func isDrivePath(p string) bool {
	return len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') && (p[0]|0x20) >= 'a' && (p[0]|0x20) <= 'z'
}

// Home returns the folder to search for projects, "" if there is none.
func (l *Looker) Home() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Clean(home)
}
