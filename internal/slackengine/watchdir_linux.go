//go:build linux

// watchdir_linux.go holds open a directory under a hub that agents write, for a file watch that follows no link to it.

package slackengine

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Knatte18/loomyard/internal/areaengine"
)

// holdDirBeneath opens the directory dir, which lies under root, following no symbolic link.
// It answers a path that names the opened directory itself, valid until release is called.
func holdDirBeneath(root, dir string) (path string, release func(), err error) {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return "", nil, fmt.Errorf("slack: name %s under %s: %w", dir, root, err)
	}
	directory, err := areaengine.OpenBeneath(root, rel, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("/proc/self/fd/%d", directory.Fd()), func() { _ = directory.Close() }, nil
}
