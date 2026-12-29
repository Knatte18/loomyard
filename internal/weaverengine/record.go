// record.go ends every batch attempt the same way.
// It records the attempt's outcome, journals its report, saves the run state and commits Weaver's records.
// A recordable attempt first passes the shared post-batch checks before its batch is terminal done.

package weaverengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
)

// The outcomes an attempt record takes once it ends.
const (
	outcomeDone        = "done"
	outcomeFailed      = "failed"
	outcomeLost        = "lost"
	outcomeNeedsParent = "needs_parent"
	// outcomeUnjudged marks an attempt whose batch gate judged no code, so the attempt's work stands unjudged.
	outcomeUnjudged = "unjudged"
	// outcomeFault marks an attempt whose end Weaver could not judge, since a check or a write of its own failed.
	outcomeFault = "fault"
)

// defaultReentryStep is the step that re-enters the run when the told one is empty.
const defaultReentryStep = "re-step the row"

// minAbbreviatedSHA is the fewest hex digits a commit id may have and still resolve as an abbreviation.
const minAbbreviatedSHA = 4

// fullSHALength is the length of a full commit id in hex digits.
const fullSHALength = 40

// batchWork is one batch whose work is checked and recorded done.
type batchWork struct {
	// Geom is the told geometry the worktree, the run directories and the state are read from.
	Geom Geometry
	// State is the run state the batch is recorded in.
	State *State
	// Plan is the parsed plan the post-batch checks read.
	Plan  *planparser.Plan
	Batch batcher.Batch
	// Label names the batch as NN-<slug>.
	Label string
	// Record is the batch's own record in State.Batches.
	Record *runplan.BatchState
	// ReentryStep is the step that re-enters the run,
	// and an empty one means defaultReentryStep.
	ReentryStep string
	// Clock stamps the end of the batch once it is done.
	Clock runplan.Clock
}

// recordInputs is everything one ended attempt is recorded from.
type recordInputs struct {
	// batchWork is the batch the attempt builds.
	batchWork
	// Attempt is the ended attempt's record in State.Attempts.
	Attempt *AttemptState
	// Verdict is how the attempt ended, and carries its parsed report when one parsed.
	Verdict attemptVerdict
	// ParentBranch names the branch a clean parent merge-in comes from;
	// nil accepts no merge.
	ParentBranch ParentBranchFunc
	// CommitRecords commits Weaver's run directory and the plan directory.
	CommitRecords func(msg string) error
}

// recordOutcome is what was recorded about one attempt.
type recordOutcome struct {
	// Outcome is the attempt's recorded outcome, one of the outcome constants.
	Outcome string
	// Cause says why an attempt that did not record done ended so.
	Cause string
}

// endAttempt ends one attempt, whatever its verdict: it journals a parsed report, saves the run records and commits them.
// A recordable verdict ends done only when every check on it passes;
// a finding fails the attempt instead.
// Paths uncommitted at this call are recorded as its own, less those it began with that no earlier attempt left.
// A lost attempt with no recorded strand records none.
// An attempt whose recorded strand a resume finds gone ends at that resume,
// so an edit made between the crash and the resume counts as the attempt's own, and a later reset discards it.
// A failed read of those paths ends a recordable attempt as a fault, and any other keeps its outcome with no paths.
// A done batch also clears the run's stop record.
// The outcome is returned beside the error, as far as it was recorded.
func endAttempt(in recordInputs) (recordOutcome, error) {
	var dirty, left []string
	var dirtyErr error
	// A lost attempt with no recorded strand leaves no paths, since nothing shows that a strand ran.
	if in.Verdict.Kind != verdictLost || in.Attempt.StrandGUID != "" {
		dirty, left, dirtyErr = readUncommitted(in.Geom, in.Attempt)
	}
	var checkErr error
	var out recordOutcome
	switch in.Verdict.Kind {
	case verdictRecordable:
		if checkErr = dirtyErr; checkErr == nil {
			out, checkErr = checkRecordable(in, dirty)
		}
	case verdictFailed:
		out = recordOutcome{Outcome: outcomeFailed, Cause: in.Verdict.Cause}
	case verdictLost:
		out = recordOutcome{Outcome: outcomeLost, Cause: in.Verdict.Cause}
	case verdictNeedsParent:
		out = recordOutcome{Outcome: outcomeNeedsParent, Cause: in.Verdict.Need}
		in.Record.Status = runplan.DigestStatusWaiting
		in.Attempt.DriftGateFailed = in.Verdict.DriftGateFailed
	case verdictUnjudged:
		out = recordOutcome{Outcome: outcomeUnjudged, Cause: in.Verdict.Cause}
	default:
		return recordOutcome{}, fmt.Errorf("weaver: attempt %d of batch %s ended with unknown verdict %q", in.Attempt.Number, in.Label, in.Verdict.Kind)
	}
	if checkErr != nil {
		out = recordOutcome{Outcome: outcomeFault, Cause: checkErr.Error()}
	} else if dirtyErr != nil {
		logger.Warn("weaver: uncommitted paths not recorded, so a reset will refuse those the attempt left", "batch", in.Label, "cause", dirtyErr)
	}

	head, err := in.Geom.git().HeadSHA(in.Geom.WorktreeRoot)
	if err != nil {
		return out, errors.Join(checkErr, fmt.Errorf("weaver: read HEAD to record the end of batch %s: %w", in.Label, err))
	}
	in.Attempt.Outcome = out.Outcome
	in.Attempt.Cause = out.Cause
	in.Attempt.Uncommitted = left
	if out.Outcome == outcomeDone {
		in.Attempt.InFlight = false
	}
	in.State.LastEnd = head

	if report := in.Verdict.Report; report != nil {
		// An attempt that did not finish the batch still left its commits, so its signature changes are carried on.
		if out.Outcome != outcomeDone {
			in.Record.EarlierSignatureChanges = runplan.MergeSignatureChanges(in.Record.EarlierSignatureChanges, report.SignatureChanges)
		}
		// The append runs before the state save, so a crash between them re-appends nothing.
		if err := AppendJournal(JournalPath(in.Geom.RunDir), JournalHeading(in.Label, in.Attempt.Number), JournalEntry(*report)); err != nil {
			return out, errors.Join(checkErr, err)
		}
	}
	if err := saveRunState(in.Geom, in.State, false); err != nil {
		return out, errors.Join(checkErr, err)
	}
	if err := commitRecords(in.CommitRecords, in.Label, in.ReentryStep); err != nil {
		return out, errors.Join(checkErr, err)
	}
	return out, checkErr
}

