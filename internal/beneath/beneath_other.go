//go:build !linux

// beneath_other.go refuses the symlink-free opens on a platform with no openat2.

package beneath

import (
	"errors"
	"net"
	"os"
)

// Open refuses with errors.ErrUnsupported, since this platform has no openat2.
func Open(root, rel string, flags int, mode uint32) (*os.File, error) {
	return nil, errors.ErrUnsupported
}

// Dial refuses with errors.ErrUnsupported, since this platform has no openat2.
func Dial(root, rel string) (*net.UnixConn, error) {
	return nil, errors.ErrUnsupported
}
