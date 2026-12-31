package dockerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// ExecOptions say what to run in a container, with a terminal.
type ExecOptions struct {
	Cmd        []string
	Env        []string
	User       string // "" is the one of the container
	Cols, Rows int
}

// Exec is a program that runs in a container (docker exec -it). Reads give
// what its terminal shows, writes are key strokes.
type Exec struct {
	io.ReadWriteCloser
	ID string

	c *Client
}

// Exec starts a program in a running container. The connection stays open
// until the program ends or the caller closes it; ctx only bounds the start.
func (c *Client) Exec(ctx context.Context, container string, o ExecOptions) (*Exec, error) {
	size := []int{o.Rows, o.Cols}
	var made struct {
		ID string `json:"Id"`
	}
	err := c.post(ctx, "/containers/"+url.PathEscape(container)+"/exec", nil, map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Tty": true,
		"Cmd": o.Cmd, "Env": o.Env, "User": o.User, "ConsoleSize": size,
	}, &made)
	if err != nil {
		return nil, err
	}
	version, err := c.negotiate(ctx)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]any{"Detach": false, "Tty": true, "ConsoleSize": size})
	if err != nil {
		return nil, err
	}
	// The connection outlives ctx, but until the answer is there it ends with it.
	streaming, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, cancel)
	resp, err := c.sendWith(streaming, http.MethodPost, "/v"+version+"/exec/"+made.ID+"/start", bytes.NewReader(body), http.Header{
		"Content-Type": {"application/json"}, "Connection": {"Upgrade"}, "Upgrade": {"tcp"},
	})
	if err == nil && !stop() {
		resp.Body.Close()
		err = ctx.Err()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	stream, ok := resp.Body.(io.ReadWriteCloser)
	if resp.StatusCode != http.StatusSwitchingProtocols || !ok {
		resp.Body.Close()
		cancel()
		return nil, errors.New("the engine did not open a terminal: " + resp.Status)
	}
	return &Exec{ReadWriteCloser: execStream{stream, cancel}, ID: made.ID, c: c}, nil
}

type execStream struct {
	io.ReadWriteCloser
	cancel context.CancelFunc
}

func (s execStream) Close() error {
	defer s.cancel()
	return s.ReadWriteCloser.Close()
}

// Resize tells the program the size of the terminal.
func (e *Exec) Resize(ctx context.Context, cols, rows int) error {
	return e.c.do(ctx, http.MethodPost, "/exec/"+e.ID+"/resize", url.Values{"w": {strconv.Itoa(cols)}, "h": {strconv.Itoa(rows)}})
}

// ExitCode is how the program ended.
func (e *Exec) ExitCode(ctx context.Context) (int, error) {
	var out struct{ ExitCode int }
	return out.ExitCode, e.c.get(ctx, "/exec/"+e.ID+"/json", nil, &out)
}

// ExecDetached runs a program without looking at it.
func (c *Client) ExecDetached(ctx context.Context, container, user string, cmd ...string) error {
	var made struct {
		ID string `json:"Id"`
	}
	if err := c.post(ctx, "/containers/"+url.PathEscape(container)+"/exec", nil, map[string]any{"Cmd": cmd, "User": user}, &made); err != nil {
		return err
	}
	return c.post(ctx, "/exec/"+made.ID+"/start", nil, map[string]any{"Detach": true}, nil)
}
