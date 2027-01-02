// capture.go holds the main capture and the current capture of a drift baseline.
// The main capture writes the baseline and its capture record.
// The current capture writes into a scratch directory and writes no capture record.

package driftengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pacedwait"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// CaptureHaltPrefix opens every Drift-Baseline Stuck reason on a failed or refused capture.
const CaptureHaltPrefix = "drift capture halt: "

// CaptureRequest is the input of a main or current capture.
type CaptureRequest struct {
	// Paths are the drift paths of the task's anchor root.
	Paths Paths
	// WorktreeDir is the absolute worktree root that a command's relative dir is relative to.
	WorktreeDir string
	// AnchorDir is the absolute anchored directory a command with no dir runs in.
	AnchorDir string
	// Step is the declared capture command.
	Step CommandStep
	// Tent is where the command runs; nil runs it outside a tent.
	Tent *tentrun.Tent
	// Pool is the gate-slot pool the capture takes one slot of.
	Pool *gateslot.Pool
	// WaitDir is where the capture's wait record is written while it waits for a slot.
	WaitDir string
	// InheritedSlot is the lock path of the gate slot held around the capture, or empty when none is held.
	// When the pool reports that slot as held, the capture runs in it and takes no slot of its own.
	// The engine never reads it from the process environment.
	InheritedSlot string
	// Sleep is the wait of a current capture for the capture lock;
	// nil sleeps for real.
	Sleep func(context.Context, time.Duration) error
	// Check is the precondition a main capture runs under its lock;
	// its error is returned untouched.
	// It returns the commit the capture runs on, which the capture record names.
	Check func() (head string, err error)
	// Timeout bounds the command from its start.
	Timeout time.Duration
	// Now is the clock the records' times come from.
	Now func() time.Time
	// LockRetry bounds how long a main capture retries a held capture lock before it refuses.
	LockRetry time.Duration
	// OnEnd, when non-nil, receives the final record of a main capture whose command ran.
	// It is called once the record is written and while the capture lock is still held.
	OnEnd func(rec CaptureRecord)
}

// lockHeldRefusal returns the refusal of a capture or a spawn that finds the capture lock held.
func lockHeldRefusal(lockPath string) error {
	return fmt.Errorf("drift: a capture already holds %s (%s); way forward: wait for it to end (lym drift status shows it), then lym loom resume", lockPath, lock.HolderNote(lockPath))
}

