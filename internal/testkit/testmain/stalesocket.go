// stalesocket.go builds a stale unix socket file for tests.

package testmain

import (
	"net"
	"testing"
)

// BindStaleSocket leaves a socket file at path that refuses every stream connection.
// A unix socket path is limited to about 104 bytes, so callers keep path short.
func BindStaleSocket(t *testing.T, path string) {
	t.Helper()
	// The socket is a datagram one because a datagram socket never listens.
	// A child forked by a parallel test can inherit the fd before its exec,
	// and an inherited copy of a closed stream listener would still answer a `Dial`.
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}