// readUncommitted returns every uncommitted path of the worktree as dirty.
// It returns as left those of them that are not in attempt's DirtyAtStart.
func readUncommitted(geom Geometry, attempt *AttemptState) (dirty, left []string, err error) {
	dirty, err = checkCleanTree(geom.git(), geom.WorktreeRoot)
	if err != nil {
		return nil, nil, err
	}
	left = slices.DeleteFunc(slices.Clone(dirty), func(path string) bool { return slices.Contains(attempt.DirtyAtStart, path) })
	return dirty, left, nil
}

// pathsNoAttemptLeft returns those of the uncommitted paths dirty that no attempt recorded in st left.
func pathsNoAttemptLeft(st *State, dirty []string) []string {
	own := ownUncommittedPaths(st)
	return slices.DeleteFunc(slices.Clone(dirty), func(path string) bool { return slices.Contains(own, path) })
}

// checkRecordable runs the checks a recordable attempt owes before its batch is recorded done.
// dirty holds the worktree's uncommitted paths.
// A finding about the attempt's work comes back as a failed outcome.
func checkRecordable(in recordInputs, dirty []string) (recordOutcome, error) {
	report := in.Verdict.Report

	if finding := uncommittedFinding(dirty); finding != "" {
		return recordOutcome{Outcome: outcomeFailed, Cause: finding}, nil
	}

	head, problem, err := reconcileReportHead(in.Geom.git(), in.Geom.WorktreeRoot, report.HeadSHA, in.ParentBranch)
	if err != nil {
		return recordOutcome{}, err
	}
	if problem != "" {
		return recordOutcome{Outcome: outcomeFailed, Cause: problem}, nil
	}

	deviations, finding, err := checkBatchWork(in.batchWork, head, report.Renames)
	if err != nil {
		return recordOutcome{}, err
	}
	if finding != "" {
		return recordOutcome{Outcome: outcomeFailed, Cause: finding}, nil
	}

	digest := runplan.Distill(report)
	digest.Deviations = deviations
	if err := markBatchDone(in.batchWork, head, digest); err != nil {
		return recordOutcome{}, err
	}
	return recordOutcome{Outcome: outcomeDone}, nil
}

// uncommittedFinding returns the finding that names the uncommitted paths dirty, empty when there are none.
func uncommittedFinding(dirty []string) string {
	if len(dirty) == 0 {
		return ""
	}
	return fmt.Sprintf("the worktree holds uncommitted paths: %s; commit or remove them", strings.Join(dirty, ", "))
}

