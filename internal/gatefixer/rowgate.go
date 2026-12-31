// rowgate.go wraps a row gate so that its failure goes to a cold fixer at the writer's idle boundary,
// and the gate re-runs over the fixer's finished tree.

package gatefixer

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// awaitSlice is how long one call to the fixer's wait blocks before the wrap asks again.
const awaitSlice = time.Minute

// RowFixer holds what a row gate's wrap needs to hand a failure to a cold fixer.
type RowFixer struct {
	// Fixer spawns, waits on and stops the fixer strands.
	Fixer Fixer
	// VisitDir returns the directory of the row visit, under which the wrap keeps its records.
	VisitDir func() (string, error)
	// Spec builds the fixer's launch from the report the fixer reads and the reply file it writes.
	Spec func(reportPath, replyPath string) (Spec, error)
	// Timeout bounds each fixer's run.
	Timeout time.Duration
	// Forked reports whether the row's run evaluates the entries' Forked closures.
	Forked bool
	// SkipForked, when non-nil, reports whether a forked failure's findings are for the writer alone, so no fixer runs.
	SkipForked func(findings string) bool
	// Guards, when non-nil, is the guard pass: a gate run each time the named entry's own gate passes.
	// Its failure goes to a fixer alone and never back to the writer.
	Guards shuttleengine.Gate
	// GuardsNote opens the report of a fixer that a Guards failure spawns, ahead of the failure's findings.
	GuardsNote string
}

// fixerOutcome is what one wait on a fixer ended with.
type fixerOutcome struct {
	status     string
	deadReason string
	reply      string
	// endedAt is when the fixer ended, zero when its wait failed before its end was read.
	endedAt time.Time
	// replaceErr is why the replacement of an interrupted fixer could not be started.
	replaceErr error
}

// note returns the text a failing gate's findings carry for this outcome: the fixer's reply, or why it ended without one.
func (o fixerOutcome) note() string {
	switch {
	case o.status == StatusDone:
		return o.reply
	case o.deadReason == DeadReasonInterrupted:
		cause := "The cold fixer was interrupted, by a machine stop, a killed pane or a cut-off start, before it replied"
		if o.replaceErr != nil {
			cause += fmt.Sprintf(", and its replacement could not be started (%v)", o.replaceErr)
		}
		return cause + "; any change it left uncommitted is in the worktree."
	}
	return fmt.Sprintf("The cold fixer ended without a reply (%s); any change it left uncommitted is in the worktree.", o.deadReason)
}

// rowWrap is the state of one wrapped gate: the entry that spawns fixers, its re-prompt budget and the strands it knows.
type rowWrap struct {
	rf       RowFixer
	entry    string
	attempts int

	mu sync.Mutex
	// known holds the strands this wrap spawned and those it left live after they ended interrupted.
	known map[string]bool
}

// WrapRowGate returns a copy of spec whose entry named entry hands a failure to a cold fixer.
// Its other entries wait for a running fixer before they judge.
// Every entry keeps its name, attempts, pass-on-cap flag and re-prompt line.
//
// A failure of the named entry's gate, or of its forked gate when set,
// spawns one fixer with the findings as its report.
// The entry is judged again once the fixer ends, and that verdict is returned with the fixer's reply appended to a failure.
// No fixer is spawned for a passing, pending, terminal, writer-only or erroring result;
// a writer-only failure is returned as it is.
// A writer-only verdict of the run after the fixer carries the fixer's reply.
// It is not spawned for a forked failure SkipForked reports, or once the entry's set holds attempts plus one records.
// A record of an interrupted fixer does not count toward that bound.
// A fixer that cannot be started leaves the inner failure standing with a line saying no fixer ran.
// A live record in the set is waited on instead of spawning, so a fixer left running over a restart is found.
// The named entry, its final closure included, may wait on a fixer that ends interrupted.
// It then spawns a replacement on the same report and reply files, and judges once the replacement ends.
// The replacement resumes the interrupted session where it can be resumed.
// The set may come to hold more than attempts plus one interrupted records.
// A further interruption then stands as the fixer's outcome.
// The record turns terminal when the spawning entry returns a result judged over the fixer's finished tree.
// It also turns terminal when any other entry fails over it, unless the fixer ended interrupted:
// that record stays live for the named entry to replace, and Expired no longer reports it.
// An entry that passes over a live record leaves it live;
// a later entry still folds the fixer's reply into its findings.
// The entry's final closure spawns no fixer for a failure of its own.
// It waits for a live record, then judges once.
//
// With rf.Guards set, each pass of the named entry's gate runs Guards.
// A Guards failure within the same budget goes to a fixer, whose report opens with rf.GuardsNote.
// The entry's gate is then judged over the fixer's finished tree, and Guards again once it passes.
// A failure of the entry's own gate there is returned as any judged-again failure is.
// Any other Guards outcome lets the entry's pass stand, logged when Guards did not pass:
// a terminal or pending result, an error, a spent budget or a fixer that cannot be started.
// The forked and final closures run no Guards.
// One call spawns at most attempts plus one guard fixers, interrupted ones included.
func WrapRowGate(spec shuttleengine.GateSpec, entry string, rf RowFixer) (shuttleengine.GateSpec, error) {
	at := slices.IndexFunc(spec, func(candidate shuttleengine.GateEntry) bool { return candidate.Name == entry })
	if at < 0 {
		return nil, fmt.Errorf("gatefixer: the gate has no entry %q to hand a fixer; way forward: name the entry that carries the fixer element", entry)
	}
	wrap := &rowWrap{rf: rf, entry: entry, attempts: spec[at].Attempts, known: map[string]bool{}}

	wrapped := make(shuttleengine.GateSpec, len(spec))
	for i, candidate := range spec {
		if i == at {
			wrapped[i] = wrap.fixerEntry(candidate)
			continue
		}
		candidate.Gate = wrap.waitOnly(candidate.Gate, false, false)
		candidate.Forked = wrap.waitOnly(candidate.Forked, false, false)
		candidate.Final = wrap.waitOnly(candidate.Final, false, false)
		wrapped[i] = candidate
	}
	return wrapped, nil
}

