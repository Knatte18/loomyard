// dependencyawait.go implements the DependencyAwait producer, the engine of the Ahead-Await and Dependency-Await rows.
// A row on it parks a run planning ahead while a dependency is pending.
// It merges the parent once none is, and it records each step's mark in the plan-ahead record.
// After the plan's approval it then re-aligns the plan onto what landed and routes the run by the result.

package loomshed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// The phases a DependencyAwait row runs in, which decide what it acts on.
const (
	// DependencyAwaitBeforePlan is the phase of a row before any plan is written: it acts on a wait verdict alone.
	DependencyAwaitBeforePlan = "before-plan"
	// DependencyAwaitAfterPlan is the phase of a row after the plan's approval: it acts on any verdict.
	DependencyAwaitAfterPlan = "after-plan"
)

// ParsePlanAhead parses the bytes of a plan-ahead record, as a commit stores it.
// A key the type does not declare is accepted.
// Bytes that do not decode return an error wrapping state.ErrDecode.
func ParsePlanAhead(data []byte) (PlanAheadRecord, error) {
	var record PlanAheadRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return PlanAheadRecord{}, fmt.Errorf("loomshed: decode the plan-ahead record: %w: %w", state.ErrDecode, err)
	}
	return record, nil
}

// PlanGateFinding is one blocking finding of the plan gate over the merged tree.
type PlanGateFinding struct {
	// ID names the finding to the re-align fixer, as F1, F2 and on.
	ID string
	// Card is the plan card the finding names, empty when it names none.
	Card string
	// Text is the finding as the plan gate renders it.
	Text string
}

// RealignEntry is one decision entry the re-align fixer proposes.
type RealignEntry struct {
	Title     string
	Decision  string
	Rationale string
	// Cards names each plan card the entry changes, by slug; empty when it names none.
	Cards []string
	// Findings names each plan gate finding the entry covers.
	Findings []string
}

// RealignRequest is what the row tells its re-align fixer.
type RealignRequest struct {
	// Findings are the plan gate's findings over the merged tree.
	Findings []PlanGateFinding
	// Dependencies are the slugs the plan-ahead record holds, whose landing commits the fixer reads.
	Dependencies []string
	// MergedTip is the parent tip the row merged.
	MergedTip string
}

// RealignProposal is what the re-align fixer returned.
type RealignProposal struct {
	// Entries are the entries of a report that passed Go's check.
	Entries []RealignEntry
	// ReportPath is the re-align report's file.
	ReportPath string
	// Failure is why the fixer gave no report that passes, empty when it gave one; it names no way forward.
	Failure string
	// Halt is why the fixer could not run, worded with its own way forward; empty otherwise.
	Halt string
}