// checkBatchWork runs the post-batch checks on the work w's batch committed up to head.
// renames are the glyph renames the batch reported.
// It returns the scope guard's deviations, and the finding that keeps the batch from being done, empty when none does.
func checkBatchWork(w batchWork, head string, renames []runplan.ReportRename) (deviations []string, finding string, err error) {
	batches, err := runplan.MapPartition(w.Plan, w.State.Partition, partitionWayForward(w.ReentryStep))
	if err != nil {
		return nil, "", err
	}
	number, _ := runplan.BatchIdentity(w.Batch)
	deviations, warnings, err := runplan.PostBatchChecks(runplan.PostBatchInputs{
		Plan:                   w.Plan,
		State:                  &w.State.State,
		Batch:                  w.Record,
		Geom:                   w.Geom.runPlan(),
		Batches:                batches,
		Number:                 number,
		Cards:                  w.Batch.Cards,
		DecisionRecordPath:     w.Geom.DecisionRecordPath,
		StartSHA:               w.Record.StartSHA,
		HeadSHA:                head,
		Label:                  w.Label,
		Renames:                renames,
		HandBackRemovedTargets: true,
		HandBackWayForward:     "the next attempt of this batch is told this finding: restore the removed symbol or report its rename",
		RecordWarning: func(id, class, detail string) (string, bool) {
			return recordBatchWarning(w.Record, id, class, detail)
		},
	})
	for _, warning := range warnings {
		logger.Warn("weaver: post-batch warning", "batch", w.Label, "warning", warning)
	}
	if errors.Is(err, runplan.ErrCardNotDone) || errors.Is(err, runplan.ErrLaterTargetRemoved) {
		return nil, err.Error(), nil
	}
	if err != nil {
		return nil, "", err
	}
	return deviations, "", nil
}

// markBatchDone takes w's batch terminal at head with digest, and clears the run's stop record.
// It completes digest with the batch's label, its departures and the signature changes of its earlier attempts.
// It saves nothing, and changes nothing when it returns an error.
func markBatchDone(w batchWork, head string, digest runplan.Digest) error {
	departures, err := runplan.BatchDepartures(w.Geom.runPlan(), w.Record.StartSHA, head)
	if err != nil {
		return err
	}
	digest.Batch = w.Label
	digest.Departures = departures
	digest.SignatureChanges = runplan.MergeSignatureChanges(w.Record.EarlierSignatureChanges, digest.SignatureChanges)
	w.Record.Digest = &digest
	w.Record.CardSHAs = []string{head}
	w.Record.MarkTerminal(digest.Status, w.Clock.Now())
	w.State.Stop = nil
	return nil
}

// reconcileReportHead returns the full commit id the batch is recorded at, which a report's `head_sha` names.
// `reportHead` is a full or abbreviated commit id; an abbreviation must name exactly one commit.
// A head is accepted when it is the worktree's HEAD,
// or when every commit between HEAD and it, along the first parents, is a clean merge of the parent branch.
// A head that is not accepted comes back as the problem.
func reconcileReportHead(git Git, worktree, reportHead string, parentBranch ParentBranchFunc) (head, problem string, err error) {
	head = reportHead
	if len(reportHead) >= minAbbreviatedSHA && len(reportHead) < fullSHALength && isHex(reportHead) {
		commits, err := git.CommitsNamedBy(worktree, strings.ToLower(reportHead))
		if err != nil {
			return "", "", err
		}
		if len(commits) != 1 {
			return "", fmt.Sprintf("the report's head_sha %q names %d commits; it must be the output of `git rev-parse HEAD`", reportHead, len(commits)), nil
		}
		head = commits[0]
	}

	current, err := git.HeadSHA(worktree)
	if err != nil {
		return "", "", err
	}
	for walked := current; walked != head; {
		parents, err := git.CommitParents(worktree, walked)
		if err != nil {
			return "", "", fmt.Errorf("weaver: walk the first-parent chain from %s: %w", current, err)
		}
		if len(parents) < 2 {
			return "", fmt.Sprintf("the report's head_sha %s is not the worktree's HEAD %s, and only clean parent merges may sit between them", head, current), nil
		}
		if reason := git.MergeRejection(worktree, walked, parents, parentBranch); reason != "" {
			return "", fmt.Sprintf("commit %s above the report's head_sha %s is not a clean merge of the parent branch: %s", walked, head, reason), nil
		}
		walked = parents[0]
	}
	return head, "", nil
}

// isHex reports whether s is non-empty and holds only hex digits of either case.
func isHex(s string) bool {
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return s != ""
}

// partitionWayForward returns the way forward of a recorded partition that no longer matches the plan.
func partitionWayForward(reentryStep string) string {
	return "restore the plan the run recorded, or start the run over with `lym weaver reset`, then " + stepOrDefault(reentryStep)
}

// stepOrDefault returns step, or defaultReentryStep when step is empty.
func stepOrDefault(step string) string {
	if step == "" {
		return defaultReentryStep
	}
	return step
}

