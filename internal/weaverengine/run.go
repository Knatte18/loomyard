// run.go holds Run, the row's producer body: every batch, then the plan-level verify and its fixers.
// A stop is returned as a stuck result, which carries the stop's reason;
// a build skew's stop is returned as an error.

package weaverengine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// runLockName is the run lock's filename inside the scratch directory.
const runLockName = "run.lock"

// The two outcomes a run returns, and the values outcome.yaml's outcome key takes.
const (
	resultDone  = "done"
	resultStuck = "stuck"
)

// The kinds of stop a StopRecord holds.
const (
	stopKindBatch       = "batch"
	stopKindNeedsParent = "needs_parent"
	stopKindVerify      = "verify"
)

// maxLostPerRung is how many lost attempts or fixers one rung takes before the next one counts as a failure.
const maxLostPerRung = 2

// fixerWaitSlice is how long one wait on a verify fixer blocks.
const fixerWaitSlice = time.Minute

// stuckReasonBytes bounds each of the leading text and the way forward of the cause a stuck reason quotes,
// so the one-line reason stays readable.
const stuckReasonBytes = 600

// causeWayForwardMarker opens the way forward a cause ends with.
const causeWayForwardMarker = "; way forward: "

// parentStepGateRule closes the digest of an attempt that runs after the parent settled a needs-parent stop.
const parentStepGateRule = "Let the batch's gates judge the committed tree before you report NEEDS_PARENT again: " +
	"finish and commit your cards, write an OK report and end your turn. " +
	"Report NEEDS_PARENT again only when a gate's findings show that the step is still needed."

// ErrRunBusy reports that another call already holds the scratch directory's run lock.
var ErrRunBusy = errors.New("weaver: run is already in progress")

// RunResult is what one run returns.
type RunResult struct {
	// Outcome is "done" or "stuck".
	Outcome string
	// StuckReason is the one-line account of the stop, set when Outcome is "stuck".
	StuckReason string
	// BatchesDone counts the batches recorded done, set when Outcome is "done".
	BatchesDone int
	// VerifySpans are the time spans of this call's plan-level verify, in the order they started:
	// one gate span per run of the verify and one rework span per verify fixer, from its spawn to its end.
	// They are nil when the call ran no verify.
	VerifySpans []shuttleengine.GateSpan
}

// outcomeRecord is outcome.yaml's one shape.
type outcomeRecord struct {
	Outcome     string `yaml:"outcome"`
	StuckReason string `yaml:"stuck_reason"`
	BatchesDone int    `yaml:"batches_done"`
}

// writeOutcome writes rec to path atomically.
func writeOutcome(path string, rec outcomeRecord) error {
	data, err := yaml.Marshal(rec)
	if err != nil {
		return fmt.Errorf("weaver: marshal the outcome record: %w", err)
	}
	if err := fsx.AtomicWriteInExistingDir(path, data, 0o644); err != nil {
		return fmt.Errorf("weaver: write %s: %w", path, err)
	}
	return nil
}

// batchEnd is how one batch ended: the batch recorded done, or the run stopped with a reason.
type batchEnd struct {
	Done   bool
	Reason string
}

// checkDeps refuses a nil seam a run needs as a wiring error naming the field.
func checkDeps(deps RunDeps) error {
	missing := ""
	switch {
	case deps.Batcher == nil:
		missing = "Batcher"
	case deps.Runner == nil:
		missing = "Runner"
	case deps.Fixer == nil:
		missing = "Fixer"
	case deps.Reed == nil:
		missing = "Reed"
	case deps.CommitRecords == nil:
		missing = "CommitRecords"
	case deps.RecordsHead == nil:
		missing = "RecordsHead"
	case deps.Geom.GateConfig == nil:
		missing = "Geom.GateConfig"
	case len(deps.Ladder) == 0:
		missing = "Ladder"
	}
	if missing != "" {
		return fmt.Errorf("weaver: RunDeps.%s was not told; way forward: the CLI layer must set it before it calls Run", missing)
	}
	return nil
}

