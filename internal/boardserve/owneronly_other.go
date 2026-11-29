//go:build !windows

// owneronly_other.go holds the non-Windows half of the owner-only hardening of the server's files.
// On these platforms the filesystem honors the mode bits, so chmod alone restricts a file to its owner.

package boardserve

import (
	"fmt"
	"os"
)

// hardenFile sets mode 0600 on path, so only its owner reads or writes it.
func hardenFile(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	return nil
}