// fixerEntry returns a copy of original as the entry that spawns fixers.
func (w *rowWrap) fixerEntry(original shuttleengine.GateEntry) shuttleengine.GateEntry {
	finalInner := original.Gate
	if w.rf.Forked && original.Forked != nil {
		finalInner = original.Forked
	}
	if original.Final != nil {
		finalInner = original.Final
	}
	wrapped := original
	wrapped.Gate = w.guarded(w.spawning(original.Gate, false), original.Gate)
	if original.Forked != nil {
		wrapped.Forked = w.spawning(original.Forked, true)
	}
	wrapped.MayHold = true
	wrapped.Final = w.waitOnly(finalInner, true, true)
	wrapped.Expired = w.expired
	return wrapped
}

// openStore returns the store of the wrapped entry's records under the row visit directory.
func (w *rowWrap) openStore() (rowStore, error) {
	visitDir, err := w.rf.VisitDir()
	if err != nil {
		return rowStore{}, fmt.Errorf("gatefixer: resolve the row visit directory: %w", err)
	}
	return newRowStore(visitDir, w.entry), nil
}

// waitOnly returns inner behind a wait on the set's live fixer, and nil for a nil inner.
// With no live record it runs inner at once.
// markOnPass says whether a passing or pending inner marks the live record terminal.
// A failing one does, except on an entry that does not carry the fixer, over a fixer that ended interrupted.
// afterFixer says whether the entry is the one that carries the fixer:
// it replaces an interrupted fixer.
func (w *rowWrap) waitOnly(inner shuttleengine.Gate, markOnPass, afterFixer bool) shuttleengine.Gate {
	if inner == nil {
		return nil
	}
	return func() (shuttleengine.GateResult, error) {
		store, live, err := w.liveRecord()
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		if live == nil {
			return inner()
		}
		return w.waitThenRun(store, live, inner, markOnPass, afterFixer)
	}
}

// spawning returns inner behind the fixer hand-off.
// It waits on a live record, and on a failure of its own it spawns a fixer and judges again.
func (w *rowWrap) spawning(inner shuttleengine.Gate, forked bool) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		store, live, err := w.liveRecord()
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		if live != nil {
			return w.waitThenRun(store, live, inner, true, true)
		}
		failed, err := inner()
		if err != nil || failed.Passed || failed.Pending || failed.Terminal || failed.WriterOnly {
			return failed, err
		}
		spent, _, err := store.budget()
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		if spent >= w.attempts+1 || (forked && w.rf.SkipForked != nil && w.rf.SkipForked(failed.Findings)) {
			return failed, nil
		}
		return w.spawnAndJudgeAgain(store, spent+1, inner, failed)
	}
}

// liveRecord returns the store of the wrapped entry's records and its live record, nil when it holds none.
func (w *rowWrap) liveRecord() (rowStore, *Record, error) {
	store, err := w.openStore()
	if err != nil {
		return rowStore{}, nil, err
	}
	live, err := store.Live()
	if err != nil {
		return rowStore{}, nil, err
	}
	return store, live, nil
}

