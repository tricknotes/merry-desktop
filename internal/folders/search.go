package folders

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// composeFiles are the names docker compose looks for.
var composeFiles = map[string]bool{
	"compose.yaml": true, "compose.yml": true, "docker-compose.yaml": true, "docker-compose.yml": true,
}

// skipDirs hold no projects of the user and are slow to read.
var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "Library": true, "AppData": true, "go": true, "dist": true, "target": true, "tmp": true,
}

const (
	searchDepth = 7
	searchTime  = 5 * time.Second
)

// FindProjects looks for folders with a Compose file below root and returns
// them by the project name docker compose gives them. It only helps to say
// where a leftover volume may come from: a project that is not found is not
// proof that its folder is gone.
func FindProjects(ctx context.Context, root string) map[string][]string {
	ctx, cancel := context.WithTimeout(ctx, searchTime)
	defer cancel()
	out := map[string][]string{}
	if root == "" {
		return out
	}
	base := strings.Count(filepath.Clean(root), string(filepath.Separator))
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			hidden := strings.HasPrefix(name, ".") && name != ".claude" && name != ".worktrees"
			if p != root && (skipDirs[name] || hidden || strings.Count(p, string(filepath.Separator))-base > searchDepth) {
				return fs.SkipDir
			}
			return nil
		}
		if !composeFiles[d.Name()] {
			return nil
		}
		dir := filepath.Dir(p)
		names := []string{NormalizeName(filepath.Base(dir))}
		if n := declaredName(p); n != "" {
			names = append(names, n)
		}
		for _, n := range names {
			if have := out[n]; n != "" && (len(have) == 0 || have[len(have)-1] != dir) {
				out[n] = append(have, dir)
			}
		}
		return nil
	})
	return out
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
