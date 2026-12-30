package folders

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// composeFiles are the names docker compose looks for.
var composeFiles = map[string]bool{
	"compose.yaml": true, "compose.yml": true, "docker-compose.yaml": true, "docker-compose.yml": true,
}

// skipDirs hold no projects of the user and are slow to read.
var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "Library": true, "AppData": true, "go": true, "dist": true, "target": true, "tmp": true,
	"__pycache__": true, "site-packages": true, "venv": true, "Pods": true,
}

const (
	searchDepth   = 7
	searchTime    = 8 * time.Second
	searchReaders = 16
)

// FindProjects looks for folders with a Compose file below root and returns
// them by the project name docker compose gives them. complete is false if
// time ran out or a folder could not be read. It only helps to say where a
// leftover volume may come from: a project that is not found is not proof
// that its folder is gone.
func FindProjects(ctx context.Context, root string) (found map[string][]string, complete bool) {
	ctx, cancel := context.WithTimeout(ctx, searchTime)
	defer cancel()
	found = map[string][]string{}
	if root == "" {
		return found, false
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		slots = make(chan struct{}, searchReaders)
	)
	complete = true
	var look func(dir string, depth int)
	look = func(dir string, depth int) {
		defer wg.Done()
		slots <- struct{}{}
		var entries []fs.DirEntry
		err := ctx.Err()
		if err == nil {
			entries, err = os.ReadDir(dir)
		}
		names := map[string]bool{}
		for _, e := range entries {
			if composeFiles[e.Name()] && !e.IsDir() {
				names[NormalizeName(filepath.Base(dir))] = true
				names[declaredName(filepath.Join(dir, e.Name()))] = true
			}
		}
		<-slots
		mu.Lock()
		// A folder of somebody else holds no project of the user.
		if err != nil && !errors.Is(err, fs.ErrPermission) && !errors.Is(err, fs.ErrNotExist) {
			complete = false
		}
		for n := range names {
			if n != "" {
				found[n] = append(found[n], dir)
			}
		}
		mu.Unlock()
		if depth == searchDepth {
			return
		}
		for _, e := range entries {
			name := e.Name()
			hidden := strings.HasPrefix(name, ".") && name != ".claude" && name != ".worktrees"
			if e.IsDir() && !skipDirs[name] && !hidden {
				wg.Add(1)
				go look(filepath.Join(dir, name), depth+1)
			}
		}
	}
	wg.Add(1)
	go look(filepath.Clean(root), 0)
	wg.Wait()
	for _, dirs := range found {
		sort.Strings(dirs)
	}
	return found, complete
}

var (
	notAllowed  = regexp.MustCompile(`[^-_a-z0-9]`)
	nameElement = regexp.MustCompile(`(?m)^name:[ \t]*["']?([a-z0-9][-_a-z0-9]*)["']?[ \t]*(?:#.*)?$`)
)

// NormalizeName is how docker compose turns a folder name into a project name.
func NormalizeName(s string) string {
	return strings.TrimLeft(notAllowed.ReplaceAllString(strings.ToLower(s), ""), "_-")
}

func declaredName(file string) string {
	data, err := os.ReadFile(file)
	if err != nil || len(data) > 1<<20 {
		return ""
	}
	if m := nameElement.FindSubmatch(data); m != nil {
		return string(m[1])
	}
	return ""
}
