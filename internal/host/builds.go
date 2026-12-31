package host

import (
	"context"

	"github.com/tricknotes/merry-desktop/internal/builds"
	"github.com/tricknotes/merry-desktop/internal/inventory"
	"github.com/tricknotes/merry-desktop/internal/proc"
)

// NewHistory reads the builds of the engine that the board looks at (F-46).
func NewHistory(board *inventory.Manager) *builds.History {
	return &builds.History{Docker: func(ctx context.Context, args ...string) ([]byte, error) {
		cmd, err := DockerCommand(ctx, board.Engine(ctx).Endpoint, args...)
		if err != nil {
			return nil, err
		}
		cmd.Env = ShellEnv()
		proc.HideWindow(cmd)
		return cmd.CombinedOutput()
	}}
}
