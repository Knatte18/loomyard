// owner.go holds the choices about who may land.
// They cover the owner checks, the parent lock recheck, the pre-verify and the hand-off of a landed run.

package landingcore

import "fmt"

// OwnerStep names a step of the owner checks: the one the caller has made, or the one it is to make next.
type OwnerStep int

// The steps of the owner checks.
const (
	// OwnerStart is the start of the checks of a landing.
	OwnerStart OwnerStep = iota
	// OwnerStartHandedOver is the start of the read of whether another machine owns the run now.
	OwnerStartHandedOver
	// OwnerGoOn lets the landing go on.
	OwnerGoOn
	// OwnerEnd ends the call with the answer's Stop.
	OwnerEnd

	// OwnerReconcileOnly leaves the verdict to the origin reconcile alone.
	OwnerReconcileOnly
	// OwnerReadReconcile reads the origin reconcile, and OwnerJudgeReconcile judges its report.
	OwnerReadReconcile
	OwnerJudgeReconcile
	// OwnerReadParent reads who owns the parent.
	OwnerReadParent
	// OwnerReadSubject reads what adopting the run takes.
	OwnerReadSubject
	// OwnerReadElsewhere reads whether another machine owns the run now.
	OwnerReadElsewhere
	// OwnerFailElsewhere ends the call on the failed read of that, which the driver waits out.
	OwnerFailElsewhere
	// OwnerHandOver hands the run over to the answer's Owner under its Subject.
	OwnerHandOver
	// OwnerFailHandOver ends the call on a hand-over that did not hand the run over.
	OwnerFailHandOver
)

// OwnerFacts is what has been read for the owner checks.
// A field not yet read holds its zero value.
type OwnerFacts struct {
	// Last is the step the caller has just made.
	Last OwnerStep
	// Producer is the calling row's name, which an error carries.
	Producer string
	// Prefix opens the reason of an owner halt, and Rerun is the way forward of a check that could not be judged.
	Prefix, Rerun string
	// Slug is the run's slug.
	Slug string
	// RootSubject is what adopting the prime takes.
	RootSubject string

	// Held marks that the parent already holds the task's work.
	Held bool
	// ReconcileWired, ParentWired, HandOverWired and ElsewhereWired mark what the run can read and do.
	ReconcileWired, ParentWired, HandOverWired, ElsewhereWired bool
	// PushSkipped marks a hub whose pushes are skipped.
	PushSkipped bool

	// Unreachable marks a reconcile that could not reach origin.
	Unreachable bool
	// Reconcile is the verdict on the reconcile's report.
	Reconcile Stop
	// ElsewhereOwners are the owners of the report's entries another machine owns, in the report's order.
	ElsewhereOwners []string

	// ParentError is the failed read of the parent's owner.
	ParentError error
	// ParentHere marks a parent this machine may land on.
	// ParentSlug is its pair's slug, empty for the prime, and ParentOwner the other machine that owns it.
	ParentHere              bool
	ParentSlug, ParentOwner string

	// Subject is what adopting the run takes, empty when it is not known.
	Subject string

	// Elsewhere marks a run another machine owns now, and ElsewhereOwner names that machine.
	// ElsewhereFailed marks a failed read of that ownership.
	Elsewhere, ElsewhereFailed bool
	ElsewhereOwner             string

	// HandedOver marks a hand-over that handed the run over, and HandOverError is what it returned.
	HandedOver    bool
	HandOverError error
}

// OwnerAnswer is what the owner checks call for next.
type OwnerAnswer struct {
	// Step is the step that is due.
	Step OwnerStep
	// Stop ends the call when Step is OwnerEnd.
	Stop Stop
	// Owner and Subject are what a hand-over names.
	Owner, Subject string
}

