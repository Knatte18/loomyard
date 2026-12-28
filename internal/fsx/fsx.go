// fsx.go implements the path guard and the atomic file write of the fsx package.

package fsx

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// TempPrefix opens the name of the temporary file an atomic write makes beside its target.
// A process killed during the write leaves that file behind.
const TempPrefix = ".tmp-"

// PathError represents an invalid or unsafe path.
type PathError string

// Error returns the message as the error's text.
func (e PathError) Error() string {
	return string(e)
}

// PathGuard validates a relative path, rejecting empty, absolute, and parent-directory-reference paths.
func PathGuard(relPath string) error {
	if relPath == "" {
		return PathError("empty path")
	}

	if filepath.IsAbs(relPath) || (len(relPath) > 0 && relPath[0] == '/') {
		return PathError("absolute path not allowed")
	}

	if len(relPath) > 1 && relPath[1] == ':' {
		return PathError("absolute path not allowed")
	}

	parts := strings.FieldsFunc(relPath, func(r rune) bool {
		return r == '\\' || r == '/'
	})
	for _, c := range parts {
		if c == ".." {
			return PathError("parent directory reference not allowed")
		}
	}

	return nil
}

// AtomicWriteBytes writes data to an absolute file path atomically, creating the file's directory when it is missing.
// Only the user may read or write the file.
// Concurrent readers never see a partial write.
func AtomicWriteBytes(absPath string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	return AtomicWriteInExistingDir(absPath, data, 0o600)
}

// AtomicWriteInExistingDir writes data to an absolute file path atomically and gives the file exactly mode.
// The file's directory must exist: it is never created, so a write never brings a removed directory back.
// Concurrent readers never see a partial write.
func AtomicWriteInExistingDir(absPath string, data []byte, mode os.FileMode) error {
	tmpFile, err := os.CreateTemp(filepath.Dir(absPath), TempPrefix)
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.Write(data); err != nil {
		tmpFile.Close()
		return fmt.Errorf("write: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return fmt.Errorf("chmod: %w", err)
	}

	if err := os.Rename(tmpPath, absPath); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// AtomicWrite writes content to dir/relPath atomically.
func AtomicWrite(dir, relPath, content string) error {
	if err := PathGuard(relPath); err != nil {
		return err
	}

	return AtomicWriteBytes(filepath.Join(dir, relPath), []byte(content))
}
