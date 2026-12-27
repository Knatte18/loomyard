// remoterefslock.go holds the remote-refs lock: one lock per repository, in its common git dir.
// Every lym git call that writes the repository's remote-tracking refs holds it while git runs, and so does a tag write.
// A push's transfer writes none and runs outside it; only the push's tracking-ref write that follows takes it.

package gitrepo

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/dotgit"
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
// It then waits while a pause is in force, before it takes the lock.
// A pause never holds a git call made under the lock, since other processes wait on it.
// Until the release, a remote call of the process refuses a standing host wait instead of sleeping it,
// so no host wait is slept while others queue on the lock.
// A holder that reads origin and then judges the tracking refs sees no fetch and no push's tracking-ref write in between.
// The lock is not reentrant, since each pull, push or tag creation through this package takes it itself.
// So a holder runs none of them, and fetches only through FetchUnderHeldRemoteRefs.
func (r *Repo) HoldRemoteRefs() (release func() error, err error) {
	gitexec.AwaitRemoteHost(r.callContext(), fetchRemote, r.path)
	return r.holdRemoteRefsUnawaited()
}

// WithFetchesHeldOff runs call, which reaches no remote, under the remote-refs lock and returns its error.
// No fetch, pull or tag creation through this package writes a ref of the repository meanwhile.
// It waits while a pause is in force, but never for origin's host.
// The lock is not reentrant, so call runs no fetch, pull or push through this package and creates no tag.
func (r *Repo) WithFetchesHeldOff(call func() error) error {
	release, err := r.holdRemoteRefsUnawaited()
	if err != nil {
		return err
	}
	defer func() { _ = release() }()
	return call()
}

// holdRemoteRefsUnawaited takes the remote-refs lock, waiting out a pause first but no host wait.
// It returns the function that releases the lock.
func (r *Repo) holdRemoteRefsUnawaited() (release func() error, err error) {
	leaveGate, err := pauserecord.AdmitContext(r.callContext(), remoteRefsGateOp)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: hold the remote-refs lock of %s: %w", r.path, err)
	}
	held, err := r.acquireRemoteRefsFile()
	if err != nil {
		leaveGate()
		return nil, err
	}
	leaveUnslept := gitexec.HoldHostWaitsUnslept()
	return func() error {
		leaveUnslept()
		err := held.Release()
		leaveGate()
		return err
	}, nil
}

// acquireRemoteRefsFile takes the lock of the remote-refs lock file, waiting for no pause and no host.
// The handle's path may be a checkout or the git directory itself.
func (r *Repo) acquireRemoteRefsFile() (*lock.FileLock, error) {
	commonDir, err := r.CommonDir()
	if errors.Is(err, dotgit.ErrNotRepository) && dotgit.IsRepository(dotgit.Geometry{GitDir: r.path, CommonDir: r.path}) {
		commonDir, err = r.path, nil
	}
	if err != nil {
		return nil, fmt.Errorf("gitrepo: hold the remote-refs lock of %s: %w", r.path, err)
	}
	lockPath := filepath.Join(commonDir, RemoteRefsLockFileName)
	if hook := remoteRefsWaitHook.Load(); hook != nil {
		(*hook)(lockPath)
	}
	held, err := lock.AcquireWriteLockContext(r.callContext(), lockPath)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: hold the remote-refs lock of %s: %w", r.path, err)
	}
	return held, nil
}

// withTagWriteLocked runs call, a tag write that reaches no remote, under the remote-refs lock and returns its error.
// It passes no pause gate, so a local write never stops for a pause while its caller holds other locks.
func (r *Repo) withTagWriteLocked(call func() error) error {
	held, err := r.acquireRemoteRefsFile()
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()
	return call()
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
// It brings no tag args do not name.
// An object that a ref names and the repository lacks is restored from origin when it fails the fetch.
// A non-zero exit returns *gitexec.GitError.
func (r *Repo) FetchWithArgs(args ...string) (stdout string, err error) {
	err = r.withRemoteRefs(func() error {
		stdout, err = r.fetchChecked(args...)
		return err
	})
	return stdout, err
}

// FetchUnderHeldRemoteRefs runs `git fetch` with args without taking the remote-refs lock, and returns git's stdout.
// It is for use while the lock is already held, where a fetch taking it would deadlock,
// and for a fetch that writes no remote-tracking ref, such as one into FETCH_HEAD alone.
// It brings no tag args do not name.
// An object that a ref names and the repository lacks is restored from origin when it fails the fetch.
// A non-zero exit returns *gitexec.GitError.
func (r *Repo) FetchUnderHeldRemoteRefs(args ...string) (stdout string, err error) {
	return r.fetchChecked(args...)
}
