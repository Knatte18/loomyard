// friction_test.go covers the Tier 2 friction wiring that the runCmd and startCmd call sites own.
// It tests the once-per-task clear-and-create split of ensureFrictionDirAfterSeed for the shared bootstrap.
// It also tests run's own unconditional ensure.
// A halt's note is covered by halt_test.go.
// Every test here is untagged Tier 1.
// It spawns no subprocess and drives no real git operation.
// It builds no real hub fixture and contains no time.Sleep at or above one second.

package loomcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestEnsureFrictionDirAfterSeed asserts the once-per-task clear-and-create split.
func TestEnsureFrictionDirAfterSeed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// seedFrictionDirWithNote returns a friction directory holding one pre-existing note, and the note's path.
	seedFrictionDirWithNote := func(t *testing.T) (string, string) {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "friction")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
		notePath := filepath.Join(dir, "some-note.md")
		if err := os.WriteFile(notePath, []byte("pre-existing note"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", notePath, err)
		}
		return dir, notePath
	}

	// A genuine first seed (nil seedErr) clears a pre-populated friction directory before recreating it empty.
	t.Run("a first seed clears the notes then creates the directory", func(t *testing.T) {
		t.Parallel()
		dir, notePath := seedFrictionDirWithNote(t)

		ensureFrictionDirAfterSeed(dir, nil)

		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("Stat(%q) = %v; want the directory to exist after ensure", dir, err)
		}
		if _, err := os.Stat(notePath); !os.IsNotExist(err) {
			t.Errorf("Stat(%q) = %v; want the pre-existing note to have been cleared", notePath, err)
		}
	})

	// An ErrSeedExists re-entry -- the crash-resume guarantee -- leaves existing notes untouched.
	t.Run("an ErrSeedExists re-entry leaves the notes untouched", func(t *testing.T) {
		t.Parallel()
		dir, notePath := seedFrictionDirWithNote(t)

		ensureFrictionDirAfterSeed(dir, loomshed.ErrSeedExists)

		content, err := os.ReadFile(notePath)
		if err != nil {
			t.Fatalf("ReadFile(%q) = %v; want the pre-existing note to survive a resume", notePath, err)
		}
		if string(content) != "pre-existing note" {
			t.Errorf("note content = %q; want it untouched", content)
		}
	})

	// An empty frictionDir is a no-op: Tier 2 is off and neither the clear nor the ensure runs.
	// No panic and no filesystem effect is the whole assertion.
	// An empty dir gives os.RemoveAll and os.MkdirAll nothing to act on, and this call must attempt neither.
	t.Run("an empty directory skips both operations", func(t *testing.T) {
		t.Parallel()
		ensureFrictionDirAfterSeed("", nil)
		ensureFrictionDirAfterSeed("", loomshed.ErrSeedExists)
	})

	// A failed create, where frictionDir's parent is a regular file, leaves the call's outcome unchanged.
	// ensureFrictionDirAfterSeed has no error return.
	// So startCmd proceeds with the seed's outcome whether or not the directory could be created.
	// friction.EnsureDir's contract is to warn and continue.
	t.Run("a failed create does not error", func(t *testing.T) {
		t.Parallel()
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", blocker, err)
		}

		ensureFrictionDirAfterSeed(filepath.Join(blocker, "friction"), nil)
	})

	// The friction.EnsureDir call that run makes at startup creates an absent friction directory.
	// This test mirrors that call directly, since run's RunE is not invocable on its own without a real Shed.
	t.Run("run's ensure creates an absent directory", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "friction")
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("Stat(%q) = %v; want the directory absent before the ensure", dir, err)
		}

		friction.EnsureDir(dir)

		if _, err := os.Stat(dir); err != nil {
			t.Errorf("Stat(%q) = %v; want the directory to exist after EnsureDir", dir, err)
		}
	})
}