// Run drives one step of Weaver's row to a stop or to Done: every batch, then the plan-level verify and its fixers.
// It holds the run lock for its whole call, and a held lock returns ErrRunBusy wrapped with the way forward.
// It removes a stale plan-conflict record, and the outcome and summary of an earlier call, on entry.
// A pass writes the summary and the outcome and commits.
// Every stop is returned as a stuck result.
// The exception is a stop whose cause is a build skew, returned as an error wrapping ErrBuildSkew.
// Every seam a run needs must be set in deps.
func Run(deps RunDeps) (RunResult, error) {
	if err := checkDeps(deps); err != nil {
		return RunResult{}, err
	}
	geom := deps.Geom
	for _, dir := range []string{geom.RunDir, geom.ReportsDir, geom.ScratchDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return RunResult{}, fmt.Errorf("weaver: create %s: %w", dir, err)
		}
	}
	runLock, locked, err := lock.TryAcquireWriteLock(filepath.Join(geom.ScratchDir, runLockName))
	if err != nil {
		return RunResult{}, fmt.Errorf("weaver: acquire the run lock in %s: %w", geom.ScratchDir, err)
	}
	if !locked {
		return RunResult{}, fmt.Errorf("%w: %q (%s held); way forward: wait for the running row to stop, then %s", ErrRunBusy, geom.ScratchDir, runLockName, stepOrDefault(deps.ReentryStep))
	}
	defer func() { _ = runLock.Release() }()

	if err := runplan.RemoveConflictRecord(runplan.ConflictDir(geom.AnchorRoot)); err != nil {
		logger.Warn("weaver: stale plan-conflict record not removed", "err", err)
	}
	for _, name := range []string{outcomeFileName, summaryparser.FileName} {
		if err := os.Remove(filepath.Join(geom.RunDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return RunResult{}, fmt.Errorf("weaver: remove the stale %s: %w", name, err)
		}
	}

	st, err := LoadState(geom.RunDir, geom.ScratchDir)
	if err != nil {
		return stopOn(deps, &State{}, "the run state", err)
	}
	if st == nil {
		guid, err := newRunGUID()
		if err != nil {
			return RunResult{}, err
		}
		st = &State{RunGUID: guid}
	}
	if st.Batches == nil {
		st.Batches = map[int]*runplan.BatchState{}
	}

	resumed, err := resumeStrands(deps, st)
	if err != nil {
		return stopOn(deps, st, resumeLabel, err)
	}
	if resumed.Stuck != "" {
		return stuck(resumed.Stuck), nil
	}
	start := firstAttempt{batch: resumed.Batch, rung: resumed.Rung}
	if st.Stop != nil && !st.Stop.Reentered {
		plan, err := planparser.ParsePlan(geom.PlanDefault, geom.PlanDir)
		if err != nil {
			return stopOn(deps, st, reentryLabel, err)
		}
		re, err := reenter(deps, st, plan)
		if err != nil {
			return stopOn(deps, st, reentryLabel, err)
		}
		if re.Verify {
			return finishRun(deps, st)
		}
		if re.Batch != 0 {
			start = firstAttempt{batch: re.Batch, rung: re.Rung, reentry: true}
		}
	}

	resetMarkerRemoved := false
	for {
		plan, batch, finished, err := beginBatch(deps, st)
		var conflict *runplan.PlanConflictError
		switch {
		case errors.As(err, &conflict):
			if werr := runplan.WriteConflictRecord(runplan.ConflictDir(geom.AnchorRoot), conflict); werr != nil {
				logger.Warn("weaver: plan-conflict record not written", "err", werr)
			}
			return stuck(stopReason(deps, st, fmt.Sprintf("batch %02d", conflict.Batch), conflict.Error())), nil
		case err != nil:
			return stopOn(deps, st, "the batch begin", err)
		case finished:
			return finishRun(deps, st)
		}
		if !resetMarkerRemoved {
			marker := filepath.Join(geom.ScratchDir, resetPendingFileName)
			if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
				return stuck(stopReason(deps, st, "the reset marker", err.Error())), nil
			}
			resetMarkerRemoved = true
		}
		number, slug := runplan.BatchIdentity(batch)
		rung, reentryAttempt := 0, false
		if start.batch == number {
			rung, reentryAttempt = start.rung, start.reentry
		}
		start = firstAttempt{}
		end, err := runBatch(deps, st, plan, batch, rung, reentryAttempt)
		if err != nil {
			return stopOn(deps, st, fmt.Sprintf("batch %02d-%s", number, slug), err)
		}
		if !end.Done {
			return stuck(end.Reason), nil
		}
	}
}

// firstAttempt names the batch whose first attempt of a call starts on a told rung, and whether it is a re-entry's.
type firstAttempt struct {
	batch   int
	rung    int
	reentry bool
}

// stuck returns the stuck result for reason.
func stuck(reason string) RunResult {
	return RunResult{Outcome: resultStuck, StuckReason: reason}
}

