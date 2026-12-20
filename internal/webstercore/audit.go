// audit.go decides whether pending audit findings can be accepted, from what was read about their paths.
// It also judges a path on the run's records side and the HEAD an acceptance may stand on.
// And it decides whether a failed batch's pathless fabric references may be accepted.

package webstercore

import (
	"fmt"
	"strings"
)

// The reasons and notes a finding's path carries in a refusal.
const (
	// ReasonNoPath is the reason of a finding that names no path.
	ReasonNoPath = "the finding names no path"
	// ReasonNoBatchHead is the reason of a tracked path when the run recorded no batch head to compare it with.
	ReasonNoBatchHead = "no batch head recorded to compare against"
	// NoteChangedRecords is the note of a records-side path that differs from what it held when Master spawned.
	NoteChangedRecords = "changed since Master spawned"
	// NoteKeptFriction is the note of a changed records-side path that exists under the friction directory.
	// Such a path is kept as written, never restored: the restore could delete a note the base commit lacks.
	NoteKeptFriction = "a friction note changed since Master spawned, kept as written"
)

// The way-forward steps that accepting and clearing findings name.
const (
	// StepAcceptAudit accepts the pending findings.
	StepAcceptAudit = "lym webster accept-audit"
	// StepResetToStart moves the task branch back to the run's start commit.
	StepResetToStart = "lym webster reset --to start"
	// StepRun runs, or starts, the run.
	StepRun = "lym webster run"
)

// UncheckablePath is a finding's path that nothing the run recorded can check.
type UncheckablePath struct {
	Path string
	// Reason says why, empty when the run recorded no batch head to compare the path with.
	Reason string
}

// AuditEvidence is what has been read about the pending findings' paths when their acceptance is decided.
type AuditEvidence struct {
	// Pathless says whether any finding names no path.
	Pathless bool
	// DifferingPlan holds the plan files that differ from the plan the run recorded.
	DifferingPlan []string
	// DifferingGit holds the other paths that differ from Head.
	DifferingGit []string
	Unverifiable []UncheckablePath
	// RecordsChanged holds the changed records-side paths to restore.
	RecordsChanged []string
	// KeptNotes holds the changed friction notes, accepted as written.
	KeptNotes []string
	// ContractDeleteClause is the delete route of the uncleared contract files, empty when there is none.
	ContractDeleteClause string
	// ContractAbsent says whether a path was cleared on an absent contract file.
	ContractAbsent bool
	// Head is the commit the paths were compared with.
	Head string
	// RecordsBase is the records side's commit from before Master could write.
	RecordsBase string
	// PlanPathClause is the way forward for differing plan files.
	PlanPathClause string
}

// AuditPartKind names which evidence a part of an acceptance refusal states.
type AuditPartKind string

// The kinds of refusal part, one per kind of evidence.
const (
	AuditContractFiles  AuditPartKind = "contract files"
	AuditPlanDiffers    AuditPartKind = "plan differs"
	AuditHeadDiffers    AuditPartKind = "differs from head"
	AuditKeptNote       AuditPartKind = "kept friction note"
	AuditRecordsChanged AuditPartKind = "records changed"
	AuditUnverifiable   AuditPartKind = "unverifiable"
)

// AuditPart is one part of an acceptance refusal.
type AuditPart struct {
	Kind AuditPartKind
	Text string
}

// AuditVerdict is whether the pending findings are accepted.
type AuditVerdict struct {
	Accept bool
	// OnAbsentContract says that the acceptance rests partly on an absent contract file.
	OnAbsentContract bool
	// Parts holds a refusal's parts in the order they are worded.
	Parts []AuditPart
}

