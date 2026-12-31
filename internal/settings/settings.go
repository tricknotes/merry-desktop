// Package settings stores the app's user settings as JSON. Nothing secret goes
// here: registry passwords live in the OS credential store (F-12).
package settings

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/vm"

	"github.com/tricknotes/merry-desktop/internal/atomicfile"
)

// Settings is what the user configured.
type Settings struct {
	// Registries are the registries offered for login (F-12), as host[:port].
	Registries []string `json:"registries"`
	// Integrations are the environments (WSL distros) whose docker CLI may use
	// the engine. nil means the backend's default; an empty list means none.
	Integrations *[]string `json:"integrations,omitempty"`
	// BuildProxy is the proxy written into the docker CLI configs for builds
	// (nil: not enabled). It is kept so that disabling removes exactly it.
	BuildProxy *vm.ClientProxy `json:"buildProxy,omitempty"`
	// AutoCleanup turns the daily cleanup of old build cache and untagged
	// images on or off (I-22). nil means on.
	AutoCleanup *bool `json:"autoCleanup,omitempty"`
	// ContainerCA gives new containers the CA bundle with the host's
	// certificates (F-11). Off by default: it changes what containers see.
	ContainerCA bool `json:"containerCA,omitempty"`
	// IdleStopMinutes is how long the engine may be idle (no running
	// container, no request) before it is stopped (F-06). nil means
	// DefaultIdleStopMinutes; 0 means never.
	IdleStopMinutes *int `json:"idleStopMinutes,omitempty"`
	// Endpoint is the engine the user picked (F-30), "" for automatic.
	Endpoint string `json:"endpoint,omitempty"`
	// Language is "ja" or "en" (F-47), "" to follow the computer.
	Language string `json:"language,omitempty"`
}

// DefaultIdleStopMinutes is the idle time when the user has not chosen one.
const DefaultIdleStopMinutes = 10

// IdleStop returns the idle time before the engine is stopped (0: never).
func (s Settings) IdleStop() time.Duration {
	m := DefaultIdleStopMinutes
	if s.IdleStopMinutes != nil {
		m = max(*s.IdleStopMinutes, 0)
	}
	return time.Duration(m) * time.Minute
}

// AutoCleanupEnabled reports whether the daily cleanup runs.
func (s Settings) AutoCleanupEnabled() bool { return s.AutoCleanup == nil || *s.AutoCleanup }

// Store reads and writes Settings at Path.
type Store struct {
	Path string
	mu   sync.Mutex
}

// Load returns the settings; a missing file gives the zero Settings.
func (s *Store) Load() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Settings
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(data, &out)
}

// Update loads the settings, applies change and writes them back atomically.
func (s *Store) Update(change func(*Settings)) (Settings, error) {
	cur, err := s.Load()
	if err != nil {
		return cur, err
	}
	change(&cur)
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return cur, err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return cur, err
	}
	return cur, atomicfile.Write(s.Path, data)
}
