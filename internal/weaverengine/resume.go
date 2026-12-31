// resume.go holds what a new run does before it begins a batch.
// It finds the strands a crash left running and judges where the open batch stands.
// After a stop it re-enters the stopped batch, the needs-parent step or the plan-level verify.

package weaverengine

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// begunBatchWayForward is the way forward of a plan that no longer allows a begun batch to run as it was begun.
const begunBatchWayForward = "put the plan's card set and the begun cards' refs back as the batch was begun with them, or run lym weaver reset to start the run over from the plan it started with"

// resumeLabel names a resume in a stop reason.
const resumeLabel = "the resume of the run's strands"

// reentryLabel names a re-entry in a stop reason.
const reentryLabel = "the re-entry"

// reentrySite labels the batch gate runs of a re-entry in the running marker.
const reentrySite = "weaver re-entry"

// resumeResult is what a resume judged about the run a crash interrupted.
type resumeResult struct {
	// Batch is the number of the begun batch with no terminal record that continues, zero when none does.
	Batch int
	// Rung is the ladder rung that batch's next attempt starts on.
	Rung int
	// Stuck is the stop reason of a resume that must stop the row before it starts anything, empty when it goes on.
	Stuck string
}

// reentry is what a re-entry decided about the stop it re-enters.
type reentry struct {
	// Batch is the stopped batch whose next attempt runs first, zero when the run goes on from its next begin.
	Batch int
	// Rung is the ladder rung that attempt starts on.
	Rung int
	// Verify is set when no batch is left to run, so the plan-level verify is next.
	Verify bool
}

// resumeStrands settles the strands an earlier call left behind and judges where the open batch stands.
// The result's `Stuck` is set when the run must stop the row before it starts anything.
// A crash never resets the attempt count behind that judgement.
func resumeStrands(deps RunDeps, st *State) (resumeResult, error) {
	stuckWith := func(cause string) resumeResult {
		return resumeResult{Stuck: stopReason(deps, st, resumeLabel, cause)}
	}

	cause, err := stopRecordedStrands(deps, st)
	if err != nil || cause != "" {
		return stuckWith(cause), err
	}
	if cause, err = resumeAttempts(deps, st); err != nil || cause != "" {
		return stuckWith(cause), err
	}
	if cause, err = resumeFixers(deps, st); err != nil || cause != "" {
		return stuckWith(cause), err
	}
	return judgeOpenBatch(deps, st)
}

// stopRecordedStrands stops the strand of every attempt with a recorded outcome and an uncleared in-flight mark.
// It also stops the strand of every fixer whose outcome and strand are both recorded.
// It returns the failed stop's text as a stop cause.
func stopRecordedStrands(deps RunDeps, st *State) (stopCause string, err error) {
	changed := false
	for _, attempt := range st.Attempts {
		if attempt.Outcome == "" || !attempt.InFlight {
			continue
		}
		if err := stopAttempt(deps.Runner, attempt.StrandGUID); err != nil {
			return err.Error(), nil
		}
		attempt.InFlight = false
		changed = true
	}
	for _, fixer := range st.Fixers {
		if fixer.Outcome == "" || fixer.Record == nil {
			continue
		}
		if err := stopAttempt(deps.Runner, fixer.Record.StrandGUID); err != nil {
			return err.Error(), nil
		}
	}
	if !changed {
		return "", nil
	}
	return "", saveRunState(deps.Geom, st, false)
}

// resumeAttempts resumes every attempt recorded in flight with no outcome, one after another.
// With one to resume, it first records in st the partition plan now runs as.
// The plan must keep the card set of every begun batch and the text of every done batch's card.
// A card of a kept batch may depend only on cards of kept batches.
func resumeAttempts(deps RunDeps, st *State) (stopCause string, err error) {
	var open []*AttemptState
	for _, attempt := range st.Attempts {
		if attempt.InFlight && attempt.Outcome == "" {
			open = append(open, attempt)
		}
	}
	if len(open) == 0 {
		return "", nil
	}
	plan, err := planparser.ParsePlan(deps.Geom.PlanDefault, deps.Geom.PlanDir)
	if err != nil {
		return "", err
	}
	if _, err := keepBegunBatches(deps, st, plan); err != nil {
		return "", err
	}
	if err := checkDoneCardsUnedited(deps, plan, st); err != nil {
		return "", err
	}
	for _, attempt := range open {
		if cause, err := resumeAttempt(deps, st, plan, attempt); err != nil || cause != "" {
			return cause, err
		}
		if reparsed, reparseErr := plan.Reparse(); reparseErr == nil {
			plan = reparsed
		}
	}
	return "", nil
}

