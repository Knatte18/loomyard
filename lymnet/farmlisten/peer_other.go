// peer_other.go: off Linux the listener reads no socket peer.

//go:build !linux

package farmlisten

import "net"

// readPeer returns an empty peer.
func readPeer(net.Conn) (socketPeer, error) { return socketPeer{}, nil }

// gone reports whether the peer's process has exited: always false, since the platform cannot tell.
func (socketPeer) gone() (bool, error) { return false, nil }