// JudgeAuditAcceptance accepts the pending findings when every path holds up against its evidence.
// A differing, unverifiable, changed records-side or uncleared contract path refuses, and so does a pathless finding.
// A kept friction note alone does not refuse; a refusal for another reason names it.
func JudgeAuditAcceptance(e AuditEvidence) AuditVerdict {
	if len(e.DifferingPlan) == 0 && len(e.DifferingGit) == 0 && len(e.Unverifiable) == 0 &&
		len(e.RecordsChanged) == 0 && e.ContractDeleteClause == "" && !e.Pathless {
		return AuditVerdict{Accept: true, OnAbsentContract: e.ContractAbsent}
	}
	var parts []AuditPart
	add := func(kind AuditPartKind, text string) {
		parts = append(parts, AuditPart{Kind: kind, Text: text})
	}
	if e.ContractDeleteClause != "" {
		add(AuditContractFiles, e.ContractDeleteClause)
	}
	if len(e.DifferingPlan) > 0 {
		add(AuditPlanDiffers, fmt.Sprintf("plan file(s) differ from the plan the run recorded: %s; way forward: %s", strings.Join(e.DifferingPlan, ", "), e.PlanPathClause))
	}
	if len(e.DifferingGit) > 0 {
		add(AuditHeadDiffers, "differs from the last batch head; "+WayForwardSteps(RestoreStep(e.Head, e.DifferingGit), StepAcceptAudit))
	}
	for _, p := range e.KeptNotes {
		add(AuditKeptNote, p+": "+NoteKeptFriction)
	}
	if len(e.RecordsChanged) > 0 {
		add(AuditRecordsChanged, fmt.Sprintf("%s %s; %s", strings.Join(e.RecordsChanged, ", "), NoteChangedRecords, WayForwardSteps(RecordsRestoreStep(e.RecordsBase, e.RecordsChanged), StepAcceptAudit)))
	}
	if len(e.Unverifiable) > 0 || e.Pathless {
		var what []string
		for _, u := range e.Unverifiable {
			reason := u.Reason
			if reason == "" {
				reason = ReasonNoBatchHead
			}
			what = append(what, fmt.Sprintf("%s cannot be checked: %s", u.Path, reason))
		}
		if e.Pathless {
			what = append(what, ReasonNoPath)
		}
		add(AuditUnverifiable, fmt.Sprintf("%s; %s", strings.Join(what, "; "), WayForwardSteps(StepResetToStart, StepRun)))
	}
	return AuditVerdict{Parts: parts}
}

// RecordsSideClass is how a suspect path stands with respect to the run's records side.
type RecordsSideClass int

const (
	// RecordsSideRest is a path off the records side, judged against the task branch.
	RecordsSideRest RecordsSideClass = iota
	// RecordsSideClean is a records-side path unchanged since its base.
	RecordsSideClean
	// RecordsSideChanged is a changed records-side path to restore.
	RecordsSideChanged
	// RecordsSideKept is a changed friction note, kept as written.
	RecordsSideKept
)

// ClassifyRecordsSide classifies a path from its place, its state and whether it is a friction note to keep.
func ClassifyRecordsSide(onRecords, clean, keptFriction bool) RecordsSideClass {
	switch {
	case !onRecords:
		return RecordsSideRest
	case clean:
		return RecordsSideClean
	case keptFriction:
		return RecordsSideKept
	default:
		return RecordsSideChanged
	}
}

// HeadOutcome is what one head check or walk answered.
type HeadOutcome int

const (
	// HeadUnchecked means the check has not been made.
	HeadUnchecked HeadOutcome = iota
	// HeadReconciled means only clean parent merges lie above the expected commit.
	HeadReconciled
	// HeadMismatched means some other commit lies there.
	HeadMismatched
	// HeadReadFailed means a git read failed.
	HeadReadFailed
)

// AcceptHeadFacts is what is known so far of the HEAD an acceptance stands on.
type AcceptHeadFacts struct {
	// Last is HEAD against the last batch head.
	Last HeadOutcome
	// HasFixedBase and HasFixedHead say whether the verify gate recorded the range of its fix commits.
	HasFixedBase bool
	HasFixedHead bool
	// FixedIsLast says whether the fixed head is the last batch head itself.
	FixedIsLast bool
	// FixedExist says whether both fixed commits exist, nil until read.
	FixedExist *bool
	// FixedBase is the fixed base against the last batch head.
	FixedBase HeadOutcome
	// FixedHead is HEAD against the fixed head.
	FixedHead HeadOutcome
}

// AcceptHeadStep is either the next read due or the answer on HEAD.
type AcceptHeadStep int

const (
	// AcceptHeadAccept means HEAD is acceptable.
	AcceptHeadAccept AcceptHeadStep = iota
	// CheckLastHead asks for AcceptHeadFacts.Last.
	CheckLastHead
	// ReadFixedExist asks for AcceptHeadFacts.FixedExist.
	ReadFixedExist
	// WalkFixedBase asks for AcceptHeadFacts.FixedBase.
	WalkFixedBase
	// CheckFixedHead asks for AcceptHeadFacts.FixedHead.
	CheckFixedHead
	// RefuseAcceptHead refuses over the mismatch with the last batch head.
	RefuseAcceptHead
	// FailAcceptHead returns the error of the read that just failed.
	FailAcceptHead
)

