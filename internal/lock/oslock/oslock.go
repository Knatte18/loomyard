// Package oslock holds plain advisory file locks, exclusive and shared, with no rule on where a lock file sits.
//
// It suits a lock file in the system temp directory, and depends on none of lym's directory names.
//
// An exclusive holder writes its holder record into the lock file and empties the file before it releases,
// so a bounded wait that runs out can name the process that holds the lock.
// The record says whether the lock is taken for one short step or for as long as the holder's work lasts.
// A shared lock writes no record, since many processes hold it at once.
// A holder is recorded on Linux only.
package oslock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/gofrs/flock"
)

// boundedWaitRetryDelay is the pause between acquisition attempts in a bounded wait for a held lock.
const boundedWaitRetryDelay = 10 * time.Millisecond

// holderCommandLimit bounds the recorded command line, in runes,
// so a long argument cannot fill the refusal that names the holder.
const holderCommandLimit = 200

// Lock is a held file-based advisory lock, exclusive or shared.
// Being an OS file lock, it coordinates across processes.
type Lock struct {
	fl *flock.Flock
	// record is the file opened for writing that holds this holder's record, and nil when none was written.
	// Release empties that file.
	// It is not the locked file when the path was replaced between the take and the open.
	record *os.File
	// holder is what record holds.
	holder Holder
}

// Hold is how long a holder means to keep an exclusive lock.
type Hold string

const (
	// HoldBrief is a lock taken for one short step, which every exclusive lock is until it is marked otherwise.
	HoldBrief Hold = "brief"
	// HoldLasting is a lock kept for as long as the holder's work lasts, such as a daemon's or a run's.
	HoldLasting Hold = "lasting"
)

// Holder names the process that holds an exclusive lock, as the lock file records it.
type Holder struct {
	PID int `json:"pid"`
	// PIDNamespace names the PID namespace PID belongs to, and is empty where none is readable.
	PIDNamespace string `json:"pid_namespace,omitempty"`
	// StartTime is the holder's start time, which tells it from a later process under the same pid.
	// It is empty where none is readable.
	StartTime string `json:"start_time,omitempty"`
	// Command is the holder's command line, with control characters made spaces and cut to a bounded length.
	Command string `json:"command"`
	// Since is when the holder took the lock.
	Since time.Time `json:"since"`
	// Hold is how long the holder means to keep the lock.
	// It is empty in a record of an older build, which does not say.
	Hold Hold `json:"hold,omitempty"`
}

