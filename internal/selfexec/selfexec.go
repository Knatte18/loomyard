// selfexec.go holds the Watcher that detects a replaced binary and re-execs the process onto it.

package selfexec

import (
	"errors"
	"os"

	"github.com/Knatte18/loomyard/internal/logger"
)

// identity is the file identity of the binary at a path.
type identity struct {
	device       uint64
	inode        uint64
	size         int64
	modTimeNanos int64
}

// errNoExecutable reports a running executable that never resolved.
var errNoExecutable = errors.New("selfexec: the running executable did not resolve")

// errUnderTest reports an exec skipped inside a test binary.
var errUnderTest = errors.New("selfexec: exec skipped under go test")

// Watcher records the binary a process started from and re-execs the process when that binary changes.
// It is not safe for concurrent use; a single goroutine must call Check.
type Watcher struct {
	path string
	stat func(string) (identity, error)
	exec func(path string, argv, env []string) error

	// noExec is true on a platform that cannot replace a process; Check then never execs.
	noExec bool

	// hasStart is false when the start identity could not be recorded; Check then never execs.
	hasStart bool
	start    identity

	// previous is the changed identity the last check saw, valid while hasPrevious.
	hasPrevious bool
	previous    identity

	// failed is the identity whose exec failed, valid while hasFailed.
	hasFailed bool
	failed    identity
}

// New returns a Watcher for the running executable, resolved once now.
// A failure is only logged, and yields a Watcher that never sees a change.
func New() *Watcher {
	return NewFor(os.Executable)
}

// NewFor returns a Watcher for the binary at the path executable resolves, called once now.
// A failure is only logged, and yields a Watcher that never sees a change.
func NewFor(executable func() (string, error)) *Watcher {
	path, err := executable()
	if err != nil {
		logger.Debug("selfexec: could not resolve the executable; a replaced binary will go unnoticed", "err", err)
		return &Watcher{}
	}
	w := newWatcher(path, statIdentity, execSelf)
	w.noExec = !platformExecs
	return w
}

// newWatcher returns a Watcher for the binary at path, where stat gives a file's identity and exec replaces the process.
// A failure to read the start identity is only logged, and yields a Watcher that never sees a change.
func newWatcher(path string, stat func(string) (identity, error), exec func(path string, argv, env []string) error) *Watcher {
	w := &Watcher{path: path, stat: stat, exec: exec}
	start, err := stat(path)
	if err != nil {
		logger.Debug("selfexec: could not stat the executable at startup; a replaced binary will go unnoticed", "path", path, "err", err)
		return w
	}
	w.start = start
	w.hasStart = true
	return w
}

// Check replaces the process with the binary at the executable's path
// when that binary differs from the start binary on two consecutive checks.
// A process whose exec succeeds does not return.
func (w *Watcher) Check() {
	w.CheckWith(nil, nil)
}

// CheckWith replaces the process with the binary at the executable's path
// when that binary differs from the start binary on two consecutive checks.
// A process whose exec succeeds does not return.
// beforeExec runs right before the exec.
// failed receives the exec's error after an exec fails.
// A failed identity is never exec'd again, so failed runs at most once per identity.
// A nil callback is skipped.
// On a platform that cannot replace a process it does nothing.
func (w *Watcher) CheckWith(beforeExec func(), failed func(error)) {
	if !w.CanReexec() {
		return
	}
	current, changed := w.changedTwice()
	if !changed || (w.hasFailed && w.failed == current) {
		return
	}
	logger.Info("selfexec: the binary changed on disk; the process replaces itself", "path", w.path)
	if beforeExec != nil {
		beforeExec()
	}
	if err := w.exec(w.path, os.Args, os.Environ()); err != nil {
		logger.Warn("selfexec: could not re-exec onto the changed binary; the process keeps running", "path", w.path, "err", err)
		w.failed = current
		w.hasFailed = true
		if failed != nil {
			failed(err)
		}
	}
}

// Reexec replaces the process with the binary at the recorded path, changed or not.
// A process whose exec succeeds does not return.
// beforeExec runs right before the exec.
// failed receives the error of an exec that failed, or an error when the path never resolved, which execs nothing.
// A nil callback is skipped.
// It does not guard against a binary caught mid-write, and a failed exec does not block a later one,
// so a caller that needs the re-exec calls it again after a failure.
func (w *Watcher) Reexec(beforeExec func(), failed func(error)) {
	err := errNoExecutable
	if w.exec != nil {
		logger.Info("selfexec: the process replaces itself", "path", w.path)
		if beforeExec != nil {
			beforeExec()
		}
		if err = w.exec(w.path, os.Args, os.Environ()); err == nil {
			return
		}
	}
	logger.Warn("selfexec: could not re-exec; the process keeps running", "path", w.path, "err", err)
	if failed != nil {
		failed(err)
	}
}

// Replaced reports whether the binary at the executable's path differs from the start binary on two consecutive calls.
// It never execs, so a process that exits on a replaced binary can use it instead of replacing itself.
func (w *Watcher) Replaced() bool {
	if _, changed := w.changedTwice(); !changed {
		return false
	}
	logger.Info("selfexec: the binary changed on disk", "path", w.path)
	return true
}

// RunsInstalled reports whether the binary at the executable's path is, at this moment, the one the process started from.
// It reports false where the two cannot be compared.
func (w *Watcher) RunsInstalled() bool {
	if !w.hasStart {
		return false
	}
	current, err := w.stat(w.path)
	return err == nil && current == w.start
}

// CanReexec reports whether the process can notice a changed binary and replace itself with it.
func (w *Watcher) CanReexec() bool {
	return w.hasStart && !w.noExec
}

// changedTwice returns the current identity of the binary at the executable's path,
// and reports whether it differs from the start identity on this call and the one before.
func (w *Watcher) changedTwice() (identity, bool) {
	if !w.hasStart {
		return identity{}, false
	}
	current, err := w.stat(w.path)
	if err != nil {
		logger.Debug("selfexec: could not stat the executable; treating it as unchanged", "path", w.path, "err", err)
		w.hasPrevious = false
		return identity{}, false
	}
	if current == w.start {
		w.hasPrevious = false
		return current, false
	}
	seenTwice := w.hasPrevious && w.previous == current
	w.previous = current
	w.hasPrevious = true
	return current, seenTwice
}
