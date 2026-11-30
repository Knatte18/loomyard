//go:build !windows

// owneronly_other.go limits a file to its owner where permission bits do that.

package boardserve

import (
	"fmt"
	"os"
)

// hardenFile makes path readable and writable by its owner alone.
func hardenFile(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	return nil
}
