// passpanic.go halts a run whose pass panicked, and re-execs the dobby once nothing is in flight.
// A pass that exits PassExitPanicked may leave file locks held that only the end of the process image frees.
// The dobby then marks its run halted in RunState.PassPanic.
// It re-execs through Deps.Reexec once no other pass is in flight; no pass starts till then.
// The halt holds against every trigger, a parked run's resume included.
// It lifts once batten's status file is written past the baseline a later image records.

package dobbyengine

import (
	"context"
	"fmt"
	"time"
)

// PassPanic is the dobby's mark of a run whose pass panicked.
// It halts the run: no trigger gives the run a pass until batten's status file is written past the mark's baseline.
type PassPanic struct {
	// At is when the dobby read the panicked pass's exit, and Error is the error text the pass left.
	At    time.Time `json:"at"`
	Error string    `json:"error,omitempty"`
	// Baseline is the modification time of batten's status file that a later write must pass to lift the halt.
	// It is zero for a run with no status file.
	// It stays nil while the process image that ran the panicked pass runs:
	// a goroutine of that pass may still write the file.
	// The first tick of a later image records it.
	Baseline *time.Time `json:"baseline,omitempty"`
}

// panicHalt decides, for one listed run and its mark, whether the mark still halts the run, and the mark to keep.
// panickedHere reports that the panicked pass ran in this process image.
// A mark from an earlier image takes the run's current status time as its baseline,
// and a status write past the baseline lifts the halt, which keeps no mark.
func panicHalt(mark *PassPanic, run RunView, panickedHere bool) (halts bool, next *PassPanic) {
	switch {
	case mark == nil:
		return false, nil
	case panickedHere:
		return true, mark
	case mark.Baseline == nil:
		based := *mark
		based.Baseline = &run.StatusModified
		return true, &based
	case run.StatusModified.After(*mark.Baseline):
		return false, nil
	}
	return true, mark
}

// settlePanicHalts applies panicHalt to every listed run and records each mark it changed.
// It returns the slugs a mark still halts, and logs each halt a status write lifted.
func (d *daemon) settlePanicHalts(now time.Time, runs []RunView, current State) (map[string]bool, error) {
	halted := map[string]bool{}
	changed := map[string]*PassPanic{}
	for _, run := range runs {
		mark := current.Runs[run.Slug].PassPanic
		halts, next := panicHalt(mark, run, d.panickedHere[run.Slug])
		if halts {
			halted[run.Slug] = true
		}
		if next != mark {
			changed[run.Slug] = next
		}
	}
	if len(changed) == 0 {
		return halted, nil
	}
	for slug, next := range changed {
		if next == nil {
			d.logLine(now, "run "+slug+": its batten status moved on, so the halt of its panicked pass lifts")
		}
	}
	return halted, UpdateState(d.geom.StatePath, func(s *State) error {
		for slug, next := range changed {
			rs, found := s.Runs[slug]
			if !found {
				continue
			}
			rs.PassPanic = next
			s.Runs[slug] = rs
		}
		return nil
	})
}

// owePanicReexec remembers that a pass of slug panicked in this process image.
// It owes the re-exec that ends the image, and holds every pass until then.
// A nil Deps.Reexec owes none and holds nothing.
func (d *daemon) owePanicReexec(slug string) {
	if d.panickedHere == nil {
		d.panickedHere = map[string]bool{}
	}
	d.panickedHere[slug] = true
	if d.deps.Reexec == nil {
		return
	}
	d.reexecOwed, d.passesHeld = true, true
}

// panickedPassHalted logs and notices the halt of slug, whose pass panicked with errText.
func (d *daemon) panickedPassHalted(slug, errText string, at time.Time) {
	d.logLine(at, "pass "+slug+" panicked: "+oneLine(errText)+"; the run halts")
	d.post(d.tickCtx, fmt.Sprintf("%s: a batten pass panicked: %s; the dobby halts the run and re-execs once no other pass is in flight, "+
		"which frees the locks the pass held; way forward: fix the cause the stack in the dobby's trace log names, then run lym batten run %s", slug, errText, slug))
}

// reexecWhenIdle re-execs the dobby once nothing a re-exec would cut short is in flight:
// a teardown, a build cache trim, a board squash, an archive tag expiry or a pass.
// It re-execs at once when a panicked pass owes it; the goroutines of that pass count as no flight.
// Otherwise it re-execs only through the binary check onto a changed binary.
func (d *daemon) reexecWhenIdle(ctx context.Context) {
	if d.teardown != nil || d.cacheTrim != nil || d.boltSquash != nil || d.archiveTagExpiry != nil || len(d.flights) != 0 {
		return
	}
	if d.reexecOwed {
		d.reexecForPanic(ctx)
		return
	}
	d.deps.CheckBinary(
		func() { d.logOwn(d.deps.Now(), "re-exec onto the changed lym binary") },
		func(err error) {
			d.reexecFailed = true
			d.logOwn(d.deps.Now(), fmt.Sprintf("re-exec failed: %v; the dobby keeps running", err))
			d.post(ctx, fmt.Sprintf("%s: the dobby could not re-exec onto the changed lym binary: %v; it keeps running on the old binary; way forward: fix the binary, then run lym beam stop and lym beam start", d.geom.WorktreeName, err))
		},
	)
}

// reexecForPanic re-execs the dobby onto its binary.
// The end of the image a pass panicked in frees the locks that pass held.
// A failed re-exec is logged and noticed; the dobby keeps running, and the passes are no longer held.
func (d *daemon) reexecForPanic(ctx context.Context) {
	d.deps.Reexec(
		func() { d.logOwn(d.deps.Now(), "re-exec to free the locks of a panicked pass") },
		func(err error) {
			d.reexecOwed, d.reexecFailed = false, true
			d.logOwn(d.deps.Now(), fmt.Sprintf("re-exec after a panicked pass failed: %v; the dobby keeps running", err))
			d.post(ctx, fmt.Sprintf("%s: the dobby could not re-exec after a pass panicked: %v; the locks that pass held stay held; way forward: run lym beam stop, then lym beam start", d.geom.WorktreeName, err))
		},
	)
}
