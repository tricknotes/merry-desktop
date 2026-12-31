// Package dockerapi is a small client for the parts of the Docker Engine API
// the app uses. It speaks HTTP over any connection (unix socket, named pipe,
// the standard input and output of a command), so it does not depend on the OS.
package dockerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxVersion is the newest API version the types here were written for.
// Newer engines are asked for this version.
const maxVersion = "1.47"

// Client talks to one engine.
type Client struct {
	http *http.Client

	mu      sync.Mutex
	version string
}

// New returns a client that opens connections with dial.
func New(dial func(ctx context.Context) (net.Conn, error)) *Client {
	return &Client{http: &http.Client{Transport: &http.Transport{
		DialContext:         func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableCompression:  true,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
	}}}
}

// Close drops the idle connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// Error is an error answer of the engine.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// IsNotFound reports whether the engine answered that the object is gone.
func IsNotFound(err error) bool { return hasStatus(err, http.StatusNotFound) }

// IsConflict reports whether the engine refused because the object is in use.
func IsConflict(err error) bool { return hasStatus(err, http.StatusConflict) }

func hasStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}

// Version is the answer of GET /version.
type Version struct {
	Version       string
	APIVersion    string `json:"ApiVersion"`
	MinAPIVersion string
	Os            string
	Arch          string
}

// Version asks the engine for its version. It needs no API version, so it
// works with every engine.
func (c *Client) Version(ctx context.Context) (Version, error) {
	var v Version
	resp, err := c.send(ctx, http.MethodGet, "/version", nil)
	if err != nil {
		return v, err
	}
	defer resp.Body.Close()
	return v, json.NewDecoder(resp.Body).Decode(&v)
}

// negotiate picks the API version once per client.
func (c *Client) negotiate(ctx context.Context) (string, error) {
	c.mu.Lock()
	version := c.version
	c.mu.Unlock()
	if version != "" {
		return version, nil
	}
	v, err := c.Version(ctx)
	if err != nil {
		return "", err
	}
	version = maxVersion
	if v.APIVersion != "" && olderVersion(v.APIVersion, version) {
		version = v.APIVersion
	}
	if v.MinAPIVersion != "" && olderVersion(version, v.MinAPIVersion) {
		version = v.MinAPIVersion
	}
	c.mu.Lock()
	c.version = version
	c.mu.Unlock()
	return version, nil
}

// olderVersion compares "1.9" and "1.47" by number.
func olderVersion(a, b string) bool {
	parse := func(s string) (int, int) {
		major, minor, _ := strings.Cut(s, ".")
		x, _ := strconv.Atoi(major)
		y, _ := strconv.Atoi(minor)
		return x, y
	}
	a1, a2 := parse(a)
	b1, b2 := parse(b)
	return a1 < b1 || a1 == b1 && a2 < b2
}

func (c *Client) send(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	return c.sendWith(ctx, method, path, body, http.Header{"Content-Type": {"application/json"}})
}

func (c *Client) sendWith(ctx context.Context, method, path string, body io.Reader, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://engine"+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header = header
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drop the made-up URL
		}
		return nil, err
	}
	if resp.StatusCode < 400 {
		return resp, nil
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var msg struct{ Message string }
	if json.Unmarshal(data, &msg) != nil || msg.Message == "" {
		msg.Message = strings.TrimSpace(string(data))
	}
	if msg.Message == "" {
		msg.Message = resp.Status
	}
	return nil, &Error{Status: resp.StatusCode, Message: msg.Message}
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values) (*http.Response, error) {
	version, err := c.negotiate(ctx)
	if err != nil {
		return nil, err
	}
	path = "/v" + version + path
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return c.send(ctx, method, path, nil)
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	resp, err := c.request(ctx, http.MethodGet, path, query)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("read the answer of %s: %w", path, err)
	}
	return nil
}

