package inventory

import (
	"context"
	"crypto/rand"
	"strings"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Shell is a shell in a container, with a terminal (F-43).
type Shell struct {
	exec   *dockerapi.Exec
	client *dockerapi.Client
	// container, user and mark find the shell again to end it.
	container, user, mark string

	mu     sync.Mutex
	change *sync.Cond
	output []byte
	held   bool // the output may be why the shell did not start
	ended  bool
	closed bool
	code   int
	failed string
	touch  time.Time
}

// ShellOutput is what a shell wrote since the last read.
type ShellOutput struct {
	Data []byte `json:"data"`
	// Ended: the shell is gone; ExitCode is how it ended.
	Ended    bool `json:"ended"`
	ExitCode int  `json:"exitCode"`
	// Error says why the shell did not start, if so.
	Error string `json:"error"`
}

const (
	// maxShellOutput stops reading from a program that writes faster than the
	// window shows.
	maxShellOutput = 1 << 20
	shellMark      = "MERRY_SHELL="
	execFailed     = "OCI runtime exec failed"
)

// ShellCommand starts bash, or sh in an image without it.
var ShellCommand = []string{"sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash; exec sh"}

// ErrNoShell is what to say about images without a shell, as distroless ones.
var ErrNoShell = i18n.Error("このイメージにはシェル(sh)が入っていないので、開けません", "This image has no shell (sh), so it cannot be opened")

// ErrShellEnded is returned for a shell that is not open any more.
var ErrShellEnded = i18n.Error("シェルは終わっています", "The shell has ended")

// OpenShell opens a shell in a running container. user "" is the user of the
// container.
func (m *Manager) OpenShell(ctx context.Context, container, user string, cols, rows int) (*Shell, error) {
	s := &Shell{container: container, user: user, mark: shellMark + rand.Text(), touch: time.Now()}
	s.change = sync.NewCond(&s.mu)
	err := m.use(ctx, func(c *connection) error {
		s.client = c.client
		d, err := c.client.Inspect(ctx, container)
		if err != nil {
			return err
		}
		if d.State.Status != "running" {
			return &dockerapi.Error{Message: i18n.T("コンテナが動いていないので、シェルを開けません", "The container is not running, so a shell cannot be opened")}
		}
		s.exec, err = c.client.Exec(ctx, container, dockerapi.ExecOptions{
			Cmd: ShellCommand, Env: []string{"TERM=xterm-256color", s.mark}, User: user, Cols: cols, Rows: rows,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	go s.pump()
	return s, nil
}

func (s *Shell) pump() {
	buf := make([]byte, 32<<10)
	first := true
	for {
		n, err := s.exec.Read(buf)
		s.mu.Lock()
		s.output = append(s.output, buf[:n]...)
		// The engine writes that it could not start the program to the terminal.
		if n > 0 {
			s.held = first && strings.HasPrefix(string(s.output), execFailed)
			first = false
		}
		s.change.Broadcast()
		for len(s.output) > maxShellOutput && !s.closed {
			s.change.Wait()
		}
		s.mu.Unlock()
		if err != nil {
			break
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	code, err := s.exec.ExitCode(ctx)
	if err != nil {
		code = -1 // the container is gone
	}
	s.mu.Lock()
	s.ended, s.code = true, code
	if said := string(s.output); s.held && (code == 126 || code == 127) {
		s.output, s.failed = nil, strings.TrimSpace(said)
		if strings.Contains(said, "not found") || strings.Contains(said, "no such file") {
			s.failed = ErrNoShell.Error()
		}
	}
	s.change.Broadcast()
	s.mu.Unlock()
}

// Read waits up to limit for something new to show. It returns nothing if
// there is nothing.
func (s *Shell) Read(limit time.Duration) ShellOutput {
	end := time.Now().Add(limit)
	timer := time.AfterFunc(limit, func() {
		s.mu.Lock()
		s.change.Broadcast()
		s.mu.Unlock()
	})
	defer timer.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.touch = time.Now()
	for (len(s.output) == 0 || s.held) && !s.ended && !s.closed && time.Now().Before(end) {
		s.change.Wait()
	}
	s.touch = time.Now()
	if s.held && !s.ended && !s.closed {
		return ShellOutput{Data: []byte{}}
	}
	out := ShellOutput{Data: s.output, Ended: s.ended || s.closed, ExitCode: s.code, Error: s.failed}
	if out.Data == nil {
		out.Data = []byte{}
	}
	s.output = nil
	s.change.Broadcast()
	return out
}

// Idle is how long nobody has read from the shell.
func (s *Shell) Idle() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.touch)
}

func (s *Shell) Write(data []byte) error {
	s.mu.Lock()
	over := s.ended || s.closed
	s.mu.Unlock()
	if over {
		return ErrShellEnded
	}
	_, err := s.exec.Write(data)
	return err
}

func (s *Shell) Resize(ctx context.Context, cols, rows int) error {
	if cols < 1 || rows < 1 {
		return nil
	}
	return s.exec.Resize(ctx, cols, rows)
}

// hangUp ends the shell with the mark. The engine leaves it running when the
// connection closes. Only the leader of the session gets the signal, as when a
// terminal closes; the shell passes it on.
const hangUp = `for p in /proc/[0-9]*; do
  read -r pid name state parent group session rest 2>/dev/null <"$p/stat" || continue
  [ "$pid" = "$session" ] && grep -q "$1" "$p/environ" 2>/dev/null && kill -HUP "$pid"
done`

// Close ends the shell.
func (s *Shell) Close() {
	s.mu.Lock()
	over, ended := s.closed, s.ended
	s.closed = true
	s.change.Broadcast()
	s.mu.Unlock()
	if over {
		return
	}
	if !ended {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.client.ExecDetached(ctx, s.container, s.user, "sh", "-c", hangUp, "merry", s.mark)
	}
	_ = s.exec.Close()
}
