// remoterefslock.go holds the remote-refs lock: one lock per repository, in its common git dir.
// Every lym git call that writes the repository's remote-tracking refs holds it while git runs.
// A push's transfer writes none and runs outside it; only the push's tracking-ref write that follows takes it.
// The one exception is UpdateRemoteBranchLeasedUnderHeldLocks, whose caller holds the lock across its transfer.

package gitrepo

import (
	"fmt"
	"path/filepath"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// RemoteRefsLockFileName names the remote-refs lock file in a repository's common git dir.
// A fetch and a push both write the remote-tracking refs that every worktree of the repository shares.
// Two such calls racing on one ref make the loser fail with git's "incorrect old value provided" or "cannot lock ref".
const RemoteRefsLockFileName = "lym-remote-refs.lock"

// remoteRefsGateOp names the pause-gate operation a process marks while it wants or holds the remote-refs lock.
const remoteRefsGateOp = "remote-refs"

// remoteRefsWaitHook is a test seam, nil in production.
// When set, it is called with the lock file's path just before a call waits to take the remote-refs lock.
// An atomic pointer lets parallel tests read it without a race.
var remoteRefsWaitHook atomic.Pointer[func(lockPath string)]

// SetRemoteRefsWaitHook installs hook, called with the remote-refs lock file's path before each wait on that lock.
// A nil hook removes it.
// It lets a test that holds the lock see a call parked on it, without timing the call.
func SetRemoteRefsWaitHook(hook func(lockPath string)) {
	if hook == nil {
		remoteRefsWaitHook.Store(nil)
		return
	}
	remoteRefsWaitHook.Store(&hook)
}

// HoldRemoteRefs takes the remote-refs lock of the repository this checkout belongs to.
// It blocks while another holder has the lock, and returns the function that releases it.
// It first waits out the machine's host wait on origin.
// It then passes the pause gate the handle's context carries, else the process's, before it takes the lock.
// A wait there that the carried gate's context ends returns that context's error, with nothing taken.
// It stays admitted until the release,
// so a pause never holds a git call made under the lock while other processes wait on it.
// Until the release, a remote call of the process refuses a standing host wait instead of sleeping it,
// so no host wait is slept while others queue on the lock.
// A holder that reads origin and then judges the tracking refs sees no fetch and no push's tracking-ref write in between.
// The lock is not reentrant, since each pull or push through this package takes it itself.
// So a holder runs neither, and fetches only through FetchUnderHeldRemoteRefs.
// The one push a holder of this lock and the push round lock may run is UpdateRemoteBranchLeasedUnderHeldLocks.
func (r *Repo) HoldRemoteRefs() (release func() error, err error) {
	commonDir, err := r.CommonDir()
	if err != nil {
		return nil, fmt.Errorf("gitrepo: hold the remote-refs lock of %s: %w", r.path, err)
	}
	lockPath := filepath.Join(commonDir, RemoteRefsLockFileName)
	gitexec.AwaitRemoteHost(r.callContext(), fetchRemote, r.path)
	leaveGate, err := pauserecord.AdmitContext(r.callContext(), remoteRefsGateOp)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: hold the remote-refs lock of %s: %w", r.path, err)
	}
	if hook := remoteRefsWaitHook.Load(); hook != nil {
		(*hook)(lockPath)
	}
	held, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		leaveGate()
		return nil, fmt.Errorf("gitrepo: hold the remote-refs lock of %s: %w", r.path, err)
	}
	leaveUnslept := gitexec.HoldHostWaitsUnslept()
	return func() error {
		leaveUnslept()
		err := held.Release()
		leaveGate()
		return err
	}, nil
}

// TryHoldRemoteRefs takes the remote-refs lock of the repository this checkout belongs to, without waiting for it.
// It reports held false, with nothing taken, while another holder has the lock.
// Before it takes the lock, it passes the pause gate the handle's context carries, else the process's.
// It stays admitted until the release.
// Until the release, a remote call of the process refuses a standing host wait instead of sleeping it.
func (r *Repo) TryHoldRemoteRefs() (release func() error, held bool, err error) {
	releaseLock, held, err := r.tryHoldCommonDirLock(RemoteRefsLockFileName, remoteRefsGateOp)
	if !held {
		return nil, held, err
	}
	leaveUnslept := gitexec.HoldHostWaitsUnslept()
	return func() error {
		leaveUnslept()
		return releaseLock()
	}, true, nil
}

// tryHoldCommonDirLock takes the lock file name of the common git dir without waiting.
// The caller is admitted through the pause gate as gateOp until the release.
func (r *Repo) tryHoldCommonDirLock(name, gateOp string) (release func() error, held bool, err error) {
	commonDir, err := r.CommonDir()
	if err != nil {
		return nil, false, fmt.Errorf("gitrepo: take %s of %s: %w", name, r.path, err)
	}
	leaveGate, err := pauserecord.AdmitContext(r.callContext(), gateOp)
	if err != nil {
		return nil, false, fmt.Errorf("gitrepo: take %s of %s: %w", name, r.path, err)
	}
	fileLock, held, err := lock.TryAcquireWriteLock(filepath.Join(commonDir, name))
	if err != nil || !held {
		leaveGate()
		if err != nil {
			err = fmt.Errorf("gitrepo: take %s of %s: %w", name, r.path, err)
		}
		return nil, false, err
	}
	return func() error {
		err := fileLock.Release()
		leaveGate()
		return err
	}, true, nil
}

// withRemoteRefs runs call under the remote-refs lock, releasing it once call returns.
func (r *Repo) withRemoteRefs(call func() error) error {
	release, err := r.HoldRemoteRefs()
	if err != nil {
		return err
	}
	defer func() { _ = release() }()
	return call()
}

// FetchWithArgs runs `git fetch` with args under the remote-refs lock and returns git's stdout.
// It serves a caller that names its own remote and refspecs.
// A non-zero exit returns *gitexec.GitError.
func (r *Repo) FetchWithArgs(args ...string) (stdout string, err error) {
	err = r.withRemoteRefs(func() error {
		stdout, err = r.runChecked(append([]string{"fetch"}, args...)...)
		return err
	})
	return stdout, err
}

// FetchUnderHeldRemoteRefs runs `git fetch` with args without taking the remote-refs lock, and returns git's stdout.
// It serves a caller that holds the lock already, which a fetch taking it would deadlock,
// and a fetch that writes no remote-tracking ref, such as one into FETCH_HEAD alone.
// A non-zero exit returns *gitexec.GitError.
func (r *Repo) FetchUnderHeldRemoteRefs(args ...string) (stdout string, err error) {
	return r.runChecked(append([]string{"fetch"}, args...)...)
}
