package host

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// Starter starts projects that need each other (F-41).
type Starter struct {
	Board *inventory.Manager
	Envs  *Envs
}

// readyLimit is how long a project may take before the next one is given up.
const readyLimit = 5 * time.Minute

// Up runs docker compose up with the variables of the project, for the
// services that have a container, or for all if none has. External networks
// that are missing are created: docker compose does not.
func (s Starter) Up(ctx context.Context, p inventory.Project) error {
	args := []string{"up", "-d"}
	for _, svc := range p.Services {
		if !svc.Absent {
			args = append(args, svc.Name)
		}
	}
	return s.compose(ctx, p, args)
}

// RebuildArgs are the options of docker compose that build services again and
// replace only their containers (F-42). The rest of the project keeps running.
// freshVolumes also drops what is in their anonymous volumes. scale has the
// number of containers of those that have more than one: compose would go back
// to what the file says.
func RebuildArgs(services []string, scale map[string]int, freshVolumes bool) []string {
	args := []string{"up", "-d", "--build", "--force-recreate", "--no-deps"}
	if freshVolumes {
		args = append(args, "--renew-anon-volumes")
	}
	for _, name := range services {
		if scale[name] > 1 {
			args = append(args, "--scale", fmt.Sprintf("%s=%d", name, scale[name]))
		}
	}
	return append(args, services...)
}

// Scale counts the containers of each service that docker compose up made.
func Scale(p inventory.Project) map[string]int {
	scale := map[string]int{}
	for _, c := range p.Containers() {
		if !c.OneOff {
			scale[c.Service]++
		}
	}
	return scale
}

// Rebuild builds one service again and replaces its containers. If the build
// fails, the old ones keep running.
func (s Starter) Rebuild(ctx context.Context, p inventory.Project, service string, freshVolumes bool) error {
	if !slices.ContainsFunc(p.Services, func(x inventory.Service) bool { return x.Name == service }) {
		return fmt.Errorf(i18n.T("%s に %s というサービスはありません", "%s has no service %s"), p.Name, service)
	}
	return s.compose(ctx, p, RebuildArgs([]string{service}, Scale(p), freshVolumes), service)
}

// compose runs docker compose with the variables of the project.
// services are those that args start, none for all that have a container.
func (s Starter) compose(ctx context.Context, p inventory.Project, args []string, services ...string) error {
	place, err := s.Envs.Project(p, s.Board.Engine(ctx).Endpoint)
	if err != nil {
		return err
	}
	c, err := s.Envs.Store.Get(place.Key)
	if err != nil {
		return err
	}
	view, err := ReadFor(ctx, place, c, p, services...)
	if err != nil {
		return err
	}
	created := map[string]bool{}
	recreate := slices.Contains(args, "--force-recreate")
	for {
		err = envs.Run(ctx, place, c, view, place.Compose(args...)...)
		if err != nil && !recreate && networkGone.MatchString(err.Error()) {
			// Compose 2.38 starts the old containers even if their network was
			// replaced by one of the same name. Newer ones create them again.
			recreate = true
			args = slices.Insert(args, 2, "--force-recreate")
			continue
		}
		name := missingNetwork(err)
		if name == "" || created[name] {
			return s.Board.Explain(ctx, s.hide(ctx, p, err))
		}
		if err := s.Board.CreateNetwork(ctx, name); err != nil {
			return fmt.Errorf(i18n.T("ネットワーク %s を作れませんでした: %w", "Could not create the network %s: %w"), name, err)
		}
		created[name] = true
	}
}

// hideTimeout is for reading the build history, after ctx may have ended.
const hideTimeout = 20 * time.Second

// hide hides the credentials that a failed build wrote.
func (s Starter) hide(ctx context.Context, p inventory.Project, err error) error {
	if err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hideTimeout)
	defer cancel()
	said := err.Error()
	if hidden := NewHistory(s.Board).Hide(ctx, p.Name, p.Dir, said); hidden != said {
		return errors.New(hidden)
	}
	return err
}

var (
	externalMissing = regexp.MustCompile(`network (\S+) declared as external, but could not be found`)
	networkGone     = regexp.MustCompile(`network \S+ not found`)
)

func missingNetwork(err error) string {
	if err == nil {
		return ""
	}
	if m := externalMissing.FindStringSubmatch(err.Error()); m != nil {
		return m[1]
	}
	return ""
}

// Start starts the projects one after the other. Each has to be ready before
// the next one starts. say, if not nil, hears what happens.
func (s Starter) Start(ctx context.Context, names []string, say func(string)) error {
	if say == nil {
		say = func(string) {}
	}
	for i, name := range names {
		p, err := s.Board.Project(ctx, name)
		if err != nil {
			return err
		}
		if inventory.Usable(p).Progress == inventory.Ready {
			continue
		}
		say(i18n.T(name+" を起動しています…", "Starting "+name+"…"))
		if err = s.start(ctx, p); err == nil {
			err = s.ready(ctx, name)
		}
		if err != nil {
			err = fmt.Errorf(i18n.T("%s を起動できませんでした: %w", "Could not start %s: %w"), name, err)
			if i < len(names)-1 {
				err = fmt.Errorf(i18n.T("%w\nこのあとの %s は起動していません", "%w\nNot started, because they come after it: %s"), err, names[i+1])
			}
			return err
		}
	}
	return nil
}

func (s Starter) start(ctx context.Context, p inventory.Project) error {
	if len(p.Containers()) == 0 {
		return s.Up(ctx, p)
	}
	err := s.Board.ActOnProject(ctx, p.Name, nil, inventory.ActionStart)
	if err != nil && networkGone.MatchString(err.Error()) {
		// The containers belong to a network that was removed: create them again.
		return s.Up(ctx, p)
	}
	return err
}

func (s Starter) ready(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, readyLimit)
	defer cancel()
	var w inventory.Waiter
	for {
		p, err := s.Board.Project(ctx, name)
		if err != nil {
			return err
		}
		checks := inventory.Checks(p)
		switch w.Next(checks, time.Now()) {
		case inventory.Ready:
			return nil
		case inventory.Broken:
			c := checks[0]
			for _, x := range checks {
				if x.Progress == inventory.Broken || x.Progress == inventory.Trouble {
					c = x
					break
				}
			}
			return fmt.Errorf("%s: %s", c.Service, c.Reason)
		}
		select {
		case <-ctx.Done():
			return errors.New(i18n.T("準備が終わるのを待ちきれませんでした", "It did not get ready in time"))
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Stop stops the projects in the opposite order.
func (s Starter) Stop(ctx context.Context, names []string) error {
	var errs []error
	for i := len(names) - 1; i >= 0; i-- {
		p, err := s.Board.Project(ctx, names[i])
		if err == nil && p.Active() {
			err = s.Board.ActOnProject(ctx, p.Name, nil, inventory.ActionStop)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf(i18n.T("%s を停止できませんでした: %w", "Could not stop %s: %w"), names[i], err))
		}
	}
	return errors.Join(errs...)
}
