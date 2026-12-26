package shedworktree_test

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedworktree"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestArbiterSeam_ReadsChangesAndSnapshot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hash := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return hex.EncodeToString(sum[:])
	}
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	worktree := hub.PrimeWorktree()
	gitkit.CommitFile(t, worktree, "kept.go", "kept", "add kept")
	gitkit.CommitFile(t, worktree, "edited.go", "before", "add edited")
	gitkit.CommitFile(t, worktree, "removed.go", "removed", "add removed")

	seam := shedworktree.ArbiterSeam(hub.Location)
	got, err := seam.Changes()
	if err != nil || len(got) != 0 {
		t.Fatalf("Changes() over a clean worktree = %v, %v; want none, nil", got, err)
	}

	if err := os.WriteFile(filepath.Join(worktree, "edited.go"), []byte("after"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(worktree, "removed.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(worktree, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "sub", "new.go"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"edited.go":  hash("after"),
		"removed.go": "deleted",
		"sub/new.go": hash("new"),
	}
	got, err = seam.Changes()
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("Changes() = %v, %v; want %v, nil", got, err, want)
	}

	branch := gitkit.CurrentBranch(t, worktree)
	wantSnapshot := sheddriver.WorktreeSnapshot{
		Head:   gitkit.RevParse(t, worktree, "HEAD"),
		Branch: branch,
		Dirty: map[string]string{
			filepath.Join(worktree, "edited.go"):  hash("after"),
			filepath.Join(worktree, "removed.go"): "deleted",
		},
	}
	if snapshot, err := seam.Snapshot(); err != nil || !snapshot.Equal(wantSnapshot) {
		t.Errorf("Snapshot() on a branch = %+v, %v; want %+v, nil", snapshot, err, wantSnapshot)
	}

	gitkit.Git(t, worktree, "checkout", "-q", "--detach")
	if snapshot, err := seam.Snapshot(); err == nil {
		t.Errorf("Snapshot() on a detached HEAD with no detach marker = %+v, nil; want an error", snapshot)
	}
	if err := fabricengine.WriteDetachMarker(hub.Location, branch); err != nil {
		t.Fatal(err)
	}
	wantSnapshot.Branch = ""
	if snapshot, err := seam.Snapshot(); err != nil || !snapshot.Equal(wantSnapshot) {
		t.Errorf("Snapshot() on a marked detached HEAD = %+v, %v; want %+v, nil", snapshot, err, wantSnapshot)
	}
}
