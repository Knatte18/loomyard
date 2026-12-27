// retention.go implements the trace-file retention sweep: it deletes old and surplus trace files from a directory.
// It also lists the files of one trace.
// The sweep stays independent of the durable sink and of trace identity.

package logger

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
)

const traceFileTimestampLayout = "20060102T150405Z"

// HeapReportFileSuffix, appended to a trace file's path, names the heap report of the process that wrote the trace.
const HeapReportFileSuffix = ".heap.json"

// sweepStampName is the file in a logs directory whose modification time is that of the last rate-limited sweep.
const sweepStampName = "trace-sweep.stamp"

// sweepInterval is the least time between two rate-limited sweeps of one directory.
const sweepInterval = time.Hour

// writerStartSlack is how long after a file's last write a process may seem to have started and still be its writer.
// A process's start is computed from the clock, which may have been adjusted since the write.
const writerStartSlack = time.Minute

var traceFilePattern = regexp.MustCompile(`^trace-(\d{8}T\d{6}Z)-([0-9a-f]{16})-(\d+)\.log$`)

// TraceFilesFor lists the files in dir that hold lines of the trace traceID, as absolute paths.
// The files of single processes come first, the oldest first, and then the shared files.
// A shared file holds other traces too, so a reader must pick out the trace's own lines.
// An absent dir or a trace with no file yields an empty list and no error.
// A shared file that cannot be read is left out, and the paths found are then returned beside an error.
func TraceFilesFor(dir, traceID string) ([]string, error) {
	files, err := ProcessTraceFilesFor(dir, traceID)
	if err != nil {
		return nil, err
	}
	shared, err := filesNamed(dir, sharedFilePattern.MatchString)
	if err != nil {
		return nil, err
	}
	var unread []error
	for _, path := range shared {
		content, err := TraceContent(path, traceID)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				unread = append(unread, err)
			}
			continue
		}
		if len(content) > 0 {
			files = append(files, path)
		}
	}
	return files, errors.Join(unread...)
}

// ProcessTraceFilesFor lists the files in dir that single processes of the trace traceID wrote.
// The paths are absolute, the oldest first.
// A file that several traces share is not among them.
// An absent dir or a trace with no such file yields an empty list and no error.
func ProcessTraceFilesFor(dir, traceID string) ([]string, error) {
	return filesNamed(dir, func(name string) bool {
		match := traceFilePattern.FindStringSubmatch(name)
		return match != nil && match[2] == traceID
	})
}

// filesNamed returns the absolute paths of the files in dir whose names satisfy wanted, in name order.
// An absent dir yields none and no error.
func filesNamed(dir string, wanted func(name string) bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if !entry.IsDir() && wanted(entry.Name()) {
			paths = append(paths, filepath.Join(absDir, entry.Name()))
		}
	}
	return paths, nil
}

// RetentionBounds holds the limits that decide which trace files the retention sweep deletes.
// Count is how many trace groups with no live file to keep, newest first.
// MaxAge is how long a file whose process has ended may go unwritten before it is deleted.
type RetentionBounds struct {
	Count  int
	MaxAge time.Duration
}

// DefaultRetentionBounds returns the compiled-in bounds for a sweep that has no configured bounds.
func DefaultRetentionBounds() RetentionBounds {
	return RetentionBounds{Count: 200, MaxAge: 14 * 24 * time.Hour}
}

// traceGroup holds the files within the age bound that share one trace id and whose processes have ended.
// activity is the newest activity time among them,
// and live reports whether the process of another file of the trace still runs.
type traceGroup struct {
	paths    []string
	activity time.Time
	live     bool
}

// sweepReads holds what a sweep reads from outside its directory listing.
type sweepReads struct {
	now  time.Time
	stat func(path string) (fs.FileInfo, error)
	// writerLives reports whether the process pid runs and is the one that last wrote a file at written.
	writerLives func(pid int, written time.Time) bool
}

// Sweep deletes the trace files in dir that fall outside bounds.
// A file's activity time is its mtime, or the timestamp in its name when its stat fails.
// A file is live while the process that wrote it runs, and a live file is never deleted.
// A later process under the same pid, one that started after the file's last write, does not make it live.
// Any other file idle for longer than bounds.MaxAge is deleted, whatever else its trace holds.
// The files left that share a trace id form a trace group.
// Of the groups with no live file, the bounds.Count with the newest activity time are kept whole,
// and the files of the rest are deleted.
// A heap report, named by its trace file's name and a suffix, is judged as a file of its trace.
// A shared file is bound by its age alone.
// Other files, and subdirectories, are untouched.
// Failed deletes are ignored, and an empty or absent directory returns nil.
func Sweep(dir string, bounds RetentionBounds) error {
	return sweep(dir, bounds, currentReads())
}

