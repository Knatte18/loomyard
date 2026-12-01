// commitweftpaths_test.go tests the git-free early returns of CommitRecordsPaths.
// Every test here builds its inputs by hand and spawns no git, per the Test Tier Purity Invariant.

package fabricengine

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommitRecordsPaths_SkipGit asserts CommitRecordsPaths returns ("", false, nil) for SyncOptions{SkipGit: true}.
// With a path that does not exist, it takes no lock and creates no directory; the recorder's snapshot stays empty.
//
//testtiming:keep CommitRecordsPaths taking no lock and creating no directory under SkipGit against a nonexistent path, leaving the recorder empty; coverage of its blocks by other tests does not show an assertion of this
func TestCommitRecordsPaths_SkipGit(t *testing.T) {
	tiergate.Require(t, 0)
	weftPath := filepath.Join(t.TempDir(), "does-not-exist")
	rec := NewMutations("")

	sha, committed, err := CommitRecordsPaths(rec, weftPath, ".", []string{"_lym/fabric/origin.json"}, "msg", SyncOptions{SkipGit: true})
	if err != nil {
		t.Fatalf("CommitRecordsPaths() error = %v; want nil", err)
	}
	if sha != "" || committed {
		t.Errorf("CommitRecordsPaths() = (%q, %v); want (\"\", false)", sha, committed)
	}
	if got := rec.Snapshot().Len(); got != 0 {
		t.Errorf("recorder snapshot has %d entries; want 0 — the SkipGit early return must claim no commit", got)
	}
}

// TestCommitRecordsPaths_EmptyPaths asserts CommitRecordsPaths returns ("", false, nil) for an empty relPaths slice.
// With a path that does not exist, it takes no lock and creates no directory; the recorder's snapshot stays empty.
func TestCommitRecordsPaths_EmptyPaths(t *testing.T) {
	tiergate.Require(t, 0)
	weftPath := filepath.Join(t.TempDir(), "does-not-exist")
	rec := NewMutations("")

	sha, committed, err := CommitRecordsPaths(rec, weftPath, ".", nil, "msg", SyncOptions{})
	if err != nil {
		t.Fatalf("CommitRecordsPaths() error = %v; want nil", err)
	}
	if sha != "" || committed {
		t.Errorf("CommitRecordsPaths() = (%q, %v); want (\"\", false)", sha, committed)
	}
	if got := rec.Snapshot().Len(); got != 0 {
		t.Errorf("recorder snapshot has %d entries; want 0 — the empty-relPaths early return must claim no commit", got)
	}
}
