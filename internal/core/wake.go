package core

import (
	"context"
	"net"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/vm"
)

// engineDialer is implemented by backends whose engine can be reached the way
// the docker CLI does, which starts it again after its idle stop.
type engineDialer interface {
	DialEngine(meta string) (net.Conn, error)
}

// Wake starts the engine again after its idle stop (F-06).
func (c *Controller) Wake(ctx context.Context) error {
	d, ok := c.backend.(engineDialer)
	if !ok {
		return vm.ErrNotSupported
	}
	client := dockerapi.New(func(context.Context) (net.Conn, error) { return d.DialEngine("") })
	defer client.Close()
	_, err := client.Version(ctx)
	return err
}
