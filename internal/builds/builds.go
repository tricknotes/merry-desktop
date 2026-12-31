// Package builds reads the build history that BuildKit keeps, with the user's
// docker buildx (F-46).
package builds

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Status is how a build ended.
type Status string

const (
	Running   Status = "running"
	Completed Status = "completed"
	Failed    Status = "failed"
	Canceled  Status = "canceled"
)

// Build is one entry of the history.
type Build struct {
	Ref string `json:"ref"`
	// Service is the one docker compose built it for, or "".
	Service string    `json:"service"`
	Name    string    `json:"name"`
	Status  Status    `json:"status"`
	Started time.Time `json:"started"`
	// Seconds is how long it took.
	Seconds float64  `json:"seconds"`
	Steps   int      `json:"steps"`
	Cached  int      `json:"cached"`
	Failure *Failure `json:"failure"`
}

// Failure says where a build failed.
type Failure struct {
	Message string `json:"message"`
	// Step is what BuildKit calls it: "[2/3] RUN make".
	Step string `json:"step"`
	// File and Line are 0 values if the step is not in a Dockerfile.
	File   string   `json:"file"`
	Line   int      `json:"line"`
	Source []Source `json:"source"`
	// Logs are the last lines the step wrote.
	Logs []string `json:"logs"`
}

// Source is a line of the Dockerfile around a failure.
type Source struct {
	Line int    `json:"line"`
	Text string `json:"text"`
	// Failed: it belongs to the step that failed.
	Failed bool `json:"failed"`
}

// Step is one step of a build.
type Step struct {
	Name    string  `json:"name"`
	Seconds float64 `json:"seconds"`
	Cached  bool    `json:"cached"`
	Error   string  `json:"error"`
	Log     string  `json:"log"`

	started time.Time
}

// ErrNoHistory means that this docker buildx is too old, or not there.
var ErrNoHistory = i18n.Error("ビルドの履歴を読めません。履歴に対応した docker buildx が必要です(docker buildx history ls を試してください)", "Cannot read the build history. It needs a docker buildx that supports it (try docker buildx history ls)")

// History reads builds with docker.
type History struct {
	// Docker runs the docker CLI and returns what it wrote to both outputs.
	Docker func(ctx context.Context, args ...string) ([]byte, error)

	mu   sync.Mutex
	kept map[string]record // finished builds do not change
}

const (
	// newest limits how many builds are looked at: each one starts a process.
	newest = 60
	// maxLog is what is kept of the output of one step.
	maxLog = 64 << 10
)

// record is a part of docker buildx history inspect --format json.
type record struct {
	Name        string
	Ref         string
	Context     string
	StartedAt   time.Time
	CompletedAt *time.Time
	Duration    time.Duration
	Status      string
	Error       *struct {
		Message string
		Name    string
		Logs    []string
		Sources []byte
	}
	NumTotalSteps  int
	NumCachedSteps int
	Labels         []struct{ Name, Value string }
	BuildArgs      []struct{ Name, Value string }
}

func (r record) label(name string) string {
	for _, l := range r.Labels {
		if l.Name == name {
			return l.Value
		}
	}
	return ""
}

// of reports whether the build belongs to a project: docker compose said so,
// or it was a docker build in its folder.
func (r record) of(project, dir string) bool {
	if p := r.label("com.docker.compose.project"); p != "" {
		return p == project
	}
	where := filepath.ToSlash(r.Context)
	dir = strings.TrimSuffix(filepath.ToSlash(dir), "/")
	return dir != "" && path.IsAbs(where) && (where == dir || strings.HasPrefix(where, dir+"/"))
}

// List returns the builds of a project, the newest first.
func (h *History) List(ctx context.Context, project, dir string) ([]Build, error) {
	records, err := h.records(ctx, project, dir)
	if err != nil {
		return nil, err
	}
	builds := []Build{}
	for _, r := range records {
		builds = append(builds, r.build())
	}
	return builds, ctx.Err()
}

// Hide hides credentials in what docker compose wrote when it built images of
// a project. Without a history, only what looks like a credential is hidden.
func (h *History) Hide(ctx context.Context, project, dir, text string) string {
	records, _ := h.records(ctx, project, dir)
	var all record
	for _, r := range records {
		all.BuildArgs = append(all.BuildArgs, r.BuildArgs...)
	}
	return all.masker()(text)
}

