// Package host connects the OS-independent board (internal/inventory) with
// this machine: which engines there are and where the project folders are.
package host

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/appinfo"
	"github.com/tricknotes/merry-desktop/internal/endpoint"
	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/inventory"
	"github.com/tricknotes/merry-desktop/internal/snapshots"
	"github.com/tricknotes/merry-desktop/internal/vm/wsl"
)

// Options tells what the caller knows about this machine.
type Options struct {
	// DataDir is where the app remembers the projects.
	DataDir string
	// SnapshotDir is where copies of volumes go. "" is the usual folder for
	// data of an app.
	SnapshotDir string
	// OwnVM is the WSL distro of the app's own VM, "" if it has none.
	OwnVM string
	// OwnAddress returns the address where that VM serves the docker CLI, ""
	// while it does not. The board does not use it: requests there count as use
	// and would keep the engine from its idle stop (F-06).
	OwnAddress func() string
	Log        *slog.Logger
}

// NewManager returns a board for this machine.
func NewManager(o Options) *inventory.Manager {
	finder := endpoint.NewFinder()
	w := o.wsl()
	if w != nil && runtime.GOOS == "windows" {
		finder.Distros = func(ctx context.Context) []string { return wsl.EngineDistros(ctx, wsl.ExecRunner{}, o.OwnVM) }
	}
	looker := folders.NewLooker(w)
	m := &inventory.Manager{
		Find:  o.find(finder),
		Look:  remember(looker.Look),
		Known: &inventory.KnownStore{Path: filepath.Join(o.DataDir, "projects.json")},
		Ports: &inventory.PortStore{Path: filepath.Join(o.DataDir, "ports.json")},
		Links: &inventory.LinkStore{Path: filepath.Join(o.DataDir, "links.json")},
		Log:   o.Log,
	}
	if o.SnapshotDir == "" {
		o.SnapshotDir = snapshotDir()
	}
	if o.SnapshotDir != "" {
		m.Snapshots = &snapshots.Store{Dir: o.SnapshotDir}
	}
	m.Declared = (&composeReader{wsl: w}).declared
	m.Places = func(ctx context.Context) *inventory.Places {
		if runtime.GOOS == "windows" {
			return nil // the projects are inside the distros
		}
		dirs, complete := folders.FindProjects(ctx, looker.Home())
		return &inventory.Places{Dirs: dirs, Complete: complete}
	}
	return m
}

// snapshotDir is for big files: not in a roaming profile, nor among settings.
func snapshotDir() string {
	var base string
	var err error
	switch runtime.GOOS {
	case "windows":
		base, err = os.UserCacheDir() // %LOCALAPPDATA%
	case "darwin":
		base, err = os.UserConfigDir() // Application Support
	default:
		if base = os.Getenv("XDG_DATA_HOME"); !filepath.IsAbs(base) {
			base, err = os.UserHomeDir()
			base = filepath.Join(base, ".local", "share")
		}
	}
	if err != nil {
		return ""
	}
	return filepath.Join(base, appinfo.ID, "snapshots")
}

// wsl reaches the WSL distros of this machine, nil if it has none.
func (o Options) wsl() *folders.WSL {
	if runtime.GOOS != "windows" && !folders.InWSL() {
		return nil
	}
	runner := wsl.ExecRunner{}
	return &folders.WSL{
		List: func(ctx context.Context) ([]folders.Distro, error) { return wsl.UserDistros(ctx, runner, o.OwnVM) },
		Run: func(ctx context.Context, distro, script string, args ...string) (string, error) {
			res, err := runner.RunWith(ctx, wsl.RunOptions{Stdin: []byte(script)},
				append([]string{"--distribution", distro, "--exec", "sh", "-s", "--"}, args...)...)
			if err == nil && res.ExitCode != 0 {
				err = errors.New(strings.TrimSpace(res.Stderr))
			}
			return res.Stdout, err
		},
	}
}

// find names the app's own VM, and leaves out its address for the docker CLI.
func (o Options) find(f *endpoint.Finder) func(context.Context) []endpoint.Endpoint {
	return func(ctx context.Context) []endpoint.Endpoint {
		own := ""
		if o.OwnAddress != nil {
			own = o.OwnAddress()
		}
		var out []endpoint.Endpoint
		for _, e := range f.Find(ctx) {
			if own != "" && e.Address == own {
				continue
			}
			if o.OwnVM != "" && strings.EqualFold(e.Distro(), o.OwnVM) {
				e.Own = true
				e = e.Named()
			}
			out = append(out, e)
		}
		return out
	}
}

type look = func(context.Context, folders.Engine, []string) map[string]folders.Info

// remember keeps answers for a moment: many events come in a row, and asking
// WSL distros starts a process each time. Only "exists" is kept. What looks
// gone is always checked again.
func remember(f look) look {
	const keep = 5 * time.Second
	type entry struct {
		info folders.Info
		at   time.Time
	}
	var mu sync.Mutex
	kept := map[string]entry{}
	return func(ctx context.Context, e folders.Engine, dirs []string) map[string]folders.Info {
		out := map[string]folders.Info{}
		key := func(d string) string { return e.Address + "\x00" + d }
		mu.Lock()
		ask := slices.DeleteFunc(slices.Clone(dirs), func(d string) bool {
			k, ok := kept[key(d)]
			if ok = ok && time.Since(k.at) < keep; ok {
				out[d] = k.info
			}
			return ok
		})
		mu.Unlock()
		if len(ask) == 0 {
			return out
		}
		for d, i := range f(ctx, e, ask) {
			out[d] = i
			mu.Lock()
			if i.State == folders.Exists {
				kept[key(d)] = entry{i, time.Now()}
			} else {
				delete(kept, key(d))
			}
			mu.Unlock()
		}
		return out
	}
}
