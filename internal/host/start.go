package host

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/tricknotes/merry-desktop/internal/envs"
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
	place, err := s.Envs.Project(p, s.Board.Engine(ctx).Endpoint)
	if err != nil {
		return err
	}
	c, err := s.Envs.Store.Get(place.Key)
	if err != nil {
		return err
	}
	view, err := envs.Read(ctx, place, c)
	if err != nil {
		return err
	}
	args := []string{"up", "-d"}
	for _, svc := range p.Services {
		if !svc.Absent {
			args = append(args, svc.Name)
		}
	}
	created := map[string]bool{}
	recreate := false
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
			return s.Board.Explain(ctx, err)
		}
		if err := s.Board.CreateNetwork(ctx, name); err != nil {
			return fmt.Errorf("ネットワーク %s を作れませんでした: %w", name, err)
		}
		created[name] = true
	}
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
		say(name + " を起動しています…")
		if err = s.start(ctx, p); err == nil {
			err = s.ready(ctx, name)
		}
		if err != nil {
			err = fmt.Errorf("%s を起動できませんでした: %w", name, err)
			if i < len(names)-1 {
				err = fmt.Errorf("%w\nこのあとの %s は起動していません", err, names[i+1])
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
			return errors.New("準備が終わるのを待ちきれませんでした")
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
			errs = append(errs, fmt.Errorf("%s を停止できませんでした: %w", names[i], err))
		}
	}
	return errors.Join(errs...)
}
