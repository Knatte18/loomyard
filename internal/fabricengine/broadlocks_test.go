// broadlocks_test.go pins that each lock a verb waits on orders the verb after its holder:
// the test holds the lock, through its exported holder where it has one, the verb parks on it after its pre-lock phase,
// and the state the test writes before it releases is the state the verb decides on.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTeardownLock_TakeOverMovesOntoTheTipPushedWhileItWaited holds the moved run's teardown lock.
// TakeOverRun waits on it meanwhile.
// TakeOverRun reads the directories it covers before the lock and fetches them under it,
// so the commit another clone pushed to the pair's code branch during the wait is the tip it moves the local branch onto.
func TestTeardownLock_TakeOverMovesOntoTheTipPushedWhileItWaited(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "taken-over-mid-wait"
	b := newBroadTakeoverHub(t, slug)
	h := b.hub
	lockPath := fabriclayout.TeardownLockPath(h.Location.HubPath, slug)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("make the directory of %s: %v", lockPath, err)
	}
	fileLock, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		t.Fatalf("hold %s: %v", lockPath, err)
	}
	req := b.request()
	req.LockWait = time.Minute
	finish := parkOnHeldLock(t, lockPath, fileLock.Release, func() error {
		_, takeErr := traced(t, "TakeOverRun", func() (fabriclayout.TakeOverResult, error) { return fabricengine.TakeOverRun(h.Location, req) })
		return takeErr
	})

	pushCommitToOrigin(t, h.CodeBare, b.codeBranch)

	if err := finish(); err != nil {
		t.Fatalf("TakeOverRun() error = %v", err)
	}
	originTip := refAt(t, h.CodeBare, "refs/heads/"+b.codeBranch)
	if got := refAt(t, h.PairCodeWorktree(slug), "HEAD"); got != originTip {
		t.Errorf("pair code HEAD after TakeOverRun = %s; want origin's commit pushed during the wait, %s", got, originTip)
	}
}

// TestRecordsWriteLock_MergeInRecordsTheStartsLandedWhileItWaited holds the records write lock while MergeIn waits on it.
// MergeIn reads both sides' starts before the lock and again under it.
// A commit landed on each side during the wait must be the recorded start, or an abort of the merge resets through it.
// MergeIn also reads the code checkout's dirt before the lock and again under it,
// so a tracked change made during a wait is refused, and the merge leaves HEAD and the change as they were.
func TestRecordsWriteLock_MergeInRecordsTheStartsLandedWhileItWaited(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newBroadHub(t)
	f := hubforge.OpenFabric(t, h)
	prime := h.PrimeWorktree()
	setupConflictingDivergence(t, prime, "feature", "clash.txt")
	commitOnBranch(t, h.PrimeRecords(), "feature-weft", "_lym/clean.txt", "clean\n", "weft: clean branch")

	release, held, err := fabricengine.HoldRecordsWriteLock(h.PrimeRecords(), time.Minute)
	if err != nil || !held {
		t.Fatalf("HoldRecordsWriteLock() = (held %v, %v); want the lock held", held, err)
	}
	refusedAt := refAt(t, prime, "HEAD")
	refusedFinish := parkOnHeldLock(t, fabricengine.WeftWriteLockPathForTest(t, f), release, func() error {
		_, mergeErr := traced(t, "MergeIn", func() (fabriclayout.MergeResult, error) { return f.MergeIn("feature") })
		return mergeErr
	})
	clashPath := filepath.Join(prime, "clash.txt")
	const changed = "changed while merge-in waited\n"
	if err := os.WriteFile(clashPath, []byte(changed), 0o644); err != nil {
		t.Fatalf("change clash.txt: %v", err)
	}
	refusal := refusedFinish()
	var guard *fabricengine.MergeGuardError
	if !errors.As(refusal, &guard) || !guard.WorktreeDirty() {
		t.Fatalf("MergeIn(feature) over a change made during the wait error = %v; want a guard refusal over the dirty worktree", refusal)
	}
	if got := refAt(t, prime, "HEAD"); got != refusedAt {
		t.Errorf("prime HEAD = %s after the refused merge; want it unmoved at %s", got, refusedAt)
	}
	if got, err := os.ReadFile(clashPath); err != nil || string(got) != changed {
		t.Errorf("clash.txt after the refused merge = %q, %v; want the change made during the wait", got, err)
	}
	if err := os.WriteFile(clashPath, []byte("current content\n"), 0o644); err != nil {
		t.Fatalf("restore clash.txt: %v", err)
	}

	release, held, err = fabricengine.HoldRecordsWriteLock(h.PrimeRecords(), time.Minute)
	if err != nil || !held {
		t.Fatalf("HoldRecordsWriteLock() = (held %v, %v); want the lock held", held, err)
	}
	var merged fabriclayout.MergeResult
	finish := parkOnHeldLock(t, fabricengine.WeftWriteLockPathForTest(t, f), release, func() error {
		var mergeErr error
		merged, mergeErr = traced(t, "MergeIn", func() (fabriclayout.MergeResult, error) { return f.MergeIn("feature") })
		return mergeErr
	})

	landedWarp := commitFile(t, h.PrimeWorktree(), "landed-mid-wait.txt", "landed while merge-in waited\n")
	landedWeft := commitFile(t, h.PrimeRecords(), "_lym/landed-mid-wait.txt", "landed while merge-in waited\n")

	if err := finish(); err != nil {
		t.Fatalf("MergeIn(feature) error = %v", err)
	}
	if len(merged.Conflicts) == 0 {
		t.Fatal("MergeIn(feature) reported no conflicts; the fixture must conflict so the merge record stays to be read")
	}
	st, found, err := fabricengine.LoadMergeStateForTest(f)
	if err != nil || !found {
		t.Fatalf("LoadMergeStateForTest() = (_, %v, %v); want found", found, err)
	}
	if st.WarpStart != landedWarp || st.WeftStart != landedWeft {
		t.Errorf("recorded starts = (%s, %s); want the commits landed during the wait, (%s, %s)", st.WarpStart, st.WeftStart, landedWarp, landedWeft)
	}
}

