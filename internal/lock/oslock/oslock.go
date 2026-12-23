// Package oslock holds plain advisory file locks, exclusive and shared, with no rule on where a lock file sits.
//
// The lock package builds every lym lock on these and adds its refusal of a lock file in a tracked tree.
// That refusal reads lym's directory names.
// A package whose lock files sit only in the system temp directory takes its locks here and imports none of them.
//
// An exclusive holder writes its holder record into the lock file and empties the file before it releases,
// so a bounded wait that runs out can name the process that holds the lock.
// A shared lock writes no record, since many processes hold it at once.
// A holder is recorded on Linux only.
//
// The package imports only the standard library, gofrs/flock and the process facts of internal/proc.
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

// boundedWaitRetryDelay is the pause between acquisition attempts while a bounded wait polls a held lock.
const boundedWaitRetryDelay = 10 * time.Millisecond

// holderCommandLimit bounds the recorded command line, in runes,
// so a long argument cannot fill the refusal that names the holder.
const holderCommandLimit = 200

// Lock is a held file-based advisory lock, exclusive or shared.
// Being an OS file lock, it coordinates across processes, since each lym command runs as one short-lived process.
type Lock struct {
	fl *flock.Flock
	// record is the file opened for writing that holds this holder's record, and nil when none was written.
	// Release empties that file.
	// It is not the locked file when the path was replaced between the take and the open.
	record *os.File
}

// Holder names the process that holds an exclusive lock, as the lock file records it.
type Holder struct {
	// PID is the holder's process id.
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
	return &Lock{fl: fl, record: recordHolderAt(lockPath)}, nil
}

// AcquireWriteContext acquires an exclusive lock on the file at lockPath, blocking until available or until ctx ends.
// A wait that ctx ends returns ctx's error, wrapped.
// The operating system's own wait then goes on in the background until the lock comes free, and lets go of it at once.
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
		// A blocked flock cannot be interrupted, so the goroutine is left to it and the lock it may still get is released.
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
	return &Lock{fl: fl, record: recordHolderAt(lockPath)}, true, nil
}

// AcquireWriteWithin acquires an exclusive lock on the file at lockPath, waiting at most wait for it.
// It reports (lock, true, nil) on success.
// It reports (nil, false, nil) when the lock is still held once wait runs out, and that is not an error.
func AcquireWriteWithin(lockPath string, wait time.Duration) (*Lock, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	fl := flock.New(lockPath)
	_, err := fl.TryLockContext(ctx, boundedWaitRetryDelay)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("acquire write lock within %s: %w", wait, err)
	}
	return &Lock{fl: fl, record: recordHolderAt(lockPath)}, true, nil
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

// recordHolderAt writes this process's holder record into the held lock file at lockPath.
// It returns the file opened for writing, which the lock keeps to clear the record on release.
// It creates no file, so a lock file removed since the take gets no record.
// A record that cannot be written returns nil: the lock stays held, and a refusal cannot name its holder.
func recordHolderAt(lockPath string) *os.File {
	file, err := openRecordFile(lockPath, os.O_WRONLY)
	if err != nil {
		return nil
	}
	if err := writeHolder(file); err != nil {
		_ = file.Close()
		return nil
	}
	return file
}

// writeHolder replaces the content of the held lock file with this process's holder record.
func writeHolder(file *os.File) error {
	// Either fact is empty where it cannot be read.
	namespace, _ := proc.PIDNamespace()
	startTime, _ := proc.StartTime(os.Getpid())
	content, err := json.Marshal(Holder{
		PID:          os.Getpid(),
		PIDNamespace: namespace,
		StartTime:    startTime,
		Command:      holderCommand(os.Args),
		Since:        time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	if err := file.Truncate(0); err != nil {
		return err
	}
	_, err = file.WriteAt(content, 0)
	return err
}

// holderCommand joins args into one line and makes each control character a space.
// A line past holderCommandLimit runes is cut there and marked with an ellipsis.
func holderCommand(args []string) string {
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
