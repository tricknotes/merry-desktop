package appservice

import (
	"context"
	"errors"
	"time"

	"github.com/tricknotes/merry-desktop/internal/builds"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

const buildsTimeout = time.Minute

// Builds lists the builds of a project, the newest first (F-46).
func (s *Service) Builds(project string) ([]builds.Build, error) {
	ctx, cancel := context.WithTimeout(context.Background(), buildsTimeout)
	defer cancel()
	if s.History == nil {
		return nil, errors.New(i18n.T("ビルドの履歴は使えません", "The build history is not available"))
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
		return nil, errors.New(i18n.T("ビルドの履歴は使えません", "The build history is not available"))
	}
	return s.History.Steps(ctx, ref)
}
