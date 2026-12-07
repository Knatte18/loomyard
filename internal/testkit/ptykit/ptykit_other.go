//go:build !linux

// ptykit_other.go keeps a caller compiling where no pseudo-terminal opens.

package ptykit

import (
	"os"
	"testing"
)

// Open fails the test, since a pseudo-terminal opens only on Linux.
// A caller reaches it only behind a check that the platform is Linux.
func Open(t *testing.T) (master, terminal *os.File) {
	t.Helper()
	t.Fatal("a pseudo-terminal opens only on Linux")
	return nil, nil
}
