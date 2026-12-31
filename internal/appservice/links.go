package appservice

import (
	"context"

	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// LinkProjects remembers that a project needs another one (F-41).
func (s *Service) LinkProjects(from, to string) error {
	err := s.Board.Link(context.Background(), from, to)
	s.emit(EventBoard, nil)
	return err
}

func (s *Service) UnlinkProjects(from, to string) error {
	err := s.Board.Unlink(context.Background(), from, to)
	s.emit(EventBoard, nil)
	return err
}

// StartWithNeeds starts what a project needs and then the project.
func (s *Service) StartWithNeeds(project string) error {
	return s.startAll(project, inventory.StartOrder)
}

// StartWorkspace starts all projects connected with one, in order.
func (s *Service) StartWorkspace(project string) error {
	return s.startAll(project, inventory.Workspace)
}

func (s *Service) startAll(project string, members func([]inventory.Link, string) []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), upTimeout)
	defer cancel()
	links, err := s.Board.ProjectLinks(ctx)
	if err != nil {
		return err
	}
	err = s.starter().Start(ctx, members(links, project), nil)
	s.emit(EventBoard, nil)
	return err
}

// StopWorkspace stops all projects connected with one, in the opposite order.
func (s *Service) StopWorkspace(project string) error {
	ctx, cancel := context.WithTimeout(context.Background(), upTimeout)
	defer cancel()
	links, err := s.Board.ProjectLinks(ctx)
	if err != nil {
		return err
	}
	err = s.starter().Stop(ctx, inventory.Workspace(links, project))
	s.emit(EventBoard, nil)
	return err
}
