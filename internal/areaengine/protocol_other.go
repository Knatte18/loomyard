//go:build !linux

// protocol_other.go refuses to read a socket's peer on a platform that cannot run an area.

package areaengine

import (
	"errors"
	"net"
)

// readPeer refuses with errors.ErrUnsupported, since no area runs on this platform.
func readPeer(conn *net.UnixConn) (Peer, error) {
	return Peer{}, errors.ErrUnsupported
}

// close releases nothing, since no Peer is read on this platform.
func (p Peer) close() {}