// guarded returns gate followed by the guard pass rf.Guards, or gate itself when rf.Guards is nil.
// inner is the entry's own closure, which judges the entry again over a guard fixer's finished tree.
func (w *rowWrap) guarded(gate, inner shuttleengine.Gate) shuttleengine.Gate {
	if w.rf.Guards == nil {
		return gate
	}
	return func() (shuttleengine.GateResult, error) {
		result, err := gate()
		spawned := 0
		for err == nil && result.Passed {
			guards, guardsErr := w.rf.Guards()
			if guardsErr != nil {
				logger.Warn("gatefixer: the guard pass could not run; the entry's pass stands", "entry", w.entry, "error", guardsErr)
				return result, nil
			}
			if guards.Passed {
				return result, nil
			}
			if guards.Pending || guards.Terminal {
				logger.Warn("gatefixer: the guard pass reached no verdict a fixer can act on; the entry's pass stands", "entry", w.entry, "findings", guards.Findings)
				return result, nil
			}
			store, storeErr := w.openStore()
			if storeErr != nil {
				return shuttleengine.GateResult{}, storeErr
			}
			spent, _, budgetErr := store.budget()
			if budgetErr != nil {
				return shuttleengine.GateResult{}, budgetErr
			}
			if spent >= w.attempts+1 || spawned >= w.attempts+1 {
				logger.Warn("gatefixer: the guard pass failed with the fixer budget spent; the entry's pass stands", "entry", w.entry, "findings", guards.Findings)
				return result, nil
			}
			spawned++
			rec, spawnErr, writeErr := w.spawnFixer(store, spent+1, w.rf.GuardsNote+guards.Findings)
			if writeErr != nil {
				return shuttleengine.GateResult{}, writeErr
			}
			if spawnErr != nil {
				logger.Warn("gatefixer: the guard pass's fixer could not be started; the entry's pass stands", "entry", w.entry, "error", spawnErr)
				return result, nil
			}
			waited := result.Waited
			result, err = w.waitThenRun(store, rec, inner, true, true)
			result.Waited += waited
		}
		return result, err
	}
}

// spawnAndJudgeAgain writes failed's findings as the report of the fixer numbered n;
// it spawns that fixer and returns inner's verdict once the fixer has ended.
// The verdict's Waited counts failed's too.
func (w *rowWrap) spawnAndJudgeAgain(store rowStore, n int, inner shuttleengine.Gate, failed shuttleengine.GateResult) (shuttleengine.GateResult, error) {
	rec, spawnErr, err := w.spawnFixer(store, n, failed.Findings)
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	if spawnErr != nil {
		failed.Findings += fmt.Sprintf("\n\nThe cold fixer could not be started (%v); no fixer ran.", spawnErr)
		return failed, nil
	}
	result, err := w.waitThenRun(store, rec, inner, true, true)
	result.Waited += failed.Waited
	return result, err
}

// spawnFixer writes report as the report of the fixer numbered n and spawns that fixer.
// spawnErr is the fixer's own refusal to start, which leaves no record; err is a failure to write or build its launch.
func (w *rowWrap) spawnFixer(store rowStore, n int, report string) (rec *Record, spawnErr, err error) {
	reportPath, replyPath := store.reportPath(n), store.replyPath(n)
	if err := os.MkdirAll(store.dir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("gatefixer: create the fixer directory %s: %w", store.dir, err)
	}
	if err := os.WriteFile(reportPath, []byte(report), 0o644); err != nil {
		return nil, nil, fmt.Errorf("gatefixer: write the fixer report %s: %w", reportPath, err)
	}
	spec, err := w.rf.Spec(reportPath, replyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("gatefixer: build the fixer's launch: %w", err)
	}
	rec, spawned, spawnErr := w.rf.Fixer.SpawnOrAttach(store, spec)
	if spawnErr != nil {
		return nil, spawnErr, nil
	}
	if spawned {
		w.markKnown(rec.StrandGUID)
	}
	return rec, nil, nil
}

// markKnown adds guid to the strands the wrap knows.
func (w *rowWrap) markKnown(guid string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.known[guid] = true
}

