// connector_other.go: off Linux the farm server cannot tell who connected, so it takes no farm connection.

//go:build !linux

package farmserve

import (
	"errors"
	"net"
)

// connectorOf returns an error, since the platform does not tell which user connected a socket.
func connectorOf(net.Conn) (int, error) {
	return 0, errors.New("farmserve: a farm server takes connections on Linux alone")
}
