// recordsfamily_helpers_test.go holds the git and file helpers the records-family tests share.
// They plant status files, review files and foreign git state in a pair's records sibling.
// They also read back what a seam left there or on origin.
// They also plant board entries and a run's status file on a hub pair, and read the status file back.

package loomcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// upsertBoardEntry writes a released task entry for slug on loc's hub board.
// A non-nil record is stored as the entry's decision record, which flags it discussed.
func upsertBoardEntry(t *testing.T, loc *lymcwd.Location, slug string, record []byte) {
	t.Helper()
	boardDir := fabriclayout.BoardDir(loc.HubPath)
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: boardDir}, "board")
	if err != nil {
		t.Fatalf("load the board config: %v", err)
	}
	cfg.Path = boardDir
	board := boardengine.New(cfg)
	if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("UpsertTask(%s): %v", slug, err)
	}
	if err := board.SetStatus(slug, nil); err != nil {
		t.Fatalf("SetStatus(%s, nil): %v", slug, err)
	}
	if record == nil {
		return
	}
	if err := board.StoreDecisionRecord(slug, record); err != nil {
		t.Fatalf("StoreDecisionRecord(%s): %v", slug, err)
	}
}

// writeRunStatus writes status as loc's self-run status file.
func writeRunStatus(t *testing.T, loc *lymcwd.Location, status shedengine.Status) {
	t.Helper()
	lockPath := shedrun.StatusLock(loc, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("create the status lock directory: %v", err)
	}
	if err := state.WriteJSON(shedrun.StatusFile(loc, shedrun.SelfRunID), lockPath, status); err != nil {
		t.Fatalf("write the run status: %v", err)
	}
}

// readRunStatus reads loc's self-run status file, failing the test when it is absent.
func readRunStatus(t *testing.T, loc *lymcwd.Location) shedengine.Status {
	t.Helper()
	status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID))
	if err != nil || !found {
		t.Fatalf("read the run status: found=%v err=%v", found, err)
	}
	return status
}

// writeStatusFile writes content at loom's own status path for location, creating the directory the first call needs.
// It goes through shedrun's own accessor rather than a hand-built join,
// so the test commits exactly the path the seam's own pathspec names.
func writeStatusFile(t *testing.T, location *lymcwd.Location, content string) {
	t.Helper()
	path := shedrun.StatusFile(location, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) error = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) error = %v; want nil", path, err)
	}
}

// startForeignMergeInRecords leaves a live MERGE_HEAD in the records sibling by running plain git there.
// This is the operator behaviour the Fabric Git Invariant's carve-out permits.
// No fabric verb puts merge state in the records, so this is the only way it gets there.
func startForeignMergeInRecords(t *testing.T, recordsSibling string) {
	t.Helper()
	current := gitkit.CurrentBranch(t, recordsSibling)
	gitkit.Git(t, recordsSibling, "checkout", "-q", "-b", "foreign-side")
	if err := os.WriteFile(filepath.Join(recordsSibling, "foreign.txt"), []byte("foreign\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(foreign.txt) error = %v; want nil", err)
	}
	gitkit.Git(t, recordsSibling, "add", "foreign.txt")
	gitkit.Git(t, recordsSibling, "commit", "-q", "-m", "foreign side commit")
	gitkit.Git(t, recordsSibling, "checkout", "-q", current)
	gitkit.Git(t, recordsSibling, "merge", "--no-commit", "--no-ff", "foreign-side")

	if !mergeHeadPresent(t, recordsSibling) {
		t.Fatal("no MERGE_HEAD in the records sibling after a plain-git merge --no-commit; the fixture proves nothing without one")
	}
}

// startStoppedCherryPickInRecords leaves a cherry-pick in progress in the records sibling, with a clean index.
// It picks an empty commit, which git stops on with CHERRY_PICK_HEAD set, as a fabric replay mid-pick leaves it.
func startStoppedCherryPickInRecords(t *testing.T, recordsSibling string) {
	t.Helper()
	current := gitkit.CurrentBranch(t, recordsSibling)
	gitkit.Git(t, recordsSibling, "checkout", "-q", "-b", "replayed-side")
	gitkit.Git(t, recordsSibling, "commit", "-q", "--allow-empty", "-m", "replayed side commit")
	gitkit.Git(t, recordsSibling, "checkout", "-q", current)
	runGitAllowingFailure(t, recordsSibling, "cherry-pick", "replayed-side")

	path := gitkit.Git(t, recordsSibling, "rev-parse", "--git-path", "CHERRY_PICK_HEAD")
	if !filepath.IsAbs(path) {
		path = filepath.Join(recordsSibling, path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("no CHERRY_PICK_HEAD in the records sibling after picking an empty commit: %v", err)
	}
}

// runGitAllowingFailure runs git in dir and ignores its exit status, for a command that stops on a conflict.
func runGitAllowingFailure(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	_, _ = cmd.CombinedOutput()
}

// mergeHeadPresent reports whether the repo at dir currently has a live MERGE_HEAD.
func mergeHeadPresent(t *testing.T, dir string) bool {
	t.Helper()
	path := gitkit.Git(t, dir, "rev-parse", "--git-path", "MERGE_HEAD")
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	_, err := os.Stat(path)
	return err == nil
}

// remoteBranchTip returns the SHA origin holds for the branch checked out in repo.
func remoteBranchTip(t *testing.T, repo string) string {
	t.Helper()
	fields := strings.Fields(gitkit.Git(t, repo, "ls-remote", "origin", "refs/heads/"+gitkit.CurrentBranch(t, repo)))
	if len(fields) == 0 {
		t.Fatalf("origin of %s holds no branch %s", repo, gitkit.CurrentBranch(t, repo))
	}
	return fields[0]
}

// writeReviewsDirFile writes content at rel under the reviews directory, creating its directories.
func writeReviewsDirFile(t *testing.T, location *lymcwd.Location, rel, content string) {
	t.Helper()
	path := filepath.Join(loomengine.LoomReviewsDir(location), rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) error = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) error = %v; want nil", path, err)
	}
}

// writeRecordFile writes content at path, creating its directory.
func writeRecordFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
