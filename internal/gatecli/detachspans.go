// detachspans.go records how long each capped gate call waited on its run, and reads those waits back for a strand.

package gatecli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// waitsDirName is the subdirectory of a run directory that holds one record per call that waited on the run.
const waitsDirName = "waits"

// callWait is one call's wait on a run.
type callWait struct {
	// Strand is the full name of the strand that made the call.
	Strand string    `json:"strand"`
	Start  time.Time `json:"start"`
	// Until is the latest the call can still be waiting, which bounds a call that has no return recorded.
	Until time.Time `json:"until"`
	// End is when the call stopped waiting, zero while it waits.
	End time.Time `json:"end"`
}

// recordCallWait records that a call of strand, begun at start, waits on the run no later than until.
// The returned function records that the call stopped waiting.
// A failed write is only logged.
// A failed first write leaves the wait uncounted.
// Without a recorded stop, the wait counts up to until.
func (d detachRun) recordCallWait(strand string, start, until time.Time) (ended func()) {
	path := d.path(filepath.Join(waitsDirName, fmt.Sprintf("%d-%d.json", start.UnixNano(), os.Getpid())))
	wait := callWait{Strand: strand, Start: start, Until: until}
	write := func() {
		if err := writeCallWait(path, wait); err != nil {
			logger.Warn("gate test: could not record the call's wait", "path", path, "cause", err)
		}
	}
	write()
	return func() {
		wait.End = time.Now()
		write()
	}
}

// writeCallWait writes wait to path, creating the directory of path.
func writeCallWait(path string, wait callWait) error {
	data, err := json.Marshal(wait)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsx.AtomicWriteBytes(path, data)
}

// CallWaitsIn returns a reader of the spans in which one strand's capped gate calls waited in location's worktree.
// The reader returns the spans of the strand's calls that overlap the window from to, sorted by start.
// A span runs from the call's start to its return.
// A call with no recorded return runs until to or until the call's own deadline, whichever comes first.
// An empty strand yields no spans, and neither does a missing directory or a record that cannot be read.
// A call that runs its tiers in its own process records no wait and adds no span.
func CallWaitsIn(location *lymcwd.Location) func(strand string, from, to time.Time) []pauserecord.Interval {
	roots := []string{
		filepath.Join(gateslot.WaitDir(location.AnchorPath()), detachDirName),
		fabriclayout.TentRunsDir(location.HubPath, location.WorktreeName),
	}
	return func(strand string, from, to time.Time) []pauserecord.Interval {
		if strand == "" {
			return nil
		}
		var spans []pauserecord.Interval
		for _, root := range roots {
			paths, err := filepath.Glob(filepath.Join(root, "*", "*", waitsDirName, "*.json"))
			if err != nil {
				return nil
			}
			for _, path := range paths {
				if span, ok := waitSpan(path, strand, from, to); ok {
					spans = append(spans, span)
				}
			}
		}
		slices.SortFunc(spans, func(a, b pauserecord.Interval) int { return a.Start.Compare(b.Start) })
		return spans
	}
}

// waitSpan returns the span of the wait recorded at path.
// It reports whether the wait is a call of strand whose span overlaps the window from to.
func waitSpan(path, strand string, from, to time.Time) (pauserecord.Interval, bool) {
	// A record last written before the window is a call that ended before it, so it is not read.
	info, err := os.Stat(path)
	if err != nil || !info.ModTime().After(from) {
		return pauserecord.Interval{}, false
	}
	wait, found := readRunFile[callWait](path)
	if !found || wait.Strand != strand {
		return pauserecord.Interval{}, false
	}
	span := pauserecord.Interval{Start: wait.Start, End: wait.End}
	if span.End.IsZero() {
		span.End = to
		if wait.Until.Before(to) {
			span.End = wait.Until
		}
	}
	return span, span.End.After(span.Start) && span.End.After(from) && span.Start.Before(to)
}
