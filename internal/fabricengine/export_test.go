// export_test.go exposes unexported names of the package to its broad tests.

package fabricengine

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// SnapshotReaderForTest is a snapshot reader with its ref and HEAD reads exposed.
type SnapshotReaderForTest struct{ reader *snapshotReader }

// NewSnapshotReaderForTest returns a new snapshot reader.
func NewSnapshotReaderForTest() *SnapshotReaderForTest {
	return &SnapshotReaderForTest{reader: newSnapshotReader()}
}

// BranchTip returns the commit of the local branch in the repository at dir, empty when the branch does not exist.
func (s *SnapshotReaderForTest) BranchTip(dir, branch string) (string, error) {
	return s.reader.branchTip(dir, branch)
}

// HeadRef returns the branch the HEAD of the worktree at dir names and whether that HEAD is detached.
func (s *SnapshotReaderForTest) HeadRef(dir string) (string, bool, error) {
	return s.reader.headRef(dir)
}

// HeadCommit returns the commit the HEAD of the worktree at dir holds.
func (s *SnapshotReaderForTest) HeadCommit(dir string) (string, error) {
	return s.reader.headCommit(dir)
}

// OriginArchiveTagDeleteBatchForTest is how many tags one leased delete of the origin archive tag expiry carries.
const OriginArchiveTagDeleteBatchForTest = originArchiveTagDeleteBatch

// StartDetachedPushForTest starts the pusher of a push request from the binary at a path.
var StartDetachedPushForTest = startDetachedPush

// WeftPushLockFileForTest is the name of the push lock file in a records worktree's lock directory.
const WeftPushLockFileForTest = weftPushLockFile

// WeftWriteLockPathForTest returns the path of f's combined commit write lock file.
// It creates the records lock directory if needed, so the lock can be held.
func WeftWriteLockPathForTest(t *testing.T, f *Fabric) string {
	t.Helper()

	lockDir, err := f.ensureWeftLockDir()
	if err != nil {
		t.Fatalf("ensureWeftLockDir() error = %v", err)
	}
	return filepath.Join(lockDir, weftWriteLockFile)
}

// MergeStateForTest is the merge record a merge in progress keeps, with exported fields.
type MergeStateForTest struct {
	Verb          string
	Source        string
	Squash        bool
	Message       string
	WarpStart     string
	WarpSource    string
	WarpOutcome   string
	WeftOutcome   string
	WarpCommitted string
	WeftCommitted string
	StartedAt     time.Time
}

// LoadMergeStateForTest returns f's merge record, and found false when f holds none.
func LoadMergeStateForTest(f *Fabric) (MergeStateForTest, bool, error) {
	st, err := f.loadMergeState()
	if err != nil || st == nil {
		return MergeStateForTest{}, false, err
	}
	return mergeStateForTestOf(st), true, nil
}

// SaveMergeStateForTest writes record as f's merge record, as a merge does before it touches git.
func SaveMergeStateForTest(f *Fabric, record fabriccore.MergeRecord) error {
	return f.saveMergeState(&record)
}

// mergeStateForTestOf copies the merge record st into a MergeStateForTest.
func mergeStateForTestOf(st *fabriccore.MergeRecord) MergeStateForTest {
	return MergeStateForTest{
		Verb:          st.Verb,
		Source:        st.Source,
		Squash:        st.Squash,
		Message:       st.Message,
		WarpStart:     st.WarpStart,
		WarpSource:    st.WarpSource,
		WarpOutcome:   st.WarpOutcome,
		WeftOutcome:   st.WeftOutcome,
		WarpCommitted: st.WarpCommitted,
		WeftCommitted: st.WeftCommitted,
		StartedAt:     st.StartedAt,
	}
}

// TreeStatusRelForTest returns the path of a run's status record in a records tree, as the installed seam names it.
func TreeStatusRelForTest(runID string) (string, error) {
	return installedRunRecordPaths.Load().TreeStatusRel(runID)
}

// CodeLymLink returns the path to the _lym junction link in a named slug's warp worktree.
// It is the warp-side end of the junction that points into the paired weft worktree.
func CodeLymLink(l *lymcwd.Location, slug string) string {
	return filepath.Join(l.HubPath, slug, l.AnchorRel, lymdirs.LymDirName)
}