// DependencyAwaitDeps are the told paths and seams of a DependencyAwait producer.
// The after-plan phase alone reads the fields from SnapshotsDir on.
type DependencyAwaitDeps struct {
	// RecordPath and RecordLockPath are the plan-ahead record and its lock.
	RecordPath     string
	RecordLockPath string
	// Pending returns the pending dependencies of the run's board entry as it stands now.
	// Each is a slug of that board, or `<hub shortname>:<slug>` for another hub's entry.
	Pending func() ([]string, error)
	// CommittedRecord reads the plan-ahead record at the committed HEAD of the run's records checkout.
	// found is false when that commit holds none.
	CommittedRecord func() (record PlanAheadRecord, found bool, err error)
	// CommitRecord commits the plan-ahead record alone with message; a record with no change commits nothing.
	CommitRecord func(message string) error
	// SetAheadOf writes the run's board entry's plan-ahead mark; nil clears it.
	SetAheadOf func(slugs []string) error
	// MergeParent merges the parent's upstream tip into the run's code branch and writes the merge record.
	// It returns the tip merged, or the reason it did not merge, which names the way forward.
	// A pause that ended its parent lock wait returns the reason together with parentlock.ErrPaused.
	MergeParent func(ctx context.Context) (mergedTip, stuckReason string, err error)
	// AlignTip sets the merge record's aligned tip to tip.
	AlignTip func(tip string) error

	// SnapshotsDir is the directory holding each dependency's snapshot, which the re-align fixer reads.
	SnapshotsDir string
	// LandingCommits names the landing commits each of slugs made between from and to, keyed by slug.
	LandingCommits func(from, to string, slugs []string) (map[string][]string, error)
	// Recapture takes the drift baseline capture again on tip, the merged tip.
	// It returns the row's Stuck reason, or empty when the row goes on.
	Recapture func(ctx context.Context, tip string) (stuckReason string, err error)
	// PlanGate runs the plan gate over the merged tree, with the snapshot exemption set aside.
	// It returns the gate's blocking findings.
	PlanGate func() ([]PlanGateFinding, error)
	// Realign runs the re-align fixer over request.
	Realign func(ctx context.Context, request RealignRequest) (RealignProposal, error)
	// RealignCap returns the most cards the proposed entries may change before Go records them, and the setting's full name.
	RealignCap func() (cap int, key string, err error)
	// RecordRealign records entries in the decision record, each amending the plan, in one commit.
	// That commit also carries the plan-ahead record.
	// It returns the recording's refusal, which names its own way forward, or empty once the entries are committed.
	RecordRealign func(entries []RealignEntry) (refusal string, err error)
	// AmendmentPath is the plan amendment record, which a recorded amending entry writes.
	AmendmentPath string
	// StuckCount returns how many Stuck verdicts of row the run's status history holds, each folded one counted.
	StuckCount func(row string) (int, error)
}

// dependencyAwait is the DependencyAwait producer.
type dependencyAwait struct {
	name  string
	phase string
	deps  DependencyAwaitDeps
}

// NewDependencyAwait returns the producer of a DependencyAwait row, identified as name and running in phase.
// With no plan-ahead record it is Done at once; in the after-plan phase it clears the plan-ahead mark first.
// A settled record is Done at once too, but in the after-plan phase a plan amendment record routes it again (step 8).
// In the before-plan phase it is also Done at once on any verdict but wait.
// Otherwise, while a dependency is pending, it yields.
// Before its first such yield it commits the park mark, which names the row.
// It skips that commit when the records checkout's committed record already holds the mark.
// Once none is pending, it clears the park mark and commits that clear alone.
// It then merges the parent and commits the merged tip mark.
// A merge that does not run is Stuck, with its reason.
// In the before-plan phase it then sets the merge record's aligned tip to the merged tip and clears the plan-ahead mark.
// Last, it marks the record merged and settled and is Done.
// The after-plan phase re-aligns instead; see realign.
// A re-entry skips each step whose mark the record holds, save a realigned mark that did not land; see realign.
func NewDependencyAwait(name, phase string, deps DependencyAwaitDeps) shedengine.ShedProducer {
	return &dependencyAwait{name: name, phase: phase, deps: deps}
}

