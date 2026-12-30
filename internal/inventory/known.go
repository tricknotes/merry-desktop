package inventory

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Known is what the app remembers about a Compose project (F-35). Only
// containers carry the folder; after `docker compose down` the volumes that
// stay name just the project.
type Known struct {
	Dir         string    `json:"dir"`
	ConfigFiles []string  `json:"configFiles"`
	LastUsed    time.Time `json:"lastUsed"`
	// Dirs are all the folders the project was seen in: worktrees whose
	// Compose file sets `name:` share one project.
	Dirs []string `json:"dirs"`
	// Repo is the main checkout the folder belonged to when it was last seen,
	// so that a removed worktree is still shown with its repository.
	Repo string `json:"repo,omitempty"`
}

const (
	maxDirs     = 20
	forgetAfter = 2 * 365 * 24 * time.Hour
)

// KnownStore keeps the projects of each engine in a JSON file.
type KnownStore struct {
	Path string // "" keeps them in memory only

	mu      sync.Mutex
	loaded  bool
	engines map[string]map[string]Known // engine ID, project
}

func (s *KnownStore) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.engines = map[string]map[string]Known{}
	if s.Path == "" {
		return
	}
	if data, err := os.ReadFile(s.Path); err == nil {
		if json.Unmarshal(data, &s.engines) != nil || s.engines == nil {
			s.engines = map[string]map[string]Known{} // damaged: it fills up again
		}
	}
}

// Get returns a copy of the projects known for the engine.
func (s *KnownStore) Get(engine string) map[string]Known {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	out := map[string]Known{}
	for name, k := range s.engines[engine] {
		k.Dirs = slices.Clone(k.Dirs)
		out[name] = k
	}
	return out
}

// Remember records the folders the containers name. seen maps a project to
// what its containers say now.
func (s *KnownStore) Remember(engine string, seen map[string]Known, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	have := s.engines[engine]
	if have == nil {
		have = map[string]Known{}
		s.engines[engine] = have
	}
	changed := false
	for name, k := range seen {
		old, ok := have[name]
		k.Dirs = union(old.Dirs, k.Dirs)
		if k.Repo == "" {
			k.Repo = old.Repo
		}
		if ok && old.Dir == k.Dir && old.Repo == k.Repo && slices.Equal(old.Dirs, k.Dirs) && slices.Equal(old.ConfigFiles, k.ConfigFiles) &&
			k.LastUsed.Sub(old.LastUsed) < time.Hour {
			continue
		}
		have[name] = k
		changed = true
	}
	for name, k := range have {
		if now.Sub(k.LastUsed) > forgetAfter {
			delete(have, name)
			changed = true
		}
	}
	if !changed || s.Path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.engines, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, d := range b {
		if d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	if len(out) > maxDirs {
		out = out[len(out)-maxDirs:]
	}
	return out
}