func (h *History) records(ctx context.Context, project, dir string) ([]record, error) {
	out, err := h.Docker(ctx, "buildx", "history", "ls", "--format", "json", "--no-trunc")
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New(i18n.T("docker コマンドが見つからないので、ビルドの履歴を読めません", "Cannot read the build history, because the docker command was not found"))
	}
	if err != nil {
		if s := string(out); strings.Contains(s, "unknown command") || strings.Contains(s, "unknown flag") || strings.Contains(s, "not a docker command") ||
			strings.Contains(s, "unknown shorthand flag") || len(bytes.TrimSpace(out)) == 0 {
			return nil, ErrNoHistory
		}
		return nil, errors.New(strings.TrimSpace(string(out)))
	}
	type entry struct {
		Ref     string    `json:"ref"`
		Created time.Time `json:"created_at"`
	}
	var entries []entry
	eachLine(out, func(line []byte) {
		var e entry
		if json.Unmarshal(line, &e) == nil && e.Ref != "" {
			e.Ref = path.Base(e.Ref) // builder/node/ref
			entries = append(entries, e)
		}
	})
	slices.SortFunc(entries, func(a, b entry) int { return b.Created.Compare(a.Created) })
	entries = entries[:min(len(entries), newest)]

	records := make([]record, len(entries))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i, e := range entries {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			records[i], _ = h.inspect(ctx, e.Ref) // one removed meanwhile stays empty
		})
	}
	wg.Wait()
	return slices.DeleteFunc(records, func(r record) bool { return r.Ref == "" || !r.of(project, dir) }), nil
}

func (h *History) inspect(ctx context.Context, ref string) (record, error) {
	h.mu.Lock()
	r, ok := h.kept[ref]
	h.mu.Unlock()
	if ok {
		return r, nil
	}
	if !validRef.MatchString(ref) {
		return r, errors.New("not a build: " + ref)
	}
	out, err := h.Docker(ctx, "buildx", "history", "inspect", ref, "--format", "json")
	if err != nil {
		return r, err
	}
	// Warnings may come first.
	if i := bytes.IndexByte(out, '{'); i > 0 {
		out = out[i:]
	}
	if err := json.NewDecoder(bytes.NewReader(out)).Decode(&r); err != nil {
		return record{}, err
	}
	r.Ref = ref
	if r.CompletedAt != nil {
		h.mu.Lock()
		if h.kept == nil {
			h.kept = map[string]record{}
		}
		h.kept[ref] = r
		h.mu.Unlock()
	}
	return r, nil
}

var validRef = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func (r record) build() Build {
	b := Build{
		Ref: r.Ref, Name: r.Name, Service: r.label("com.docker.compose.service"), Started: r.StartedAt,
		Seconds: r.Duration.Seconds(), Steps: r.NumTotalSteps, Cached: r.NumCachedSteps, Status: Status(strings.ToLower(r.Status)),
	}
	if b.Status == "error" {
		b.Status = Failed
	}
	if b.Status == Failed && r.Error != nil && strings.Contains(r.Error.Message, "context canceled") {
		b.Status = Canceled
	}
	if r.Error != nil {
		mask := r.masker()
		f := &Failure{Message: mask(r.Error.Message), Step: mask(tidy(r.Error.Name)), Logs: []string{}}
		for _, l := range r.Error.Logs {
			f.Logs = append(f.Logs, mask(l))
		}
		f.File, f.Line, f.Source = parseSource(mask(string(r.Error.Sources)))
		b.Failure = f
	}
	return b
}

var (
	sourceHead = regexp.MustCompile(`^(.+):(\d+)$`)
	sourceLine = regexp.MustCompile(`^\s*(\d+) \| (>>>|   ) ?(.*)$`)
)