// RunCapture runs the main capture under the capture lock and returns its final record.
// The capture marker is held from before its gate-slot wait until the end, so a queued capture reads as activity.
// A capture waiting for its gate slot holds no capture lock and writes no record,
// and a lock holder holds its slot.
// A refusal of the capture lock or of Check writes no record.
// A command still holding the `{skip_file}` placeholder is refused first,
// before the marker, the slot, the lock and the baseline backup.
// A command that fails, times out or writes no file to the baseline yields a failed record, returned without an error.
// The record's reason names the directory the command ran in and its last output lines, or that it printed nothing.
// An existing non-empty baseline moves with its metadata to a free numbered backup beside it, so none is overwritten.
// A leftover metadata directory beside an empty baseline directory is removed.
// Once the command has run, OnEnd receives the final record while the capture lock is still held.
func RunCapture(ctx context.Context, req CaptureRequest) (CaptureRecord, error) {
	if err := refuseSkipFilePlaceholder(siteCapture, stepCapture, req.Step.Command); err != nil {
		return CaptureRecord{}, err
	}
	p := req.Paths
	run := stepRun{
		WorktreeDir:   req.WorktreeDir,
		AnchorDir:     req.AnchorDir,
		Name:          stepCapture,
		Step:          req.Step,
		Tent:          req.Tent,
		Pool:          req.Pool,
		WaitDir:       req.WaitDir,
		InheritedSlot: req.InheritedSlot,
		Site:          siteCapture,
		BaselineDir:   p.BaselineDir,
		MetaDir:       p.BaselineMetaDir,
		Timeout:       req.Timeout,
		Now:           req.Now,
	}
	marker, err := holdCaptureMarker(p.CaptureMarker)
	if err != nil {
		return CaptureRecord{}, err
	}
	defer marker.Release()
	slot, err := acquireSlot(ctx, run)
	if err != nil {
		return CaptureRecord{}, err
	}
	defer slot.release()

	if err := os.MkdirAll(filepath.Dir(p.CaptureLock), 0o755); err != nil {
		return CaptureRecord{}, fmt.Errorf("drift: create %s: %w", filepath.Dir(p.CaptureLock), err)
	}
	held, taken, err := lock.AcquireWriteLockWithin(p.CaptureLock, req.LockRetry)
	if err != nil {
		return CaptureRecord{}, err
	}
	if !taken {
		return CaptureRecord{}, lockHeldRefusal(p.CaptureLock)
	}
	held.MarkLasting()
	defer held.Release()

	head, err := req.Check()
	if err != nil {
		return CaptureRecord{}, err
	}

	rec := CaptureRecord{State: CaptureRunning, Pid: os.Getpid(), Head: head}
	if err := WriteCapture(p, rec); err != nil {
		return CaptureRecord{}, err
	}
	if err := backUpBaseline(p.BaselineDir); err != nil {
		return failCapture(p, rec, req.Now, err)
	}

	rec.Log = logPathFor(p.LogsDir, "capture", req.Now())
	run.Slot, run.LogPath = slot, rec.Log
	run.OnSlot = func(at time.Time) {
		rec.SlotAcquiredAt = stamp(at)
		_ = WriteCapture(p, rec)
	}
	run.OnStart = func(_ int, at time.Time) {
		rec.CommandStartedAt = stamp(at)
		_ = WriteCapture(p, rec)
	}
	outcome, err := runStep(ctx, run)
	if err != nil {
		return failCapture(p, rec, req.Now, err)
	}

	rec.ExitCode = outcome.ExitCode
	rec.EndedAt = stamp(req.Now())
	report := func() string { return commandReport(outcome.Dir, rec.Log) }
	switch {
	case outcome.TimedOut:
		rec.State, rec.Reason = CaptureFailed, "timed out after "+timeoutMinutes(req.Timeout)+"m"+report()
	case outcome.ExitCode != 0:
		rec.State, rec.Reason = CaptureFailed, "exit "+strconv.Itoa(outcome.ExitCode)+report()
	default:
		wrote, err := holdsFile(p.BaselineDir)
		if err != nil {
			return failCapture(p, rec, req.Now, err)
		}
		if wrote {
			rec.State = CapturePassed
		} else {
			rec.State, rec.Reason, rec.WroteNoFile = CaptureFailed, noFileReason(p.BaselineDir)+report(), true
		}
	}
	if err := WriteCapture(p, rec); err != nil {
		return rec, err
	}
	if req.OnEnd != nil {
		req.OnEnd(rec)
	}
	return rec, nil
}

// FailedCaptureError returns the error of a main capture whose record ended failed.
// It carries the record's reason and log,
// and it names the ways forward.
// The ways forward apply while HEAD is on the branch point.
func FailedCaptureError(rec CaptureRecord) error {
	return fmt.Errorf("drift: the baseline capture ended %s (%s)%s; way forward: %s", rec.State, rec.Reason, logClause(rec.Log), awaitWaysForward(true))
}

// noFileReason returns the reason of a capture that exited 0 and wrote no file under baselineDir.
func noFileReason(baselineDir string) string {
	return "exit 0 but wrote no file to " + baselineDir
}

// failCapture records rec as failed because cause stopped the capture, and returns both.
func failCapture(p Paths, rec CaptureRecord, now func() time.Time, cause error) (CaptureRecord, error) {
	rec.State, rec.Reason, rec.EndedAt = CaptureFailed, cause.Error(), stamp(now())
	return rec, errors.Join(cause, WriteCapture(p, rec))
}

// stamp formats t as the RFC 3339 UTC text the records hold.
func stamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// timeoutMinutes renders a timeout as minutes, with a decimal for a fraction of one.
func timeoutMinutes(timeout time.Duration) string {
	return strconv.FormatFloat(timeout.Minutes(), 'f', -1, 64)
}

