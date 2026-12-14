//go:build !linux

// below_other.go refuses the no-follow file operations on a platform that has none built.

package fsx

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// errBelowUnsupported is the refusal of every no-follow operation off Linux.
var errBelowUnsupported = errors.New("fsx: access that follows no symlink is built for Linux only")

// OpenBelow refuses: opening without following a symlink is built for Linux only.
func OpenBelow(dir, rel string, flag int, perm fs.FileMode) (*os.File, error) {
	return nil, errBelowUnsupported
}

// OpenDirBelow refuses: opening without following a symlink is built for Linux only.
func OpenDirBelow(dir, rel string) (*os.File, error) {
	return nil, errBelowUnsupported
}

// RenameBelow refuses: renaming without following a symlink is built for Linux only.
func RenameBelow(dir, from, to string) error {
	return errBelowUnsupported
}

// RemoveBelow refuses: removing without following a symlink is built for Linux only.
func RemoveBelow(dir, name string) error {
	return errBelowUnsupported
}

// SetModTime refuses: setting an open file's times is built for Linux only.
func SetModTime(f *os.File, modTime time.Time) error {
	return errBelowUnsupported
}
