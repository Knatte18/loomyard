// detachspans.go records how long each capped gate call waited on its run, and reads those waits back for a strand,
// so a session's time limit can leave out the time the session spent waiting on gate calls.

package gatecli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// waitsDirName is the subdirectory of a run directory that holds one record per call that waited on the run.
const waitsDirName = "waits"

// callWait is one call's wait on a run.
type callWait struct {
	// Strand is the full name of the strand that made the call.
	Strand string `json:"strand"`
	// Start is when the call began.
	Start time.Time `json:"start"`
	// Until is the latest the call can still be waiting, which bounds a call killed before it wrote End.
	Until time.Time `json:"until"`
	// End is when the call stopped waiting, zero while it waits.
	End time.Time `json:"end"`
}

// recordCallWait records that a call of strand, begun at start, waits on the run no later than until.
// The returned function records that the call stopped waiting.
// A write that fails is logged.
// A failed first write leaves the wait uncounted, and a failed end write leaves it counted up to until.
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

// CallWaitsIn returns a reader of the spans in which one strand's capped gate calls waited in the worktree at anchorPath.
// The reader returns, sorted by start, the spans of the strand's calls that overlap the window from to.
// A call that started a run and a call that joined one each count for their own strand.
// A call's span runs from its start to its return.
// One with no recorded return runs until to or until the call's own deadline, whichever comes first.
// An empty strand, a missing directory and a record that cannot be read yield no span.
// Bound: a call that runs its tiers in its own process, as a `--wait` call does, records no wait and adds no span.
func CallWaitsIn(anchorPath string) func(strand string, from, to time.Time) []pauserecord.Interval {
	root := filepath.Join(gateslot.WaitDir(anchorPath), detachDirName)
	return func(strand string, from, to time.Time) []pauserecord.Interval {
		if strand == "" {
			return nil
		}
		paths, err := filepath.Glob(filepath.Join(root, "*", "*", waitsDirName, "*.json"))
		if err != nil {
			return nil
		}
		var spans []pauserecord.Interval
		for _, path := range paths {
			if span, ok := waitSpan(path, strand, from, to); ok {
				spans = append(spans, span)
			}
		}
		slices.SortFunc(spans, func(a, b pauserecord.Interval) int { return a.Start.Compare(b.Start) })
		return spans
	}
}

// waitSpan returns the span of the wait recorded at path.
// It reports false unless the wait is a call of strand whose span overlaps the window from to.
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