// backUpBaseline moves a non-empty baseline directory to a numbered backup beside it.
// The backup is the first number whose directory and metadata directory are both free.
// The baseline's metadata directory, when it exists, moves to the backup's metadata directory.
// When that move fails, the baseline moves back, so the pair stays together unless the move back fails too.
// An empty baseline directory stays in place.
// The metadata beside it is removed, since it describes no baseline.
func backUpBaseline(baselineDir string) error {
	entries, err := os.ReadDir(baselineDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("drift: read the baseline directory: %w", err)
	}
	if len(entries) == 0 {
		if err := os.RemoveAll(metaDirFor(baselineDir)); err != nil {
			return fmt.Errorf("drift: remove the metadata of the empty baseline: %w", err)
		}
	}
	if len(entries) > 0 {
		backup := nextFreeBackup(baselineDir)
		if err := os.Rename(baselineDir, backup); err != nil {
			return fmt.Errorf("drift: move the existing baseline to %s: %w", backup, err)
		}
		err := os.Rename(metaDirFor(baselineDir), metaDirFor(backup))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			// The baseline moves back so the pair stays together:
			// an absent baseline would make the next capture delete the metadata left behind.
			moveErr := fmt.Errorf("drift: move the existing baseline's metadata to %s: %w", metaDirFor(backup), err)
			if rollbackErr := os.Rename(backup, baselineDir); rollbackErr != nil {
				return errors.Join(moveErr, fmt.Errorf("drift: move the backup %s back to %s: %w", backup, baselineDir, rollbackErr))
			}
			return moveErr
		}
	}
	if err := os.MkdirAll(baselineDir, 0o755); err != nil {
		return fmt.Errorf("drift: create the baseline directory: %w", err)
	}
	return nil
}

// nextFreeBackup returns the backup path of baselineDir with the lowest positive number.
// Neither the backup nor its metadata directory may exist yet.
func nextFreeBackup(baselineDir string) string {
	exists := func(path string) bool {
		_, err := os.Lstat(path)
		return !errors.Is(err, os.ErrNotExist)
	}
	facts := backupFacts{base: filepath.Base(baselineDir)}
	probed := 0
	for {
		n := backupNumber(facts)
		candidate := baselineDir + "." + strconv.Itoa(n)
		if n == probed {
			return candidate
		}
		probed = n
		name := filepath.Base(candidate)
		if exists(candidate) {
			facts.taken = append(facts.taken, name)
		} else if exists(metaDirFor(candidate)) {
			facts.taken = append(facts.taken, metaDirFor(name))
		}
	}
}

// holdsFile reports whether dir holds at least one file at any depth.
func holdsFile(dir string) (bool, error) {
	found := false
	err := filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("drift: scan the baseline directory: %w", err)
	}
	return found, nil
}

// CurrentCapture is how a current capture ended.
type CurrentCapture struct {
	// Dir is the fresh directory under the current-capture directory that the command wrote to.
	Dir string
	// MetaDir is the sibling of Dir that the command's {meta_dir} renders to.
	MetaDir string
	// Log is the command's log file, a sibling of Dir, outside the captured files.
	Log string
	// Passed is true when the command exited 0 within its timeout and wrote at least one file.
	Passed bool
	// Reason says why the capture did not pass: where its command ran, what it printed last, or the refusal of its step.
	// It is empty when the capture passed.
	Reason string
}

