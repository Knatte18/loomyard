//go:build !linux

// openbeneath_other.go refuses the symlink-free opens on a platform that cannot run an area.

package areaengine

import (
	"errors"
	"net"
	"os"
)

// OpenBeneath refuses with errors.ErrUnsupported, since no area runs on this platform.
func OpenBeneath(root, rel string, flags int, mode uint32) (*os.File, error) {
	return nil, errors.ErrUnsupported
}

// DialBeneath refuses with errors.ErrUnsupported, since no area runs on this platform.
func DialBeneath(root, rel string) (*net.UnixConn, error) {
	return nil, errors.ErrUnsupported
}

// ChdirBeneath refuses with errors.ErrUnsupported, since no area runs on this platform.
func ChdirBeneath(root, rel string) error {
	return errors.ErrUnsupported
}