// newRunGUID returns a random identifier for a run's first init.
func newRunGUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("weaver: mint the run guid: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// beginBatch begins the next batch under the state-mutation lease and returns it with the plan as it now stands.
// A begun batch with no terminal record stays the first batch with the cards it was begun over;
// the plan must still hold each of them, and none may depend on an unbuilt card outside the batch.
// It records the partition in st and saves st, and may rewrite the plan on disk.
// It records the batch's card set, card hashes and start commit once, and the records head on the run's first begin.
// With that record it keeps the summary lines of the verify fixers' commits that precede the batch.
// It leaves the stop record alone, for a re-entry's Reentered marking.
// It reports finished when no card remains.
// A plan conflict is returned as a *runplan.PlanConflictError.
func beginBatch(deps RunDeps, st *State) (plan *planparser.Plan, batch batcher.Batch, finished bool, err error) {
	geom := deps.Geom
	lease, err := runplan.AcquireStateMutation(geom.ScratchDir)
	if err != nil {
		return nil, batcher.Batch{}, false, err
	}
	defer func() {
		if err := lease.Release(); err != nil {
			logger.Warn("weaver: release the state-mutation lease", "cause", err)
		}
	}()

	plan, err = planparser.ParsePlan(geom.PlanDefault, geom.PlanDir)
	if err != nil {
		return nil, batcher.Batch{}, false, err
	}
	if !plan.Approved {
		return nil, batcher.Batch{}, false, fmt.Errorf("weaver: plan %s is not approved; way forward: approve the plan through its review, then %s", geom.PlanDir, stepOrDefault(deps.ReentryStep))
	}
	if err := adoptPlan(deps, plan, st); err != nil {
		return nil, batcher.Batch{}, false, err
	}

	// A begun batch is never regrouped: the plan's text and the files' sizes may have changed since it began.
	var done []runplan.PartitionBatch
	var fresh []batcher.Batch
	sizes := batcher.DiskSizes(geom.WorktreeRoot)
	if _, open := openBatch(st); open != nil {
		done, fresh, err = runplan.PendingPartitionKeepingBegun(plan, &st.State, open.Cards, deps.Batcher, sizes, begunBatchWayForward)
	} else {
		done, fresh, err = runplan.PendingPartition(plan, &st.State, deps.Batcher, sizes)
	}
	if err != nil {
		return nil, batcher.Batch{}, false, err
	}
	if len(fresh) == 0 {
		return plan, batcher.Batch{}, true, nil
	}
	number, _ := runplan.BatchIdentity(fresh[0])
	runplan.RecordBeginPartition(&st.State, done, fresh)

	batches, err := runplan.MapPartition(plan, st.Partition, partitionWayForward(deps.ReentryStep))
	if err != nil {
		return nil, batcher.Batch{}, false, err
	}
	conflictWayForward := func(string) string {
		return "the parent fixes the pending cards the findings name through plan review, then " + stepOrDefault(deps.ReentryStep)
	}
	if _, err := runplan.ResolveAtDispatch(geom.runPlan(), plan, batches, &st.State, number, conflictWayForward); err != nil {
		return nil, batcher.Batch{}, false, err
	}
	// The dispatch re-resolution may rewrite the plan on disk, so the batch is read from the plan as it now stands.
	if plan, err = plan.Reparse(); err != nil {
		return nil, batcher.Batch{}, false, err
	}
	if batches, err = runplan.MapPartition(plan, st.Partition, partitionWayForward(deps.ReentryStep)); err != nil {
		return nil, batcher.Batch{}, false, err
	}
	if batch, err = runplan.FindBatch(batches, number, "the partition was just recorded"); err != nil {
		return nil, batcher.Batch{}, false, err
	}

	if existing := st.Batches[number]; existing == nil || existing.Terminal {
		head, err := geom.git().HeadSHA(geom.WorktreeRoot)
		if err != nil {
			return nil, batcher.Batch{}, false, fmt.Errorf("weaver: read HEAD as batch %02d's start: %w", number, err)
		}
		hashes, err := runplan.BatchCardHashes(batch, geom.PlanDir)
		if err != nil {
			return nil, batcher.Batch{}, false, err
		}
		_, slug := runplan.BatchIdentity(batch)
		begunAt := deps.clock().Now().UTC().Format(time.RFC3339)
		st.Batches[number] = &runplan.BatchState{
			Slug:       slug,
			Cards:      runplan.BatchCardIDs(batch),
			CardHashes: hashes,
			StartSHA:   head,
			Kind:       "strand",
			SpawnedAt:  begunAt,
			BegunAt:    begunAt,
		}
		if len(st.Fixers) > 0 {
			// The end of this batch moves LastEnd past these commits, so they are read now.
			lines, err := fixCommitLines(deps, st)
			if err != nil {
				return nil, batcher.Batch{}, false, err
			}
			st.FixCommits = append(st.FixCommits, lines...)
		}
	}
	if st.PlanRecordsCommit == "" {
		if st.PlanRecordsCommit, err = deps.RecordsHead(); err != nil {
			return nil, batcher.Batch{}, false, fmt.Errorf("weaver: read the records repository's head: %w", err)
		}
	}
	if err := saveRunState(geom, st, true); err != nil {
		return nil, batcher.Batch{}, false, err
	}
	return plan, batch, false, nil
}

// adoptPlan records the plan's fingerprint on the run's first begin.
// A plan that changed since, a card inserted or removed through plan review included, is adopted.
// A plan whose edit reaches a card whose batch is already done is refused.
func adoptPlan(deps RunDeps, plan *planparser.Plan, st *State) error {
	if st.PlanFingerprint == "" {
		return runplan.RestampBaseline(&st.State, deps.Geom.PlanDir, deps.Geom.RunDir)
	}
	current, err := runplan.Fingerprint(deps.Geom.PlanDir)
	if err != nil {
		return err
	}
	if current == st.PlanFingerprint {
		return nil
	}
	if err := checkDoneCardsUnedited(deps, plan, st); err != nil {
		return err
	}
	return runplan.RestampFingerprint(&st.State, deps.Geom.PlanDir, deps.Geom.RunDir)
}

// checkDoneCardsUnedited refuses a plan whose text of a card differs from the text its done batch was built from.
func checkDoneCardsUnedited(deps RunDeps, plan *planparser.Plan, st *State) error {
	edited, err := runplan.EditedDoneCards(plan, &st.State)
	if err != nil {
		return err
	}
	if len(edited) > 0 {
		return fmt.Errorf("weaver: the plan edits card(s) %s whose work is already built; way forward: restore them, or start the run over with `lym weaver reset`, then %s", strings.Join(edited, ", "), stepOrDefault(deps.ReentryStep))
	}
	return nil
}

// runBatch runs the attempts of one begun batch from startRung until it records done or the run must stop.
// A failed attempt climbs to the next rung, and a failure on the last rung stops the row.
// A lost attempt is retried once on its rung, counted from the batch's latest re-entry attempt, and the next loss climbs.
// A NEEDS_PARENT report stops the row at once.
// An attempt that does not record done has its strand stopped after its outcome is recorded.
// A failed stop of that strand stops the row with the kind the attempt's outcome names.
// reentry marks the call's first attempt as a re-entry's.
func runBatch(deps RunDeps, st *State, plan *planparser.Plan, batch batcher.Batch, startRung int, reentry bool) (batchEnd, error) {
	geom := deps.Geom
	number, slug := runplan.BatchIdentity(batch)
	label := fmt.Sprintf("%02d-%s", number, slug)
	record := st.Batches[number]
	if record == nil {
		return batchEnd{}, fmt.Errorf("weaver: batch %s has no record", label)
	}
	if err := CheckRenameTooling(plan, batch.Cards, deps.Rename, geom.WorktreeRoot); err != nil {
		return batchEnd{}, fmt.Errorf("%w, then %s", err, stepOrDefault(deps.ReentryStep))
	}
	if notice := RenameCheckNotice(plan, batch.Cards, deps.Rename); notice != "" {
		logger.Warn("weaver: "+notice, "batch", label)
	}
	gate, err := geom.GateConfig()
	if err != nil {
		return batchEnd{}, fmt.Errorf("weaver: read the gate config: %w", err)
	}

	stop := func(kind string, rung int, cause string) (batchEnd, error) {
		st.Stop = &StopRecord{Kind: kind, Batch: number, Rung: rung}
		if kind == stopKindNeedsParent {
			if err := markNeedsParentStop(deps, st.Stop, latestAttempt(st, number)); err != nil {
				cause += "; " + err.Error()
			}
		}
		if err := saveRunState(geom, st, false); err != nil {
			cause += "; the stop record could not be saved: " + err.Error()
		}
		return batchEnd{Reason: stopReason(deps, st, fmt.Sprintf("batch %s (cards %s)", label, strings.Join(runplan.BatchCardIDs(batch), ", ")), cause)}, nil
	}

	rung := startRung
	firstOfCall := true
	for {
		if rung >= len(deps.Ladder) {
			return stop(stopKindBatch, len(deps.Ladder)-1, lastCause(st, number, "every ladder rung failed"))
		}
		prior := latestAttempt(st, number)
		dirty, err := checkCleanTree(geom.git(), geom.WorktreeRoot)
		if err != nil {
			return batchEnd{}, err
		}
		attemptNumber := 1
		failureDigest, uncommitted := "", ""
		if prior != nil {
			attemptNumber = prior.Number + 1
			// A path committed or restored since the prior attempt ended is no longer there to tell of.
			left := slices.DeleteFunc(slices.Clone(prior.Uncommitted), func(path string) bool { return !slices.Contains(dirty, path) })
			uncommitted = strings.Join(left, "\n")
			switch prior.Outcome {
			case outcomeFailed, outcomeLost, outcomeFault:
				failureDigest = fmt.Sprintf("Attempt %d, on rung %d, ended %s: %s", prior.Number, prior.Rung+1, prior.Outcome, prior.Cause)
			case outcomeNeedsParent:
				if failureDigest, err = parentStepDigest(deps, st.Stop, prior); err != nil {
					return batchEnd{}, err
				}
			}
		}
		reportPath := AttemptReportPath(geom.ReportsDir, number, slug, attemptNumber)

		// An attempt saved in flight counts as a lost strand after a crash.
		// Its prompt and gate spec, whose builds can fail, are therefore built first.
		engine := deps.Runner.EngineName(deps.Ladder[rung])
		prompt, err := RenderBatchPrompt(BatchPromptInputs{
			StencilsDir:        geom.StencilsDir,
			Engine:             engine,
			PromptsDir:         geom.PromptsDir,
			Label:              label,
			Attempt:            attemptNumber,
			Plan:               plan,
			Cards:              batch.Cards,
			PlanDirDisplay:     planDirDisplay(geom),
			Gate:               gate,
			AnchorPath:         geom.PaneCwd,
			RepoRoot:           geom.WorktreeRoot,
			DecisionRecordPath: geom.DecisionRecordPath,
			JournalPath:        JournalPath(geom.RunDir),
			ReportPath:         reportPath,
			FailureDigest:      failureDigest,
			UncommittedPaths:   uncommitted,
			GateTiers:          gate.TiersValue(),
			RenameTools:        deps.Rename.Tools,
			ParentName:         geom.ParentName,
			NotePath:           frictionNotePath(deps, label, attemptNumber),
		})
		if err != nil {
			return batchEnd{}, err
		}
		gateSpec, unmerged, err := batchGateSpec(deps, batch.Cards, reportPath)
		if err != nil {
			return batchEnd{}, err
		}
		spec := attemptSpec(attemptLaunch{Prompt: prompt, Engine: engine, ReportPath: reportPath, Choice: deps.Ladder[rung], Label: label, Skills: deps.LanguageSkills, Timeout: deps.attemptTimeout(), RowName: deps.RowName})

		attempt := &AttemptState{
			Batch:        number,
			Number:       attemptNumber,
			Rung:         rung,
			ReportPath:   reportPath,
			InFlight:     true,
			BeganAt:      deps.clock().Now().UTC().Format(time.RFC3339),
			DirtyAtStart: pathsNoAttemptLeft(st, dirty),
		}
		if reentry && firstOfCall {
			attempt.Reentry = true
			if st.Stop != nil {
				st.Stop.Reentered = true
			}
		}
		firstOfCall = false
		if record.Status == runplan.DigestStatusWaiting {
			record.Status = ""
		}
		st.Attempts = append(st.Attempts, attempt)
		if err := saveRunState(geom, st, false); err != nil {
			return batchEnd{}, err
		}

		var verdict attemptVerdict
		run, startErr := deps.Runner.StartGated(spec, gateSpec)
		if startErr != nil {
			verdict = attemptVerdict{Kind: verdictLost, Cause: fmt.Sprintf("the strand did not start: %v", startErr)}
		} else {
			attempt.StrandGUID = run.StrandGUID()
			attempt.StrandName = run.StrandName()
			if err := saveRunState(geom, st, false); err != nil {
				return batchEnd{}, errors.Join(err, stopAttempt(deps.Runner, attempt.StrandGUID))
			}
			result, waitErr := run.Wait()
			verdict = classifyAttempt(result, waitErr, attempt.ReportPath, deps.DriftGate, unmerged.note)
		}

		current, reparseErr := plan.Reparse()
		if reparseErr != nil {
			current = plan
		}
		plan = current
		out, stopErr, err := settleAttempt(settleInputs{Deps: deps, State: st, Plan: plan, Batch: batch, Label: label, Record: record, Attempt: attempt, Verdict: verdict})
		if err != nil {
			return batchEnd{}, err
		}
		if out.Outcome == outcomeDone {
			return batchEnd{Done: true}, nil
		}

		next, kind := nextAttemptRung(deps, st, number, attempt, out.Outcome)
		if stopErr != nil {
			if kind == "" {
				kind = stopKindBatch
			}
			return stop(kind, next, failedStopCause(out, stopErr))
		}
		if kind != "" {
			return stop(kind, attempt.Rung, out.Cause)
		}
		rung = next
	}
}

// failedStopCause returns the stop cause of an attempt that ended as out and whose strand then failed to stop.
// A needs-parent outcome, which only the parent can act on, keeps its own cause ahead of the failed stop's.
func failedStopCause(out recordOutcome, stopErr error) string {
	if out.Outcome == outcomeNeedsParent {
		return out.Cause + "; " + stopErr.Error()
	}
	return stopErr.Error()
}

// settleInputs is everything one attempt is ended from.
type settleInputs struct {
	Deps    RunDeps
	State   *State
	Plan    *planparser.Plan
	Batch   batcher.Batch
	Label   string
	Record  *runplan.BatchState
	Attempt *AttemptState
	Verdict attemptVerdict
}

// settleAttempt ends one attempt.
// An attempt that does not record done, or whose end failed, then has its strand stopped.
// Once the strand is stopped, the uncommitted paths are recorded again,
// so that those written up to the stop are among them.
// A clean end also clears the attempt's in-flight mark.
// The failed stop of a strand after a clean end is returned as stopErr, with the attempt still marked in flight.
// Any other fault, the end's own included, is returned as err.
func settleAttempt(in settleInputs) (out recordOutcome, stopErr, err error) {
	deps := in.Deps
	out, endErr := endAttempt(recordInputs{
		Geom:          deps.Geom,
		State:         in.State,
		Plan:          in.Plan,
		Batch:         in.Batch,
		Label:         in.Label,
		Record:        in.Record,
		Attempt:       in.Attempt,
		Verdict:       in.Verdict,
		ParentBranch:  deps.ParentBranch,
		CommitRecords: deps.CommitRecords,
		ReentryStep:   deps.ReentryStep,
		Clock:         deps.clock(),
	})
	if out.Outcome == outcomeDone && endErr == nil {
		return out, nil, nil
	}
	stopErr = stopAttempt(deps.Runner, in.Attempt.StrandGUID)
	if stopErr == nil && in.Attempt.StrandGUID != "" {
		if _, left, err := readUncommitted(deps.Geom, in.Attempt); err != nil {
			logger.Warn("weaver: uncommitted paths not read after the strand's stop, so those of the attempt's end stand", "batch", in.Label, "cause", err)
		} else {
			in.Attempt.Uncommitted = left
		}
	}
	if endErr != nil {
		return out, nil, errors.Join(endErr, stopErr, saveRunState(deps.Geom, in.State, false))
	}
	if stopErr != nil {
		return out, stopErr, nil
	}
	in.Attempt.InFlight = false
	return out, nil, saveRunState(deps.Geom, in.State, false)
}

// nextAttemptRung judges what follows an attempt that ended with outcome without recording its batch done.
// A needs-parent attempt stops the row.
// A lost attempt retries on its own rung until the rung's lost allowance is spent, and any other ending climbs.
// A fault attempt retries on its own rung with no allowance, since the fault says nothing of the model.
// A climb past the last rung stops the row.
// It returns the rung the next attempt runs on, or the kind of the stop that ends the row.
func nextAttemptRung(deps RunDeps, st *State, number int, attempt *AttemptState, outcome string) (rung int, stopKind string) {
	switch outcome {
	case outcomeNeedsParent:
		return attempt.Rung, stopKindNeedsParent
	case outcomeFault:
		return attempt.Rung, ""
	case outcomeLost:
		if lostOnRung(st, number, attempt.Rung) < maxLostPerRung {
			return attempt.Rung, ""
		}
	}
	if attempt.Rung+1 >= len(deps.Ladder) {
		return attempt.Rung, stopKindBatch
	}
	return attempt.Rung + 1, ""
}

// markNeedsParentStop fills the drift facts of stop, the needs-parent stop attempt asked for.
// It counts the parent's drift amendments so far, so the re-entry names the ones recorded after the stop.
// A failed read marks the count as unread and is returned.
// It marks the stop as awaiting an amendment when the attempt asked for one over a failing drift gate.
func markNeedsParentStop(deps RunDeps, stop *StopRecord, attempt *AttemptState) error {
	if attempt != nil {
		stop.AwaitsDriftAmend = attempt.DriftGateFailed
	}
	amendments, err := deps.driftAmendments()
	if err != nil {
		stop.DriftAmendmentsUnread = true
		return fmt.Errorf("weaver: read the drift amendments at the stop: %w", err)
	}
	stop.DriftAmendments = len(amendments)
	return nil
}

// parentStepDigest words why an attempt runs after prior stopped for the parent:
// the need prior stopped on, and the drift amendments the parent recorded since stop, the needs-parent stop.
// It lists no amendment for a stop whose count is unread, since none is known to be newer than the stop.
// It closes with the rule that the gates judge the tree before the attempt asks the parent again.
func parentStepDigest(deps RunDeps, stop *StopRecord, prior *AttemptState) (string, error) {
	digest := fmt.Sprintf("Attempt %d, on rung %d, stopped on a step only the run's parent can take: %s. The parent has since settled that stop and resumed the run.",
		prior.Number, prior.Rung+1, prior.Cause)
	amendments, err := deps.driftAmendments()
	if err != nil {
		return "", fmt.Errorf("weaver: read the drift amendments since the stop: %w", err)
	}
	since := 0
	if stop != nil && stop.Kind == stopKindNeedsParent {
		since = min(stop.DriftAmendments, len(amendments))
		if stop.DriftAmendmentsUnread {
			since = len(amendments)
		}
	}
	if recorded := amendments[since:]; len(recorded) > 0 {
		digest += "\n\nThe drift amendments the parent recorded since the stop:\n\n" + strings.Join(recorded, "\n\n")
	}
	return digest + "\n\n" + parentStepGateRule, nil
}

// doneBatches counts the batch records that are terminal and done.
func doneBatches(st *State) int {
	done := 0
	for _, record := range st.Batches {
		if record != nil && record.Terminal && record.Status == runplan.DigestStatusDone {
			done++
		}
	}
	return done
}

// latestAttempt returns the newest attempt recorded for batch, nil when there is none.
func latestAttempt(st *State, batch int) *AttemptState {
	for i := len(st.Attempts) - 1; i >= 0; i-- {
		if st.Attempts[i].Batch == batch {
			return st.Attempts[i]
		}
	}
	return nil
}

// lastCause returns the cause of batch's newest attempt, or fallback when it has none.
func lastCause(st *State, batch int, fallback string) string {
	if attempt := latestAttempt(st, batch); attempt != nil && attempt.Cause != "" {
		return attempt.Cause
	}
	return fallback
}

// lostOnRung counts the lost attempts of batch on rung, from the batch's latest re-entry attempt on.
// It counts from the batch's first attempt when none is marked.
// A crash and a new call never reset the count.
func lostOnRung(st *State, batch, rung int) int {
	var attempts []*AttemptState
	for _, attempt := range st.Attempts {
		if attempt.Batch == batch {
			attempts = append(attempts, attempt)
		}
	}
	from := 0
	for i, attempt := range attempts {
		if attempt.Reentry {
			from = i
		}
	}
	lost := 0
	for _, attempt := range attempts[from:] {
		if attempt.Rung == rung && attempt.Outcome == outcomeLost {
			lost++
		}
	}
	return lost
}

// lostFixersOnRung counts the lost verify fixers on rung, from the latest re-entry fixer on.
// It counts from the first fixer when none is marked.
func lostFixersOnRung(st *State, rung int) int {
	from := 0
	for i, fixer := range st.Fixers {
		if fixer.Reentry {
			from = i
		}
	}
	lost := 0
	for _, fixer := range st.Fixers[from:] {
		if fixer.Rung == rung && fixer.Outcome == outcomeLost {
			lost++
		}
	}
	return lost
}

// planDirDisplay spells the plan directory as the prompts' card pointers carry it, with forward slashes.
// It is relative to the panes' directory when it lies under it, and otherwise as the geometry holds it.
func planDirDisplay(geom Geometry) string {
	rel, err := filepath.Rel(geom.PaneCwd, geom.PlanDir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(geom.PlanDir)
	}
	return filepath.ToSlash(rel)
}

// frictionNotePath returns the friction note path of one attempt, empty when friction capture is off.
func frictionNotePath(deps RunDeps, label string, attempt int) string {
	if deps.FrictionDir == "" {
		return ""
	}
	return filepath.Join(deps.FrictionDir, fmt.Sprintf("weaver-%s-a%d.md", label, attempt))
}

// stopReason renders the one-line reason of a stop.
// It names the stopped batch with its cards, or the verify with its findings, and what stopped it.
// It then names the plan directory, the state file, the last report, the journal and the decision record.
// It ends with the step that re-enters.
// It writes no state.
func stopReason(deps RunDeps, st *State, label, cause string) string {
	geom := deps.Geom
	lastReport := "none"
	if len(st.Attempts) > 0 {
		lastReport = st.Attempts[len(st.Attempts)-1].ReportPath
	}
	cause = truncateCause(strings.Join(strings.Fields(cause), " "))
	return fmt.Sprintf("%s stopped: %s; plan directory %s; state file %s; last report %s; journal %s; decision record %s; way forward: fix what the stop names, then %s",
		label, cause, geom.PlanDir, filepath.Join(geom.RunDir, stateFileName), lastReport, JournalPath(geom.RunDir), geom.DecisionRecordPath, stepOrDefault(deps.ReentryStep))
}

// truncateCause bounds the leading text of cause and the way forward it ends with,
// each to the byte limit of a stuck reason's quote.
// A way forward is cut only when it alone is overlong, since the reader acts on it.
func truncateCause(cause string) string {
	lead, wayForward := cause, ""
	if i := strings.LastIndex(cause, causeWayForwardMarker); i >= 0 {
		lead, wayForward = cause[:i], cause[i:]
	}
	return clipBytes(lead) + clipBytes(wayForward)
}

// clipBytes returns text cut to the byte limit of a stuck reason's quote on rune boundaries,
// an ellipsis marking the cut.
// It keeps the start and the end and drops the middle:
// a wrapped error names what failed at its start and the underlying OS or tool error at its end.
func clipBytes(text string) string {
	if len(text) <= stuckReasonBytes {
		return text
	}
	head := stuckReasonBytes / 2
	for head > 0 && !utf8.RuneStart(text[head]) {
		head--
	}
	tail := len(text) - (stuckReasonBytes - head)
	for tail < len(text) && !utf8.RuneStart(text[tail]) {
		tail++
	}
	return text[:head] + "..." + text[tail:]
}

// finishRun runs the plan-level verify and its fixers once every batch is recorded.
// A failure goes to one verify fixer, and the verify runs again before any next fixer.
// Each fixer runs one rung above the one before it, but a lost fixer may be retried on its own rung,
// and the first fixer after a verify stop is re-entered runs on the last rung.
// A pass writes summary.md and outcome.yaml, commits the run record and returns done.
// Every result it returns, done or stuck, carries the spans of the verify runs and fixers it started.
func finishRun(deps RunDeps, st *State) (result RunResult, err error) {
	geom := deps.Geom
	batchesDone := doneBatches(st)
	var spans []shuttleengine.GateSpan
	defer func() { result.VerifySpans = spans }()
	verifyStop := func(rung int, cause string) RunResult {
		st.Stop = &StopRecord{Kind: stopKindVerify, Rung: rung}
		if err := saveRunState(geom, st, false); err != nil {
			cause += "; the stop record could not be saved: " + err.Error()
		}
		return stuck(stopReason(deps, st, "the plan-level verify", cause))
	}

	var flaky []string
	for evaluation := 1; ; evaluation++ {
		out, err := runVerify(deps, st, evaluation, &spans)
		if err != nil {
			return stopOn(deps, st, "the plan-level verify", err)
		}
		if out.Passed {
			flaky = append(flaky, out.Flaky...)
			break
		}
		if out.Halts {
			return verifyStop(len(st.Fixers), out.Findings), nil
		}

		rung := nextFixerRung(st)
		reentryFixer := st.Stop != nil && st.Stop.Kind == stopKindVerify && !st.Stop.Reentered
		if reentryFixer {
			rung = len(deps.Ladder) - 1
		}
		if rung >= len(deps.Ladder) {
			// A fixer whose strand never started has no record.
			ran := 0
			for _, fixer := range st.Fixers {
				if fixer.Record != nil {
					ran++
				}
			}
			return verifyStop(len(deps.Ladder)-1, spentFixersCause(ran, out.Report)), nil
		}
		fixer := &FixerState{Number: len(st.Fixers) + 1, Rung: rung, Findings: out.Findings, Reentry: reentryFixer}
		fixer.ReplyPath = FixerReplyPath(geom.ReportsDir, fixer.Number)
		// A fixer saved with no record counts as a lost strand in the next run.
		// Its spec, whose build can fail, is therefore built first.
		spec, err := fixerSpec(deps, st, fixer, fixer.Findings)
		if err != nil {
			return stopOn(deps, st, "the plan-level verify", err)
		}
		if reentryFixer {
			st.Stop.Reentered = true
		}
		st.Fixers = append(st.Fixers, fixer)
		if err := saveRunState(geom, st, false); err != nil {
			return stuck(stopReason(deps, st, "the plan-level verify", err.Error())), nil
		}
		stopCause, err := runFixer(deps, st, fixer, spec, &spans)
		if err != nil {
			return stopOn(deps, st, "the plan-level verify", err)
		}
		if stopCause != "" {
			return verifyStop(fixer.Rung, stopCause), nil
		}
	}

	st.Stop = nil
	if err := saveRunState(geom, st, false); err != nil {
		return stuck(stopReason(deps, st, "the plan-level verify", err.Error())), nil
	}
	if err := writeSummary(deps, st, flaky); err != nil {
		return stuck(stopReason(deps, st, "the run summary", err.Error())), nil
	}
	if err := writeOutcome(OutcomePath(geom.RunDir), outcomeRecord{Outcome: resultDone, BatchesDone: batchesDone}); err != nil {
		return stuck(stopReason(deps, st, "the run outcome", err.Error())), nil
	}
	if err := deps.CommitRecords("weaver: run record"); err != nil {
		return stuck(stopReason(deps, st, "the run record commit", fmt.Sprintf("%v; the fault is transient", err))), nil
	}
	return RunResult{Outcome: resultDone, BatchesDone: batchesDone}, nil
}

// nextFixerRung returns the rung the next verify fixer runs on.
// The first fixer runs on the first rung.
// A lost fixer is retried on its rung until the rung's lost allowance is spent, and any other ending climbs.
func nextFixerRung(st *State) int {
	if len(st.Fixers) == 0 {
		return 0
	}
	last := st.Fixers[len(st.Fixers)-1]
	if last.Outcome == outcomeLost && lostFixersOnRung(st, last.Rung) < maxLostPerRung {
		return last.Rung
	}
	return last.Rung + 1
}

// runFixer spawns one verify fixer from spec and waits for its end, then records the end on the fixer's state.
// The fixer must already be recorded in st.
// A terminal result sets the record's status and the fixer's outcome.
// It returns a non-empty stop cause when the fixer's strand could not be stopped, and an error for any other fault.
// A fixer that spawned appends one rework span to spans, however its run then ends.
func runFixer(deps RunDeps, st *State, fixer *FixerState, spec gatefixer.Spec, spans *[]shuttleengine.GateSpan) (stopCause string, err error) {
	store := &fixerStore{st: st, number: fixer.Number}
	rec, _, err := deps.Fixer.SpawnOrAttach(store, spec)
	if err != nil {
		return "", err
	}
	start := deps.clock().Now()
	defer func() {
		*spans = append(*spans, shuttleengine.GateSpan{Kind: shuttleengine.GateSpanRework, Start: start, End: deps.clock().Now()})
	}()
	fixer.StrandName = strandNameOf(deps.Reed, rec.StrandGUID)
	if err := saveRunState(deps.Geom, st, false); err != nil {
		return "", err
	}
	return awaitFixer(deps, st, fixer, store, rec)
}

// awaitFixer waits on the fixer strand rec names until it ends, then records the end on the fixer's state.
// It returns a non-empty stop cause when the fixer's strand could not be stopped, and an error for any other fault.
func awaitFixer(deps RunDeps, st *State, fixer *FixerState, store *fixerStore, rec *gatefixer.Record) (stopCause string, err error) {
	geom := deps.Geom
	timeout := time.Duration(deps.Config.FixerTimeoutMin) * time.Minute
	var result *gatefixer.Result
	for {
		if result, err = deps.Fixer.Await(rec, timeout, fixerWaitSlice); err != nil {
			return "", err
		}
		if result.Status != gatefixer.StatusRunning {
			break
		}
	}
	rec.Status = result.Status
	rec.DeadReason = result.DeadReason
	if err := store.Save(rec); err != nil {
		return "", err
	}
	fixer.Outcome = outcomeDone
	if result.Status != gatefixer.StatusDone {
		fixer.Outcome = outcomeLost
	}
	if err := saveRunState(geom, st, false); err != nil {
		return "", err
	}
	for _, warning := range result.Warnings {
		if strings.HasPrefix(warning, "stop strand ") {
			return (&StrandStopError{GUID: rec.StrandGUID, Err: errors.New(warning)}).Error(), nil
		}
	}
	return "", nil
}