// WireJunctions wires the warp junctions for names in the worktree of slug and records no changes.
func WireJunctions(l *lymcwd.Location, slug string, names []string) error {
	return WireJunctionsWith(nil, l, slug, names)
}

// SetTakeoverBeforePushHookForTest installs hook to run before each push of a takeover landing.
// The hook receives the attempt's number.
// It removes the hook when the test ends.
// The hook is process-global, so a test that installs it is not parallel.
func SetTakeoverBeforePushHookForTest(t *testing.T, hook func(attempt int)) {
	t.Helper()

	takeoverBeforePushHook = hook
	t.Cleanup(func() { takeoverBeforePushHook = nil })
}

// DropLocalForTest runs DropLocal for the run slug from the prime l, reading through a fresh snapshot reader.
func DropLocalForTest(rec *Mutations, l *lymcwd.Location, slug string) (DropLocalResult, error) {
	return DropLocal(rec, newSnapshotReader(), l, slug)
}

// SetDropLocalAfterTipReadHookForTest installs hook to run after each time DropLocal reads a branch's tip again.
// It removes the hook when the test ends.
// The hook is process-global, so a test that installs it is not parallel.
func SetDropLocalAfterTipReadHookForTest(t *testing.T, hook func()) {
	t.Helper()

	dropLocalAfterTipReadHook = hook
	t.Cleanup(func() { dropLocalAfterTipReadHook = nil })
}

// SetRemoveAfterLockHookForTest installs hook to run inside each removal once it holds the teardown lock.
// It removes the hook when the test ends.
// The hook is process-global, so a test that installs it is not parallel.
func SetRemoveAfterLockHookForTest(t *testing.T, hook func() error) {
	t.Helper()

	removeAfterLockHook = hook
	t.Cleanup(func() { removeAfterLockHook = nil })
}

// SetSquashHooks sets the points a squash of b reaches into: after its pull, before its import and before its push.
// A nil hook is not run.
// The hooks belong to b alone, so tests that set them share no state.
func SetSquashHooks(b *Bolt, afterPull func(), beforeImport func([]fabriccore.ChainCommit) []fabriccore.ChainCommit, beforePush func()) {
	b.squash = squashHooks{afterPull: afterPull, beforeImport: beforeImport, beforePush: beforePush}
}

// codeMoveHooks maps a code checkout to the function its test runs before the checkout's next move.
var codeMoveHooks sync.Map

// installCodeMoveDispatch installs the code-move hook once for the process.
var installCodeMoveDispatch sync.Once

// BeforeCodeMoveForTest runs hook once, right before a rule next moves the code checkout at worktree to its upstream.
// Only a move of that checkout runs it, so parallel tests each reach into their own.
func BeforeCodeMoveForTest(t *testing.T, worktree string, hook func()) {
	t.Helper()

	installCodeMoveDispatch.Do(func() {
		dispatch := func(moving string) {
			if registered, ok := codeMoveHooks.LoadAndDelete(moving); ok {
				registered.(func())()
			}
		}
		codeMoveHook.Store(&dispatch)
	})
	codeMoveHooks.Store(worktree, hook)
	t.Cleanup(func() { codeMoveHooks.Delete(worktree) })
}

// lockWaitWaiters maps a lock path to the channel its test waits on.
var lockWaitWaiters sync.Map

// installLockWaitDispatch installs the lock-wait hook once for the process.
var installLockWaitDispatch sync.Once

// AwaitLockWaitForTest registers lockPath and returns a channel.
// The channel closes when a verb is about to wait for the lock at that path:
// a fabric lock the package signals the wait on, or a repository's remote-refs lock.
// Only the registered path is signalled, so parallel tests each wait for their own verb.
func AwaitLockWaitForTest(t *testing.T, lockPath string) <-chan struct{} {
	t.Helper()

	installLockWaitDispatch.Do(func() {
		hook := func(path string) {
			if waiter, ok := lockWaitWaiters.LoadAndDelete(path); ok {
				close(waiter.(chan struct{}))
			}
		}
		lockWaitHook.Store(&hook)
		gitrepo.SetRemoteRefsWaitHook(hook)
	})
	signal := make(chan struct{})
	lockWaitWaiters.Store(lockPath, signal)
	t.Cleanup(func() { lockWaitWaiters.Delete(lockPath) })
	return signal
}
