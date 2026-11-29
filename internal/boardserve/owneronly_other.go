//go:build !windows

// owneronly_other.go restricts a file to its owner where the file system honors permission bits.

package boardserve

import (
	"fmt"
	"os"
)

// hardenFile makes the file at path readable and writable by its owner alone.
func hardenFile(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	return nil
}