// resumeAttempt finds the run of one in-flight attempt by its report path and ends the attempt on the run's result.
// A run that is not found carries no gate verdict and counts as a machinery loss, never as done.
func resumeAttempt(deps RunDeps, st *State, plan *planparser.Plan, attempt *AttemptState) (stopCause string, err error) {
	geom := deps.Geom
	if attempt.Rung < 0 || attempt.Rung >= len(deps.Ladder) {
		return "", fmt.Errorf("weaver: attempt %d of batch %02d names rung %d, but the ladder holds %d rung(s)", attempt.Number, attempt.Batch, attempt.Rung+1, len(deps.Ladder))
	}
	batches, err := runplan.MapPartition(plan, st.Partition, partitionWayForward(deps.ReentryStep))
	if err != nil {
		return "", err
	}
	batch, err := runplan.FindBatch(batches, attempt.Batch, "the partition the run recorded holds it")
	if err != nil {
		return "", err
	}
	record := st.Batches[attempt.Batch]
	if record == nil {
		return "", fmt.Errorf("weaver: attempt %d is recorded for batch %02d, which has no record", attempt.Number, attempt.Batch)
	}
	_, slug := runplan.BatchIdentity(batch)
	label := fmt.Sprintf("%02d-%s", attempt.Batch, slug)

	gateSpec, notes, err := batchGateSpec(deps, batch.Cards, attempt.ReportPath)
	if err != nil {
		return "", err
	}
	spec := attemptSpec(attemptLaunch{ReportPath: attempt.ReportPath, Choice: deps.Ladder[attempt.Rung], Label: label, Skills: deps.LanguageSkills, Timeout: deps.attemptTimeout()})
	run, found, err := deps.Runner.ProbeGated(spec, gateSpec)
	if err != nil {
		return fmt.Sprintf("probing for the run of attempt %d of batch %s failed: %v; way forward: follow the way forward the probe's error names", attempt.Number, label, err), nil
	}

	var verdict attemptVerdict
	if !found {
		verdict = attemptVerdict{Kind: verdictLost, Cause: "no live run holds the attempt's report path, so its strand was lost"}
	} else {
		attempt.StrandGUID = run.StrandGUID()
		attempt.StrandName = run.StrandName()
		if attempt.StrandName == "" {
			attempt.StrandName = strandNameOf(deps.Reed, attempt.StrandGUID)
		}
		if err := deliverUndelivered(deps, attempt.StrandName, &attempt.Delivered); err != nil {
			return "", err
		}
		if err := saveRunState(geom, st, false); err != nil {
			return "", err
		}
		result, waitErr := run.Wait()
		verdict = classifyAttempt(result, waitErr, attempt.ReportPath, deps.DriftGate, *notes)
	}

	out, stopErr, err := settleAttempt(settleInputs{Deps: deps, State: st, Plan: plan, Batch: batch, Label: label, Record: record, Attempt: attempt, Verdict: verdict})
	if err != nil {
		return "", err
	}
	if stopErr != nil {
		return failedStopCause(out, stopErr), nil
	}
	return "", nil
}

// deliverUndelivered sends strandName the decision entries whose headings delivered lacks, and records the headings sent.
// It sends nothing when no delivery seam was told or the strand has no name.
func deliverUndelivered(deps RunDeps, strandName string, delivered *[]string) error {
	if deps.Deliver == nil || strandName == "" {
		return nil
	}
	sent, err := deps.Deliver(strandName, *delivered)
	if err != nil {
		return fmt.Errorf("weaver: deliver the recorded decisions to strand %s: %w", strandName, err)
	}
	*delivered = mergeDelivered(*delivered, sent)
	return nil
}