// recordBatchWarning records a later card's drift finding once on bs, keyed by id.
// It returns the warning's text and whether it was newly recorded.
func recordBatchWarning(bs *runplan.BatchState, id, class, detail string) (string, bool) {
	if slices.ContainsFunc(bs.AuditWarnings, func(w runplan.AuditWarning) bool { return w.Identity == id }) {
		return "", false
	}
	bs.AuditWarnings = append(bs.AuditWarnings, runplan.AuditWarning{Identity: id, Class: class, Detail: detail})
	return detail, true
}

// checkCleanTree returns the worktree's uncommitted paths, empty for a clean tree.
func checkCleanTree(git Git, worktree string) ([]string, error) {
	paths, err := git.DirtyPaths(worktree)
	if err != nil {
		return nil, fmt.Errorf("weaver: read the worktree's uncommitted paths: %w", err)
	}
	return paths, nil
}

// saveRunState saves `st` as the run state.
// Delivered headings the saved state holds for an attempt or fixer are kept in `st` as well.
// The decision verb's process records deliveries into the same file, so a save never drops a delivered heading.
// Set `leaseHeld` only when the caller already holds the state-mutation lease,
// because taking it again in the same process blocks forever.
// When `leaseHeld` is unset, the save holds the state-mutation lease over the scratch directory while it runs.
func saveRunState(geom Geometry, st *State, leaseHeld bool) error {
	if !leaseHeld {
		lease, err := runplan.AcquireStateMutation(geom.ScratchDir)
		if err != nil {
			return fmt.Errorf("weaver: save the run state: %w", err)
		}
		defer func() {
			if err := lease.Release(); err != nil {
				logger.Warn("weaver: release the state-mutation lease", "cause", err)
			}
		}()
	}
	loaded, err := LoadState(geom.RunDir, geom.ScratchDir)
	if err != nil {
		return err
	}
	if loaded != nil {
		for _, attempt := range st.Attempts {
			for _, before := range loaded.Attempts {
				if before.Batch == attempt.Batch && before.Number == attempt.Number {
					attempt.Delivered = mergeDelivered(before.Delivered, attempt.Delivered)
				}
			}
		}
		for _, fixer := range st.Fixers {
			for _, before := range loaded.Fixers {
				if before.Number == fixer.Number {
					fixer.Delivered = mergeDelivered(before.Delivered, fixer.Delivered)
				}
			}
		}
	}
	return SaveState(geom.RunDir, geom.ScratchDir, st)
}

// mergeDelivered returns the headings in loaded followed by those in held that loaded lacks.
func mergeDelivered(loaded, held []string) []string {
	merged := slices.Clone(loaded)
	for _, heading := range held {
		if !slices.Contains(merged, heading) {
			merged = append(merged, heading)
		}
	}
	return merged
}

// RecordDelivery adds headings to the Delivered list of the attempt or fixer whose strand is strandName.
// A call never races another write of the run state.
// An empty strand name, a name the state does not record and an absent state file change nothing.
func RecordDelivery(anchorRoot, strandName string, headings []string) error {
	if strandName == "" {
		return nil
	}
	runDir, scratchDir := Dir(anchorRoot), ScratchDir(anchorRoot)
	lease, err := runplan.AcquireStateMutation(scratchDir)
	if err != nil {
		return fmt.Errorf("weaver: record a delivery: %w", err)
	}
	defer func() {
		if err := lease.Release(); err != nil {
			logger.Warn("weaver: release the state-mutation lease", "cause", err)
		}
	}()

	st, err := LoadState(runDir, scratchDir)
	if err != nil || st == nil {
		return err
	}
	changed := false
	for _, attempt := range st.Attempts {
		if attempt.StrandName == strandName {
			changed = addDelivered(&attempt.Delivered, headings) || changed
		}
	}
	for _, fixer := range st.Fixers {
		if fixer.StrandName == strandName {
			changed = addDelivered(&fixer.Delivered, headings) || changed
		}
	}
	if !changed {
		return nil
	}
	return SaveState(runDir, scratchDir, st)
}

// addDelivered appends the headings *delivered lacks and reports whether it added any.
func addDelivered(delivered *[]string, headings []string) bool {
	merged := mergeDelivered(*delivered, headings)
	if len(merged) == len(*delivered) {
		return false
	}
	*delivered = merged
	return true
}

// commitRecords commits Weaver's run directory and the plan directory through the told commit seam.
// The commit message is `weaver: batch <label>`.
// A failed commit is returned with its way forward: the fault is transient, so take reentryStep,
// or the default re-entry step when it is empty.
func commitRecords(commit func(msg string) error, label, reentryStep string) error {
	if commit == nil {
		return errors.New("weaver: no commit seam was told; way forward: the CLI layer must set RunDeps.CommitRecords")
	}
	if err := commit("weaver: batch " + label); err != nil {
		return fmt.Errorf("weaver: commit the run records of batch %s: %w; way forward: the fault is transient, %s", label, err, stepOrDefault(reentryStep))
	}
	return nil
}