// Call runs one pass of the row; see NewDependencyAwait.
func (p *dependencyAwait) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	record, found, err := ReadPlanAhead(p.deps.RecordPath, p.deps.RecordLockPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the plan-ahead record: %w", p.name, err)
	}
	facts := awaitFacts{
		found:        found,
		settled:      record.Settled,
		afterPlan:    p.phase == DependencyAwaitAfterPlan,
		waitVerdict:  record.Verdict == AheadVerdictWait,
		hasMergedTip: record.MergedTip != "",
	}
	var pending []string
	var tip string
	var mergeErr error
	for {
		switch decideAwait(facts) {
		case awaitDone:
			return shedengine.Done, shedengine.OutputPointer{}, nil
		case awaitReadAmendment:
			facts.amended, err = p.amended()
			if err != nil {
				return "", shedengine.OutputPointer{}, err
			}
			facts.amendmentRead = true
		case awaitReroute:
			return p.reroute()
		case awaitClearAheadOf:
			return p.clearAheadOf()
		case awaitReadPending:
			pending, err = p.deps.Pending()
			if err != nil {
				return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the pending dependencies: %w", p.name, err)
			}
			facts.pendingRead, facts.pending = true, len(pending)
		case awaitPark:
			return p.park(pending)
		case awaitMergeParent:
			if err := p.unpark(record); err != nil {
				return "", shedengine.OutputPointer{}, err
			}
			tip, facts.mergeStuck, mergeErr = p.deps.MergeParent(ctx)
			facts.mergeRan = true
			facts.mergePaused = errors.Is(mergeErr, parentlock.ErrPaused)
			facts.mergeFailed = mergeErr != nil
		case awaitHaltOnPause:
			// The halt blocks at this row, and the write recording it spends the pause that ended the wait.
			outcome, pointer, err := p.stuck(ctx, facts.mergeStuck)
			pointer.Halt, pointer.ClearPauseAfter = err == nil, err == nil
			return outcome, pointer, err
		case awaitFailOnMerge:
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: merge the parent: %w", p.name, mergeErr)
		case awaitStuckOnMerge:
			return p.stuck(ctx, facts.mergeStuck)
		case awaitMarkMergedTip:
			if err := p.mark(fmt.Sprintf("loom: %s merged the parent at %s", p.name, tip), func(current *PlanAheadRecord) { current.MergedTip = tip }); err != nil {
				return "", shedengine.OutputPointer{}, err
			}
			record.MergedTip, facts.hasMergedTip = tip, true
		case awaitRealign:
			return p.realign(ctx, record)
		case awaitSettle:
			return p.settle(record)
		}
	}
}

// settle settles a before-plan row's record once the parent is merged, and is Done.
func (p *dependencyAwait) settle(record PlanAheadRecord) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := p.deps.AlignTip(record.MergedTip); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: set the aligned tip: %w", p.name, err)
	}
	if err := p.deps.SetAheadOf(nil); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: clear the plan-ahead mark: %w", p.name, err)
	}
	if err := p.mark(fmt.Sprintf("loom: %s settled the plan-ahead record", p.name), func(current *PlanAheadRecord) {
		current.Merged, current.Settled = true, true
	}); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Done, shedengine.OutputPointer{Path: p.deps.RecordPath}, nil
}

// realign runs the after-plan phase's steps once the parent is merged.
// Step 4 takes the drift baseline capture again on the merged tip; its Stuck reason ends the pass.
// Step 5 runs the plan gate over the merged tree.
// Step 6 runs the re-align fixer on the gate's findings and records its entries within the re-align cap.
// Step 7 sets the merge record's aligned tip to the merged tip and marks the record merged.
// Step 8 routes the run.
// A record marked merged skips steps 4, 6 and 7.
// A realigned mark skips step 6 once two records bear it out.
// The committed record holds the mark too, and the plan amendment record holds every title it names.
// Otherwise the recording it was written for did not land, so it is cleared and step 6 runs.
// Entries over the cap leave their Stuck reason in the record.
// A pass returns it in place of step 8 until the run's status history holds that Stuck.
func (p *dependencyAwait) realign(ctx context.Context, record PlanAheadRecord) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if !record.Merged {
		reason, err := p.deps.Recapture(ctx, record.MergedTip)
		if err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: take the drift baseline capture again: %w", p.name, err)
		}
		if reason != "" {
			return p.stuck(ctx, reason)
		}
	}
	findings, err := p.deps.PlanGate()
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: run the plan gate over the merged tree: %w", p.name, err)
	}
	overCap := record.RealignOverCap
	if !record.Merged {
		realigned, err := p.keptRealignedMark(record)
		if err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if !realigned {
			var stop string
			stop, overCap, err = p.reAlignPlan(ctx, record, findings)
			if err != nil {
				return "", shedengine.OutputPointer{}, err
			}
			if stop != "" {
				return p.stuck(ctx, stop)
			}
		}
		if err := p.deps.AlignTip(record.MergedTip); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: set the aligned tip: %w", p.name, err)
		}
		if err := p.mark(fmt.Sprintf("loom: %s marked the plan-ahead record merged", p.name), func(current *PlanAheadRecord) { current.Merged = true }); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
	}
	if overCap != "" {
		stucks, err := p.deps.StuckCount(p.name)
		if err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: count the row's recorded Stucks: %w", p.name, err)
		}
		// The status is written after the call returns, so a Stuck returned earlier can still be lost.
		if record.RealignOverCapStuck == 0 || stucks < record.RealignOverCapStuck {
			return p.showOverCap(ctx, overCap, stucks+1)
		}
	}
	return p.route(ctx, findings)
}

