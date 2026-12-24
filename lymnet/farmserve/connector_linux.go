// connector_linux.go reads which user connected a unix socket, by SO_PEERCRED.

package farmserve

import (
	"errors"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// connectorOf returns the user id of the process that connected conn, as the kernel recorded it at connect time.
func connectorOf(conn net.Conn) (int, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("farmserve: the farm connection is no unix socket connection")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("farmserve: read who connected: %w", err)
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return 0, fmt.Errorf("farmserve: read who connected: %w", err)
	}
	if credErr != nil {
		return 0, fmt.Errorf("farmserve: read who connected: %w", credErr)
	}
	return int(cred.Uid), nil
}
