// gitrepo_test.go covers the read and commit primitives of Repo against real git repositories built under t.TempDir().
// The primitives are the commit verbs, the changed, added and new path reads, SHAExists and CurrentBranch.

package gitrepo_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommitAndReadPrimitives drives the commit and read primitives through one repository.
// It also covers the mid-merge refusal.
// The steps run serially in one order and share the repository's state.
// Each step starts from a clean tree on main with a.txt and b.txt tracked.
// Where a comment names the dirt an earlier step leaves, the next step starts from that dirt instead.
// The mid-merge step runs last, because it leaves a merge pending.
// The top-level test calls t.Parallel; no step does.
func TestCommitAndReadPrimitives(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	writeFile(t, dir, "a.txt", "initial")
	writeFile(t, dir, "b.txt", "initial")
	commitAll(t, dir, "init")

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"StageAndCommit with unchanged files reports nothing to commit", func(t *testing.T) {
			sha, committed, err := repo.StageAndCommit("no-op", []string{"a.txt"})
			if err != nil {
				t.Fatalf("StageAndCommit() error = %v; want nil", err)
			}
			if committed || sha != "" {
				t.Errorf("StageAndCommit() = (%q, %v); want (\"\", false) (nothing-to-commit signal)", sha, committed)
			}
		}},
		// Leaves wip.txt staged for the next step:
		// an index entry staged outside the call is a human's half-staged WIP in the shared worktree.
		{"StageAndCommit with an empty list never commits a pre-staged entry", func(t *testing.T) {
			writeFile(t, dir, "wip.txt", "half-staged WIP")
			gitkit.MustRun(t, dir, "git", "add", "wip.txt")
			headBefore := requireCurrentSHA(t, repo)

			for _, files := range [][]string{nil, {}} {
				sha, committed, err := repo.StageAndCommit("must not happen", files)
				if err != nil {
					t.Fatalf("StageAndCommit(%v) error = %v; want nil", files, err)
				}
				if committed || sha != "" {
					t.Errorf("StageAndCommit(%v) = (%q, %v); want (\"\", false)", files, sha, committed)
				}
			}

			if headAfter := requireCurrentSHA(t, repo); headAfter != headBefore {
				t.Errorf("HEAD after empty-list StageAndCommit = %q; want unchanged %q", headAfter, headBefore)
			}
		}},
		// Relies on wip.txt staged by the previous step; leaves wip.txt, b.txt and c.txt dirty for the StageAllAndCommit step.
		{"StageAndCommit commits only the listed files", func(t *testing.T) {
			base := requireCurrentSHA(t, repo)
			writeFile(t, dir, "a.txt", "changed")
			writeFile(t, dir, "b.txt", "also changed")
			writeFile(t, dir, "c.txt", "untracked")

			sha, committed, err := repo.StageAndCommit("commit a only", []string{"a.txt"})
			if err != nil {
				t.Fatalf("StageAndCommit() error = %v; want nil", err)
			}
			if !committed || sha == "" {
				t.Fatalf("StageAndCommit() = (%q, %v); want a real commit of a.txt", sha, committed)
			}
			if got := requireCurrentSHA(t, repo); got != sha {
				t.Errorf("CurrentSHA() = %q; want %q (StageAndCommit's returned sha)", got, sha)
			}

			// The new commit holds a.txt only: never the modified b.txt, the untracked c.txt or the pre-staged wip.txt.
			if got := headFilesOf(t, dir); got != "a.txt" {
				t.Errorf("git show --name-only HEAD = %q; want only a.txt", got)
			}
			changed, err := repo.ChangedFilesSince(base)
			if err != nil {
				t.Fatalf("ChangedFilesSince() error = %v", err)
			}
			requireSameFiles(t, "ChangedFilesSince()", changed, "a.txt")

			status := statusOf(t, dir)
			for _, dirty := range []string{"b.txt", "c.txt", "wip.txt"} {
				if !strings.Contains(status, dirty) {
					t.Errorf("git status --porcelain = %q; want it to still list %s as dirty", status, dirty)
				}
			}
		}},
		// Relies on the dirt the previous step left; a.txt is modified again so the sweep also covers a tracked modification.
		// Leaves a clean tree.
		{"StageAllAndCommit commits every dirty file, including what an explicit list left", func(t *testing.T) {
			writeFile(t, dir, "a.txt", "changed again")

			sha, committed, err := repo.StageAllAndCommit("stage everything")
			if err != nil {
				t.Fatalf("StageAllAndCommit() error = %v; want nil", err)
			}
			if !committed || sha == "" {
				t.Fatalf("StageAllAndCommit() = (%q, %v); want a real commit", sha, committed)
			}
			if got := requireCurrentSHA(t, repo); got != sha {
				t.Errorf("CurrentSHA() = %q; want %q (StageAllAndCommit's returned sha)", got, sha)
			}
			if status := statusOf(t, dir); status != "" {
				t.Errorf("git status --porcelain = %q; want empty (working tree clean)", status)
			}
			shown := headFilesOf(t, dir)
			for _, captured := range []string{"a.txt", "b.txt", "c.txt", "wip.txt"} {
				if !strings.Contains(shown, captured) {
					t.Errorf("git show --name-only HEAD = %q; want %s captured by StageAllAndCommit", shown, captured)
				}
			}
		}},
		{"StageAllAndCommit with a clean tree reports nothing to commit", func(t *testing.T) {
			headBefore := requireCurrentSHA(t, repo)

			sha, committed, err := repo.StageAllAndCommit("must not happen")
			if err != nil {
				t.Fatalf("StageAllAndCommit() error = %v; want nil", err)
			}
			if committed || sha != "" {
				t.Errorf("StageAllAndCommit() = (%q, %v); want (\"\", false)", sha, committed)
			}
			if headAfter := requireCurrentSHA(t, repo); headAfter != headBefore {
				t.Errorf("HEAD after clean-tree StageAllAndCommit = %q; want unchanged %q", headAfter, headBefore)
			}
		}},
		{"StageAllAndCommit commits a staged submodule bump", func(t *testing.T) {
			if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
				t.Fatalf("mkdir sub: %v", err)
			}
			head := requireCurrentSHA(t, repo)
			gitkit.MustRun(t, dir, "git", "update-index", "--add", "--cacheinfo", "160000,"+head+",sub")

			sha, committed, err := repo.StageAllAndCommit("bump sub")
			if err != nil {
				t.Fatalf("StageAllAndCommit() error = %v; want nil", err)
			}
			if !committed || sha == "" {
				t.Errorf("StageAllAndCommit() = (%q, %v); want a real commit of the submodule bump", sha, committed)
			}
		}},
		// Leaves a clean tree.
		{"AddedFilesInCommits lists the paths each commit in the range adds, even one a later commit deletes", func(t *testing.T) {
			base := requireCurrentSHA(t, repo)
			writeFile(t, dir, "a.txt", "modified for the added-files step")
			writeFile(t, dir, "added.txt", "new")
			commitAll(t, dir, "add one file, modify another")
			head := requireCurrentSHA(t, repo)

			got, err := repo.AddedFilesInCommits(base, head)
			if err != nil {
				t.Fatalf("AddedFilesInCommits() error = %v; want nil", err)
			}
			if want := []string{"added.txt"}; !slices.Equal(got, want) {
				t.Errorf("AddedFilesInCommits(base, head) = %v; want %v", got, want)
			}
			reversed, err := repo.AddedFilesInCommits(head, base)
			if err != nil {
				t.Fatalf("AddedFilesInCommits(head, base) error = %v; want nil", err)
			}
			if len(reversed) != 0 {
				t.Errorf("AddedFilesInCommits(head, base) = %v; want empty (base is an ancestor of head, so no commit is in head's range)", reversed)
			}

			writeFile(t, dir, "transient.txt", "added, then deleted")
			commitAll(t, dir, "add transient.txt")
			gitkit.MustRun(t, dir, "git", "rm", "-q", "transient.txt")
			gitkit.MustRun(t, dir, "git", "commit", "-m", "delete transient.txt")
			tip := requireCurrentSHA(t, repo)

			spanning, err := repo.AddedFilesInCommits(head, tip)
			if err != nil {
				t.Fatalf("AddedFilesInCommits(head, tip) error = %v; want nil", err)
			}
			if want := []string{"transient.txt"}; !slices.Equal(spanning, want) {
				t.Errorf("AddedFilesInCommits(head, tip) = %v; want %v (the net tree delta is empty, the history is not)", spanning, want)
			}
		}},
		// Leaves a clean tree: the step unstages, removes and restores what it made.
		{"NewPathsIn lists the untracked and staged-added paths a commit of the pathspec would add", func(t *testing.T) {
			infoDir := filepath.Join(dir, ".git", "info")
			if err := os.MkdirAll(infoDir, 0o755); err != nil {
				t.Fatalf("create %s: %v", infoDir, err)
			}
			writeFile(t, infoDir, "exclude", "ignored.txt\n")
			writeFile(t, dir, "a.txt", "tracked edit")
			writeFile(t, dir, "fresh.txt", "untracked")
			writeFile(t, dir, "ignored.txt", "ignored")
			writeFile(t, dir, "staged.txt", "staged")
			gitkit.MustRun(t, dir, "git", "add", "staged.txt")

			got, err := repo.NewPathsIn([]string{"."})
			if err != nil {
				t.Fatalf("NewPathsIn(.) error = %v; want nil", err)
			}
			if want := []string{"fresh.txt", "staged.txt"}; !slices.Equal(got, want) {
				t.Errorf("NewPathsIn(.) = %v; want %v (never the tracked edit or the ignored file)", got, want)
			}
			scoped, err := repo.NewPathsIn([]string{"fresh.txt", "absent.txt"})
			if err != nil {
				t.Fatalf("NewPathsIn(fresh.txt, absent.txt) error = %v; want nil", err)
			}
			if want := []string{"fresh.txt"}; !slices.Equal(scoped, want) {
				t.Errorf("NewPathsIn(fresh.txt, absent.txt) = %v; want %v", scoped, want)
			}
			none, err := repo.NewPathsIn(nil)
			if err != nil {
				t.Fatalf("NewPathsIn(nil) error = %v; want nil", err)
			}
			if len(none) != 0 {
				t.Errorf("NewPathsIn(nil) = %v; want none (an empty pathspec must not list the whole checkout)", none)
			}

			gitkit.MustRun(t, dir, "git", "rm", "--cached", "-q", "staged.txt")
			gitkit.MustRun(t, dir, "git", "checkout", "--", "a.txt")
			for _, name := range []string{"fresh.txt", "ignored.txt", "staged.txt"} {
				if err := os.Remove(filepath.Join(dir, name)); err != nil {
					t.Fatalf("remove %s: %v", name, err)
				}
			}
		}},
		// While a merge is in progress (MERGE_HEAD present), git refuses a pathspec-scoped StageAndCommit of an unrelated file.
		// Git's message is "cannot do a partial commit during a merge".
		// The refusal keeps the human's half-done merge from being silently finalized under the automated message.
		// The merge is clean and resolved, because an unresolved conflict would block any commit and mask the distinction.
		// It guards the pathspec scoping: `commit -- <files>` refuses a partial commit mid-merge.
		// An unscoped `git commit` would complete the merge, so the merge must still be pending afterward.
		// Runs last: it leaves the merge pending.
		{"StageAndCommit mid-merge refuses a partial commit", func(t *testing.T) {
			// A feature branch adds feat.txt while main edits a different file, so the merge does not conflict.
			// The merge then leaves a clean, fully-resolved index.
			gitkit.MustRun(t, dir, "git", "checkout", "-b", "feature")
			writeFile(t, dir, "feat.txt", "feature\n")
			commitAll(t, dir, "feature edit")
			gitkit.MustRun(t, dir, "git", "checkout", "main")
			writeFile(t, dir, "b.txt", "main edit\n")
			commitAll(t, dir, "main edit")

			// `--no-commit` stops after merging into the index and worktree, so `MERGE_HEAD` is set with a clean index:
			// the mid-merge state a commit could finalize.
			gitkit.MustRun(t, dir, "git", "merge", "--no-commit", "feature")
			if !mergeHeadPresent(t, dir) {
				t.Fatal("MERGE_HEAD not present after --no-commit merge; test needs a mid-merge state")
			}

			writeFile(t, dir, "other.txt", "written by caller\n")
			sha, committed, err := repo.StageAndCommit("automated commit during merge", []string{"other.txt"})
			if err == nil {
				t.Fatal("StageAndCommit() mid-merge error = nil; want git's partial-commit refusal")
			}
			if committed || sha != "" {
				t.Errorf("StageAndCommit() mid-merge = (%q, %v); want (\"\", false) -- no commit", sha, committed)
			}
			if !mergeHeadPresent(t, dir) {
				t.Error("MERGE_HEAD absent after refused StageAndCommit; the merge must not have been completed")
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}