// OwnerCheck judges, from the reads made so far, whether this machine may land the run.
// A parent already holding the task's work is judged by the origin reconcile alone.
// Otherwise a run another machine owns is handed over where that is wired.
// Where it is not wired, such a run halts with a way forward, as does a parent another machine owns.
// An unreachable origin is transient, so the checks run again once origin answers.
func OwnerCheck(f OwnerFacts) OwnerAnswer {
	step := func(next OwnerStep) OwnerAnswer { return OwnerAnswer{Step: next} }
	end := func(kind StopKind, reason string) OwnerAnswer {
		return OwnerAnswer{Step: OwnerEnd, Stop: Stop{Kind: kind, Reason: reason}}
	}
	runOwner := ""
	if len(f.ElsewhereOwners) > 0 {
		runOwner = f.ElsewhereOwners[0]
	}
	parentHere := !f.ParentWired || f.ParentHere
	// judgeOwners follows the read of the run's owner and, when it is due, of the parent's.
	judgeOwners := func() OwnerAnswer {
		if runOwner == "" && parentHere {
			return step(OwnerGoOn)
		}
		return step(OwnerReadSubject)
	}
	// readOwners follows the reconcile.
	readOwners := func() OwnerAnswer {
		switch {
		case runOwner != "" && f.HandOverWired:
			return step(OwnerReadSubject)
		case f.ParentWired:
			return step(OwnerReadParent)
		}
		return judgeOwners()
	}

	switch f.Last {
	case OwnerStart:
		switch {
		case f.Held:
			return step(OwnerReconcileOnly)
		case f.ReconcileWired:
			return step(OwnerReadReconcile)
		}
		return readOwners()
	case OwnerReadReconcile:
		if f.Unreachable {
			return end(StopTransient, fmt.Sprintf("landingshed: %s: origin was unreachable, so who owns this run could not be judged; the landing's re-step judges it once origin answers", f.Producer))
		}
		return step(OwnerJudgeReconcile)
	case OwnerJudgeReconcile:
		if f.Reconcile.Kind != StopNone {
			return OwnerAnswer{Step: OwnerEnd, Stop: f.Reconcile}
		}
		return readOwners()
	case OwnerReadParent:
		if f.ParentError != nil {
			return end(StopHalt, f.Prefix+fmt.Sprintf("could not read who owns the parent: %v; %s", f.ParentError, f.Rerun))
		}
		return judgeOwners()
	case OwnerReadSubject:
		if runOwner != "" && f.HandOverWired {
			subject := f.Subject
			if subject == "" {
				subject = f.Slug
			}
			return OwnerAnswer{Step: OwnerHandOver, Owner: runOwner, Subject: subject}
		}
		return end(StopHalt, f.Prefix+ownerHaltReason(f, runOwner, parentHere))

	case OwnerStartHandedOver:
		if !f.ElsewhereWired || f.PushSkipped {
			return step(OwnerGoOn)
		}
		return step(OwnerReadElsewhere)
	case OwnerReadElsewhere:
		switch {
		case f.ElsewhereFailed:
			return step(OwnerFailElsewhere)
		case !f.Elsewhere:
			return step(OwnerGoOn)
		}
		return OwnerAnswer{Step: OwnerHandOver, Owner: f.ElsewhereOwner, Subject: f.Subject}

	case OwnerHandOver:
		if !f.HandedOver {
			return step(OwnerFailHandOver)
		}
		return end(StopHalt, f.Prefix+fmt.Sprintf("%v; the landing finishes on that machine, and nothing more is merged or pushed here", f.HandOverError))
	}
	return step(OwnerGoOn)
}

// ownerHaltReason words the reason of an owner halt for the run f names.
// runOwner is the machine owning the run, empty when this machine does.
// Each wording names the owners at fault and the adopt commands that move them.
func ownerHaltReason(f OwnerFacts, runOwner string, parentHere bool) string {
	subject := f.Subject
	if subject == "" {
		subject = f.Slug
	}
	parentSubject, parentName := f.RootSubject, "the prime"
	if f.ParentSlug != "" {
		parentSubject, parentName = f.ParentSlug, fmt.Sprintf("the parent pair %q", f.ParentSlug)
	}
	adoptParentHere := "lym adopt " + parentSubject
	adoptRunWithParent := fmt.Sprintf("lym adopt %s %s", parentSubject, subject)
	if parentSubject == subject {
		adoptRunWithParent = "lym adopt " + subject
	}
	adoptOnParentOwner := fmt.Sprintf(`run "lym adopt %s" on machine %q`, subject, f.ParentOwner)

	switch {
	case runOwner == "":
		return fmt.Sprintf(`%s is owned by machine %q, so this machine does not land on it; way forward: adopt it here with "%s", which takes the run over and runs its check, after which the run goes on by itself once the check is green, or %s`,
			parentName, f.ParentOwner, adoptParentHere, adoptOnParentOwner)
	case parentHere:
		return fmt.Sprintf(`this run is owned by machine %q, so this machine does not land it; way forward: run "lym adopt %s" here`, runOwner, subject)
	default:
		return fmt.Sprintf(`this run is owned by machine %q and %s by machine %q, so this machine lands neither; way forward: %s, or run "%s" here`,
			runOwner, parentName, f.ParentOwner, adoptOnParentOwner, adoptRunWithParent)
	}
}

