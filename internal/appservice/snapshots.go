package appservice

import (
	"context"
	"time"

	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// EventSnapshot tells how far saving or going back is.
const EventSnapshot = "snapshot:progress" // data: inventory.SnapshotStep

const snapshotTimeout = 3 * time.Hour

func (s *Service) tellSnapshot(step inventory.SnapshotStep) { s.emit(EventSnapshot, step) }

// ProjectData lists the volumes of a project and its snapshots (F-44).
func (s *Service) ProjectData(project string) (inventory.ProjectData, error) {
	return s.Board.ProjectData(context.Background(), project)
}

// SaveSnapshot copies volumes of a project to files, all of them if volumes is
// empty.
func (s *Service) SaveSnapshot(project, name string, volumes []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), snapshotTimeout)
	defer cancel()
	_, err := s.Board.SaveSnapshot(ctx, project, name, volumes, s.tellSnapshot)
	s.emit(EventBoard, nil)
	return err
}

// RestoreSnapshot puts saved volumes back, after saving what is there now.
func (s *Service) RestoreSnapshot(project, id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), snapshotTimeout)
	defer cancel()
	err := s.Board.RestoreSnapshot(ctx, project, id, s.tellSnapshot)
	s.emit(EventBoard, nil)
	return err
}

func (s *Service) RemoveSnapshot(project, id string) error {
	return s.Board.RemoveSnapshot(context.Background(), project, id)
}
