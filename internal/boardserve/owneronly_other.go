//go:build !windows

// owneronly_other.go hardens a state file on the platforms whose file system honors os.Chmod's mode bits.
// It is the non-Windows half of hardenFile, where the 0600 mode alone restricts the file to its owner.

package boardserve

import (
	"fmt"
	"os"
)

// hardenFile sets mode 0600 on path, restricting it to its owner.
func hardenFile(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	return nil
}
