package inventory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Action is something to do with containers.
type Action string

const (
	ActionStart   Action = "start"
	ActionStop    Action = "stop"
	ActionRestart Action = "restart"
)

// waitLimit is how long a start waits for a dependency.
const waitLimit = 2 * time.Minute

// ActOnContainer starts, stops or restarts one container.
func (m *Manager) ActOnContainer(ctx context.Context, id string, a Action) error {
	return m.Explain(ctx, m.use(ctx, func(c *connection) error { return act(ctx, c.client, id, a) }))
}

func act(ctx context.Context, c *dockerapi.Client, id string, a Action) error {
	switch a {
	case ActionStart:
		if d, err := c.Inspect(ctx, id); err == nil && d.State.Status == "paused" {
			return c.UnpauseContainer(ctx, id)
		}
		return c.StartContainer(ctx, id)
	case ActionStop:
		return c.StopContainer(ctx, id)
	case ActionRestart:
		return c.RestartContainer(ctx, id)
	}
	return fmt.Errorf("unknown action %q", a)
}

// ActOnProject works on the services of a project, all of them if services is
// empty. Like docker compose, it starts dependencies first and waits for
// their condition, and stops in the opposite order.
func (m *Manager) ActOnProject(ctx context.Context, name string, services []string, a Action) error {
	snap, err := m.Load(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(snap.Projects, func(p Project) bool { return p.Name == name })
	if i < 0 {
		return fmt.Errorf(i18n.T("プロジェクト %s がありません", "There is no project %s"), name)
	}
	p := snap.Projects[i]
	picked := func(s string) bool { return len(services) == 0 || slices.Contains(services, s) }
	levels := startOrder(p.Services)
	return m.Explain(ctx, m.use(ctx, func(c *connection) error {
		if a == ActionStop || (a == ActionRestart && len(services) == 0) {
			for i := len(levels) - 1; i >= 0; i-- {
				if err := eachContainer(levels[i], picked, func(ctr Container) error {
					if !ctr.Active() {
						return nil
					}
					return c.client.StopContainer(ctx, ctr.ID)
				}); err != nil {
					return err
				}
			}
			if a == ActionStop {
				return nil
			}
		}
		for i, level := range levels {
			if i > 0 && len(services) == 0 {
				if err := waitFor(ctx, c.client, p.Services, level); err != nil {
					return err
				}
			}
			if err := eachContainer(level, picked, func(ctr Container) error {
				if a == ActionRestart && len(services) > 0 {
					return c.client.RestartContainer(ctx, ctr.ID)
				}
				return act(ctx, c.client, ctr.ID, ActionStart)
			}); err != nil {
				return err
			}
		}
		return nil
	}))
}

func eachContainer(level []Service, picked func(string) bool, f func(Container) error) error {
	var cs []Container
	for _, s := range level {
		if !picked(s.Name) {
			continue
		}
		for _, c := range s.Containers {
			if !c.OneOff {
				cs = append(cs, c)
			}
		}
	}
	var mu sync.Mutex
	var errs []error
	_ = parallel(cs, func(c Container) error {
		if err := f(c); err != nil {
			mu.Lock()
			errs = append(errs, fmt.Errorf("%s: %w", c.Name, err))
			mu.Unlock()
		}
		return nil
	})
	return errors.Join(errs...)
}

// startOrder groups the services so that each group only depends on earlier
// ones. Services in a cycle (Compose refuses them) come last.
func startOrder(services []Service) [][]Service {
	var levels [][]Service
	placed := map[string]bool{}
	left := slices.Clone(services)
	exists := map[string]bool{}
	for _, s := range services {
		exists[s.Name] = true
	}
	for len(left) > 0 {
		var level, rest []Service
		for _, s := range left {
			if slices.ContainsFunc(s.DependsOn, func(d Dependency) bool { return exists[d.Service] && !placed[d.Service] }) {
				rest = append(rest, s)
			} else {
				level = append(level, s)
			}
		}
		if len(level) == 0 {
			return append(levels, rest)
		}
		for _, s := range level {
			placed[s.Name] = true
		}
		levels, left = append(levels, level), rest
	}
	return levels
}

// waitFor waits until the conditions the services in level put on their
// dependencies hold.
func waitFor(ctx context.Context, c *dockerapi.Client, all []Service, level []Service) error {
	ctx, cancel := context.WithTimeout(ctx, waitLimit)
	defer cancel()
	conditions := map[string]string{}
	for _, s := range level {
		if s.Absent {
			continue // not started, so nothing waits
		}
		for _, d := range s.DependsOn {
			if d.Condition != "service_started" {
				conditions[d.Service] = d.Condition
			}
		}
	}
	names := make([]string, 0, len(conditions))
	for n := range conditions {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		i := slices.IndexFunc(all, func(s Service) bool { return s.Name == n })
		if i < 0 {
			continue
		}
		for _, ctr := range all[i].Containers {
			if ctr.OneOff {
				continue
			}
			if err := waitContainer(ctx, c, ctr.ID, conditions[n]); err != nil {
				return fmt.Errorf("%s: %w", n, err)
			}
		}
	}
	return nil
}

func waitContainer(ctx context.Context, c *dockerapi.Client, id, condition string) error {
	for {
		d, err := c.Inspect(ctx, id)
		if err != nil {
			return err
		}
		ended := d.State.Status == "exited" || d.State.Status == "dead"
		if condition == "service_completed_successfully" {
			if ended && d.State.ExitCode == 0 {
				return nil
			}
			if ended {
				return fmt.Errorf(i18n.T("終了コード %d で終わったので、これを待つサービスを起動しませんでした", "it exited with code %d, so the services that wait for it were not started"), d.State.ExitCode)
			}
		} else {
			if d.State.Health == nil || d.State.Health.Status == "healthy" {
				return nil
			}
			if ended {
				return fmt.Errorf(i18n.T("終了コード %d で止まったので、これを待つサービスを起動しませんでした", "it stopped with exit code %d, so the services that wait for it were not started"), d.State.ExitCode)
			}
			if d.State.Health.Status == "unhealthy" {
				return errors.New(i18n.T("healthcheck が失敗したので、これを待つサービスを起動しませんでした", "its healthcheck failed, so the services that wait for it were not started"))
			}
		}
		select {
		case <-ctx.Done():
			return errors.New(i18n.T("準備が終わるのを待ちきれませんでした", "It did not get ready in time"))
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// LogRequest selects the logs to read.
type LogRequest struct {
	Containers []string `json:"containers"` // IDs
	// Since is the time of the last line already shown (RFC 3339), or empty.
	Since string `json:"since"`
	Tail  int    `json:"tail"` // lines per container when Since is empty
}

type LogLine struct {
	Time      time.Time `json:"time"`
	Container string    `json:"container"` // ID
	Stderr    bool      `json:"stderr"`
	Text      string    `json:"text"`
}

const (
	maxLogTail  = 2000
	maxLogBatch = 5000
)

// Logs reads the logs of several containers, merged by time.
func (m *Manager) Logs(ctx context.Context, r LogRequest) ([]LogLine, error) {
	var since time.Time
	if r.Since != "" {
		var err error
		if since, err = time.Parse(time.RFC3339Nano, r.Since); err != nil {
			return nil, errors.New(i18n.T("since が正しくありません", "since is not valid"))
		}
		since = since.Add(time.Nanosecond)
	}
	if r.Tail <= 0 || r.Tail > maxLogTail {
		r.Tail = maxLogTail
	}
	out := []LogLine{}
	err := m.use(ctx, func(c *connection) error {
		var mu sync.Mutex
		return parallel(r.Containers, func(id string) error {
			d, err := c.client.Inspect(ctx, id)
			if dockerapi.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			lines, err := c.client.Logs(ctx, id, dockerapi.LogOptions{Tail: r.Tail, Since: since, Tty: d.Config.Tty})
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			for _, l := range lines {
				out = append(out, LogLine{Time: l.Time, Container: id, Stderr: l.Stderr, Text: l.Text})
			}
			return nil
		})
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	if len(out) > maxLogBatch {
		out = out[len(out)-maxLogBatch:]
	}
	return out, err
}

// Usage is what one container uses.
type Usage struct {
	CPUPercent  float64 `json:"cpuPercent"`
	MemoryBytes int64   `json:"memoryBytes"`
}

// Usages measures the running containers of a project.
func (m *Manager) Usages(ctx context.Context, ids []string) (map[string]Usage, error) {
	out := map[string]Usage{}
	return out, m.use(ctx, func(c *connection) error {
		var mu sync.Mutex
		// Each one waits for a second sample: ask many at once.
		return parallelN(32, ids, func(id string) error {
			s, err := c.client.Stats(ctx, id)
			var answered *dockerapi.Error
			if errors.As(err, &answered) {
				return nil // stopped meanwhile
			}
			if err != nil {
				return err
			}
			mu.Lock()
			out[id] = Usage{CPUPercent: s.CPUPercent, MemoryBytes: s.MemoryBytes}
			mu.Unlock()
			return nil
		})
	})
}
