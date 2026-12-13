// peer_other.go: off Linux the listener reads no socket peer, and no gate call is tented.

//go:build !linux

package farmlisten

import "net"

// readPeer returns an untented peer with no pid, since no tent runs off Linux.
func readPeer(net.Conn) (socketPeer, error) { return socketPeer{}, nil }

// gone answers false, since the platform cannot tell whether the peer's process has exited.
func (socketPeer) gone() (bool, error) { return false, nil }
