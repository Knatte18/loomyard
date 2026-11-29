//go:build !windows

// owneronly_other.go restricts a file to its owner where the filesystem honours mode bits.

package boardserve

import (
	"fmt"
	"os"
)

// hardenFile restricts path to its owner.
func hardenFile(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	return nil
}
