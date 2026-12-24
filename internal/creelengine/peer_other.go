//go:build !linux

// peer_other.go reports no peer process off Linux, where identity is the environment alone.

package creelengine

import "net"

// peerProcess is the process that connected to a connection.
// Off Linux the platform cannot tell it.
type peerProcess struct {
	pid int
}

// readPeer reports no peer: pid 0 means the platform cannot tell.
func readPeer(*net.UnixConn) (peerProcess, error) { return peerProcess{}, nil }

// gone reports whether the peer has exited.
// Off Linux the platform cannot tell, so it always reports false.
func (peerProcess) gone() (bool, error) { return false, nil }

// close has nothing to release.
func (peerProcess) close() {}
