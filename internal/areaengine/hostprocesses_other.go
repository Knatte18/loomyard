//go:build !linux

// hostprocesses_other.go refuses to find lock holders and tmux servers on a platform that cannot run an area.

package areaengine

import "errors"

// LockHolder refuses with errors.ErrUnsupported, since no area runs on this platform.
func (p Proc) LockHolder(dev, ino uint64) (int, bool, error) {
	return 0, false, errors.ErrUnsupported
}

// HostTmuxServer refuses with errors.ErrUnsupported, since no area runs on this platform.
func HostTmuxServer(socketPath string) (int, bool, error) {
	return 0, false, errors.ErrUnsupported
}
