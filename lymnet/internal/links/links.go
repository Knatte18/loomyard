// Package links is the module's owner of filesystem links.
// It makes symbolic links only and has no junction form, since only the module's Linux farm side links directories.
// On Windows, where a symbolic link needs a privilege, a refused link returns the platform's own error.
package links

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Create makes a symbolic link at link naming target, and makes the missing parent directories of link.
// It refuses a link path that already holds anything, which stays as it is.
func Create(link, target string) error {
	switch _, err := os.Lstat(link); {
	case err == nil:
		return fmt.Errorf("links: %s already exists; remove what is there first", link)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("links: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return fmt.Errorf("links: %w", err)
	}
	return os.Symlink(target, link)
}

// Copy makes link a symbolic link holding the same text as the link at source, without reading what that text names.
// A relative or dangling text is so kept as it is.
// It makes the missing parent directories of link and refuses a link path that already holds anything.
func Copy(source, link string) error {
	target, err := os.Readlink(source)
	if err != nil {
		return err
	}
	return Create(link, target)
}
