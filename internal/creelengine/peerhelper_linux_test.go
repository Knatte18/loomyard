// peerhelper_linux_test.go is the helper process of the exited-peer tests.
// The helper is this test binary, run again as a connecting peer.

package creelengine

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// HelperSocketEnv names the socket the helper process connects to.
// The test binary acts as the helper only when it is set.
const HelperSocketEnv = "CREEL_HELPER_SOCKET"

// runPeerHelperWhenAsked makes this process the helper when HelperSocketEnv is set, and ends it; otherwise it returns.
// The helper connects to that socket.
// It sends the connection's descriptor over the socket pair it inherited as descriptor 3.
func runPeerHelperWhenAsked() {
	path := os.Getenv(HelperSocketEnv)
	if path == "" {
		return
	}
	if err := connectAndHandOver(path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// connectAndHandOver dials the socket at path and sends the connection's descriptor over descriptor 3.
func connectAndHandOver(path string) error {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return fmt.Errorf("dial %s: %w", path, err)
	}
	file, err := conn.File()
	if err != nil {
		return fmt.Errorf("File: %w", err)
	}
	if err := unix.Sendmsg(3, []byte{0}, unix.UnixRights(int(file.Fd())), nil, 0); err != nil {
		return fmt.Errorf("Sendmsg: %w", err)
	}
	return nil
}
