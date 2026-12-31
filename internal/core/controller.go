// Package core is the OS-independent part of the app: it owns the state that
// the UI shows and drives the VM backend.
package core

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/vm"
)

// Snapshot is the state shown by the UI.
type Snapshot struct {
	Status    vm.Status    `json:"status"`
	Resources vm.Resources `json:"resources"`
	// Message explains an error status in user-facing words. Empty otherwise.
	Message string `json:"message"`
	// Sleeping: the VM runs, but its engine was stopped for being idle; the
	// next docker command starts it again (F-06).
	Sleeping bool `json:"sleeping"`
}

// Controller serializes VM operations and tells listeners about status changes.
type Controller struct {
	backend vm.Backend
	log     *slog.Logger

	// SkipHostIntegration leaves out the host CLI step of Setup. The
	// development CLI sets it: it runs inside WSL, not on the Windows host.
	SkipHostIntegration bool

	// op serializes VM operations. User operations wait for it; the background
	// Refresh skips when it is taken.
	op sync.Mutex
	// started is true after this controller started the VM successfully, and
	// false again after a stop or a failure. A VM can also be running because
	// someone else started it (another process, the user): then Start must
	// still run, to set up this process's connection to it. Guarded by op.
	started bool

	mu        sync.Mutex
	state     Snapshot
	listeners []func(Snapshot)
	notices   []func(string)
	// memoryHigh is true after a memory pressure notice, until the use drops.
	memoryHigh bool
	// lastCleanup is when the automatic cleanup last ran (I-22).
	lastCleanup time.Time
}

func NewController(backend vm.Backend, log *slog.Logger) *Controller {
	if log == nil {
		log = slog.Default()
	}
	c := &Controller{
		backend: backend,
		log:     log,
		state:   Snapshot{Status: vm.StatusStopped},
	}
	if n, ok := backend.(vm.Noticer); ok {
		n.OnNotice(c.notice)
	}
	if i, ok := backend.(vm.IdleStopper); ok {
		i.OnIdle(func(asleep bool) {
			c.log.Info("engine idle", "asleep", asleep)
			c.update(func(s *Snapshot) { s.Sleeping = asleep })
		})
	}
	return c
}