// waitThenRun waits for rec's fixer and runs inner once.
// The record is marked terminal only after inner has returned a result,
// so after a restart during the run, or after an inner error, the fixer is still found live.
// A passing or pending result judges nothing over the finished tree;
// when markOnPass is false, it leaves the record live.
// replace says whether an interrupted fixer is replaced before inner runs.
// Without it, the record of a fixer that ended interrupted is never marked terminal here.
// A failing verdict carries the fixer's reply or dead note.
func (w *rowWrap) waitThenRun(store rowStore, rec *Record, inner shuttleengine.Gate, markOnPass, replace bool) (shuttleengine.GateResult, error) {
	outcome, rec, err := w.waitReplacingInterrupted(store, rec, replace)
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	result, err := inner()
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	if (result.Passed || result.Pending) && !markOnPass {
		return result, nil
	}
	if outcome.deadReason == DeadReasonInterrupted && !replace {
		// The record stays live while the writer reworks this failure,
		// so it must not read as expired and finalize the writer mid-turn.
		// Its end time is stored now, so a later wait over the same strand does not stamp a later one.
		if err := store.markEnded(rec.StrandGUID, outcome.endedAt); err != nil {
			return shuttleengine.GateResult{}, err
		}
		w.markKnown(rec.StrandGUID)
	} else if err := store.markTerminal(rec.StrandGUID, outcome, verdictOf(result)); err != nil {
		return shuttleengine.GateResult{}, err
	}
	if result.Passed || result.Pending || result.Terminal {
		return result, nil
	}
	result.Findings += "\n\n## Cold fixer reply\n\n" + outcome.note()
	return result, nil
}

// verdictOf names the judgment result gives over a fixer's finished tree.
func verdictOf(result shuttleengine.GateResult) string {
	switch {
	case result.Passed:
		return VerdictPassed
	case result.Pending:
		return VerdictPending
	case result.Terminal:
		return VerdictTerminal
	}
	return VerdictHandedBack
}

// waitReplacingInterrupted waits for rec's fixer and returns its outcome and the record the wait ended on.
// With replace set, a fixer that ends interrupted is marked terminal,
// and a replacement is spawned on its report and reply files and waited on in turn.
// The replacement's output file is the interrupted run's own, so the interrupted session is resumed where it can be.
// The interruption stands as the outcome when a replacement cannot be started.
// It also stands once the set holds more than attempts plus one interrupted records.
func (w *rowWrap) waitReplacingInterrupted(store rowStore, rec *Record, replace bool) (fixerOutcome, *Record, error) {
	for {
		outcome, err := w.wait(store, rec)
		if err != nil || !replace || outcome.deadReason != DeadReasonInterrupted {
			return outcome, rec, err
		}
		if err := store.markTerminal(rec.StrandGUID, outcome, ""); err != nil {
			return fixerOutcome{}, nil, err
		}
		_, interrupted, err := store.budget()
		if err != nil {
			return fixerOutcome{}, nil, err
		}
		if interrupted > w.attempts+1 {
			return outcome, rec, nil
		}
		spec, err := w.rf.Spec(rec.ReportPath, rec.ReplyPath)
		if err != nil {
			return fixerOutcome{}, nil, fmt.Errorf("gatefixer: build the interrupted fixer's replacement launch: %w", err)
		}
		next, spawned, err := w.rf.Fixer.SpawnOrAttach(store, spec)
		if err != nil {
			// Logged here, since a passing judgment carries no findings to say it in.
			logger.Warn("gatefixer: the interrupted fixer's replacement could not be started", "strandGUID", rec.StrandGUID, "error", err)
			outcome.replaceErr = err
			return outcome, rec, nil
		}
		if spawned {
			w.markKnown(next.StrandGUID)
		}
		rec = next
	}
}

// wait waits for rec's fixer and returns its outcome.
// A wait that fails stops the strand and marks the record dead,
// so a fixer whose engine or events can no longer be read never blocks the visit;
// when that stop fails too, the record stays live.
func (w *rowWrap) wait(store rowStore, rec *Record) (fixerOutcome, error) {
	for {
		result, err := w.rf.Fixer.Await(rec, w.rf.Timeout, awaitSlice)
		if err != nil {
			if stopErr := w.rf.Fixer.Stop(rec); stopErr != nil {
				return fixerOutcome{}, errors.Join(err, stopErr)
			}
			died := fixerOutcome{status: StatusDead, deadReason: DeadReasonDied}
			if markErr := store.markTerminal(rec.StrandGUID, died, ""); markErr != nil {
				return fixerOutcome{}, errors.Join(err, markErr)
			}
			return died, nil
		}
		if result.Status != StatusRunning {
			return fixerOutcome{status: result.Status, deadReason: result.DeadReason, reply: result.Reply, endedAt: result.EndedAt}, nil
		}
	}
}

// expired reports whether the set holds a live record whose strand this wrap does not know;
// only a driver restarted onto the visit sees such a record.
func (w *rowWrap) expired() (bool, error) {
	_, live, err := w.liveRecord()
	if err != nil || live == nil {
		return false, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.known[live.StrandGUID], nil
}
