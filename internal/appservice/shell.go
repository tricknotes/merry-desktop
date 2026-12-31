package appservice

import (
	"context"
	"crypto/rand"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/inventory"
)

const (
	// shellWait is how long a read waits for output. A browser allows few
	// requests at a time, so it is short.
	shellWait = 5 * time.Second
	// shellIdle: the page that reads the shell was closed or loaded again.
	shellIdle = 90 * time.Second
)

// shells are the open shells of the windows (F-43).
type shells struct {
	mu   sync.Mutex
	open map[string]*inventory.Shell
}

func (l *shells) get(id string) (*inventory.Shell, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.open[id]; s != nil {
		return s, nil
	}
	return nil, inventory.ErrShellEnded
}

func (l *shells) add(s *inventory.Shell) string {
	id := rand.Text()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open == nil {
		l.open = map[string]*inventory.Shell{}
	}
	l.open[id] = s
	go func() {
		for range time.Tick(shellIdle / 3) {
			if _, err := l.get(id); err != nil {
				return
			}
			if s.Idle() > shellIdle {
				l.drop(id)
				return
			}
		}
	}()
	return id
}

func (l *shells) drop(id string) {
	l.mu.Lock()
	s := l.open[id]
	delete(l.open, id)
	l.mu.Unlock()
	if s != nil {
		s.Close()
	}
}

// OpenShell opens a shell in a running container and returns its ID. user ""
// is the user of the container.
func (s *Service) OpenShell(container, user string, cols, rows int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sh, err := s.Board.OpenShell(ctx, container, user, cols, rows)
	if err != nil {
		return "", err
	}
	return s.shells.add(sh), nil
}

// ReadShell waits a moment for output. The window calls it again and again.
func (s *Service) ReadShell(id string) (inventory.ShellOutput, error) {
	sh, err := s.shells.get(id)
	if err != nil {
		return inventory.ShellOutput{}, err
	}
	out := sh.Read(shellWait)
	if out.Ended {
		s.shells.drop(id)
	}
	return out, nil
}

func (s *Service) WriteShell(id string, data []byte) error {
	sh, err := s.shells.get(id)
	if err != nil {
		return err
	}
	return sh.Write(data)
}

func (s *Service) ResizeShell(id string, cols, rows int) error {
	sh, err := s.shells.get(id)
	if err != nil {
		return err
	}
	return sh.Resize(context.Background(), cols, rows)
}

// CloseShells ends all shells, before the app ends.
func (s *Service) CloseShells() {
	s.shells.mu.Lock()
	open := s.shells.open
	s.shells.open = nil
	s.shells.mu.Unlock()
	var wg sync.WaitGroup
	for _, sh := range open {
		wg.Go(sh.Close)
	}
	wg.Wait()
}

func (s *Service) CloseShell(id string) { s.shells.drop(id) }
