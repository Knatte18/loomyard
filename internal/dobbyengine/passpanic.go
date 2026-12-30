// passpanic.go halts a run whose pass panicked, against every trigger, a parked run's resume included,
// and re-execs the dobby once nothing is in flight,
// since a panicked pass may leave file locks held that only the end of the process image frees.
// A pass given up because it did not end is handled as a panicked one throughout.

package dobbyengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// PassPanic is the dobby's mark of a run whose pass panicked or was given up.
// It halts the run: no trigger gives the run a pass until batten's status file is written past the mark's baseline.
type PassPanic struct {
	// At is when the dobby read the panicked pass's exit, and Error is the error text the pass left.
	At    time.Time `json:"at"`
	Error string    `json:"error,omitempty"`
	// Baseline is the modification time of batten's status file that a later write must pass to lift the halt.
	// It is zero for a run with no status file.
	// It stays nil while the process image that ran the panicked pass runs:
	// a goroutine of that pass may still write the file.
	// It also stays nil while the run's detached shed loop runs, since each step of that loop writes the file.
	// The first tick of a later image that finds no such loop records it.
	Baseline *time.Time `json:"baseline,omitempty"`
}

// panicRecovery is what a dobby keeps of the passes that panicked: the re-exec and the marks they owe.
// Its zero value is that of a process image in which no pass panicked.
type panicRecovery struct {
	// reexecOwed reports that a pass panicked, or a pass or a leftover teardown was given up, in this process image,
	// so the dobby owes a re-exec once no pass is in flight.
	reexecOwed bool
	// panicReexecRetryAt is when the owed re-exec is next tried after a failed attempt, zero before one failed.
	panicReexecRetryAt time.Time
	// panicReexecYield reports that a failed attempt owes the passes a probe tick, through which the re-exec holds none.
	panicReexecYield bool
	// panicHeldSince is when the owed re-exec's hold on the passes started, zero while it holds none and none was lifted.
	// panicHoldLifted reports that this hold reached its bound and its line was logged.
	panicHeldSince  time.Time
	panicHoldLifted bool
	// owedPanicMarks holds, by slug, the mark of each panicked pass that the state record has not taken yet.
	owedPanicMarks map[string]PassPanic
	// panickedHere holds the slugs whose pass panicked in this process image, whose goroutines may still run.
	panickedHere map[string]bool
	// panicHalted holds the slugs a panicked pass halts, as the tick's pass step read them.
	panicHalted map[string]bool
}

