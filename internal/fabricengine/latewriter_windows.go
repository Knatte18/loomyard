//go:build windows

// latewriter_windows.go classifies the removal failures a late writer causes on a task worktree directory on Windows.

package fabricengine

import (
	"errors"

	"golang.org/x/sys/windows"
)

// isLateWriterError reports whether err is one of two failures:
// a directory that gained an entry while being deleted, or a file still held open.
func isLateWriterError(err error) bool {
	// Go opens Windows files without FILE_SHARE_DELETE, so an open file cannot be deleted until its writer closes it.
	return errors.Is(err, windows.ERROR_DIR_NOT_EMPTY) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
