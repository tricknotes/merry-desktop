package endpoint

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/proc"
)

// commandConn is a connection over the standard input and output of a command
// (`docker system dial-stdio` behind ssh or wsl.exe).
type commandConn struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.ReadCloser
	stderr *tailBuffer
	once   sync.Once
	reap   sync.Once
	ended  chan struct{} // closed once the command is gone and stderr is read
}

func dialCommand(name string, args ...string) (net.Conn, error) {
	cmd := exec.Command(name, args...)
	proc.HideWindow(cmd)
	c := &commandConn{cmd: cmd, stderr: &tailBuffer{}, ended: make(chan struct{})}
	cmd.Stderr = c.stderr
	var err error
	if c.in, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if c.out, err = cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *commandConn) Read(p []byte) (int, error) {
	n, err := c.out.Read(p)
	if n == 0 && errors.Is(err, io.EOF) {
		// The command ended: what it printed says why. Standard output can
		// reach its end first, so wait for the rest.
		c.wait()
		select {
		case <-c.ended:
		case <-time.After(time.Second):
		}
		if msg := c.stderr.String(); msg != "" {
			return 0, fmt.Errorf("%s: %s", c.cmd.Args[0], msg)
		}
	}
	return n, err
}

func (c *commandConn) Write(p []byte) (int, error) { return c.in.Write(p) }

func (c *commandConn) Close() error {
	c.once.Do(func() {
		_ = c.in.Close()
		_ = c.cmd.Process.Kill()
		c.wait()
	})
	return nil
}

// wait collects the command in the background.
func (c *commandConn) wait() {
	c.reap.Do(func() {
		go func() {
			_ = c.cmd.Wait()
			close(c.ended)
		}()
	})
}

type commandAddr string

func (a commandAddr) Network() string { return "command" }
func (a commandAddr) String() string  { return string(a) }

func (c *commandConn) LocalAddr() net.Addr              { return commandAddr("local") }
func (c *commandConn) RemoteAddr() net.Addr             { return commandAddr(c.cmd.Args[0]) }
func (c *commandConn) SetDeadline(time.Time) error      { return nil }
func (c *commandConn) SetReadDeadline(time.Time) error  { return nil }
func (c *commandConn) SetWriteDeadline(time.Time) error { return nil }

// tailBuffer keeps the last bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - 1024; over > 0 {
		b.buf = b.buf[over:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	// wsl.exe prints its own messages in UTF-16.
	return strings.TrimSpace(string(bytes.ReplaceAll(b.buf, []byte{0}, nil)))
}
