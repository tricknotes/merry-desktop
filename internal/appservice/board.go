package appservice

import (
	"context"
	"log/slog"
	"runtime"

	"github.com/tricknotes/merry-desktop/internal/appinfo"
	"github.com/tricknotes/merry-desktop/internal/endpoint"
	"github.com/tricknotes/merry-desktop/internal/inventory"
	"github.com/tricknotes/merry-desktop/internal/settings"
	"github.com/tricknotes/merry-desktop/internal/vm"
)

// Event names of the main window.
const (
	EventBoard    = "board:changed"  // no data: read the board again
	EventRemoving = "board:removing" // data: RemoveProgress
)

// App describes the app to the main window.
type App struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	OS      string `json:"os"`
	// VM: the app manages a VM of its own on this machine.
	VM bool `json:"vm"`
}

// RemoveProgress is sent while things are removed.
type RemoveProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// App is the first call of the window: it also shows that the window works.
func (s *Service) App() App {
	slog.Info("window ready")
	return App{Name: appinfo.DisplayName, Version: appinfo.FullVersion(), OS: runtime.GOOS, VM: s.Controller != nil}
}

// Engine connects to an engine if needed and describes it (F-30).
func (s *Service) Engine() inventory.Engine { return s.Board.Engine(context.Background()) }

// Endpoints lists the engines the user can pick.
func (s *Service) Endpoints() []endpoint.Endpoint {
	out := s.Board.Find(context.Background())
	if out == nil {
		out = []endpoint.Endpoint{}
	}
	return out
}

// SelectEndpoint picks an engine and remembers it; "" means automatic.
func (s *Service) SelectEndpoint(id string) (inventory.Engine, error) {
	if _, err := s.Settings.Update(func(v *settings.Settings) { v.Endpoint = id }); err != nil {
		return inventory.Engine{}, err
	}
	s.Board.Prefer(id)
	e := s.Board.Engine(context.Background())
	s.emit(EventBoard, nil)
	return e, nil
}

// Overview reads the state of everything in the engine (F-31, F-32, F-36).
func (s *Service) Overview() (inventory.Snapshot, error) {
	return s.Board.Load(context.Background())
}

// ActOnProject starts, stops or restarts services; all of them if services is
// empty (F-33).
func (s *Service) ActOnProject(project string, services []string, action inventory.Action) error {
	return s.Board.ActOnProject(context.Background(), project, services, action)
}

func (s *Service) ActOnContainer(id string, action inventory.Action) error {
	return s.Board.ActOnContainer(context.Background(), id, action)
}

// ContainerLogs reads the logs of containers, merged by time (F-21).
func (s *Service) ContainerLogs(r inventory.LogRequest) ([]inventory.LogLine, error) {
	return s.Board.Logs(context.Background(), r)
}

// Usages measures running containers, by ID.
func (s *Service) Usages(ids []string) (map[string]inventory.Usage, error) {
	return s.Board.Usages(context.Background(), ids)
}

func (s *Service) VolumeSizes() (map[string]int64, error) {
	return s.Board.VolumeSizes(context.Background())
}

// CleanupPlan lists what could be removed and why (F-34).
func (s *Service) CleanupPlan() (inventory.Plan, error) {
	return s.Board.Cleanup(context.Background())
}

// ForgetPorts stops expecting that a service listens on its usual ports (F-32).
func (s *Service) ForgetPorts(project, service string) error {
	err := s.Board.ForgetPorts(context.Background(), project, service)
	s.emit(EventBoard, nil)
	return err
}

// ProjectItems lists everything of one project, to remove it (F-34).
func (s *Service) ProjectItems(name string) (inventory.Group, error) {
	return s.Board.ProjectItems(context.Background(), name)
}

// Remove removes what the user picked and confirmed.
func (s *Service) Remove(items []inventory.Removal) ([]inventory.Removed, error) {
	return s.Board.Remove(context.Background(), items, func(done, total int) {
		s.emit(EventRemoving, RemoveProgress{Done: done, Total: total})
	})
}

// VMState tells the main window what it can offer when no engine answers.
type VMState struct {
	SetUp bool `json:"setUp"`
	// Status is as in core.Snapshot.
	Status   vm.Status `json:"status"`
	Sleeping bool      `json:"sleeping"`
}

// OwnVM describes the VM of the app.
func (s *Service) OwnVM() VMState {
	if s.Controller == nil {
		return VMState{Status: vm.StatusStopped}
	}
	need, err := s.Controller.NeedsSetup(context.Background())
	snap := s.Controller.Snapshot()
	return VMState{SetUp: err == nil && !need, Status: snap.Status, Sleeping: snap.Sleeping}
}

// WakeVM starts the engine of the VM again after its idle stop (F-06).
func (s *Service) WakeVM() error {
	if s.Controller == nil {
		return vm.ErrNotSupported
	}
	if err := s.Controller.Wake(context.Background()); err != nil {
		return err
	}
	s.Board.Disconnect()
	s.emit(EventBoard, nil)
	return nil
}