// TestPairPushLock_PushSendsTheCommitsMadeWhileItWaited holds a pair's push lock while PushPairAnchored waits on it.
// The push marks both sides owed before the lock, so the commits made during the wait are the ones it sends.
func TestPairPushLock_PushSendsTheCommitsMadeWhileItWaited(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "push-lock-wait"
	h := newBroadHub(t)
	l, branch := addBroadPair(t, h, slug)
	records := fabricengine.RecordsWorktree(l)
	release, err := fabricengine.HoldPairPushLock(l)
	if err != nil {
		t.Fatalf("HoldPairPushLock() error = %v", err)
	}
	lockPath := filepath.Join(fabriclayout.RecordsLockDirPath(records), fabricengine.WeftPushLockFileForTest)
	var pushed fabriclayout.PushResult
	finish := parkOnHeldLock(t, lockPath, func() error { release(); return nil }, func() error {
		var pushErr error
		pushed, pushErr = traced(t, "PushPairAnchored", func() (fabriclayout.PushResult, error) {
			return fabricengine.PushPairAnchored(l, fabricengine.SyncOptions{}, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded})
		})
		return pushErr
	})

	codeTip := commitFile(t, l.WorktreePath(), "code-mid-wait.txt", "made while the push waited\n")
	recordsTip := commitFile(t, records, "_lym/records-mid-wait.txt", "made while the push waited\n")

	if err := finish(); err != nil {
		t.Fatalf("PushPairAnchored() error = %v", err)
	}
	if got := refAt(t, h.CodeBare, "refs/heads/"+branch); got != codeTip {
		t.Errorf("origin code branch = %s; want the commit made during the wait, %s", got, codeTip)
	}
	if got := refAt(t, h.RecordsBare, "refs/heads/"+fabriclayout.RecordsBranchName(branch)); got != recordsTip {
		t.Errorf("origin records branch = %s; want the commit made during the wait, %s", got, recordsTip)
	}
	requireMutations(t, "PushPairAnchored", pushed.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindBranchPushed})
}

// TestRemoteRefsLock_PullFetchesTheCommitPushedWhileItWaited holds the records store's remote-refs lock.
// Pull waits on it meanwhile.
// Pull reads whether the records branch has an upstream before the lock and fetches under it,
// so the commit another clone pushed to origin during the wait is the one the records side is brought level with.
func TestRemoteRefsLock_PullFetchesTheCommitPushedWhileItWaited(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newBroadHub(t)
	records := h.PrimeRecords()
	branch := headBranch(t, records)
	gitkit.Git(t, records, "push", "--set-upstream", "origin", branch)
	f := hubforge.OpenFabric(t, h)
	repo := gitrepo.New(records)
	commonDir, err := repo.CommonDir()
	if err != nil {
		t.Fatalf("CommonDir() error = %v", err)
	}
	release, err := repo.HoldRemoteRefs()
	if err != nil {
		t.Fatalf("HoldRemoteRefs() error = %v", err)
	}
	var pulled fabriclayout.PullResult
	finish := parkOnHeldLock(t, filepath.Join(commonDir, gitrepo.RemoteRefsLockFileName), release, func() error {
		var pullErr error
		pulled, pullErr = traced(t, "Pull", func() (fabriclayout.PullResult, error) { return f.Pull(fabricengine.SyncOptions{}) })
		return pullErr
	})

	pushCommitToOrigin(t, h.RecordsBare, branch)

	if err := finish(); err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	originTip := refAt(t, h.RecordsBare, "refs/heads/"+branch)
	if got := refAt(t, records, "HEAD"); !pulled.WeftPulled || got != originTip {
		t.Errorf("Pull() WeftPulled = %v with the records side at %s; want it pulled to origin's commit pushed during the wait, %s",
			pulled.WeftPulled, got, originTip)
	}
}
