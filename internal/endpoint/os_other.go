//go:build !windows

package endpoint

import (
	"context"
	"errors"
	"net"
)

func dialPipe(context.Context, string) (net.Conn, error) {
	return nil, errors.New("名前付きパイプは Windows でだけ使えます")
}