// LockRecheckFacts is what the re-read of the parent lock record just before a landing found.
type LockRecheckFacts struct {
	// ReadError is the read's failure on an unreadable record, nil when the record was read.
	ReadError error
	// Found marks a record, and SameRun one that names this run.
	Found, SameRun bool
	// Branch is the parent branch.
	Branch string
	// Prefix opens both reasons.
	Prefix string
	// UnreadableKind and NotOwnedKind name the halt kinds of the two halts.
	UnreadableKind, NotOwnedKind string
}

// LockRecheck halts a landing whose parent lock record is unreadable or no longer names this run.
// Its zero Stop lets the landing go on.
func LockRecheck(f LockRecheckFacts) Stop {
	switch {
	case f.ReadError != nil:
		return Stop{Kind: StopHalt, HaltKind: f.UnreadableKind, Reason: fmt.Sprintf("%sthe parent lock record of %q is unreadable before the landing: %v; nothing was landed; way forward: run \"lym batten lock release %s\" from the prime, then \"lym loom resume\" in the task worktree", f.Prefix, f.Branch, f.ReadError, f.Branch)}
	case f.Found && f.SameRun:
		return Stop{}
	}
	return Stop{Kind: StopHalt, HaltKind: f.NotOwnedKind, Reason: fmt.Sprintf("%sthe parent lock on %q no longer names this run, so something released it before the landing: another machine's ownership of the run, whose hand-over releases it, or an operator's `lym batten lock release`; nothing was landed; way forward: `lym loom resume` once the run is this machine's, which after an operator's release holds already", f.Prefix, f.Branch)}
}

// PreVerifyStep names a step of the pre-verify: the one the caller has made, or the one it is to make next.
type PreVerifyStep int

// The steps of the pre-verify.
const (
	// PreStart is the start of the pre-verify, before the parent lock is read.
	PreStart PreVerifyStep = iota
	// PreSkip leaves nothing to do.
	PreSkip

	// The reads of the other run that holds the parent lock.
	// PreJudgeLock judges one lock entry, and PreHolder takes it as the holder.
	PreReadLocks
	PreJudgeLock
	PreHolder

	// The reads of whether the lock-free merge is gated.
	PreReadHeld
	PreReadEntry
	PreReadMergeRecord
	PreReadLeader

	// The gate and what follows it.
	PreGate
	PreEnd
	PreAgain
	PreReadHeadAfter
	PreKeepPass

	// Whether a lock holder's batch landed the run during the gate.
	PreStartOvertaken
	PreReadOvertaken
	PreOvertaken

	// Whether the pass still judges the landing under the lock.
	PreStartStands
	PreReadStandsHead
	PreReadParentHead
	PreStands

	// Whether the pass passed at the task head as it stands.
	PreStartAtHead
	PreReadAtHead
	PreAtHead

	// Whether the pass stands for the gate of the locked merge.
	PreStartGate
	PreReadGateHead
	PreRunGate
	PreGatePassed
)

// PreVerifyFacts is what has been read for the pre-verify.
// A field not yet read holds its zero value.
type PreVerifyFacts struct {
	// Last is the step the caller has just made.
	Last PreVerifyStep

	// LockWired marks a run with a parent lock store.
	LockWired bool
	// EntryErrored, EntryAlive, EntryOnParent and EntrySameRun describe one lock entry.
	EntryErrored, EntryAlive, EntryOnParent, EntrySameRun bool

	// Held marks that the parent already holds the task's work.
	Held bool
	// QueueWired marks a run with a landing queue.
	QueueWired bool
	// EntryFound and EntryLanded mark the run's queue entry and its landed outcome.
	EntryFound, EntryLanded bool
	// HeadUnchanged marks a task head read without failure that equals the one it is compared with.
	HeadUnchanged bool
	// MergeFound marks a merge record, and MergedTip is the parent tip it names.
	MergeFound bool
	MergedTip  string
	// LeftToLeader marks a holder whose batch lands the run.
	LeftToLeader bool

	// Ended marks a gate or fixer that ended the call, and Overtaken a batch that landed the run during the gate.
	Ended, Overtaken bool

	// LockHeld marks that this process holds the parent lock.
	LockHeld bool
	// EntryReadFailed marks a failed read of the queue entry.
	EntryReadFailed bool

	// Passed marks a pre-verify that passed in this pass.
	Passed bool
	// ParentUnchanged marks a parent head read without failure that equals the tip the pass gated.
	ParentUnchanged bool
	// MergedUpToDate marks a merge-in that brought no parent commits.
	MergedUpToDate bool
}