// resumeFixers resumes every verify fixer recorded with no outcome.
// A fixer with a terminal record ends done when the record says done, and lost otherwise.
// A fixer with a live record is awaited.
// A fixer with no record is lost, and a run found for it is stopped.
// The verify then runs again before any new fixer.
func resumeFixers(deps RunDeps, st *State) (stopCause string, err error) {
	for _, fixer := range st.Fixers {
		if fixer.Outcome != "" {
			continue
		}
		switch {
		case fixer.Record != nil && fixer.Record.Status != "":
			fixer.Outcome = outcomeLost
			if fixer.Record.Status == gatefixer.StatusDone {
				fixer.Outcome = outcomeDone
			}
		case fixer.Record != nil:
			cause, err := attachFixer(deps, st, fixer)
			if err != nil || cause != "" {
				return cause, err
			}
		default:
			cause, err := probeUnrecordedFixer(deps, fixer)
			if err != nil || cause != "" {
				return cause, err
			}
		}
		if err := saveRunState(deps.Geom, st, false); err != nil {
			return "", err
		}
	}
	return "", nil
}

// attachFixer waits for the live run of fixer and returns its stop cause, empty when there is none.
func attachFixer(deps RunDeps, st *State, fixer *FixerState) (stopCause string, err error) {
	spec, err := fixerSpec(deps, st, fixer, fixer.Findings)
	if err != nil {
		return "", err
	}
	store := &fixerStore{st: st, number: fixer.Number}
	rec, _, err := deps.Fixer.SpawnOrAttach(store, spec)
	if err != nil {
		return "", err
	}
	if fixer.StrandName == "" {
		fixer.StrandName = strandNameOf(deps.Reed, rec.StrandGUID)
	}
	if err := deliverUndelivered(deps, fixer.StrandName, &fixer.Delivered); err != nil {
		return "", err
	}
	if err := saveRunState(deps.Geom, st, false); err != nil {
		return "", err
	}
	return awaitFixer(deps, st, fixer, store, rec)
}

// strandNameOf returns the name of the strand with the given GUID, empty when no strand has it.
func strandNameOf(reed shuttleengine.ReedOps, guid string) string {
	status, err := reed.Status()
	if err != nil {
		return ""
	}
	for _, strand := range status.Strands {
		if strand.GUID == guid {
			return strand.Name
		}
	}
	return ""
}

// probeUnrecordedFixer looks for the run of a fixer whose spawn never recorded its strand, by the fixer's reply path.
// A run it finds is stopped, and the fixer counts as a machinery loss either way.
func probeUnrecordedFixer(deps RunDeps, fixer *FixerState) (stopCause string, err error) {
	if fixer.Rung < 0 || fixer.Rung >= len(deps.Ladder) {
		return "", fmt.Errorf("weaver: fixer %d names rung %d, but the ladder holds %d rung(s)", fixer.Number, fixer.Rung+1, len(deps.Ladder))
	}
	reply, err := filepath.Abs(fixer.ReplyPath)
	if err != nil {
		return "", fmt.Errorf("weaver: resolve fixer %d's reply path: %w", fixer.Number, err)
	}
	run, found, err := deps.Runner.ProbeGated(shuttleengine.Spec{OutputFiles: []string{reply}, ModelChoice: deps.Ladder[fixer.Rung]}, nil)
	if err != nil {
		return fmt.Sprintf("probing for the run of verify fixer %d failed: %v; way forward: follow the way forward the probe's error names", fixer.Number, err), nil
	}
	if found {
		if err := run.Stop(); err != nil {
			return (&StrandStopError{GUID: run.StrandGUID(), Err: err}).Error(), nil
		}
	}
	fixer.Outcome = outcomeLost
	return "", nil
}

