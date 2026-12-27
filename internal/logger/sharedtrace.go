// sharedtrace.go moves a finished process's trace into a file that many commands share, and reads one trace back out.
// A shared file holds each command as one block: its header line and then its records.

package logger

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
)

// sharedLockName is the lock file in a logs directory that serializes the writes to its shared files.
const sharedLockName = "trace-shared.lock"

// sharedLockWait bounds how long an exiting process waits for that lock.
const sharedLockWait = 2 * time.Second

// headerPrefix opens every header line, and no other line of a trace.
const headerPrefix = "command="

var (
	sharedFilePattern = regexp.MustCompile(`^trace-shared-\d{8}-[A-Za-z0-9._-]+\.log$`)
	// headerTracePattern finds the trace id in a header line; the arguments before it may hold a lookalike.
	headerTracePattern = regexp.MustCompile(`^.* trace=([0-9a-f]{16}) pid=\d+ worktree_root=`)
	unsafeNamePattern  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// ShareTraceFile moves this process's trace file into the shared file of name for the current UTC day.
// The process's own file is then gone, and a later record opens a new one.
// The own file stays when the shared file has no room for it under the size cap, or when it has a heap report.
// A process with no trace file changes nothing.
func ShareTraceFile(name string) error {
	sinkMu.Lock()
	defer sinkMu.Unlock()

	if !sinkOK {
		return nil
	}
	if _, err := os.Stat(sinkPath + HeapReportFileSuffix); err == nil {
		return nil
	}
	block, err := os.ReadFile(sinkPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// A file recreated after its directory moved away has no header, and would read as part of the block before it.
	if !bytes.HasPrefix(block, []byte(headerPrefix)) {
		block = append([]byte(headerLine()), block...)
	}
	shared, err := appendShared(filepath.Join(sinkDir, sharedFileName(name, time.Now())), block)
	if err != nil || !shared {
		return err
	}
	if err := os.Remove(sinkPath); err != nil {
		return err
	}
	sinkArmed, sinkOK, sinkPath = false, false, ""
	sinkBytesWritten, sinkTruncated = 0, false
	return nil
}

// sharedFileName returns the name of the shared file of name for the UTC day of at.
func sharedFileName(name string, at time.Time) string {
	return fmt.Sprintf("trace-shared-%s-%s.log", at.UTC().Format("20060102"), unsafeNamePattern.ReplaceAllString(name, "-"))
}

// appendShared appends block whole to the shared file at path and reports whether it did.
// The block starts on a line of its own, also when the file ends mid-line.
// It reports false when the file would pass the size cap.
func appendShared(path string, block []byte) (bool, error) {
	held, locked, err := lock.AcquireWriteLockWithin(filepath.Join(filepath.Dir(path), sharedLockName), sharedLockWait)
	if err != nil {
		return false, err
	}
	if !locked {
		return false, fmt.Errorf("the lock of the shared trace files was held for %s", sharedLockWait)
	}
	defer held.Release()

	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := file.ReadAt(last, info.Size()-1); err != nil {
			return false, err
		}
		if last[0] != '\n' {
			block = append([]byte("\n"), block...)
		}
	}
	if info.Size()+int64(len(block)) > sinkMaxBytes {
		return false, nil
	}
	if _, err := file.Write(block); err != nil {
		return false, errors.Join(err, file.Truncate(info.Size()))
	}
	return true, nil
}

// TraceContent returns what the trace file at path holds of the trace traceID.
// That is the whole file, or for a shared file the blocks of that trace alone.
func TraceContent(path, traceID string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil || !sharedFilePattern.MatchString(filepath.Base(path)) {
		return data, err
	}
	return traceBlocks(data, traceID), nil
}

// traceBlocks returns the blocks of the trace traceID in data, the content of a shared file.
func traceBlocks(data []byte, traceID string) []byte {
	var blocks []byte
	wanted := false
	for line := range bytes.Lines(data) {
		if bytes.HasPrefix(line, []byte(headerPrefix)) {
			match := headerTracePattern.FindSubmatch(line)
			wanted = match != nil && string(match[1]) == traceID
		}
		if wanted {
			blocks = append(blocks, line...)
		}
	}
	return blocks
}
