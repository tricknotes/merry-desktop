package appservice

import (
	"context"
	"errors"
	"time"

	"github.com/tricknotes/merry-desktop/internal/builds"
)

const buildsTimeout = time.Minute

// Builds lists the builds of a project, the newest first (F-46).
func (s *Service) Builds(project string) ([]builds.Build, error) {
	ctx, cancel := context.WithTimeout(context.Background(), buildsTimeout)
	defer cancel()
	if s.History == nil {
		return nil, errors.New("ビルドの履歴は使えません")
	}
	p, err := s.Board.Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return s.History.List(ctx, p.Name, p.Dir)
}

// BuildSteps returns the steps of one build with their output.
func (s *Service) BuildSteps(ref string) ([]builds.Step, error) {
	ctx, cancel := context.WithTimeout(context.Background(), buildsTimeout)
	defer cancel()
	if s.History == nil {
		return nil, errors.New("ビルドの履歴は使えません")
	}
	return s.History.Steps(ctx, ref)
}
