package dockerapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Helper is a container of the app's own that has one volume, to copy or empty
// it.
type Helper struct {
	Name    string
	Image   string
	Volume  string
	Target  string
	Command []string // run by Run
}

// CreateHelper creates the container without starting it. It has no network,
// and does not look like a part of a Compose project.
func (c *Client) CreateHelper(ctx context.Context, h Helper) (string, error) {
	command := h.Command
	if len(command) == 0 {
		command = []string{"true"} // never run
	}
	var made struct {
		ID string `json:"Id"`
	}
	err := c.post(ctx, "/containers/create", url.Values{"name": {h.Name}}, map[string]any{
		"Image": h.Image, "User": "0", "Entrypoint": command[:1], "Cmd": command[1:], "WorkingDir": "/",
		"NetworkDisabled": true, "Healthcheck": map[string]any{"Test": []string{"NONE"}},
		// The image of a service has the labels of its project.
		"Labels": map[string]string{"com.docker.compose.project": "", "com.docker.compose.service": ""},
		"HostConfig": map[string]any{
			"NetworkMode": "none",
			"Mounts": []map[string]any{{
				"Type": "volume", "Source": h.Volume, "Target": h.Target, "VolumeOptions": map[string]any{"NoCopy": true},
			}},
		},
	}, &made)
	return made.ID, err
}

// RemoveHelper removes the container and the anonymous volumes its image made.
func (c *Client) RemoveHelper(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id), url.Values{"force": {"1"}, "v": {"1"}})
}

// Run starts the container and waits until its command ends.
func (c *Client) Run(ctx context.Context, id string) error {
	if err := c.StartContainer(ctx, id); err != nil {
		return err
	}
	var out struct{ StatusCode int }
	if err := c.post(ctx, "/containers/"+url.PathEscape(id)+"/wait", nil, struct{}{}, &out); err != nil {
		return err
	}
	if out.StatusCode == 0 {
		return nil
	}
	var said []string
	lines, _ := c.Logs(ctx, id, LogOptions{Tail: 5})
	for _, l := range lines {
		said = append(said, l.Text)
	}
	return errors.New(strings.TrimSpace(fmt.Sprintf(i18n.T("終了コード %d\n%s", "exit code %d\n%s"), out.StatusCode, strings.Join(said, "\n"))))
}

// ReadArchive returns a path of a container as a tar stream.
func (c *Client) ReadArchive(ctx context.Context, id, path string) (io.ReadCloser, error) {
	resp, err := c.request(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/archive", url.Values{"path": {path}})
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// WriteArchive unpacks a tar stream, which may be compressed, in a folder of a
// container. Owners stay as they are in the stream.
func (c *Client) WriteArchive(ctx context.Context, id, path string, tar io.Reader) error {
	version, err := c.negotiate(ctx)
	if err != nil {
		return err
	}
	resp, err := c.sendWith(ctx, http.MethodPut, "/v"+version+"/containers/"+url.PathEscape(id)+"/archive?"+url.Values{"path": {path}}.Encode(),
		tar, http.Header{"Content-Type": {"application/x-tar"}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}
