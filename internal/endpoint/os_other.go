//go:build !windows

package endpoint

import (
	"context"
	"errors"
	"net"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

func dialPipe(context.Context, string) (net.Conn, error) {
	return nil, errors.New(i18n.T("名前付きパイプは Windows でだけ使えます", "Named pipes are only available on Windows"))
}
