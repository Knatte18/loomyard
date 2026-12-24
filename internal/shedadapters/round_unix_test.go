//go:build !windows

// round_unix_test.go holds the round-path tests that rest on directory mode bits, which Windows does not enforce.

package shedadapters

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestResolveRound_NonNotExistStatErrorIsReturned(t *testing.T) {
	tiergate.Require(t, 0)
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses directory permission checks")
	}

	parent := t.TempDir()
	dir := filepath.Join(parent, "run")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("Mkdir(%q) = %v; want nil", dir, err)
	}
	writeRoundFileWith(t, filepath.Join(dir, reportName(1)), "report")

	// A stat inside a directory without its search (execute) bit fails with a permission error.
	permkit.Chmod(t, dir, 0o000)

	// A stat error other than fs.ErrNotExist, read as absence, would truncate the scan
	// or re-seed an already-judged segment.
	got, err := ResolveRound(dir, reportName)
	if err == nil {
		t.Fatalf("ResolveRound(%q, ...) = %d, nil; want a non-nil error from the permission-denied stat", dir, got)
	}
}