// OnNotice registers a listener for notices from the VM (for example a slow
// bind mount warning). Listeners must not block.
func (c *Controller) OnNotice(listener func(message string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notices = append(c.notices, listener)
}

func (c *Controller) notice(message string) {
	c.log.Info("notice", "message", message)
	c.mu.Lock()
	listeners := append([]func(string){}, c.notices...)
	c.mu.Unlock()
	for _, l := range listeners {
		l(message)
	}
}

// OnChange registers a listener. Listeners run on the goroutine that changed
// the state and must not block.
func (c *Controller) OnChange(listener func(Snapshot)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listeners = append(c.listeners, listener)
}

func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

func (c *Controller) update(change func(*Snapshot)) {
	c.mu.Lock()
	change(&c.state)
	s := c.state
	listeners := append([]func(Snapshot){}, c.listeners...)
	c.mu.Unlock()
	for _, l := range listeners {
		l(s)
	}
}

func (c *Controller) setStatus(status vm.Status, message string) {
	c.update(func(s *Snapshot) {
		s.Status, s.Message = status, message
		if status != vm.StatusRunning {
			s.Sleeping = false
		}
	})
}

// sleeping reports whether the engine is stopped for being idle (F-06).
// Background checks skip it then, so that they do not wake it.
func (c *Controller) sleeping() bool { return c.Snapshot().Sleeping }

// begin waits until no other operation runs and takes its turn; end gives the turn back.
func (c *Controller) begin() { c.op.Lock() }
func (c *Controller) end()   { c.op.Unlock() }

// Start boots the VM. It blocks until the engine answers or start fails. If
// this controller already started it (for example a second click), it does
// nothing.
func (c *Controller) Start(ctx context.Context) {
	c.begin()
	defer c.end()
	if c.started && c.Snapshot().Status == vm.StatusRunning {
		return
	}
	c.start(ctx)
}

func (c *Controller) start(ctx context.Context) {
	c.setStatus(vm.StatusStarting, "")
	if err := c.backend.Start(ctx); err != nil {
		c.started = false
		c.log.Error("start failed", "err", err)
		c.setStatus(vm.StatusError, describe(err))
		return
	}
	c.started = true
	c.setStatus(vm.StatusRunning, "")
}

// Stop shuts the VM down.
func (c *Controller) Stop(ctx context.Context) {
	c.begin()
	defer c.end()
	c.stop(ctx)
}

func (c *Controller) stop(ctx context.Context) bool {
	c.started = false
	if err := c.backend.Stop(ctx); err != nil {
		c.log.Error("stop failed", "err", err)
		c.setStatus(vm.StatusError, describe(err))
		return false
	}
	c.setStatus(vm.StatusStopped, "")
	return true
}

// Restart stops and starts the VM (F-01).
func (c *Controller) Restart(ctx context.Context) {
	c.begin()
	defer c.end()
	if c.stop(ctx) {
		c.start(ctx)
	}
}

// Refresh reads the status from the backend, to notice changes made outside
// the app (for example `wsl --shutdown`). It does nothing while an operation runs.
func (c *Controller) Refresh(ctx context.Context) {
	if !c.op.TryLock() {
		return
	}
	defer c.end()
	status, err := c.backend.Status(ctx)
	if err != nil {
		c.setStatus(vm.StatusError, describe(err))
		return
	}
	if status != vm.StatusRunning {
		c.started = false
	}
	if c.Snapshot().Status != status {
		c.setStatus(status, "")
	}
	if m, ok := c.backend.(vm.Maintainer); ok && status == vm.StatusRunning {
		if err := m.Maintain(ctx); err != nil {
			c.log.Warn("maintain", "err", err)
		}
	}
}

// LoadResources reads the configured resources from the backend, if it can.
func (c *Controller) LoadResources(ctx context.Context) error {
	rm, ok := c.backend.(vm.ResourceManager)
	if !ok {
		return nil
	}
	r, err := rm.CurrentResources(ctx)
	if err != nil {
		return err
	}
	c.update(func(s *Snapshot) { s.Resources = r })
	return nil
}

// PlanResources says whether applying r needs a restart (F-03), so the UI can
// ask before saving.
func (c *Controller) PlanResources(ctx context.Context, r vm.Resources) (vm.ResourcePlan, error) {
	if err := r.Validate(); err != nil {
		return vm.ResourcePlan{}, err
	}
	rm, ok := c.backend.(vm.ResourceManager)
	if !ok {
		return vm.ResourcePlan{}, nil
	}
	return rm.PlanResources(ctx, r)
}

// ApplyResources saves r. With restartNow, it also restarts what the change
// needs: every VM of the kind (plan.RestartHost) or only this VM. Without it,
// the change takes effect on the next restart.
func (c *Controller) ApplyResources(ctx context.Context, r vm.Resources, restartNow bool) error {
	plan, err := c.PlanResources(ctx, r)
	if err != nil {
		return err
	}
	if err := c.backend.SetResources(ctx, r); err != nil {
		return err
	}
	c.update(func(s *Snapshot) { s.Resources = r })
	if !restartNow || !plan.RestartVM {
		return nil
	}
	c.begin()
	defer c.end()
	if rm, ok := c.backend.(vm.ResourceManager); ok && plan.RestartHost {
		c.setStatus(vm.StatusStarting, "")
		if err := rm.RestartHost(ctx); err != nil {
			c.log.Error("restart host failed", "err", err)
			c.setStatus(vm.StatusError, describe(err))
			return err
		}
		status, err := c.backend.Status(ctx)
		if err != nil {
			c.setStatus(vm.StatusError, describe(err))
			return err
		}
		c.setStatus(status, "")
		return nil
	}
	if c.Snapshot().Status == vm.StatusRunning && c.stop(ctx) {
		c.start(ctx)
	}
	return nil
}

// describe turns backend errors into user-facing messages (Japanese UI).
func describe(err error) string {
	switch {
	case errors.Is(err, vm.ErrNotProvisioned):
		return i18n.T("VM がまだ用意されていません。セットアップを実行してください。", "The VM is not set up yet. Run the setup.")
	case errors.Is(err, context.DeadlineExceeded):
		return i18n.T("時間内に起動しませんでした。", "It did not start in time.")
	default:
		return i18n.T("操作に失敗しました: ", "The operation failed: ") + err.Error()
	}
}
