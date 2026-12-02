// export_test.go exposes to the package's broad tests the few unexported names they read:
// the lock-wait hook, lock paths, the merge record, the hook sentinel and the run-records seam's paths.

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

// HookSentinelForTest is the marker line of the post-checkout hook fabric installs.
const HookSentinelForTest = hookSentinel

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
