//go:build !linux

// beneath_other.go refuses the link-free file operations on a platform that cannot run an area.

package areacli

import "errors"

// lockHolderBeneath refuses with errors.ErrUnsupported, since no area runs on this platform.
func lockHolderBeneath(root, rel string) (int, bool, error) {
	return 0, false, errors.ErrUnsupported
}

// mkdirBeneath refuses with errors.ErrUnsupported, since no area runs on this platform.
func mkdirBeneath(root, rel string) error {
	return errors.ErrUnsupported
}

// mkdirPrivateBeneath refuses with errors.ErrUnsupported, since no area runs on this platform.
func mkdirPrivateBeneath(root, rel string) error {
	return errors.ErrUnsupported
}

// replaceBeneath refuses with errors.ErrUnsupported, since no area runs on this platform.
func replaceBeneath(root, rel string, data []byte, mode uint32) error {
	return errors.ErrUnsupported
}

// removeSockets refuses with errors.ErrUnsupported, since no area runs on this platform.
func removeSockets(dir string) error {
	return errors.ErrUnsupported
}