// SweepIfDue deletes the trace files in dir that fall outside the bounds, unless a call swept it within the last hour.
// It calls bounds only when it sweeps.
func SweepIfDue(dir string, bounds func() RetentionBounds) error {
	stamp := filepath.Join(dir, sweepStampName)
	now := time.Now()
	if info, err := os.Stat(stamp); err == nil {
		// A stamp from the future, left by a clock since set back, must not hold the sweep off.
		if age := now.Sub(info.ModTime()); age >= 0 && age < sweepInterval {
			return nil
		}
	}
	if err := os.WriteFile(stamp, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return err
	}
	return Sweep(dir, bounds())
}

// SweepDir applies the retention bounds to dir at the current time and returns the paths to delete, sorted.
// It deletes them only when apply is true, so a dry run and an apply list the same paths.
// Failed deletes are ignored, and an empty or absent directory returns no paths.
func SweepDir(dir string, bounds RetentionBounds, apply bool) ([]string, error) {
	doomed := planSweep(dir, bounds, currentReads())
	if apply {
		removePaths(doomed)
	}
	return doomed, nil
}

// currentReads returns the reads of a sweep that runs now on this machine.
func currentReads() sweepReads {
	return sweepReads{now: time.Now(), stat: os.Stat, writerLives: writerLives}
}

// writerLives reports whether the process pid runs and had started when a file was last written at written.
// A running process whose start cannot be read counts as the writer.
func writerLives(pid int, written time.Time) bool {
	if !proc.IsAlive(pid) {
		return false
	}
	started, ok := proc.CreationTime(pid)
	return !ok || !started.After(written.Add(writerStartSlack))
}

// sweep deletes the trace files in dir that fall outside bounds, judged by reads.
// Failed deletes are ignored, and it always returns nil.
func sweep(dir string, bounds RetentionBounds, reads sweepReads) error {
	removePaths(planSweep(dir, bounds, reads))
	return nil
}

// planSweep decides which trace files a sweep deletes and returns their paths, sorted, without deleting anything.
func planSweep(dir string, bounds RetentionBounds, reads sweepReads) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	cutoff := reads.now.Add(-bounds.MaxAge)
	groups := make(map[string]*traceGroup)
	var doomed []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if sharedFilePattern.MatchString(entry.Name()) {
			if info, err := reads.stat(path); err == nil && info.ModTime().Before(cutoff) {
				doomed = append(doomed, path)
			}
			continue
		}
		match := traceFilePattern.FindStringSubmatch(strings.TrimSuffix(entry.Name(), HeapReportFileSuffix))
		if match == nil {
			continue
		}
		activity, err := time.Parse(traceFileTimestampLayout, match[1])
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(match[3])
		if err != nil {
			continue
		}
		if info, err := reads.stat(path); err == nil {
			activity = info.ModTime()
		}

		group := groups[match[2]]
		if group == nil {
			group = &traceGroup{}
			groups[match[2]] = group
		}
		switch {
		case reads.writerLives(pid, activity):
			group.live = true
		case activity.Before(cutoff):
			doomed = append(doomed, path)
		default:
			group.paths = append(group.paths, path)
			if activity.After(group.activity) {
				group.activity = activity
			}
		}
	}
	doomed = append(doomed, surplusFiles(groups, bounds.Count)...)
	sort.Strings(doomed)
	return doomed
}

// surplusFiles returns the files of the groups that are not live and not among the keep most recently active.
func surplusFiles(groups map[string]*traceGroup, keep int) []string {
	var ranked []*traceGroup
	for _, group := range groups {
		if !group.live && len(group.paths) > 0 {
			ranked = append(ranked, group)
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		return ranked[i].activity.After(ranked[j].activity)
	})
	var surplus []string
	for _, group := range ranked[min(max(keep, 0), len(ranked)):] {
		surplus = append(surplus, group.paths...)
	}
	return surplus
}

// removePaths deletes the files at paths and ignores failed deletes.
func removePaths(paths []string) {
	for _, path := range paths {
		_ = os.Remove(path)
	}
}