// keptRealignedMark reports whether record's realigned mark stands.
// It does once the committed record holds it too and the plan amendment record holds every title it names.
// The committed record alone is not enough, since another commit of the records checkout can land the mark early.
// It clears a mark that does not stand.
func (p *dependencyAwait) keptRealignedMark(record PlanAheadRecord) (bool, error) {
	if !record.Realigned {
		return false, nil
	}
	committed, found, err := p.deps.CommittedRecord()
	if err != nil {
		return false, fmt.Errorf("loomshed: %s: read the committed plan-ahead record: %w", p.name, err)
	}
	if found && committed.Realigned {
		amendment, _, err := ReadAmendment(p.deps.AmendmentPath)
		if err != nil {
			return false, fmt.Errorf("loomshed: %s: %w", p.name, err)
		}
		unrecorded := func(title string) bool { return !slices.Contains(amendment.Titles, title) }
		if !slices.ContainsFunc(record.RealignedTitles, unrecorded) {
			return true, nil
		}
	}
	if err := p.writeRealignedMark(false, nil); err != nil {
		return false, fmt.Errorf("loomshed: %s: clear a realigned mark whose recording did not land: %w", p.name, err)
	}
	return false, nil
}

// writeRealignedMark rewrites the working record's realigned mark and titles, with no over-cap reason and no commit.
func (p *dependencyAwait) writeRealignedMark(realigned bool, titles []string) error {
	return UpdatePlanAhead(p.deps.RecordPath, p.deps.RecordLockPath, func(current PlanAheadRecord, _ bool) (PlanAheadRecord, error) {
		current.Realigned, current.RealignedTitles, current.RealignOverCap = realigned, titles, ""
		return current, nil
	})
}

// showOverCap returns the over-cap Stuck with reason.
// Before it does, it commits nth, the number of Stucks the row's history holds once this one is recorded.
func (p *dependencyAwait) showOverCap(ctx context.Context, reason string, nth int) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := p.mark(fmt.Sprintf("loom: %s reported the re-align entries over the cap", p.name), func(current *PlanAheadRecord) { current.RealignOverCapStuck = nth }); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return p.stuck(ctx, reason)
}

// reAlignPlan runs step 6: the re-align fixer, the cap check and the recording.
// stop is the Stuck reason of a fixer that could not run or gave no report that passes.
// It is also the Stuck reason of a recording the decision verb refused.
// overCap is the Stuck reason of entries over the cap.
// It is committed with a realigned mark that names no entry, and the caller runs step 7 before it ends the pass on it.
// Entries at or under the cap are recorded with the realigned mark and their titles in the same commit.
func (p *dependencyAwait) reAlignPlan(ctx context.Context, record PlanAheadRecord, findings []PlanGateFinding) (stop, overCap string, err error) {
	dependencies := make([]string, len(record.Dependencies))
	for i, dependency := range record.Dependencies {
		dependencies[i] = dependency.Slug
	}
	proposal, err := p.deps.Realign(ctx, RealignRequest{Findings: findings, Dependencies: dependencies, MergedTip: record.MergedTip})
	if err != nil {
		return "", "", fmt.Errorf("loomshed: %s: run the re-align fixer: %w", p.name, err)
	}
	if proposal.Halt != "" {
		return proposal.Halt, "", nil
	}
	if proposal.Failure != "" {
		return fmt.Sprintf("%s; way forward: %s, which runs the fixer again, or %s", proposal.Failure, resumeInWorktree, gotoPlanWrite), "", nil
	}
	limit, key, err := p.deps.RealignCap()
	if err != nil {
		return "", "", fmt.Errorf("loomshed: %s: read the re-align cap: %w", p.name, err)
	}
	if cards := realignCardCount(proposal.Entries); cards > limit {
		reason := fmt.Sprintf("the re-align report %s proposes entries changing %d plan cards, over %s of %d, so no entry is recorded; "+
			"way forward: record the calls with \"lym loom decision add --amends-plan\" in the task worktree, then %s, which routes the run to %s; or %s; "+
			"a resume with no call recorded drops the report's proposals",
			proposal.ReportPath, cards, key, limit, resumeInWorktree, NamePlanBurlerReview, gotoPlanWrite)
		if err := p.mark(fmt.Sprintf("loom: %s recorded no re-align entry over the cap", p.name), func(current *PlanAheadRecord) {
			current.Realigned, current.RealignedTitles, current.RealignOverCap = true, nil, reason
		}); err != nil {
			return "", "", err
		}
		return "", reason, nil
	}
	if len(proposal.Entries) == 0 {
		return "", "", p.mark(fmt.Sprintf("loom: %s found no re-align entry to record", p.name), func(current *PlanAheadRecord) {
			current.Realigned, current.RealignedTitles = true, nil
		})
	}
	return p.recordEntries(proposal.Entries)
}