// panicHalt decides, for one listed run and its mark, whether the mark still halts the run, and the mark to keep.
// panickedHere reports that the panicked pass ran in this process image.
// A mark from an earlier image takes the run's current status time as its baseline once the run's shed loop has ended,
// and a status write past the baseline lifts the halt, which keeps no mark.
func panicHalt(mark *PassPanic, run RunView, panickedHere bool) (halts bool, next *PassPanic) {
	switch {
	case mark == nil:
		return false, nil
	case panickedHere, mark.Baseline == nil && run.LoopLockHeld:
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

// settlePanicHalts decides for every listed run whether its mark still halts it, and records each mark that changes.
// It returns the slugs a mark still halts, a mark not yet written included, and logs each halt a status write lifted.
func (d *daemon) settlePanicHalts(now time.Time, runs []RunView, current State) (map[string]bool, error) {
	halted := map[string]bool{}
	for slug := range d.owedPanicMarks {
		halted[slug] = true
	}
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
			d.logLine(now, "run "+slug+": its batten status moved on, so the halt of its pass lifts")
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
// It owes the re-exec that ends the image.
func (d *daemon) owePanicReexec(slug string) {
	if d.panickedHere == nil {
		d.panickedHere = map[string]bool{}
	}
	d.panickedHere[slug] = true
	d.oweReexec()
}

// oweReexec owes the re-exec that ends the process image, and holds every pass of the tick in flight.
// A nil Deps.Reexec owes none and holds nothing.
func (d *daemon) oweReexec() {
	if d.deps.Reexec == nil {
		return
	}
	d.reexecOwed, d.passesHeld = true, true
}

// owePanicMark keeps the mark of slug's panicked pass that the state record did not take, to be written again.
func (d *daemon) owePanicMark(slug string, mark PassPanic) {
	if d.owedPanicMarks == nil {
		d.owedPanicMarks = map[string]PassPanic{}
	}
	d.owedPanicMarks[slug] = mark
}

// writeOwedPanicMarks records each mark still owed in the state record, and keeps them all when the write fails.
func (d *daemon) writeOwedPanicMarks() {
	if len(d.owedPanicMarks) == 0 {
		return
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		for slug, mark := range d.owedPanicMarks {
			rs := s.Runs[slug]
			rs.PassPanic = &mark
			s.Runs[slug] = rs
		}
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the halt of a panicked pass could not be recorded", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.owedPanicMarks = nil
}

// panicReexecDue reports whether the re-exec owed for a panic or a given-up pass or teardown is to be tried at now.
func (d *daemon) panicReexecDue(now time.Time) bool {
	return d.reexecOwed && !now.Before(d.panicReexecRetryAt)
}

// panicHoldsPasses reports whether the re-exec owed for a panic or a give-up holds the passes of the tick at now.
// A probe tick ends the yield a failed attempt left, once it has been read.
// One hold lasts as long at most as a replaced binary's.
// Past that bound the re-exec waits for the next moment with no pass in flight, and one line is logged.
// A failed attempt ends the hold, and the next one starts a fresh bound.
func (d *daemon) panicHoldsPasses(now time.Time) bool {
	due := d.panicReexecDue(now) && !d.panicReexecYield
	if d.probeDue {
		d.panicReexecYield = false
	}
	if !due {
		d.panicHeldSince, d.panicHoldLifted = time.Time{}, false
		return false
	}
	if d.panicHeldSince.IsZero() {
		d.panicHeldSince = now
	}
	stood := now.Sub(d.panicHeldSince)
	if stood < reexecHoldBound {
		return true
	}
	if !d.panicHoldLifted {
		d.panicHoldLifted = true
		d.logOwn(now, fmt.Sprintf("the hold after a pass or a teardown that panicked or was given up ended after %s; the re-exec waits for a moment with no pass in flight", stood.Round(time.Second)))
	}
	return false
}

// panickedPassHalted logs and notices the halt of slug, whose pass panicked or was given up.
// code is the pass's exit code, which tells the two apart, and errText its error text.
func (d *daemon) panickedPassHalted(slug string, code int, errText string, at time.Time) {
	what := "panicked"
	if code == PassExitOverdue {
		what = "was given up"
	}
	d.logLine(at, "pass "+slug+" "+what+": "+oneLine(errText)+"; the run halts")
	d.post(d.tickCtx, fmt.Sprintf("%s: a batten pass %s: %s; the dobby halts the run and re-execs once no other pass is in flight, "+
		"which frees the locks the pass held; way forward: fix the cause the stack in the dobby's trace log names, then run lym batten run %s, "+
		"and again if the halt still stands after the run's shed loop ended", slug, what, errText, slug))
}

// reexecWhenIdle re-execs the dobby once nothing a re-exec would cut short is in flight:
// a teardown, a build cache trim, a board squash, an archive tag expiry, a look at the tent camp or a pass.
// It re-execs at once when a panicked pass or a given-up teardown owes it and no failed attempt's retry wait stands.
// The goroutines either left behind count as no flight.
// Otherwise it re-execs only onto a changed binary.
// It records any halt of a panicked pass still owed to the state record, and re-execs at nothing while one is owed.
func (d *daemon) reexecWhenIdle(ctx context.Context) {
	d.writeOwedPanicMarks()
	if d.teardown != nil || d.cacheTrim != nil || d.boltSquash != nil || d.archiveTagExpiry != nil || d.camp.look != nil || len(d.flights) != 0 {
		return
	}
	if len(d.owedPanicMarks) != 0 {
		return
	}
	if d.panicReexecDue(d.deps.Now()) {
		d.reexecForPanic(ctx)
		return
	}
	d.deps.CheckBinary(
		func() { d.logOwn(d.deps.Now(), "re-exec onto the changed lym binary") },
		func(err error) {
			d.reexecFailed = true
			d.reexecFailedSinceAction = true
			d.logOwn(d.deps.Now(), fmt.Sprintf("re-exec failed: %v; the dobby keeps running", err))
			d.post(ctx, fmt.Sprintf("%s: the dobby could not re-exec onto the changed lym binary: %v; it keeps running on the old binary; way forward: fix the binary, then run lym beam stop and lym beam start", d.geom.WorktreeName, err))
		},
	)
}

// reexecForPanic re-execs the dobby onto its binary.
// The end of the image a pass panicked in, or a pass or a teardown was given up in, frees the locks it held.
// A failed re-exec leaves it owed: the passes are released through the next probe tick,
// and it is tried again no sooner than a probe interval later.
// Only the first failure of the image is logged and noticed.
func (d *daemon) reexecForPanic(ctx context.Context) {
	d.deps.Reexec(
		func() {
			d.logOwn(d.deps.Now(), "re-exec to free the locks of a pass or a teardown that panicked or was given up")
		},
		func(err error) {
			first := d.panicReexecRetryAt.IsZero()
			// The loop waits at least a probe interval after this attempt, so a due time alone would hold every later tick.
			d.panicReexecRetryAt, d.panicReexecYield = d.deps.Now().Add(d.probe), true
			if !first {
				return
			}
			d.logOwn(d.deps.Now(), fmt.Sprintf("re-exec after a pass or a teardown panicked or was given up failed: %v; the dobby keeps running and tries again", err))
			d.post(ctx, fmt.Sprintf("%s: the dobby could not re-exec after a pass or a teardown panicked or was given up: %v; the locks it held stay held, and the dobby tries again; way forward: if they stay held, run lym beam stop, then lym beam start", d.geom.WorktreeName, err))
		},
	)
}