// judgeOpenBatch judges the begun batch with no terminal record from its last attempt.
// `Batch` and `Rung` name the attempt that runs next, unless `Stuck` is set.
// `Batch` is zero when no batch is open, and also while a recorded stop awaits its re-entry.
// When `Stuck` is set, the stop is recorded in `st`.
func judgeOpenBatch(deps RunDeps, st *State) (resumeResult, error) {
	if st.Stop != nil && !st.Stop.Reentered {
		return resumeResult{}, nil
	}
	number, record := openBatch(st)
	if record == nil {
		return resumeResult{}, nil
	}
	last := latestAttempt(st, number)
	if last == nil {
		return resumeResult{Batch: number}, nil
	}
	rung, kind := nextAttemptRung(deps, st, number, last, last.Outcome)
	if kind == "" {
		return resumeResult{Batch: number, Rung: rung}, nil
	}
	st.Stop = newStopOfBatch(st.Stop, kind, number, last.Rung)
	cause := last.Cause
	if kind == stopKindNeedsParent {
		if err := markNeedsParentStop(deps, st.Stop, last); err != nil {
			cause += "; " + err.Error()
		}
	}
	if err := saveRunState(deps.Geom, st, false); err != nil {
		return resumeResult{}, err
	}
	label := fmt.Sprintf("batch %02d-%s (cards %s)", number, record.Slug, strings.Join(record.Cards, ", "))
	return resumeResult{Stuck: stopReason(deps, st, label, cause)}, nil
}

// openBatch returns the number and record of the lowest-numbered batch with no terminal record.
// The record is nil when no batch is open.
func openBatch(st *State) (int, *runplan.BatchState) {
	number := 0
	var open *runplan.BatchState
	for n, record := range st.Batches {
		if record == nil || record.Terminal {
			continue
		}
		if open == nil || n < number {
			number, open = n, record
		}
	}
	return number, open
}

// checkDriftAmended returns nil for a stop that awaits no drift amendment,
// and for one with a drift amendment recorded since the stop, whether it accepts the drift or rejects it.
// A stop awaiting an amendment not yet recorded is refused with an error.
func checkDriftAmended(deps RunDeps, st *State) error {
	stop := st.Stop
	if stop.Kind != stopKindNeedsParent || !stop.AwaitsDriftAmend {
		return nil
	}
	amendments, err := deps.driftAmendments()
	if err != nil {
		return fmt.Errorf("weaver: read the drift amendments for the re-entry: %w", err)
	}
	if stop.DriftAmendmentsUnread {
		stop.DriftAmendments, stop.DriftAmendmentsUnread = len(amendments), false
		if err := saveRunState(deps.Geom, st, false); err != nil {
			return err
		}
	}
	if len(amendments) <= stop.DriftAmendments {
		return fmt.Errorf("weaver: batch %02d stopped on a drift its attempt reported as intended, and no drift amendment has been recorded since; way forward: accept the drift with `lym drift amend <slug> --entries <file>`, or have the next attempt fix the code with `lym drift amend <slug> --reject <why>`, then %s",
			stop.Batch, stepOrDefault(deps.ReentryStep))
	}
	return nil
}