// CaptureCurrent runs the declared capture command into a fresh directory under the current-capture directory,
// so a check can diff the current code against the baseline.
// It holds the capture marker from before its gate-slot wait until the end, so a queued capture reads as activity.
// It takes its gate slot first and holds it until it ends,
// and it waits for the capture lock with no bound of its own.
// The command runs while the capture lock is held.
// It writes no capture record and never touches the baseline directory or its backups.
// The result does not pass when the command is refused before it starts, fails, times out or writes no file.
// A refusal covers a dir that is no directory and a command still holding the `{skip_file}` placeholder.
// An error is an I/O failure.
func CaptureCurrent(ctx context.Context, req CaptureRequest) (CurrentCapture, error) {
	p := req.Paths
	dir, err := newCurrentDir(p.CurrentDir, req.Now())
	if err != nil {
		return CurrentCapture{}, err
	}
	result := CurrentCapture{Dir: dir, MetaDir: metaDirFor(dir), Log: dir + ".log"}
	if err := refuseSkipFilePlaceholder(siteCurrentCapture, stepCapture, req.Step.Command); err != nil {
		result.Reason = err.Error()
		return result, nil
	}
	run := stepRun{
		WorktreeDir:   req.WorktreeDir,
		AnchorDir:     req.AnchorDir,
		Name:          stepCapture,
		Step:          req.Step,
		Tent:          req.Tent,
		Pool:          req.Pool,
		WaitDir:       req.WaitDir,
		InheritedSlot: req.InheritedSlot,
		Site:          siteCurrentCapture,
		BaselineDir:   dir,
		MetaDir:       result.MetaDir,
		LogPath:       result.Log,
		Timeout:       req.Timeout,
		Now:           req.Now,
		OnSlot:        func(time.Time) {},
		OnStart:       func(int, time.Time) {},
	}
	marker, err := holdCaptureMarker(p.CaptureMarker)
	if err != nil {
		return result, err
	}
	defer marker.Release()
	slot, err := acquireSlot(ctx, run)
	if err != nil {
		return result, err
	}
	defer slot.release()
	held, err := acquireCaptureLockWaiting(ctx, p.CaptureLock, req.Sleep)
	if err != nil {
		return result, err
	}
	held.MarkLasting()
	defer held.Release()

	run.Slot = slot
	outcome, err := runStep(ctx, run)
	var refusal *stepRefusal
	if errors.As(err, &refusal) {
		result.Reason = refusal.Error()
		return result, nil
	}
	if err != nil {
		return result, err
	}
	report := commandReport(outcome.Dir, result.Log)
	switch {
	case outcome.TimedOut:
		result.Reason = "timed out after " + timeoutMinutes(req.Timeout) + "m" + report
	case outcome.ExitCode != 0:
		result.Reason = "exit " + strconv.Itoa(outcome.ExitCode) + report
	default:
		wrote, err := holdsFile(dir)
		if err != nil {
			return result, err
		}
		if wrote {
			result.Passed = true
		} else {
			result.Reason = noFileReason(dir) + report
		}
	}
	return result, nil
}

// newCurrentDir creates a fresh directory under currentDir, named by the UTC stamp of now and the pid.
// A concurrent capture of this process that took the same name gets a counter suffix.
func newCurrentDir(currentDir string, now time.Time) (string, error) {
	if err := os.MkdirAll(currentDir, 0o755); err != nil {
		return "", fmt.Errorf("drift: create %s: %w", currentDir, err)
	}
	name := now.UTC().Format(stampLayout) + "-" + strconv.Itoa(os.Getpid())
	for n := 1; ; n++ {
		candidate := filepath.Join(currentDir, name)
		if n > 1 {
			candidate += "-" + strconv.Itoa(n)
		}
		err := os.Mkdir(candidate, 0o755)
		if err == nil {
			return candidate, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("drift: create %s: %w", candidate, err)
		}
	}
}

// holdCaptureMarker takes the capture marker at markerPath shared, creating its directory.
// Concurrent captures each hold it,
// and the wait for it has no bound, since an exclusive holder keeps it only for an instant.
func holdCaptureMarker(markerPath string) (*lock.FileLock, error) {
	if err := os.MkdirAll(filepath.Dir(markerPath), 0o755); err != nil {
		return nil, fmt.Errorf("drift: create %s: %w", filepath.Dir(markerPath), err)
	}
	return lock.AcquireReadLock(markerPath)
}

// acquireCaptureLockWaiting takes the capture lock,
// and it waits while another holder keeps it.
// A nil sleep waits for real.
// It has no bound of its own and returns when it holds the lock or ctx ends.
func acquireCaptureLockWaiting(ctx context.Context, lockPath string, sleep func(context.Context, time.Duration) error) (*lock.FileLock, error) {
	if sleep == nil {
		sleep = pacedwait.Sleep
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, fmt.Errorf("drift: create %s: %w", filepath.Dir(lockPath), err)
	}
	wait := captureWaitFloor
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		held, taken, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil {
			return nil, err
		}
		if taken {
			return held, nil
		}
		if err := sleep(ctx, wait); err != nil {
			return nil, err
		}
		wait = min(wait*2, captureWaitCeiling)
	}
}
