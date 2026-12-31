package appservice

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

const (
	envTimeout = 60 * time.Second
	upTimeout  = 30 * time.Minute // it may build images
)

func (s *Service) envPlace(ctx context.Context, project string) (inventory.Project, envs.Place, envs.Config, error) {
	var none envs.Config
	snap, err := s.Board.Load(ctx)
	if err != nil {
		return inventory.Project{}, envs.Place{}, none, err
	}
	i := slices.IndexFunc(snap.Projects, func(p inventory.Project) bool { return p.Name == project })
	if i < 0 {
		return inventory.Project{}, envs.Place{}, none, fmt.Errorf(i18n.T("プロジェクト %s がありません", "There is no project %s"), project)
	}
	place, err := s.Envs.Project(snap.Projects[i], s.Board.Engine(ctx).Endpoint)
	if err != nil {
		return snap.Projects[i], place, none, err
	}
	c, err := s.Envs.Store.Get(place.Key)
	return snap.Projects[i], place, c, err
}

// ProjectEnv lists the variables of a project and where their values come
// from (F-38). It has no values.
func (s *Service) ProjectEnv(project string) (envs.View, error) {
	ctx, cancel := context.WithTimeout(context.Background(), envTimeout)
	defer cancel()
	p, place, c, err := s.envPlace(ctx, project)
	if err != nil {
		return envs.View{}, err
	}
	return host.ReadFor(ctx, place, c, p)
}

// SetEnvSource chooses how a variable gets its value. A command is tried, and
// kept unless it cannot be run at all.
func (s *Service) SetEnvSource(project, name string, source envs.Source) (envs.Try, error) {
	ctx, cancel := context.WithTimeout(context.Background(), envTimeout)
	defer cancel()
	if !envs.ValidName(name) {
		return envs.Try{}, fmt.Errorf(i18n.T("環境変数の名前ではありません: %s", "Not the name of an environment variable: %s"), name)
	}
	_, place, _, err := s.envPlace(ctx, project)
	if err != nil {
		return envs.Try{}, err
	}
	source.Command = strings.TrimSpace(source.Command)
	try := envs.Try{OK: true}
	if source.Command != "" {
		if try, err = envs.TryCommand(ctx, place, source.Command); err != nil || try.Unknown {
			return try, err
		}
	}
	return try, s.Envs.Store.Update(place.Key, func(c *envs.Config) { c.Vars[name] = source })
}

// SetEnvWith chooses the command that sets variables for another one; "" is none.
func (s *Service) SetEnvWith(project, command string) error {
	ctx, cancel := context.WithTimeout(context.Background(), envTimeout)
	defer cancel()
	_, place, _, err := s.envPlace(ctx, project)
	if err != nil {
		return err
	}
	return s.Envs.Store.Update(place.Key, func(c *envs.Config) { c.With = strings.TrimSpace(command) })
}

// UpProject runs docker compose up with the variables, for the services that
// have a container. Only what changed is created again.
func (s *Service) UpProject(project string) error {
	ctx, cancel := context.WithTimeout(context.Background(), upTimeout)
	defer cancel()
	p, err := s.Board.Project(ctx, project)
	if err != nil {
		return err
	}
	err = s.starter().Up(ctx, p)
	s.emit(EventBoard, nil)
	return err
}

// RebuildService builds one service again and replaces only its containers
// (F-42). freshVolumes also empties its anonymous volumes.
func (s *Service) RebuildService(project, service string, freshVolumes bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), upTimeout)
	defer cancel()
	p, err := s.Board.Project(ctx, project)
	if err != nil {
		return err
	}
	err = s.starter().Rebuild(ctx, p, service, freshVolumes)
	s.emit(EventBoard, nil)
	return err
}

func (s *Service) starter() host.Starter { return host.Starter{Board: s.Board, Envs: s.Envs} }
