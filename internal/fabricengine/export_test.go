// export_test.go exposes to the package's broad tests the few unexported names they read.
// Those are the lock-wait hook, the takeover landing's push hook, the local drop with its hook, and lock paths.
// They also include the merge record, the hook sentinel and the run-records seam's paths.
// The board squash's hooks are exposed too, and so is the batch size of the origin archive tag expiry.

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

// SetHostStageHook sets the function a host stage calls with its directory once its add has run; nil clears it.
func SetHostStageHook(hook func(stageDir string)) {
	if hook == nil {
		hostStageHook.Store(nil)
		return
	}
	hostStageHook.Store(&hook)
}

// AsHostGitRefusalForTest returns what h answers for err, the error of one of its confined git runs.
func AsHostGitRefusalForTest(h *HostGit, err error) error {
	return h.asRefusal(err)
}

// SnapshotReaderForTest is a snapshot reader of no hub and no store, with its ref and HEAD reads exposed.
type SnapshotReaderForTest struct{ reader *snapshotReader }

// NewSnapshotReaderForTest returns a snapshot reader of no hub and no store.
func NewSnapshotReaderForTest() *SnapshotReaderForTest {
	return &SnapshotReaderForTest{reader: newSnapshotReader("", nil)}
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

// PostCheckoutScriptForTest is the post-checkout hook fabric installs.
var PostCheckoutScriptForTest = postCheckoutScript

// WeftPushLockFileForTest is the name of the push lock file in a records worktree's lock directory.
const WeftPushLockFileForTest = weftPushLockFile

// WeftWriteLockPathForTest returns the path of f's combined commit write lock file.
// It creates the records lock directory if needed, so the package's external tests can hold the lock.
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
	WeftStart     string
	WarpSource    string
	WeftSource    string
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

// mergeStateForTestOf copies the merge record st into a MergeStateForTest.
func mergeStateForTestOf(st *fabriccore.MergeRecord) MergeStateForTest {
	return MergeStateForTest{
		Verb:          st.Verb,
		Source:        st.Source,
		Squash:        st.Squash,
		Message:       st.Message,
		WarpStart:     st.WarpStart,
		WeftStart:     st.WeftStart,
		WarpSource:    st.WarpSource,
		WeftSource:    st.WeftSource,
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
	return DropLocal(rec, newSnapshotReader(l.HubPath, nil), l, slug)
}

// SetDropLocalAfterTipReadHookForTest installs hook to run after each time DropLocal reads a branch's tip again.
// It removes the hook when the test ends.
// The hook is process-global, so a test that installs it is not parallel.
func SetDropLocalAfterTipReadHookForTest(t *testing.T, hook func()) {
	t.Helper()

	dropLocalAfterTipReadHook = hook
	t.Cleanup(func() { dropLocalAfterTipReadHook = nil })
}

// SetSquashHooks sets the points a squash of b reaches into: after its pull, before its import and before its push.
// A nil hook is not run.
// The hooks belong to b alone, so tests that set them share no state.
func SetSquashHooks(b *Bolt, afterPull func(), beforeImport func([]fabriccore.ChainCommit) []fabriccore.ChainCommit, beforePush func()) {
	b.squash = squashHooks{afterPull: afterPull, beforeImport: beforeImport, beforePush: beforePush}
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