// recordEntries records entries through the told recording.
// The same commit carries the realigned mark, which names their titles.
// The mark is written before the recording, which commits it, and is put back when the recording is refused or fails.
func (p *dependencyAwait) recordEntries(entries []RealignEntry) (stop, overCap string, err error) {
	titles := make([]string, len(entries))
	recorded := make([]RealignEntry, len(entries))
	for i, entry := range entries {
		titles[i] = strings.TrimSpace(entry.Title)
		recorded[i] = entry
		recorded[i].Decision = strings.TrimSpace(entry.Decision) + " " + cardsSentence(entry.Cards)
	}
	if err := p.writeRealignedMark(true, titles); err != nil {
		return "", "", fmt.Errorf("loomshed: %s: write the realigned mark: %w", p.name, err)
	}
	refusal, err := p.deps.RecordRealign(recorded)
	if err == nil && refusal == "" {
		return "", "", nil
	}
	if restoreErr := p.writeRealignedMark(false, nil); restoreErr != nil {
		return "", "", fmt.Errorf("loomshed: %s: put the realigned mark back after a recording that did not land: %w", p.name, restoreErr)
	}
	if err != nil {
		return "", "", fmt.Errorf("loomshed: %s: record the re-align entries: %w", p.name, err)
	}
	return fmt.Sprintf("the re-align entries were not recorded: %s; way forward: once its cause is cleared, %s, which runs the fixer again, or %s", refusal, resumeInWorktree, gotoPlanWrite), "", nil
}

// route runs step 8 over the plan gate's findings.
// With a plan amendment record the row marks the record settled and reroutes to the plan review.
// With neither an amendment record nor a finding it marks the record settled, clears the plan-ahead mark and is Done.
// With findings and no amendment record it is Stuck for the parent.
func (p *dependencyAwait) route(ctx context.Context, findings []PlanGateFinding) (shedengine.Outcome, shedengine.OutputPointer, error) {
	amended, err := p.amended()
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if !amended && len(findings) > 0 {
		texts := make([]string, len(findings))
		for i, finding := range findings {
			texts[i] = finding.ID + " " + finding.Text
		}
		return p.stuck(ctx, fmt.Sprintf("the plan gate finds %d findings over the merged tree and no plan amendment records how the plan follows the landed dependencies: %s; "+
			"way forward: record the calls with \"lym loom decision add --amends-plan\" in the task worktree, then %s, which routes the run to %s; or %s",
			len(findings), strings.Join(texts, "; "), resumeInWorktree, NamePlanBurlerReview, gotoPlanWrite))
	}
	if err := p.mark(fmt.Sprintf("loom: %s settled the plan-ahead record", p.name), func(current *PlanAheadRecord) { current.Settled = true }); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if amended {
		return p.reroute()
	}
	return p.clearAheadOf()
}