// StepAcceptHead accepts HEAD when it reconciles to the last batch head through clean parent merges.
// It also accepts HEAD reconciling to the verify gate's fixed head, when the fixed base reconciles to the last head.
// Nothing but such merges may lie below the fixed base, since only the commits above it were vetted.
func StepAcceptHead(f AcceptHeadFacts) AcceptHeadStep {
	switch {
	case f.Last == HeadUnchecked:
		return CheckLastHead
	case f.Last == HeadReconciled:
		return AcceptHeadAccept
	case f.Last == HeadReadFailed:
		return FailAcceptHead
	case !f.HasFixedBase || !f.HasFixedHead || f.FixedIsLast:
		return RefuseAcceptHead
	case f.FixedExist == nil:
		return ReadFixedExist
	case !*f.FixedExist:
		return RefuseAcceptHead
	}
	for _, check := range []struct {
		outcome HeadOutcome
		due     AcceptHeadStep
	}{{f.FixedBase, WalkFixedBase}, {f.FixedHead, CheckFixedHead}} {
		switch check.outcome {
		case HeadUnchecked:
			return check.due
		case HeadMismatched:
			return RefuseAcceptHead
		case HeadReadFailed:
			return FailAcceptHead
		}
	}
	return AcceptHeadAccept
}

// FabricAcceptFacts is what is known so far of a failed batch whose fabric references are to be accepted.
type FabricAcceptFacts struct {
	// FailedUncheckable says whether the batch is terminal failed and holds uncheckable findings.
	FailedUncheckable bool
	// OnlyFabric says whether every such finding is a pathless fabric reference.
	OnlyFabric bool
	// HasStart says whether the batch recorded its start commit.
	HasStart bool
	// AtStart says whether HEAD is the start commit, nil until read.
	AtStart *bool
	// Reachable says whether HEAD descends from the start commit, nil until read.
	Reachable *bool
	// Clean says whether the worktree holds no uncommitted work, nil until read.
	Clean *bool
	// ReadOnly says whether every reference records a read-only command, nil until read.
	ReadOnly *bool
}

// FabricAcceptStep is either the next read due or the answer on a batch's fabric references.
type FabricAcceptStep int

const (
	// FabricRefuseNotFailed refuses a batch that is not a failed one with uncheckable findings.
	FabricRefuseNotFailed FabricAcceptStep = iota + 1
	// FabricRefuseOtherFinding refuses a finding that is not a pathless fabric reference.
	FabricRefuseOtherFinding
	// FabricRefuseNoStart refuses a batch with no start commit.
	FabricRefuseNoStart
	// FabricReadHead asks for FabricAcceptFacts.AtStart.
	FabricReadHead
	// FabricReadReachable asks for FabricAcceptFacts.Reachable.
	FabricReadReachable
	// FabricRefuseUnreachable refuses a HEAD off the start commit's history.
	FabricRefuseUnreachable
	// FabricReadClean asks for FabricAcceptFacts.Clean.
	FabricReadClean
	// FabricRefuseDirty refuses a worktree with uncommitted work.
	FabricRefuseDirty
	// FabricReadReadOnly asks for FabricAcceptFacts.ReadOnly.
	FabricReadReadOnly
	// FabricRefuseWriting refuses to keep commits over a command that is not read-only.
	FabricRefuseWriting
	// FabricAcceptAtStart accepts on HEAD being the start commit with a clean tree.
	FabricAcceptAtStart
	// FabricAcceptKeptCommits accepts and keeps the batch's commits, its commands being read-only.
	FabricAcceptKeptCommits
)

// StepFabricAccept accepts the fabric references of a failed batch only over a clean tree.
// HEAD must also be the batch's start commit, or descend from it with every reference a read-only command.
func StepFabricAccept(f FabricAcceptFacts) FabricAcceptStep {
	switch {
	case !f.FailedUncheckable:
		return FabricRefuseNotFailed
	case !f.OnlyFabric:
		return FabricRefuseOtherFinding
	case !f.HasStart:
		return FabricRefuseNoStart
	case f.AtStart == nil:
		return FabricReadHead
	case !*f.AtStart && f.Reachable == nil:
		return FabricReadReachable
	case !*f.AtStart && !*f.Reachable:
		return FabricRefuseUnreachable
	case f.Clean == nil:
		return FabricReadClean
	case !*f.Clean:
		return FabricRefuseDirty
	case *f.AtStart:
		return FabricAcceptAtStart
	case f.ReadOnly == nil:
		return FabricReadReadOnly
	case !*f.ReadOnly:
		return FabricRefuseWriting
	default:
		return FabricAcceptKeptCommits
	}
}

// RestoreStep is the step that restores paths to head with git.
func RestoreStep(head string, paths []string) string {
	return fmt.Sprintf("git checkout %s -- %s (rm a path the head does not hold)", head, strings.Join(paths, " "))
}

// RecordsRestoreStep is the step that restores records-side paths to the records side's commit base.
func RecordsRestoreStep(base string, paths []string) string {
	return fmt.Sprintf("restore %s to records-side commit %s (rm a path that commit does not hold)", strings.Join(paths, " "), base)
}
