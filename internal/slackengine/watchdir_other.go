//go:build !linux

// watchdir_other.go refuses the held directory of a hub in a closed area, which runs on Linux alone.

package slackengine

import (
	"errors"
	"fmt"
)

// holdDirBeneath always fails: no directory is opened with no link followed on this system.
func holdDirBeneath(root, dir string) (path string, release func(), err error) {
	return "", nil, fmt.Errorf("slack: hold %s under %s: %w", dir, root, errors.ErrUnsupported)
}