// NextPreVerifyStep returns the step of the pre-verify that follows f.Last, given what has been read.
// A run gates its merge only while another live run holds the parent lock and no batch of that run lands it.
// A pass stands only while neither the task head nor the parent moved.
func NextPreVerifyStep(f PreVerifyFacts) PreVerifyStep {
	when := func(holds bool, then PreVerifyStep) PreVerifyStep {
		if holds {
			return then
		}
		return PreSkip
	}

	switch f.Last {
	case PreStart:
		return when(f.LockWired, PreReadLocks)
	case PreJudgeLock:
		return when(!f.EntryErrored && f.EntryAlive && f.EntryOnParent && !f.EntrySameRun, PreHolder)

	case PreReadHeld:
		switch {
		case f.Held:
			return PreSkip
		case f.QueueWired:
			return PreReadEntry
		}
		return PreReadMergeRecord
	case PreReadEntry:
		// A queue entry landed at the task head is not gated again.
		return when(!(f.EntryFound && f.EntryLanded && f.HeadUnchanged), PreReadMergeRecord)
	case PreReadMergeRecord:
		return when(f.MergeFound && f.MergedTip != "", PreReadLeader)
	case PreReadLeader:
		return when(!f.LeftToLeader, PreGate)

	case PreGate:
		switch {
		case f.Ended:
			return PreEnd
		case f.Overtaken:
			return PreAgain
		}
		return PreReadHeadAfter
	case PreReadHeadAfter:
		if !f.HeadUnchanged {
			return PreAgain
		}
		return PreKeepPass

	case PreStartOvertaken:
		return when(!f.LockHeld && f.QueueWired, PreReadOvertaken)
	case PreReadOvertaken:
		return when(!f.EntryReadFailed && f.EntryFound && f.EntryLanded, PreOvertaken)

	case PreStartStands:
		return when(f.Passed, PreReadStandsHead)
	case PreReadStandsHead:
		return when(f.HeadUnchanged, PreReadParentHead)
	case PreReadParentHead:
		return when(f.ParentUnchanged, PreStands)

	case PreStartAtHead:
		return when(f.Passed, PreReadAtHead)
	case PreReadAtHead:
		return when(f.HeadUnchanged, PreAtHead)

	case PreStartGate:
		if f.MergedUpToDate && f.Passed {
			return PreReadGateHead
		}
		return PreRunGate
	case PreReadGateHead:
		if f.HeadUnchanged {
			return PreGatePassed
		}
		return PreRunGate
	}
	return PreSkip
}

// HandOffFacts is what a landed run's hand-off is ordered from.
type HandOffFacts struct {
	// Ledger records the landing in the parent's push ledger.
	// Without it the run commits its records itself.
	Ledger bool
	// WritesDone has the run write the board's done itself.
	WritesDone bool
	// QueueWired marks a run with a landing queue.
	QueueWired bool
}

// HandOffStep is one step of a landed run's hand-off.
type HandOffStep int

// The steps of the hand-off.
const (
	// HandOffStopIfHandedOver ends the call when another machine owns the run now.
	HandOffStopIfHandedOver HandOffStep = iota
	// HandOffWriteIndexRow writes the run's index row.
	HandOffWriteIndexRow
	// HandOffApplyLocalPattern writes the declared local changes and joins their notice to the landing's.
	HandOffApplyLocalPattern
	// HandOffPushRecords commits the run's records.
	HandOffPushRecords
	// HandOffMarkDone writes the board's done.
	HandOffMarkDone
	// HandOffReadHead fails the call on a failed read of the landed head.
	HandOffReadHead
	// HandOffLandLocally records the landing in the ledger.
	HandOffLandLocally
	// HandOffRemoveAttempts removes the fixer attempt record.
	HandOffRemoveAttempts
	// HandOffRemoveQueueEntry removes the run's queue entry.
	HandOffRemoveQueueEntry
	// HandOffNotify queues the notice, when there is one.
	HandOffNotify
)

// HandOffSteps returns the steps of a landed run's hand-off, in order.
// The index row is written before the records commit that carries it.
func HandOffSteps(f HandOffFacts) []HandOffStep {
	steps := []HandOffStep{HandOffStopIfHandedOver, HandOffWriteIndexRow, HandOffApplyLocalPattern}
	if f.Ledger {
		steps = append(steps, HandOffReadHead, HandOffLandLocally)
	} else {
		steps = append(steps, HandOffPushRecords)
		if f.WritesDone {
			steps = append(steps, HandOffMarkDone)
		}
	}
	steps = append(steps, HandOffRemoveAttempts)
	if f.QueueWired {
		steps = append(steps, HandOffRemoveQueueEntry)
	}
	return append(steps, HandOffNotify)
}
