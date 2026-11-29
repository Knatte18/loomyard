// batchfail_helper_test.go holds the failed-batch fixture and the verify-fix prompt path.
// The tier0 and tier1 tests of this package share both.

package websterengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// testFixPromptPath is the verify-fix prompt path the gate tests hand the gate.
const testFixPromptPath = "/prompts/verify-fix.md"

// unreachableGit is a Git whose every method panics, so a test holding it fails as soon as it asks git anything.
type unreachableGit struct{ Git }

// failBatchFixture returns a failed-batch input over a temporary reports directory, and the live report path in it.
// withReport writes the live report.
// The pane cwd lies outside the worktree root, both temporary directories,
// so a relative suspect path records no blob and failBatch asks git nothing;
// a test that records blobs sets both to a scratch repository and Git to nil, the real git.
func failBatchFixture(t *testing.T, withReport bool) (failBatchInput, string) {
	t.Helper()
	dir := t.TempDir()
	live := filepath.Join(dir, ReportFileName(3, "alpha"))
	if withReport {
		if err := os.WriteFile(live, []byte("status: OK\nhead_sha: abc\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := &State{CurrentBatch: 3}
	return failBatchInput{
		State:        st,
		Batch:        &BatchState{},
		Number:       3,
		Slug:         "alpha",
		ReportsDir:   dir,
		PaneCwd:      dir,
		WorktreeRoot: t.TempDir(),
		Git:          unreachableGit{},
		HeadSHA:      "abc",
		Reasons:      []string{"correctness finding"},
		Now:          func() time.Time { return time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC) },
	}, live
}