// reenter returns where the run starts again after a recorded stop.
// The plan must keep the card set of every begun batch and the text of every done batch's card,
// and a card of a kept batch may depend only on cards of kept batches.
// A needs-parent stop awaiting a drift amendment must have one recorded since the stop.
// The plan must be approved as it stands; an approved edit to a card's text carries into the next attempt.
// A verify stop sets `Verify`, unless a plan card is not yet built; then the stop is cleared.
// A needs-parent stop returns its asking batch and rung.
// A batch stop whose latest attempt's gate judged no code is recorded done, with `Batch` zero, on three conditions:
// its checks pass at HEAD, its batch gate passes there, and then every gate entry of the row that is on passes.
// Otherwise `Batch` is the stopped batch and `Rung` that attempt's rung.
// Any other batch stop is recorded done the same way, but only when the row has no gate entries of its own.
// Otherwise `Batch` is the stopped batch and `Rung` the last rung of the ladder.
// A batch gate that judges no code at the re-entry is an error, and the stop stands.
func reenter(deps RunDeps, st *State, plan *planparser.Plan) (reentry, error) {
	geom := deps.Geom
	if err := checkDriftAmended(deps, st); err != nil {
		return reentry{}, err
	}
	batches, err := keepBegunBatches(deps, st, plan)
	if err != nil {
		return reentry{}, err
	}
	if err := checkDoneCardsUnedited(deps, plan, st); err != nil {
		return reentry{}, err
	}
	if err := checkApproved(deps, plan); err != nil {
		return reentry{}, err
	}
	if err := runplan.RestampBaseline(&st.State, geom.PlanDir); err != nil {
		return reentry{}, err
	}

	stop := st.Stop
	if stop.Kind == stopKindVerify {
		if len(runplan.DoneCards(plan, &st.State)) < len(plan.Cards) {
			st.Stop = nil
			return reentry{}, saveRunState(geom, st, false)
		}
		return reentry{Verify: true}, saveRunState(geom, st, false)
	}

	batch, err := runplan.FindBatch(batches, stop.Batch, "the partition the run recorded holds it")
	if err != nil {
		return reentry{}, err
	}
	record := st.Batches[stop.Batch]
	if record == nil {
		return reentry{}, fmt.Errorf("weaver: the stop names batch %02d, which has no record", stop.Batch)
	}
	if record.CardHashes, err = runplan.BatchCardHashes(batch, geom.PlanDir); err != nil {
		return reentry{}, err
	}
	if err := saveRunState(geom, st, false); err != nil {
		return reentry{}, err
	}
	if stop.Kind == stopKindNeedsParent {
		return reentry{Batch: stop.Batch, Rung: stop.Rung}, nil
	}

	number, slug := runplan.BatchIdentity(batch)
	return reenterBatchStop(deps, batchWork{
		Geom:        geom,
		State:       st,
		Plan:        plan,
		Batch:       batch,
		Label:       fmt.Sprintf("%02d-%s", number, slug),
		Record:      record,
		ReentryStep: deps.ReentryStep,
		Clock:       deps.clock(),
	})
}

// reenterBatchStop records the stopped batch of w's state done when its work at HEAD allows that.
// Otherwise it returns that batch and the rung its next attempt starts on.
func reenterBatchStop(deps RunDeps, w batchWork) (reentry, error) {
	stop := w.State.Stop
	rung := len(deps.Ladder) - 1
	unjudged := false
	var renames []runplan.ReportRename
	if last := latestAttempt(w.State, stop.Batch); last != nil && last.Outcome == outcomeUnjudged {
		// The ladder may have been shortened while the run was stopped.
		unjudged, rung = true, min(last.Rung, rung)
		renames = unrecordedRenames(last.ReportPath, w.Label)
	}

	deviations, finding, err := checkStoppedBatch(w, renames)
	if err != nil {
		return reentry{}, err
	}
	if finding == "" && (unjudged || len(deps.Gate) == 0) {
		passed, err := stoppedBatchGatePasses(deps, w.Batch)
		if err != nil {
			return reentry{}, err
		}
		if passed {
			if passed, err = rowGatesPass(deps.Gate); err != nil {
				return reentry{}, err
			}
		}
		if passed {
			return reentry{}, recordDoneWithoutSpawn(w, deviations, renames, deps.CommitRecords)
		}
	}
	return reentry{Batch: stop.Batch, Rung: rung}, nil
}

// unrecordedRenames returns the renames that the report at path lists, for the batch label names.
// A report that does not parse yields none.
func unrecordedRenames(path, label string) []runplan.ReportRename {
	report, err := runplan.ParseReport(path)
	if err != nil {
		logger.Warn("weaver: the unjudged attempt's report does not parse, so its renames are unknown", "batch", label, "report", path, "cause", err)
		return nil
	}
	return report.Renames
}

// rowGatesPass reports whether every entry of gate that is on passes, asking them in order until one does not.
func rowGatesPass(gate shuttleengine.GateSpec) (bool, error) {
	for _, entry := range gate {
		if entry.Attempts <= 0 {
			continue
		}
		result, err := entry.Gate()
		if err != nil || !result.Passed {
			return false, err
		}
	}
	return true, nil
}

