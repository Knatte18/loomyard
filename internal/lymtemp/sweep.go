// sweep.go — the lock-guarded removal of dead owners' run directories.
// It also removes session directories whose owner is gone and owner files left without their directory.

package lymtemp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lock/oslock"
)

// creationGrace is how long a run directory is left alone after its modification time.
// It covers the window between the directory's creation and its owner's lock.
const creationGrace = 10 * time.Minute

// removeRetryBudget is how long one sweep keeps retrying removals that hit the not-empty symptom.
// The budget is shared by all the directories the sweep removes.
const removeRetryBudget = time.Second

// removeRetryDelay is the pause between symptom retries.
// It is long enough for a peer's lock probe to release a recreated lock file.
const removeRetryDelay = 5 * time.Millisecond

// SweepReport is the outcome of one sweep.
type SweepReport struct {
	// Candidates are the dead owners' run directories, the session directories whose owner is gone,
	// and the owner files left without their directory:
	// removed when the sweep applied, otherwise the ones it would remove.
	Candidates []string
	// Failures are the entries the sweep could not lock or remove; each is left in place.
	Failures []SweepFailure
}

// SweepFailure is an entry a sweep could not handle.
type SweepFailure struct {
	Path string
	Err  error
}

// Sweep finds the run directories under the root whose owner is dead and past the creation grace.
// It also finds the session directories whose owner file names a path that is gone, or a run directory it found dead.
// It finds the owner files whose session directory is gone too.
// It removes them when apply is true, a session directory with its owner file;
// a dry run computes the same candidates and removes nothing.
// An entry that vanishes under a concurrent sweeper is no failure.
func (r *Root) Sweep(apply bool) SweepReport {
	var report SweepReport
	entries, err := os.ReadDir(r.path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			report.Failures = append(report.Failures, SweepFailure{Path: r.path, Err: err})
		}
		return report
	}
	now := r.now()
	var deadline time.Time
	// Entries come in name order, so every run directory is judged before the session directories it may own.
	deadRuns := map[string]bool{}
	for _, entry := range entries {
		path := filepath.Join(r.path, entry.Name())
		var dead bool
		isRun := false
		remove := removeRunDirectory
		switch {
		case strings.HasPrefix(entry.Name(), runPrefix):
			dead, err = ownerDead(path, now)
			isRun = true
		case strings.HasPrefix(entry.Name(), sessionPrefix) && entry.Type().IsRegular():
			dead, err = orphanOwnerFile(path)
			remove = removeOrphanOwnerFile
		case strings.HasPrefix(entry.Name(), sessionPrefix):
			dead, err = sessionOwnerGone(path, deadRuns)
			remove = removeSessionDirectory
		default:
			continue
		}
		if err != nil {
			report.Failures = append(report.Failures, SweepFailure{Path: path, Err: err})
			continue
		}
		if !dead {
			continue
		}
		if apply {
			if err := remove(r, path, &deadline); err != nil {
				report.Failures = append(report.Failures, SweepFailure{Path: path, Err: err})
				continue
			}
		}
		report.Candidates = append(report.Candidates, path)
		if isRun {
			deadRuns[path] = true
		}
	}
	return report
}

// SweepRemovingDenied sweeps the root, finding and removing the same candidates as a plain sweep.
// A dead directory whose removal is denied permission goes to removeDenied, which removes its tree some other way.
// The directory counts as removed when removeDenied succeeds.
// A nil removeDenied makes this a plain sweep.
func (r *Root) SweepRemovingDenied(apply bool, removeDenied func(path string) error) SweepReport {
	denying := *r
	denying.removeDenied = removeDenied
	return denying.Sweep(apply)
}

// removeRunDirectory removes the run directory at path,
// waiting out a concurrent sweeper's lock probe that keeps recreating the lock file mid-removal.
// deadline bounds that wait for all the removals of one sweep: pass each the same value, zero before the first.
// A path that no longer exists counts as removed.
// A removal denied permission goes to the root's remover for denied paths, when it has one.
func removeRunDirectory(r *Root, path string, deadline *time.Time) error {
	for {
		err := r.remove(path)
		if err == nil {
			return nil
		}
		if _, statErr := os.Lstat(path); errors.Is(statErr, fs.ErrNotExist) {
			return nil
		}
		if r.removeDenied != nil && errors.Is(err, fs.ErrPermission) {
			if deniedErr := r.removeDenied(path); deniedErr != nil {
				return errors.Join(err, deniedErr)
			}
			return nil
		}
		if !isRemovalSymptom(err, path) {
			return err
		}
		if deadline.IsZero() {
			*deadline = r.retryNow().Add(removeRetryBudget)
		}
		if !r.retryNow().Before(*deadline) {
			return err
		}
		r.sleep(removeRetryDelay)
	}
}

// removeTreeMakingWritable removes the tree at path,
// giving every directory in it owner read, write and search permission,
// so that a read-only or unreadable directory does not bar the removal of its entries.
// A path already gone counts as removed.
func removeTreeMakingWritable(path string) error {
	makeTreeOwnerWritable(path)
	return os.RemoveAll(path)
}

// makeTreeOwnerWritable adds owner read, write and search permission to path and to every directory below it.
// An unreadable directory is opened too.
// Files and links keep their bits, since removing one needs only its parent's write permission;
// a link is never followed.
// It is best-effort: a directory it cannot change or list is skipped, and the rest are still done.
func makeTreeOwnerWritable(path string) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return
	}
	if perm := info.Mode().Perm(); perm&0o700 != 0o700 {
		_ = os.Chmod(path, perm|0o700)
	}
	// ReadDir returns the entries it read before a failure, so they are walked either way.
	entries, _ := os.ReadDir(path)
	for _, entry := range entries {
		if entry.IsDir() {
			makeTreeOwnerWritable(filepath.Join(path, entry.Name()))
		}
	}
}

// isRemovalSymptom reports whether err is the directory-not-empty failure of removing path itself.
// A peer's lock probe recreating the lock file is what causes this failure.
// A not-empty error on a path inside path is no symptom.
func isRemovalSymptom(err error, path string) bool {
	var pathErr *fs.PathError
	// The POSIX rmdir errors for a non-empty directory, and Windows' directory-not-empty error, satisfy fs.ErrExist.
	return errors.As(err, &pathErr) &&
		filepath.Clean(pathErr.Path) == filepath.Clean(path) &&
		errors.Is(pathErr.Err, fs.ErrExist)
}

// ownerDead reports whether path is a run directory past the creation grace whose owner holds no lock.
// The probe may briefly recreate a lock file a concurrent sweeper has just removed.
// Its own hold is released before ownerDead returns.
// A path that is no directory, is a link, or vanishes mid-check is not dead and no error.
func ownerDead(path string, now time.Time) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, ignoreNotExist(err)
	}
	if !info.Mode().IsDir() || now.Sub(info.ModTime()) <= creationGrace {
		return false, nil
	}
	lockPath := filepath.Join(path, lockFileName)
	if _, err := os.Lstat(lockPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	held, acquired, err := oslock.TryAcquireWrite(lockPath)
	if err != nil {
		return false, ignoreNotExist(err)
	}
	if !acquired {
		return false, nil
	}
	return true, held.Release()
}

// ignoreNotExist turns a not-exist error into nil and returns any other error unchanged.
func ignoreNotExist(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