// ReadHolder reads the holder record of the lock file at lockPath.
// It reports false for a path that is absent, a symlink or no regular file.
// It reports false too for an empty file and for one that holds no record that decodes.
// The file of a released lock is empty, as is that of a lock only shared holders hold.
func ReadHolder(lockPath string) (Holder, bool) {
	file, err := openRecordFile(lockPath, os.O_RDONLY)
	if err != nil {
		return Holder{}, false
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil || len(content) == 0 {
		return Holder{}, false
	}
	var holder Holder
	if err := json.Unmarshal(content, &holder); err != nil || holder.PID <= 0 {
		return Holder{}, false
	}
	return holder, true
}

// AcquireWrite acquires an exclusive lock on the file at lockPath, blocking until available.
func AcquireWrite(lockPath string) (*Lock, error) {
	fl := flock.New(lockPath)
	if err := fl.Lock(); err != nil {
		return nil, fmt.Errorf("acquire write lock: %w", err)
	}
	return recordedLock(fl, lockPath), nil
}

// AcquireWriteContext acquires an exclusive lock on the file at lockPath, blocking until available or until ctx ends.
// After ctx ends a wait, the lock may still be taken once it comes free, and is then let go of at once.
func AcquireWriteContext(ctx context.Context, lockPath string) (*Lock, error) {
	if ctx.Done() == nil {
		return AcquireWrite(lockPath)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("acquire write lock: %w", err)
	}
	type acquisition struct {
		lock *Lock
		err  error
	}
	acquired := make(chan acquisition, 1)
	go func() {
		lock, err := AcquireWrite(lockPath)
		acquired <- acquisition{lock: lock, err: err}
	}()
	select {
	case got := <-acquired:
		return got.lock, got.err
	case <-ctx.Done():
		// A blocked flock cannot be interrupted, so it may still get the lock after ctx ends.
		go func() {
			if got := <-acquired; got.err == nil {
				_ = got.lock.Release()
			}
		}()
		return nil, fmt.Errorf("acquire write lock: %w", ctx.Err())
	}
}

// TryAcquireWrite attempts to acquire an exclusive lock on the file at lockPath without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when already held (not an error).
func TryAcquireWrite(lockPath string) (*Lock, bool, error) {
	fl := flock.New(lockPath)
	locked, err := fl.TryLock()
	if err != nil {
		return nil, false, fmt.Errorf("try acquire write lock: %w", err)
	}
	if !locked {
		return nil, false, nil
	}
	return recordedLock(fl, lockPath), true, nil
}

// AcquireWriteWithin acquires an exclusive lock on the file at lockPath, waiting at most wait for it.
// It reports (lock, true, nil) on success.
// It reports (nil, false, nil) when the lock is still held once wait runs out, and that is not an error.
// A free lock is acquired however short wait is.
func AcquireWriteWithin(lockPath string, wait time.Duration) (*Lock, bool, error) {
	fl := flock.New(lockPath)
	// TryLockContext makes no attempt under a context that has already ended.
	// On a busy machine a short wait can run out before the first attempt.
	locked, err := fl.TryLock()
	if err == nil && !locked {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		_, err = fl.TryLockContext(ctx, boundedWaitRetryDelay)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("acquire write lock within %s: %w", wait, err)
	}
	return recordedLock(fl, lockPath), true, nil
}

// AcquireRead acquires a shared lock on the file at lockPath, blocking until available.
func AcquireRead(lockPath string) (*Lock, error) {
	fl := flock.New(lockPath)
	if err := fl.RLock(); err != nil {
		return nil, fmt.Errorf("acquire read lock: %w", err)
	}
	return &Lock{fl: fl}, nil
}

// TryAcquireRead attempts to acquire a shared lock on the file at lockPath without blocking.
// It reports (lock, true, nil) on success, and (nil, false, nil) when an exclusive holder has it (not an error).
func TryAcquireRead(lockPath string) (*Lock, bool, error) {
	fl := flock.New(lockPath)
	locked, err := fl.TryRLock()
	if err != nil {
		return nil, false, fmt.Errorf("try acquire read lock: %w", err)
	}
	if !locked {
		return nil, false, nil
	}
	return &Lock{fl: fl}, true, nil
}

// MarkLasting records that the holder keeps the lock for as long as its work lasts, and not for one short step.
// Mark the lock of a daemon or a run, and any other whose holder may rightly keep it for many minutes.
// A lock with no holder record stays without one.
func (l *Lock) MarkLasting() {
	if l.record == nil {
		return
	}
	l.holder.Hold = HoldLasting
	// A record that cannot be rewritten names no holder, which costs a reader the note and the holder nothing.
	_ = writeHolder(l.record, l.holder)
}

// Release empties the holder record it wrote and gives up the lock, so that another holder can acquire it.
// A record that cannot be emptied stays until the next exclusive holder overwrites it.
func (l *Lock) Release() error {
	if l.record != nil {
		_ = l.record.Truncate(0)
		_ = l.record.Close()
		l.record = nil
	}
	if err := l.fl.Unlock(); err != nil {
		return fmt.Errorf("release lock: %w", err)
	}
	return nil
}

// recordedLock returns the lock fl holds on the file at lockPath, with this process recorded in the file as its holder.
// It creates no file, so a lock file removed since the take gets no record.
// The lock stays held when its record cannot be written, with no holder to name.
func recordedLock(fl *flock.Flock, lockPath string) *Lock {
	file, err := openRecordFile(lockPath, os.O_WRONLY)
	if err != nil {
		return &Lock{fl: fl}
	}
	// Either fact is empty where it cannot be read.
	namespace, _ := proc.PIDNamespace()
	startTime, _ := proc.StartTime(os.Getpid())
	holder := Holder{
		PID:          os.Getpid(),
		PIDNamespace: namespace,
		StartTime:    startTime,
		Command:      CommandLine(os.Args),
		Since:        time.Now().UTC(),
		Hold:         HoldBrief,
	}
	if err := writeHolder(file, holder); err != nil {
		_ = file.Close()
		return &Lock{fl: fl}
	}
	return &Lock{fl: fl, record: file, holder: holder}
}

// writeHolder replaces the content of the held lock file with holder.
func writeHolder(file *os.File, holder Holder) error {
	content, err := json.Marshal(holder)
	if err != nil {
		return err
	}
	if err := file.Truncate(0); err != nil {
		return err
	}
	_, err = file.WriteAt(content, 0)
	return err
}

// CommandLine joins args into one line and makes each control character a space.
// A long line is cut to the length a holder record bounds its command to, and marked with an ellipsis.
func CommandLine(args []string) string {
	line := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.Join(args, " ")))
	if len(line) <= holderCommandLimit {
		return string(line)
	}
	return string(line[:holderCommandLimit]) + "…"
}