// reroute returns the Stuck that takes the row's reroute edge to the plan review, which carries the plan amendment.
// The plan-ahead mark stays set until the row's Done on its re-entry.
func (p *dependencyAwait) reroute() (shedengine.Outcome, shedengine.OutputPointer, error) {
	return shedengine.Stuck, shedengine.OutputPointer{
		Reroute: true,
		Reason:  fmt.Sprintf("the plan amendment record holds entries that re-align the plan onto the landed dependencies, so %s routes the run to the plan review", p.name),
	}, nil
}

// clearAheadOf clears the plan-ahead mark and is Done.
func (p *dependencyAwait) clearAheadOf() (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := p.deps.SetAheadOf(nil); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: clear the plan-ahead mark: %w", p.name, err)
	}
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// amended reports whether the plan amendment record exists.
func (p *dependencyAwait) amended() (bool, error) {
	_, found, err := ReadAmendment(p.deps.AmendmentPath)
	if err != nil {
		return false, fmt.Errorf("loomshed: %s: %w", p.name, err)
	}
	return found, nil
}

// stuck returns the Stuck that halts the run with reason, or the context's error once ctx has ended.
func (p *dependencyAwait) stuck(ctx context.Context, reason string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := cancelErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
}

// The ways forward the re-align Stucks name.
const (
	resumeInWorktree = "\"lym loom resume\" in the task worktree"
	gotoPlanWrite    = "\"lym loom goto --to " + NamePlanWrite + "\", then \"lym loom resume\", which writes the plan anew against the merged tree"
)

// realignCardCount counts the plan cards entries change: each card once, and each entry naming no card as one.
func realignCardCount(entries []RealignEntry) int {
	cards := map[string]bool{}
	count := 0
	for _, entry := range entries {
		if len(entry.Cards) == 0 {
			count++
		}
		for _, card := range entry.Cards {
			cards[strings.TrimSpace(card)] = true
		}
	}
	return count + len(cards)
}

// cardsSentence names the cards an entry changes as the closing sentence of its recorded decision.
// An entry naming no card says some card must carry it.
func cardsSentence(cards []string) string {
	if len(cards) == 0 {
		return "Cards: none named; some card of the plan must carry this entry."
	}
	return "Cards: " + strings.Join(cards, ", ") + "."
}

// park yields on the pending dependencies.
// Before it does, it writes and commits the park mark naming this row, unless the committed record already holds it.
func (p *dependencyAwait) park(pending []string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	committed, found, err := p.deps.CommittedRecord()
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the committed plan-ahead record: %w", p.name, err)
	}
	if !found || committed.Parked != p.name {
		message := fmt.Sprintf("loom: %s parked on %s", p.name, strings.Join(pending, ", "))
		if err := p.mark(message, func(current *PlanAheadRecord) { current.Parked = p.name }); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
	}
	return shedengine.Yield, shedengine.OutputPointer{}, nil
}

// unpark clears the park mark and commits the clear on its own.
// It commits when the working record or the committed one still holds the mark.
// A clear that a crash left uncommitted is therefore committed.
func (p *dependencyAwait) unpark(record PlanAheadRecord) error {
	committed, found, err := p.deps.CommittedRecord()
	if err != nil {
		return fmt.Errorf("loomshed: %s: read the committed plan-ahead record: %w", p.name, err)
	}
	if record.Parked == "" && (!found || committed.Parked == "") {
		return nil
	}
	return p.mark(fmt.Sprintf("loom: %s cleared the park mark", p.name), func(current *PlanAheadRecord) { current.Parked = "" })
}

// mark rewrites the plan-ahead record through change and commits it alone with message.
func (p *dependencyAwait) mark(message string, change func(current *PlanAheadRecord)) error {
	err := UpdatePlanAhead(p.deps.RecordPath, p.deps.RecordLockPath, func(current PlanAheadRecord, _ bool) (PlanAheadRecord, error) {
		change(&current)
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("loomshed: %s: write the plan-ahead record: %w", p.name, err)
	}
	if err := p.deps.CommitRecord(message); err != nil {
		return fmt.Errorf("loomshed: %s: commit the plan-ahead record: %w", p.name, err)
	}
	return nil
}
