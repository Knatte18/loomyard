// broadhostmerge_linux_test.go pins the merge steps run on the host for a confined session under the shipped policy:
// they act on the pair's own branch only, and refuse a record or a linked file the session could have planted.

package fabricengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/hostrunkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// plantLink replaces path with a link to a file outside every worktree.
// The returned lift fails the test when that file changed, and puts back what path held.
func plantLink(t *testing.T, path string) (lift func()) {
	t.Helper()
	outside := t.TempDir()
	target, aside := filepath.Join(outside, "target"), filepath.Join(outside, "aside")
	writeFile(t, target, "untouched\n")
	renameErr := os.Rename(path, aside)
	if renameErr != nil && !os.IsNotExist(renameErr) {
		t.Fatal(renameErr)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if data, err := os.ReadFile(target); err != nil || string(data) != "untouched\n" {
			t.Errorf("the target of the link at %s = %q, %v; want it unchanged", path, data, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if renameErr == nil {
			if err := os.Rename(aside, path); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// It sets HOME, XDG_STATE_HOME and PATH, which are process-wide, so neither it nor its subtests run in parallel.
// The subtests run in order on one merge task, each from the branches the one before left.
func TestHostMerge_StepsActOnTheOwnBranchOnly(t *testing.T) {
	tiergate.Require(t, 1)

	h := newBroadHub(t)
	task := addBroadMergeTask(t, h, "beam")
	_, bystander := addBroadPair(t, h, "bystander")
	l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(task))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", task, err)
	}
	// The parent branch is the one the beam was forked from, checked out in the prime.
	code, prime, records := l.WorktreePath(), h.PrimeWorktree(), h.PairRecordsSibling(task)
	own, parent := syncGit(t, code, "branch", "--show-current"), syncGit(t, prime, "branch", "--show-current")
	gitDir := syncGit(t, code, "rev-parse", "--absolute-git-dir")
	recordsBranch := syncGit(t, records, "branch", "--show-current")
	recordsGitDir := syncGit(t, records, "rev-parse", "--absolute-git-dir")
	recordsCommonDir := syncGit(t, records, "rev-parse", "--path-format=absolute", "--git-common-dir")
	recordPath := filepath.Join(recordsGitDir, "fabric-merge.json")

	tenter, _ := installTenterInFreshHome(t)
	lymbin.ApproveTenter(t, tenter, hostrunkit.InstallHostGitPolicy(t, l.HubPath))

	// conflicted is a path a pathspec pattern reads as matching the file beside it.
	const conflicted = "app/[id].txt"
	tip := func(t *testing.T, branch string) string {
		t.Helper()
		sha := refAt(t, code, "refs/heads/"+branch)
		if sha == "" {
			t.Fatalf("branch %s is absent in %s", branch, code)
		}
		return sha
	}
	mergeIn := func(t *testing.T) fabriclayout.MergeResult {
		t.Helper()
		res, err := fabricengine.HostMergeIn(l)
		if err != nil {
			t.Fatalf("HostMergeIn() = %v; want nil", err)
		}
		return res
	}
	// requireMergeCommit checks that the own branch holds a merge of the parent's tip onto before, mapped to records.
	requireMergeCommit := func(t *testing.T, before string) {
		t.Helper()
		got := syncGit(t, code, "log", "-1", "--format=%P %s", "refs/heads/"+own)
		if want := before + " " + tip(t, parent) + " Merge branch '" + parent + "' into " + own; got != want {
			t.Errorf("the own branch's tip = %q; want %q", got, want)
		}
		f, err := fabricengine.Open(l)
		if err != nil {
			t.Fatalf("Open() = %v", err)
		}
		if weft, err := f.WeftSHAForWarpSHA(tip(t, own)); err != nil || weft != syncGit(t, records, "rev-parse", "HEAD") {
			t.Errorf("WeftSHAForWarpSHA(own tip) = %q, %v; want the records head", weft, err)
		}
	}
	diverge := func(t *testing.T, round string) {
		t.Helper()
		commitFile(t, prime, conflicted, "parent "+round+"\n")
		commitFile(t, code, conflicted, "own "+round+"\n")
	}
	resolve := func(t *testing.T) {
		t.Helper()
		writeUntracked(t, code, conflicted, "resolved\n")
		if _, err := fabricengine.HostMergeStage(l, []string{conflicted}); err != nil {
			t.Fatalf("HostMergeStage() = %v; want nil", err)
		}
	}
	rewriteRecord := func(t *testing.T, key, value string) (restore func()) {
		t.Helper()
		before, err := os.ReadFile(recordPath)
		if err != nil {
			t.Fatalf("read the merge record: %v", err)
		}
		record := map[string]any{}
		if err := json.Unmarshal(before, &record); err != nil {
			t.Fatalf("decode the merge record: %v", err)
		}
		record[key] = value
		rewritten, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, recordPath, string(rewritten))
		return func() { writeFile(t, recordPath, string(before)) }
	}
	requireNoCommit := func(t *testing.T, verb, before string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s = nil; want a refusal", verb)
		}
		if got := tip(t, own); got != before {
			t.Errorf("the own branch after the refused %s = %s; want %s", verb, got, before)
		}
	}

	t.Run("AFastForwardTakesTheParentCommitOnlyOriginHolds", func(t *testing.T) {
		commitFile(t, prime, "parent.txt", "parent\n")
		syncGit(t, prime, "push", "-q", "origin", parent)
		pushCommitToOrigin(t, h.CodeBare, parent)
		want := refAt(t, h.CodeBare, "refs/heads/"+parent)

		got := mergeIn(t)

		if got.Committed || tip(t, own) != want {
			t.Errorf("committed = %v, own tip %s; want a fast-forward to origin's parent tip %s", got.Committed, tip(t, own), want)
		}
		requireStands(t, filepath.Join(code, "parent.txt"), true)
		requireStands(t, recordPath, false)
		f, err := fabricengine.Open(l)
		if err != nil {
			t.Fatalf("Open() = %v", err)
		}
		if weft, err := f.WeftSHAForWarpSHA(want); err != nil || weft != syncGit(t, records, "rev-parse", "HEAD") {
			t.Errorf("WeftSHAForWarpSHA(own tip) = %q, %v; want the records head", weft, err)
		}
		syncGit(t, prime, "merge", "-q", "--ff-only", "origin/"+parent)
	})

	t.Run("ALinkedRecordsReflogRefuses", func(t *testing.T) {
		commitFile(t, prime, "second.txt", "second\n")
		before := tip(t, own)
		lift := plantLink(t, filepath.Join(recordsCommonDir, "logs", "refs", "heads", filepath.FromSlash(recordsBranch)))
		defer lift()

		_, err := fabricengine.HostMergeIn(l)

		requireNoCommit(t, "HostMergeIn()", before, err)
	})

	t.Run("ALinkedRecordsIndexRefuses", func(t *testing.T) {
		before := tip(t, own)
		indexPath := filepath.Join(recordsGitDir, "index")
		lift := plantLink(t, indexPath)
		defer lift()

		_, err := fabricengine.HostMergeIn(l)

		requireNoCommit(t, "HostMergeIn()", before, err)
		if err != nil && !strings.Contains(err.Error(), "are links") {
			t.Errorf("HostMergeIn() = %v; want the refusal of the link at %s", err, indexPath)
		}
	})

	t.Run("ACleanMergeConcludesInTheSameRun", func(t *testing.T) {
		before := commitFile(t, code, "own.txt", "own\n")
		indexPath := filepath.Join(recordsGitDir, "fabric-corrindex.json")
		index, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatalf("read the correspondence index: %v", err)
		}
		writeFile(t, indexPath, strings.Replace(string(index), "{", `{"newer_key":"kept",`, 1))

		got := mergeIn(t)

		if !got.Committed {
			t.Error("committed = false; want the conclude commit")
		}
		requireMergeCommit(t, before)
		if data, err := os.ReadFile(indexPath); err != nil || !strings.Contains(string(data), "newer_key") {
			t.Errorf("the correspondence index after the merge = %s, %v; want the key it did not declare kept", data, err)
		}
	})

	t.Run("ALinkedRecordRefuses", func(t *testing.T) {
		commitFile(t, prime, "third.txt", "third\n")
		before := tip(t, own)
		lift := plantLink(t, recordPath)
		defer lift()

		_, err := fabricengine.HostMergeIn(l)

		requireNoCommit(t, "HostMergeIn()", before, err)
	})

	t.Run("ADetachedHeadStillMergesOntoTheOwnBranch", func(t *testing.T) {
		// No fetch writes the records FETCH_HEAD, where a confined session could have planted a link.
		lift := plantLink(t, filepath.Join(recordsGitDir, "FETCH_HEAD"))
		defer lift()
		syncGit(t, code, "switch", "-q", "--detach")
		want := commitFile(t, prime, "fourth.txt", "fourth\n")

		mergeIn(t)

		if !syncIsAncestor(code, want, tip(t, own)) {
			t.Errorf("own branch %s does not hold the parent's %s", tip(t, own), want)
		}
		syncGit(t, code, "switch", "-q", own)
	})

	t.Run("ADetachedHeadBelowTheOwnTipRefuses", func(t *testing.T) {
		before := tip(t, own)
		syncGit(t, code, "switch", "-q", "--detach", before+"^")
		defer syncGit(t, code, "switch", "-q", own)
		commitFile(t, prime, "behind.txt", "behind\n")

		_, err := fabricengine.HostMergeIn(l)

		requireNoCommit(t, "HostMergeIn()", before, err)
		if err != nil && !strings.Contains(err.Error(), "git switch "+own) {
			t.Errorf("HostMergeIn() = %v; want the refusal naming the switch back to %s", err, own)
		}
	})

	t.Run("AConflictIsStagedAndContinuedWithTheHeadOnAnotherPairsBranch", func(t *testing.T) {
		commitFile(t, prime, conflicted, "base\n")
		mergeIn(t)
		diverge(t, "one")
		writeUntracked(t, code, "app/i.txt", "beside\n")
		before := tip(t, own)
		// The other branch holds the own tip, so the checkout stays clean against the HEAD it now names.
		syncGit(t, code, "update-ref", "refs/heads/"+bystander, before)
		syncGit(t, code, "symbolic-ref", "HEAD", "refs/heads/"+bystander)
		defer syncGit(t, code, "symbolic-ref", "HEAD", "refs/heads/"+own)

		got := mergeIn(t)

		if !slices.Equal(got.Conflicts, []string{conflicted}) || tip(t, own) != before {
			t.Errorf("conflicts = %v, own tip %s; want %s conflicted and the branch at %s", got.Conflicts, tip(t, own), conflicted, before)
		}
		var stages []string
		for _, line := range strings.Split(syncGit(t, code, "ls-files", "-u"), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 4 && fields[3] == conflicted {
				stages = append(stages, fields[2])
			}
		}
		if !slices.Equal(stages, []string{"1", "2", "3"}) {
			t.Errorf("stages of %s = %v; want 1, 2 and 3", conflicted, stages)
		}
		if data, err := os.ReadFile(filepath.Join(code, filepath.FromSlash(conflicted))); err != nil || !strings.Contains(string(data), "<<<<<<<") {
			t.Errorf("%s = %q, %v; want conflict markers", conflicted, data, err)
		}
		if data, err := os.ReadFile(filepath.Join(gitDir, "MERGE_HEAD")); err != nil || strings.TrimSpace(string(data)) != tip(t, parent) {
			t.Errorf("MERGE_HEAD = %q, %v; want the parent's tip", data, err)
		}

		resolve(t)
		if got := syncGit(t, code, "status", "--porcelain", "app/i.txt"); got != "?? app/i.txt" {
			t.Errorf("status of the file the pattern matches = %q; want it untracked", got)
		}
		restore := rewriteRecord(t, "warp_source", before)
		_, err := fabricengine.HostMergeContinue(l)
		requireNoCommit(t, "HostMergeContinue() with a source off the parent", before, err)
		restore()
		if _, err := fabricengine.HostMergeContinue(l); err != nil {
			t.Fatalf("HostMergeContinue() = %v; want nil", err)
		}
		requireMergeCommit(t, before)
		if got := tip(t, bystander); got != before {
			t.Errorf("the other pair's branch = %s; want %s unmoved", got, before)
		}
	})

	// abortedRecord holds the record of the merge the abort below discards.
	var abortedRecord string
	t.Run("AnAbortRestoresTheStartAndRefusesAnotherTarget", func(t *testing.T) {
		diverge(t, "two")
		before := tip(t, own)
		mergeIn(t)

		restore := rewriteRecord(t, "warp_start", syncGit(t, code, "rev-parse", before+"^"))
		_, err := fabricengine.HostMergeAbort(l)
		requireNoCommit(t, "HostMergeAbort() with another start", before, err)
		restore()
		record, err := os.ReadFile(recordPath)
		if err != nil {
			t.Fatalf("read the merge record: %v", err)
		}
		abortedRecord = string(record)

		if _, err := fabricengine.HostMergeAbort(l); err != nil {
			t.Fatalf("HostMergeAbort() = %v; want nil", err)
		}
		if got := syncGit(t, code, "status", "--porcelain", "--untracked-files=no"); got != "" || tip(t, own) != before {
			t.Errorf("after the abort, status = %q and own tip %s; want it clean at %s", got, tip(t, own), before)
		}
		requireStands(t, filepath.Join(gitDir, "MERGE_HEAD"), false)
		requireStands(t, recordPath, false)
	})

	t.Run("AContinueRefusesAMergeNoLongerInProgress", func(t *testing.T) {
		before := tip(t, own)
		// The aborted merge's record written back stands for a merge a reset ended behind the record's back:
		// the record names a merge, and the checkout holds none.
		writeFile(t, recordPath, abortedRecord)

		_, err := fabricengine.HostMergeContinue(l)
		requireNoCommit(t, "HostMergeContinue() after a reset", before, err)

		writeUntracked(t, code, "own.txt", "edited\n")
		_, err = fabricengine.HostMergeContinue(l)
		requireNoCommit(t, "HostMergeContinue() with a tracked change", before, err)
		var guard *fabricengine.MergeGuardError
		if !errors.As(err, &guard) || !slices.Contains(guard.Reasons, fabriccore.MergeReasonRecordedMergeGone) {
			t.Errorf("HostMergeContinue() = %v; want the recorded-merge-gone reason", err)
		}
		syncGit(t, code, "checkout", "-q", "--", ".")
		if _, err := fabricengine.HostMergeAbort(l); err != nil {
			t.Fatalf("HostMergeAbort() = %v; want nil", err)
		}
	})
}
