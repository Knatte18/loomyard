// Package fslink provides a unified cross-platform link primitive.
// It abstracts the differences between Windows junctions and POSIX symlinks.
// On Windows, links are junctions (mount-point reparse points), and creating a junction needs no special privileges.
// On non-Windows platforms, links are symlinks.
//
// `CreateDirLink` creates a directory link pointing to a target.
// `CreateFileLink` creates a symlink to a target file, off Windows only:
// on Windows a file symlink needs elevated privileges, and a junction links only a directory.
// Both create the link's missing parent directories.
// `Remove` removes a link, and returns nil if the link does not exist.
// `IsLink` reports whether a path is a link.
// `PointsTo` returns the absolute target of a link, with the whole chain resolved and no \??\ prefix.
//
// The tests run on Linux, so only the symlink path is executed.
// The Windows junction path is reasoned about rather than run.
package fslink

import (
	"fmt"
	"os"
	"path/filepath"
)

// Remove idempotently deletes a link, returning nil if absent.
// It removes only the link entry, never the target.
func Remove(link string) error {
	err := os.Remove(link)
	if err == nil {
		return nil
	}
	if os.IsNotExist(err) {
		return nil
	}
	return fmt.Errorf("remove link %s: %w", link, err)
}

// prepareLink enforces refuse-to-clobber and parent-mkdir guards.
func prepareLink(link string) error {
	if _, err := os.Lstat(link); err == nil {
		return fmt.Errorf("link already exists — remove it first: %s", link)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("lstat %s: %w", link, err)
	}

	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return fmt.Errorf("mkdir parent of %s: %w", link, err)
	}

	return nil
}