// do sends a request whose answer does not matter.
func (c *Client) do(ctx context.Context, method, path string, query url.Values) error {
	resp, err := c.request(ctx, method, path, query)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

// post sends in as JSON and reads the answer into out, if it is not nil.
func (c *Client) post(ctx context.Context, path string, query url.Values, in, out any) error {
	version, err := c.negotiate(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	path = "/v" + version + path
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	resp, err := c.send(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Info is the part of GET /info the app uses.
type Info struct {
	ID              string
	Name            string // host name of the engine
	OperatingSystem string
	NCPU            int
	MemTotal        int64
}

func (c *Client) Info(ctx context.Context) (Info, error) {
	var out Info
	return out, c.get(ctx, "/info", nil, &out)
}

// Container is one entry of GET /containers/json.
type Container struct {
	ID              string `json:"Id"`
	Names           []string
	Image           string
	ImageID         string
	Command         string
	Created         int64
	State           string
	Status          string
	Labels          map[string]string
	Ports           []Port
	Mounts          []Mount
	NetworkSettings struct {
		Networks map[string]struct{ NetworkID string }
	}
}

// Name is the container name without the leading slash.
func (c Container) Name() string {
	if len(c.Names) == 0 {
		return c.ID[:min(12, len(c.ID))]
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

type Port struct {
	IP          string
	PrivatePort int
	PublicPort  int
	Type        string
}

type Mount struct {
	Type        string
	Name        string
	Source      string
	Destination string
	RW          bool
}

// Containers lists all containers, stopped ones included.
func (c *Client) Containers(ctx context.Context) ([]Container, error) {
	var out []Container
	return out, c.get(ctx, "/containers/json", url.Values{"all": {"1"}}, &out)
}

// ContainerDetail is the part of GET /containers/{id}/json the app uses.
type ContainerDetail struct {
	ID           string `json:"Id"`
	RestartCount int
	State        struct {
		Status     string
		ExitCode   int
		OOMKilled  bool
		Error      string
		StartedAt  time.Time
		FinishedAt time.Time
		Health     *Health
	}
	HostConfig struct {
		NetworkMode   string
		RestartPolicy struct{ Name string }
	}
	Config struct {
		Tty bool
		Env EnvNames
	}
}

// EnvNames are the names of the environment variables that have a value. The
// values are dropped at once: they may be secrets.
type EnvNames []string

func (n *EnvNames) UnmarshalJSON(data []byte) error {
	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	*n = nil
	for _, e := range list {
		if name, value, _ := strings.Cut(e, "="); value != "" {
			*n = append(*n, name)
		}
	}
	return nil
}

type Health struct {
	Status        string
	FailingStreak int
	Log           []struct {
		Start    time.Time
		ExitCode int
		Output   string
	}
}

func (c *Client) Inspect(ctx context.Context, id string) (ContainerDetail, error) {
	var out ContainerDetail
	return out, c.get(ctx, "/containers/"+url.PathEscape(id)+"/json", nil, &out)
}

func (c *Client) StartContainer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/start", nil)
}

func (c *Client) StopContainer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/stop", nil)
}

func (c *Client) RestartContainer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/restart", nil)
}

func (c *Client) UnpauseContainer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/unpause", nil)
}

// RemoveContainer removes a stopped container. The engine refuses a running
// one. Its anonymous volumes stay (they are listed on their own).
func (c *Client) RemoveContainer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id), nil)
}

// Volume is a volume; UsageData is only set by DiskUsage.
type Volume struct {
	Name       string
	Driver     string
	Mountpoint string
	CreatedAt  string
	Labels     map[string]string
	UsageData  *struct {
		Size     int64
		RefCount int64
	}
}

func (c *Client) Volumes(ctx context.Context) ([]Volume, error) {
	var out struct{ Volumes []Volume }
	return out.Volumes, c.get(ctx, "/volumes", nil, &out)
}

// RemoveVolume removes a volume. The engine refuses one that a container uses.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), nil)
}

type Network struct {
	ID      string `json:"Id"`
	Name    string
	Driver  string
	Scope   string
	Created time.Time
	Labels  map[string]string
}

func (c *Client) Networks(ctx context.Context) ([]Network, error) {
	var out []Network
	return out, c.get(ctx, "/networks", nil, &out)
}

// CreateNetwork creates a network with the usual driver of the engine.
func (c *Client) CreateNetwork(ctx context.Context, name string) error {
	return c.post(ctx, "/networks/create", nil, map[string]any{"Name": name, "CheckDuplicate": true}, nil)
}

func (c *Client) RemoveNetwork(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/networks/"+url.PathEscape(id), nil)
}

type Image struct {
	ID          string `json:"Id"`
	RepoTags    []string
	RepoDigests []string
	Created     int64
	Size        int64
	SharedSize  int64
	Containers  int64
	Labels      map[string]string
}

// Images lists the images with a tag, and the untagged ones nothing builds on.
func (c *Client) Images(ctx context.Context) ([]Image, error) {
	var out []Image
	return out, c.get(ctx, "/images/json", nil, &out)
}

// RemoveImage removes a tag, or an untagged image by ID. The engine refuses
// an image that a container uses.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	return c.do(ctx, http.MethodDelete, "/images/"+url.PathEscape(ref), nil)
}

// DiskUsage is GET /system/df. It can take long: the engine measures every
// volume.
type DiskUsage struct {
	Images     []Image
	Volumes    []Volume
	BuildCache []struct {
		ID         string
		Size       int64
		InUse      bool
		Shared     bool
		LastUsedAt *time.Time
	}
}

func (c *Client) DiskUsage(ctx context.Context) (DiskUsage, error) {
	var out DiskUsage
	return out, c.get(ctx, "/system/df", url.Values{"type": {"image", "volume", "build-cache"}}, &out)
}

