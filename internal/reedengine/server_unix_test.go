// server_unix_test.go holds the server checks that rest on directory mode bits, which do not gate traversal on Windows.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/permkit"
)

func testUnreadableParentIsNotTheSentinel(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the permission bit")
	}

	parent := t.TempDir()
	worktreeRoot := filepath.Join(parent, "worktree")
	if err := os.Mkdir(worktreeRoot, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	// An unreadable parent makes the stat fail with EACCES rather than fs.ErrNotExist,
	// and only a path proven gone carries errWorktreeRootGone.
	permkit.Chmod(t, parent, 0o000)

	err := validateToldWorktreeRootLive(Geometry{WorktreeRoot: worktreeRoot})
	if err == nil {
		t.Fatal("validateToldWorktreeRootLive with an unreadable parent = nil; want an error")
	}
	if errors.Is(err, errWorktreeRootGone) {
		t.Errorf("validateToldWorktreeRootLive with an unreadable parent matched errWorktreeRootGone; want a plain non-sentinel refusal")
	}
}
