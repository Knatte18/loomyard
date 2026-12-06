//go:build !(linux && (amd64 || arm64))

// restrict_other.go refuses the area's restriction on a platform that cannot run an area.

package areaengine

import "errors"

// LandlockABI answers errors.ErrUnsupported, since no area runs on this platform.
func LandlockABI() (int, error) {
	return 0, errors.ErrUnsupported
}

// Restrict refuses with errors.ErrUnsupported, since no area runs on this platform.
func Restrict(rules []Rule) error {
	return errors.ErrUnsupported
}

// Narrow refuses with errors.ErrUnsupported, since no area runs on this platform.
func Narrow(rules []Rule) error {
	return errors.ErrUnsupported
}