// PruneBuildCache removes the build cache that nothing uses and returns the
// space it took.
func (c *Client) PruneBuildCache(ctx context.Context) (int64, error) {
	resp, err := c.request(ctx, http.MethodPost, "/build/prune", url.Values{"all": {"1"}})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var out struct{ SpaceReclaimed int64 }
	return out.SpaceReclaimed, json.NewDecoder(resp.Body).Decode(&out)
}

// Event is one message of GET /events.
type Event struct {
	Type   string
	Action string
	Actor  struct {
		ID         string
		Attributes map[string]string
	}
}

// Events calls handle for each event about containers, volumes, networks and
// images until ctx ends or the connection breaks.
func (c *Client) Events(ctx context.Context, handle func(Event)) error {
	filters, _ := json.Marshal(map[string][]string{"type": {"container", "volume", "network", "image"}})
	resp, err := c.request(ctx, http.MethodGet, "/events", url.Values{"filters": {string(filters)}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var e Event
		if err := dec.Decode(&e); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		handle(e)
	}
}

// LogOptions selects what Logs returns.
type LogOptions struct {
	Tail  int       // last lines; 0 means all
	Since time.Time // zero means from the start
	Tty   bool      // the container has a terminal: the stream has no frames
}

// LogLine is one line a container wrote.
type LogLine struct {
	Time   time.Time
	Stderr bool
	Text   string
}

// Logs reads what a container wrote so far.
func (c *Client) Logs(ctx context.Context, id string, o LogOptions) ([]LogLine, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}}
	if o.Tail > 0 {
		q.Set("tail", strconv.Itoa(o.Tail))
	}
	if !o.Since.IsZero() {
		q.Set("since", fmt.Sprintf("%d.%09d", o.Since.Unix(), o.Since.Nanosecond()))
	}
	resp, err := c.request(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs", q)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return parseLogs(resp.Body, o.Tty)
}

// parseLogs reads the log stream. Without a terminal, the engine sends frames:
// an 8-byte header (stream, 0, 0, 0, length) and the payload.
func parseLogs(r io.Reader, tty bool) ([]LogLine, error) {
	var out []LogLine
	if tty {
		data, err := io.ReadAll(r)
		return appendLines(nil, data, false), err
	}
	var header [8]byte
	pending := map[bool][]byte{} // a line can span frames
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			for _, stderr := range []bool{false, true} {
				out = appendLines(out, pending[stderr], stderr)
			}
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return out, err
		}
		size := int(header[4])<<24 | int(header[5])<<16 | int(header[6])<<8 | int(header[7])
		payload := make([]byte, size)
		if _, err := io.ReadFull(r, payload); err != nil {
			return out, err
		}
		stderr := header[0] == 2
		buf := append(pending[stderr], payload...)
		end := bytes.LastIndexByte(buf, '\n') + 1
		out = appendLines(out, buf[:end], stderr)
		pending[stderr] = append([]byte(nil), buf[end:]...)
	}
}

func appendLines(out []LogLine, data []byte, stderr bool) []LogLine {
	for _, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSuffix(l, "\r")
		if l == "" {
			continue
		}
		stamp, text, _ := strings.Cut(l, " ")
		t, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			text = l
			if len(out) > 0 {
				t = out[len(out)-1].Time
			}
		}
		out = append(out, LogLine{Time: t, Stderr: stderr, Text: strings.ToValidUTF8(text, "\uFFFD")})
	}
	return out
}

// Stats is what a running container uses.
type Stats struct {
	CPUPercent  float64 // 100 = one CPU
	MemoryBytes int64
}

// Stats measures a running container. The engine takes two samples a second
// apart.
func (c *Client) Stats(ctx context.Context, id string) (Stats, error) {
	type cpu struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs  int    `json:"online_cpus"`
	}
	var raw struct {
		CPU    cpu `json:"cpu_stats"`
		PreCPU cpu `json:"precpu_stats"`
		Memory struct {
			Usage uint64            `json:"usage"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
	}
	if err := c.get(ctx, "/containers/"+url.PathEscape(id)+"/stats", url.Values{"stream": {"0"}}, &raw); err != nil {
		return Stats{}, err
	}
	var out Stats
	used := float64(raw.CPU.CPUUsage.TotalUsage) - float64(raw.PreCPU.CPUUsage.TotalUsage)
	system := float64(raw.CPU.SystemUsage) - float64(raw.PreCPU.SystemUsage)
	if used > 0 && system > 0 {
		out.CPUPercent = used / system * float64(max(raw.CPU.OnlineCPUs, 1)) * 100
	}
	// Like the docker CLI: the page cache that can be dropped does not count.
	cache := raw.Memory.Stats["inactive_file"] // cgroup v2
	if v, ok := raw.Memory.Stats["total_inactive_file"]; ok {
		cache = v // cgroup v1
	}
	if cache < raw.Memory.Usage {
		out.MemoryBytes = int64(raw.Memory.Usage - cache)
	}
	return out, nil
}
