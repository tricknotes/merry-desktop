package inventory

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Progress says whether a service still has to be waited for (F-39).
type Progress string

const (
	Ready   Progress = "ready"
	Waiting Progress = "waiting" // on its way
	Trouble Progress = "trouble" // failing, but may recover by itself
	Broken  Progress = "broken"  // stays like this until somebody does something
)

// Check is what one service means for somebody who needs the whole project.
type Check struct {
	Service  string   `json:"service"`
	Progress Progress `json:"progress"`
	Reason   string   `json:"reason"`
	Output   string   `json:"output"` // of the last failed healthcheck
	// Stopped tells a service that was stopped or ended from one that failed.
	Stopped bool `json:"stopped"`
	// Unchecked: ready, as far as the engine can tell (see Service).
	Unchecked bool `json:"unchecked"`
	// Affects are the services that depend on this one, directly or not.
	Affects []string `json:"affects"`
	// BlockedBy are the services it depends on that are in trouble themselves.
	BlockedBy []string `json:"blockedBy"`
	// Containers are the IDs of those that are not ready.
	Containers []string `json:"containers"`

	restarts int
}

var progressOrder = []Progress{Broken, Trouble, Waiting, Ready}

func worse(a, b Progress) bool {
	return slices.Index(progressOrder, a) < slices.Index(progressOrder, b)
}

// Checks judges the services of a project, causes before their effects.
// Services without a container count only if another one needs them: the rest
// may belong to a profile that is not in use.
func Checks(p Project) []Check {
	out := []Check{}
	down := isDown(p)
	for _, level := range startOrder(p.Services) {
		for _, s := range level {
			neededBy := dependents(p, s.Name)
			c := Check{Service: s.Name, Progress: Ready, Unchecked: s.Unchecked, Affects: nonNil(s.Affects), BlockedBy: []string{}, Containers: []string{}}
			if s.Absent {
				if len(neededBy) == 0 {
					continue
				}
				c.Progress, c.Reason = Broken, fmt.Sprintf(i18n.T("コンテナがありません(%s が必要としています)", "it has no container (needed by %s)"), strings.Join(neededBy, ", "))
				if s.Conflict != nil {
					c.Reason = s.Conflict.Reason()
				}
			}
			for _, ctr := range s.Containers {
				if ctr.OneOff {
					continue
				}
				progress, reason := containerProgress(ctr, neededBy)
				// Stopping a project also ends many services with 0. When nothing
				// runs, only what others wait on to complete is known to be a job.
				if down && progress == Ready && !isJob(p, s.Name) {
					progress, reason = Broken, i18n.T("止まっています(動いているサービスがありません)", "it is stopped (no service is running)")
				}
				c.restarts += ctr.Restarts
				if progress != Ready {
					c.Containers = append(c.Containers, ctr.ID)
				}
				if worse(progress, c.Progress) {
					c.Progress, c.Reason, c.Output = progress, reason, ctr.Output
					c.Stopped = progress == Broken && (ctr.Health == Done || ctr.Health == Stopped)
				}
			}
			if down && !s.Absent && !hasRegular(s) {
				c.Progress, c.Reason, c.Stopped = Broken, s.Reason, true
			}
			if c.Progress == Ready && s.Health == Starting { // a job that runs
				c.Progress, c.Reason = Waiting, s.Reason
			}
			for _, d := range s.DependsOn {
				i := slices.IndexFunc(out, func(o Check) bool { return o.Service == d.Service })
				if i >= 0 && worse(out[i].Progress, Waiting) {
					c.BlockedBy = append(c.BlockedBy, d.Service)
				}
			}
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b Check) int {
		return slices.Index(progressOrder, a.Progress) - slices.Index(progressOrder, b.Progress)
	})
	return out
}

// isDown reports whether nothing of the project runs or is about to.
func isDown(p Project) bool {
	return !slices.ContainsFunc(p.Containers(), func(c Container) bool {
		return !c.OneOff && (c.Active() || c.State == "created" && c.Health != Failed)
	})
}

func hasRegular(s Service) bool {
	return slices.ContainsFunc(s.Containers, func(c Container) bool { return !c.OneOff })
}

// isJob reports whether another service waits for name to complete.
func isJob(p Project, name string) bool {
	return slices.ContainsFunc(p.Services, func(s Service) bool {
		return slices.ContainsFunc(s.DependsOn, func(d Dependency) bool {
			return d.Service == name && d.Condition == "service_completed_successfully"
		})
	})
}

// dependents are the services with a container that need name to keep running.
func dependents(p Project, name string) []string {
	var out []string
	for _, s := range p.Services {
		if s.Absent {
			continue
		}
		for _, d := range s.DependsOn {
			if d.Service == name && d.Condition != "service_completed_successfully" {
				out = append(out, s.Name)
			}
		}
	}
	return out
}

func containerProgress(c Container, neededBy []string) (Progress, string) {
	switch {
	case c.State == "created" && c.Health != Failed:
		return Waiting, c.Reason
	case c.State == "paused":
		return Broken, c.Reason
	case c.Active():
		switch c.Health {
		case OK:
			return Ready, ""
		case Starting:
			return Waiting, c.Reason
		}
		return Trouble, c.Reason
	case c.Health == Done && len(neededBy) > 0:
		return Broken, fmt.Sprintf(i18n.T("止まっています(%s が必要としています)", "it is stopped (needed by %s)"), strings.Join(neededBy, ", "))
	case c.Health == Done:
		return Ready, ""
	}
	return Broken, c.Reason
}

const (
	settleTime  = 2 * time.Second  // a process that ends at once is not ready
	restartTime = 10 * time.Second // also between two restarts it looks fine
	// TroubleTime is how long a service may fail before waiting is pointless.
	TroubleTime = 30 * time.Second
)

// Waiter decides from repeated Checks when waiting is over.
type Waiter struct {
	readySince map[string]time.Time
	troubled   map[string]time.Time
	restarts   map[string]int
}

// Next takes the Checks at a time. It returns Ready when every service stays
// ready, Broken when one will not get ready, and Waiting otherwise.
func (w *Waiter) Next(checks []Check, now time.Time) Progress {
	if w.readySince == nil {
		w.readySince, w.troubled, w.restarts = map[string]time.Time{}, map[string]time.Time{}, map[string]int{}
	}
	result := Ready
	for i := range checks {
		c := &checks[i]
		before, seen := w.restarts[c.Service]
		restarted := seen && c.restarts > before
		w.restarts[c.Service] = c.restarts
		if c.Progress == Broken {
			return Broken
		}
		if c.Progress == Trouble || restarted {
			if _, ok := w.troubled[c.Service]; !ok {
				w.troubled[c.Service] = now
			}
		}
		if c.Progress != Ready || restarted {
			delete(w.readySince, c.Service)
		} else if _, ok := w.readySince[c.Service]; !ok {
			w.readySince[c.Service] = now
		}
		need := settleTime
		if c.restarts > 0 {
			need = restartTime
		}
		if since, ok := w.readySince[c.Service]; ok && now.Sub(since) >= need {
			delete(w.troubled, c.Service)
			continue
		}
		result = Waiting
		if since, ok := w.troubled[c.Service]; ok && now.Sub(since) >= TroubleTime {
			if c.Progress != Trouble {
				c.Progress, c.Reason = Trouble, i18n.T("落ちて、再起動を繰り返しています", "it keeps failing and restarting")
			}
			return Broken
		}
		if c.Progress == Ready {
			c.Progress, c.Reason = Waiting, i18n.T("起動した直後なので、続けて動くか確かめています", "it has just started; checking that it keeps running")
		}
	}
	return result
}
