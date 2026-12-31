// Package envs hands environment variables to docker compose when a project
// starts (F-38). It remembers the command that prints a value (pass, op, gh or
// anything else), never the value.
package envs

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/tricknotes/merry-desktop/internal/atomicfile"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Config is what the user chose for one project.
type Config struct {
	// With is a command that runs another one with variables set, such as
	// `op run --env-file=.env.tpl --`.
	With string            `json:"with,omitempty"`
	Vars map[string]Source `json:"vars,omitempty"`
}

// Source is how one variable gets its value.
type Source struct {
	// Command prints the value.
	Command string `json:"command,omitempty"`
	// Optional: the project works without it.
	Optional bool `json:"optional,omitempty"`
}

var nameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidName reports whether a variable can have this name.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// Store keeps the choices in a JSON file. It reads the file each time: the
// app and the merry command share it.
type Store struct {
	Path string

	mu sync.Mutex
}

func (s *Store) load() (map[string]Config, error) {
	all := map[string]Config{}
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, errors.New(s.Path + i18n.T(" を読めません: ", " cannot be read: ") + err.Error())
	}
	return all, nil
}

// Get returns the choices for a project (Place.Key).
func (s *Store) Get(key string) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	c := all[key]
	if c.Vars == nil {
		c.Vars = map[string]Source{}
	}
	return c, err
}

// Update changes the choices for a project.
func (s *Store) Update(key string, change func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return err // do not overwrite a file that cannot be read
	}
	c := all[key]
	if c.Vars == nil {
		c.Vars = map[string]Source{}
	}
	change(&c)
	for name, v := range c.Vars {
		if v == (Source{}) {
			delete(c.Vars, name)
		}
	}
	if all[key] = c; c.With == "" && len(c.Vars) == 0 {
		delete(all, key)
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(s.Path, data)
}