// parseSource reads the excerpt that buildx prints:
//
//	Dockerfile:3
//	--------------------
//	   2 |     RUN one
//	   3 | >>> RUN two
func parseSource(text string) (file string, line int, source []Source) {
	source = []Source{}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(l, "\r")
		if m := sourceLine.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			source = append(source, Source{Line: n, Text: m[3], Failed: m[2] == ">>>"})
		} else if m := sourceHead.FindStringSubmatch(l); m != nil && file == "" {
			file = m[1]
			line, _ = strconv.Atoi(m[2])
		}
	}
	// The excerpt ends with an empty line of its own.
	if n := len(source); n > 0 && source[n-1].Text == "" && !source[n-1].Failed {
		source = source[:n-1]
	}
	return file, line, source
}

// tidy makes one line of a step: the line breaks of a RUN became many spaces.
func tidy(name string) string { return strings.Join(strings.Fields(name), " ") }

// Steps returns the steps of a build in the order they ran, with their output.
func (h *History) Steps(ctx context.Context, ref string) ([]Step, error) {
	if !validRef.MatchString(ref) {
		return nil, errors.New(i18n.T("ビルドの番号ではありません: ", "Not a build ID: ") + ref)
	}
	// Without the record it is not known what to hide.
	r, err := h.inspect(ctx, ref)
	if err != nil {
		return nil, errors.New(i18n.T("このビルドの記録を読めません: ", "Cannot read the record of this build: ") + err.Error())
	}
	mask := r.masker()
	out, err := h.Docker(ctx, "buildx", "history", "logs", ref, "--progress", "rawjson")
	steps := parseSteps(out, mask)
	// It ends with an error if the build did.
	if err != nil && len(steps) == 0 {
		return nil, errors.New(mask(strings.TrimSpace(string(out))))
	}
	return steps, nil
}

func parseSteps(out []byte, mask func(string) string) []Step {
	type vertex struct {
		Digest    string     `json:"digest"`
		Name      string     `json:"name"`
		Started   *time.Time `json:"started"`
		Completed *time.Time `json:"completed"`
		Cached    bool       `json:"cached"`
		Error     string     `json:"error"`
	}
	type state struct {
		Step
		completed time.Time
	}
	found := map[string]*state{}
	get := func(digest string) *state {
		if found[digest] == nil {
			found[digest] = &state{}
		}
		return found[digest]
	}
	eachLine(out, func(line []byte) {
		var msg struct {
			Vertexes []vertex `json:"vertexes"`
			Logs     []struct {
				Vertex string `json:"vertex"`
				Data   []byte `json:"data"`
			} `json:"logs"`
		}
		if json.Unmarshal(line, &msg) != nil {
			return
		}
		for _, v := range msg.Vertexes {
			s := get(v.Digest)
			s.Name = cmp.Or(mask(tidy(v.Name)), s.Name)
			s.Cached = s.Cached || v.Cached
			s.Error = cmp.Or(mask(v.Error), s.Error)
			if v.Started != nil && (s.started.IsZero() || v.Started.Before(s.started)) {
				s.started = *v.Started
			}
			if v.Completed != nil && v.Completed.After(s.completed) {
				s.completed = *v.Completed
			}
		}
		for _, l := range msg.Logs {
			s := get(l.Vertex)
			s.Log += string(l.Data)
			if len(s.Log) > 2*maxLog {
				// Before the cut: half of a secret would not be found.
				s.Log = mask(s.Log)
				s.Log = s.Log[max(0, len(s.Log)-maxLog):]
			}
		}
	})
	steps := []Step{}
	for _, s := range found {
		if s.Name == "" || (s.started.IsZero() && s.Error == "") {
			continue // it did not run
		}
		if s.completed.After(s.started) && !s.started.IsZero() {
			s.Seconds = s.completed.Sub(s.started).Seconds()
		}
		s.Log = mask(s.Log)
		s.Log = strings.ToValidUTF8(s.Log[max(0, len(s.Log)-maxLog):], "\uFFFD")
		steps = append(steps, s.Step)
	}
	slices.SortFunc(steps, func(a, b Step) int {
		return cmp.Or(a.started.Compare(b.started), strings.Compare(a.Name, b.Name))
	})
	return steps
}

func eachLine(out []byte, f func([]byte)) {
	in := bufio.NewReader(bytes.NewReader(out))
	for {
		line, err := in.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 && line[0] == '{' {
			f(line)
		}
		if err != nil {
			return
		}
	}
}