// keepBegunBatches records in st the partition plan runs as, and returns its batches.
// Every batch up to the last begun one stays as recorded, and the plan's other cards, added ones included, follow.
// A plan that changes the card set of a kept batch is refused with ErrPartitionMismatch and leaves st unchanged.
// So is a plan in which a card of a kept batch depends on a card outside the kept batches.
// It never saves.
func keepBegunBatches(deps RunDeps, st *State, plan *planparser.Plan) ([]batcher.Batch, error) {
	batches, rest, problem := runplan.KeepBegunBatches(plan, &st.State)
	if problem != "" {
		return nil, fmt.Errorf("%w: %s; way forward: %s", runplan.ErrPartitionMismatch, problem, begunBatchWayForward)
	}
	if len(rest) > 0 {
		fresh, err := deps.Batcher.Batch(plan, rest, batcher.DiskSizes(deps.Geom.WorktreeRoot), len(batches))
		if err != nil {
			return nil, fmt.Errorf("weaver: batch the cards of plan %s that no batch has begun: %w", plan.Dir, err)
		}
		batches = append(batches, fresh...)
	}
	runplan.RecordPartition(&st.State, batches)
	return batches, nil
}

// checkStoppedBatch checks a stopped batch's work at HEAD, where renames are the glyph renames the batch reported.
// It returns the scope guard's deviations, and the finding that keeps the batch from being done, empty when none does.
// It checks no report's `head_sha`, since a repair committed after the stop moves HEAD past the last report.
func checkStoppedBatch(w batchWork, renames []runplan.ReportRename) (deviations []string, finding string, err error) {
	head, err := w.Geom.git().HeadSHA(w.Geom.WorktreeRoot)
	if err != nil {
		return nil, "", err
	}
	dirty, err := checkCleanTree(w.Geom.git(), w.Geom.WorktreeRoot)
	if err != nil {
		return nil, "", err
	}
	if finding := uncommittedFinding(dirty); finding != "" {
		return nil, finding, nil
	}
	return checkBatchWork(w, head, renames)
}

// stoppedBatchGatePasses runs the call `batchGateCall` returns for batch at HEAD.
// It reports whether the call passed, and refuses a call that judged no code.
func stoppedBatchGatePasses(deps RunDeps, batch batcher.Batch) (bool, error) {
	call, err := batchGateCall(deps.Geom, batch.Cards)
	if err != nil {
		return false, err
	}
	res, err := deps.verify()(verifytree.Site{Label: reentrySite, Attempt: 1, Hold: deps.Geom.VerifyHold, GateConfig: deps.Geom.GateConfig}, call)
	if err != nil {
		return false, fmt.Errorf("weaver: re-entry gate %q: %w", call, err)
	}
	if res.Status == verifytree.StatusFailed {
		unjudged, err := noCodeJudgedFindings(res)
		if err != nil {
			return false, err
		}
		if unjudged != "" {
			return false, fmt.Errorf("weaver: the stopped batch's gate judged no code, so no attempt starts: %s; way forward: clear that cause, then %s", strings.TrimSuffix(unjudged, "."), stepOrDefault(deps.ReentryStep))
		}
	}
	return res.Status == verifytree.StatusPassed || res.Status == verifytree.StatusSkipped, nil
}

// recordDoneWithoutSpawn records a stopped batch done at HEAD without an attempt, and saves the run state.
// The digest carries deviations, renames and HEAD.
// commit commits the run records.
func recordDoneWithoutSpawn(w batchWork, deviations []string, renames []runplan.ReportRename, commit func(msg string) error) error {
	head, err := w.Geom.git().HeadSHA(w.Geom.WorktreeRoot)
	if err != nil {
		return fmt.Errorf("weaver: read HEAD to record batch %s done: %w", w.Label, err)
	}
	digest := runplan.Digest{Status: runplan.DigestStatusDone, HeadSHA: head, Deviations: deviations, Renames: renames}
	if err := markBatchDone(w, head, digest); err != nil {
		return err
	}
	w.State.LastEnd = head
	if err := saveRunState(w.Geom, w.State, false); err != nil {
		return err
	}
	return commitRecords(commit, w.Label, w.ReentryStep)
}
