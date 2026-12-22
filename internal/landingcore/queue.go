// queue.go holds the landing queue's choices that Finalize makes over its reads.
// They cover the join, a held landing's commit, the leader's order and the watch for a late run.
// The bisection of a failed batch, the landing of a passing prefix and the batch wait are here too.

package landingcore

import (
	"slices"
	"time"
)

// JoinFacts is what has been read about a run that may write a landing queue entry.
// A field not yet read holds its zero value, which is never a reason to write none.
type JoinFacts struct {
	// QueueWired marks a run with a landing queue.
	QueueWired bool
	// NeedsGitHub is whether the landing needs GitHub, and NeedsGitHubFailed marks a failed read of it.
	NeedsGitHub, NeedsGitHubFailed bool
	// Squash marks a hub whose landings squash.
	Squash bool
	// Mode is the landing's pull-request mode, empty when none is read.
	Mode string
	// MergeInMode is the mode whose landing never squashes.
	MergeInMode string
}

// JoinAnswer is whether a run writes a queue entry, and how that entry lands.
type JoinAnswer struct {
	Writes bool
	// TrueMerge marks an entry that lands as a merge commit.
	TrueMerge bool
}

// JoinChoice reports whether a run writes a landing queue entry and whether the entry lands as a true merge.
// A run with no queue writes none, nor does one whose landing needs GitHub or whose need could not be read.
func JoinChoice(f JoinFacts) JoinAnswer {
	return JoinAnswer{
		Writes:    f.QueueWired && !f.NeedsGitHub && !f.NeedsGitHubFailed,
		TrueMerge: !f.Squash || f.Mode == f.MergeInMode,
	}
}

// HeldLandingFacts is what has been read to find the commit that landed a run whose work the parent holds.
// A field not yet read holds its zero value.
type HeldLandingFacts struct {
	// EntryCommit is the commit the run's landed queue entry names.
	EntryCommit string
	// EntryOnParent marks that the parent holds EntryCommit.
	EntryOnParent bool
	// Newest is the newest parent commit naming the run, and NewestFound marks that there is one.
	Newest      string
	NewestFound bool
	// ParentHead is the parent branch's head.
	ParentHead string
}

// HeldLandingCommit returns the commit that landed a held run, and reports whether it is the run's own.
// The queue entry's commit wins while the parent holds it, then the newest parent commit naming the run.
// With neither it returns the parent's head, which is not the run's own.
// An own answer needs no further read.
func HeldLandingCommit(f HeldLandingFacts) (string, bool) {
	switch {
	case f.EntryOnParent:
		return f.EntryCommit, true
	case f.NewestFound:
		return f.Newest, true
	}
	return f.ParentHead, false
}

// HeldLandingBase returns the revision a held landing's diff starts at, empty when it is not known.
// Only a commit of the run's own has one, its first parent.
func HeldLandingBase(commit string, own bool) string {
	if !own {
		return ""
	}
	return commit + "^1"
}

// LeadFacts is what has been read by the time a leading run's next step is picked.
// A field not yet read holds its zero value.
type LeadFacts struct {
	// Last is the step the caller has just made.
	Last LeadStep
	// Held marks that the parent branch already holds the run's work.
	Held bool
	// MergeSeam marks that a trial merge of the parent can be made, and Clean that it met no conflict.
	MergeSeam, Clean bool
	// Members is how many runs the batch took, the leader's own included.
	Members int
	// Joined marks that a joining run stopped the batch's gate.
	Joined bool
	// AttemptUndecoded marks a fixer attempt record that does not decode.
	AttemptUndecoded bool
	// FixerBaseline marks an attempt record that names a fixer change's baseline.
	FixerBaseline bool
	// EntryFound marks a queue entry for the run, and EntryHasOutcome one that holds an outcome.
	EntryFound, EntryHasOutcome bool
}

// LeadStep names a step of a leading run: one the caller has made, or the one it is to make next.
type LeadStep int

// The steps of a leading run.
const (
	// LeadStart is the start of a lead, before any step.
	LeadStart LeadStep = iota

	// The steps of the lead, in order.
	LeadReadHeld
	LeadLandHeld
	LeadCheckMerge
	LeadReadMergeClean
	LeadFreeLock
	LeadTakeBatch
	LeadAlone
	LeadBatch
	LeadSettle

	// The read of the fixer attempt record and its answers.
	LeadReadAttempts
	LeadChangeHeld
	LeadNoChange

	// The read of the queue entry of a run a session works on, and its answers.
	LeadReadEntry
	LeadKeepOut
	LeadLeaveEntry
)

// NextLeadStep returns the step that follows the facts' last one.
// A run whose work the parent holds lands as held, and one whose merge would conflict frees the parent lock.
// Otherwise it takes its batch, leads it only with two or more runs, and takes it again when a run joined.
// An attempt record that does not decode counts as holding a fixer change.
// Only an entry that is found with no outcome is kept out of other batches.
func NextLeadStep(f LeadFacts) LeadStep {
	switch f.Last {
	case LeadReadHeld:
		if f.Held {
			return LeadLandHeld
		}
		return LeadCheckMerge
	case LeadCheckMerge:
		if f.MergeSeam {
			return LeadReadMergeClean
		}
		return LeadTakeBatch
	case LeadReadMergeClean:
		if !f.Clean {
			return LeadFreeLock
		}
		return LeadTakeBatch
	case LeadTakeBatch:
		if f.Members < 2 {
			return LeadAlone
		}
		return LeadBatch
	case LeadBatch:
		if f.Joined {
			return LeadReadHeld
		}
		return LeadSettle
	case LeadReadAttempts:
		if f.AttemptUndecoded || f.FixerBaseline {
			return LeadChangeHeld
		}
		return LeadNoChange
	case LeadReadEntry:
		if f.EntryFound && !f.EntryHasOutcome {
			return LeadKeepOut
		}
		return LeadLeaveEntry
	}
	return LeadReadHeld
}

// GateWatchFacts is what has been read about a batch gate that a joining run may stop.
// A field not yet read holds its zero value.
type GateWatchFacts struct {
	// QueueWired marks a run with a landing queue.
	QueueWired bool
	// Members is how many runs the gate judges, 0 for a gate set to watch none.
	Members int
	// Window is how long a gate stays young enough to take a joining run.
	Window time.Duration
	// SleepWired marks a run that can wait between its reads of the queue.
	SleepWired bool
	// BatchSize is the most runs a batch holds.
	BatchSize int
	// EntryFound marks a queue entry for a lone leader, and HeadIsEntry one that names the task head.
	EntryFound, HeadIsEntry bool
	// Joiner marks that a joining run was found while the gate ran.
	Joiner bool
	// GateFailed marks a gate that returned an error, and ContextDone a call that was cancelled.
	GateFailed, ContextDone bool
}

// GateWatchAnswer is what a batch gate does about a joining run.
type GateWatchAnswer struct {
	// Marks is set for a gate that leaves its mark in the queue.
	Marks bool
	// Watches is set for a gate that reads the queue for a joining run.
	Watches bool
	// FollowsHead is set for a lone leader, whose entry must name the task head before its gate is watched.
	FollowsHead bool
	// Follows is set when the entry can name the task head, and MovesEntry when it has to be rewritten for that.
	Follows, MovesEntry bool
	// Stops is set when the joining run stopped the gate, so the batch is taken again.
	Stops bool
}

// GateWatch answers how a batch gate treats a run that joins while it is young.
// The gate is watched only with a queue, a restart window, a sleeper and a batch below its size.
// A stop counts only for a joining run while the gate failed and the call lives,
// so a gate that ended on its own keeps its verdict.
func GateWatch(f GateWatchFacts) GateWatchAnswer {
	marks := f.QueueWired && f.Members > 0
	watches := marks && f.Window > 0 && f.SleepWired && f.Members < f.BatchSize
	return GateWatchAnswer{
		Marks:       marks,
		Watches:     watches,
		FollowsHead: watches && f.Members == 1,
		Follows:     f.EntryFound,
		MovesEntry:  f.EntryFound && !f.HeadIsEntry,
		Stops:       f.Joiner && f.GateFailed && !f.ContextDone,
	}
}

// BisectionStage is which choice of a failed batch's bisection the facts are for.
type BisectionStage int

// The choices of a bisection.
const (
	// BisectionPrefix judges the gate's verdict on one prefix.
	BisectionPrefix BisectionStage = iota
	// BisectionSettled picks what the narrowed chain leaves to do.
	BisectionSettled
	// BisectionCulprit picks what a failing leader does.
	BisectionCulprit
)

// BisectionAction is what a bisection does next.
type BisectionAction int

// The actions of a bisection.
const (
	// BisectPassed records the prefix as passing.
	BisectPassed BisectionAction = iota
	// BisectFailed records the prefix as failing.
	BisectFailed
	// BisectHaltUnjudged halts on a gate that judged no code.
	BisectHaltUnjudged
	// BisectGiveUp gives up the batch and lands none of it.
	BisectGiveUp
	// BisectLandPrefix lands the passing prefix and leaves the rest out.
	BisectLandPrefix
	// BisectFailLeader takes the leader, the culprit, to its own failure.
	BisectFailLeader
	// BisectEndSpent ends a culprit with no fix attempt left.
	BisectEndSpent
	// BisectRunFixer runs the culprit's fixer.
	BisectRunFixer
)

// BisectionFacts is what has been read by the time a choice of a bisection is made.
type BisectionFacts struct {
	Stage BisectionStage
	// Passed, Unjudged and BudgetOnly are the gate's verdict on a prefix; none of them is a failure on a run's work.
	Passed, Unjudged, BudgetOnly bool
	// Passing is the length of the longest prefix that passed.
	Passing int
	// Spent is the fix attempts the culprit has spent, out of FixAttempts.
	Spent, FixAttempts int
}

// BisectionAnswer is the action a choice of a bisection picks.
type BisectionAnswer struct {
	Action BisectionAction
}

// BisectionStep returns what a failed batch's bisection does at the facts' stage.
// A prefix failing only on test budgets gives up the batch.
// With no passing prefix the leader is the culprit; otherwise the passing prefix lands.
// A culprit whose spent attempts reach its cap ends spent, else its fixer runs.
func BisectionStep(f BisectionFacts) BisectionAnswer {
	switch f.Stage {
	case BisectionSettled:
		if f.Passing == 0 {
			return BisectionAnswer{Action: BisectFailLeader}
		}
		return BisectionAnswer{Action: BisectLandPrefix}
	case BisectionCulprit:
		if f.Spent >= f.FixAttempts {
			return BisectionAnswer{Action: BisectEndSpent}
		}
		return BisectionAnswer{Action: BisectRunFixer}
	}
	switch {
	case f.Passed:
		return BisectionAnswer{Action: BisectPassed}
	case f.Unjudged:
		return BisectionAnswer{Action: BisectHaltUnjudged}
	case f.BudgetOnly:
		return BisectionAnswer{Action: BisectGiveUp}
	}
	return BisectionAnswer{Action: BisectFailed}
}

// PrefixStage is which choice of a passing prefix's landing the facts are for.
type PrefixStage int

// The choices of a prefix's landing, in order.
const (
	// PrefixMember judges whether one run of the prefix still stands.
	PrefixMember PrefixStage = iota
	// PrefixMembers judges the prefix once every run of it was judged.
	PrefixMembers
	// PrefixHead judges the parent's head.
	PrefixHead
	// PrefixMove judges the guarded move of the parent.
	PrefixMove
	// PrefixLedger picks whether the landings go to the ledger.
	PrefixLedger
)

// PrefixAction is what a prefix's landing does next.
type PrefixAction int

// The actions of a prefix's landing.
const (
	// PrefixProceed goes on to the next step of the landing.
	PrefixProceed PrefixAction = iota
	// PrefixReadAtHead reads whether the leader's task branch is at its entry's head.
	PrefixReadAtHead
	// PrefixReadStands reads whether a queued run still stands.
	PrefixReadStands
	// PrefixLeaveOut leaves a run out of the batch.
	PrefixLeaveOut
	// PrefixRebuild moves nothing, so the chain is built again.
	PrefixRebuild
	// PrefixStuckDirtyParent is stuck on the parent's dirty worktree.
	PrefixStuckDirtyParent
	// PrefixFail is the error of the move.
	PrefixFail
	// PrefixWriteLedger writes each run's landing to the ledger.
	PrefixWriteLedger
	// PrefixSkipLedger writes none.
	PrefixSkipLedger
)

// PrefixFacts is what has been read by the time a choice of a prefix's landing is made.
type PrefixFacts struct {
	Stage PrefixStage
	// Leader marks the run that leads the batch, and LeftOut one already left out.
	Leader, LeftOut bool
	// StandsRead marks that whether the run stands was read, and Stands is the answer.
	StandsRead, Stands bool
	// AnyLeftOut marks a prefix holding a run that is left out.
	AnyLeftOut bool
	// Head is the parent's head, and Base the commit the chain was built on.
	Head, Base string
	// Refused marks a move a merge guard refused over a dirty worktree.
	// Failed marks any error of the move, and Moved a parent that did move.
	Refused, Failed, Moved bool
	// HandOffLedger marks a landing whose hand-off writes the ledger.
	HandOffLedger bool
}

// PrefixAnswer is the action a choice of a prefix's landing picks.
type PrefixAnswer struct {
	Action PrefixAction
}

// PrefixLanding returns what the landing of a passing prefix does at the facts' stage.
// Every run must still stand, the leader by its task head only, and a run left out already is not read again.
// A run left out, a parent off the chain's base and a move that did not happen each rebuild the chain.
func PrefixLanding(f PrefixFacts) PrefixAnswer {
	answer := func(a PrefixAction) PrefixAnswer { return PrefixAnswer{Action: a} }
	switch f.Stage {
	case PrefixMember:
		switch {
		case f.StandsRead && f.Stands && !f.LeftOut:
			return answer(PrefixProceed)
		case f.StandsRead:
			return answer(PrefixLeaveOut)
		case f.Leader:
			return answer(PrefixReadAtHead)
		case f.LeftOut:
			return answer(PrefixLeaveOut)
		}
		return answer(PrefixReadStands)
	case PrefixMembers:
		if f.AnyLeftOut {
			return answer(PrefixRebuild)
		}
	case PrefixHead:
		if f.Head != f.Base {
			return answer(PrefixRebuild)
		}
	case PrefixMove:
		switch {
		case f.Refused:
			return answer(PrefixStuckDirtyParent)
		case f.Failed:
			return answer(PrefixFail)
		case !f.Moved:
			return answer(PrefixRebuild)
		}
	case PrefixLedger:
		if f.HandOffLedger {
			return answer(PrefixWriteLedger)
		}
		return answer(PrefixSkipLedger)
	}
	return answer(PrefixProceed)
}

// The batch wait's poll spacing starts at gatherPollBase.
// It doubles to gatherPollCeiling while the set of runs waited for is unchanged.
const (
	gatherPollBase    = 5 * time.Second
	gatherPollCeiling = 30 * time.Second
)

// GatherStage is which choice of the batch wait the facts are for.
type GatherStage int

// The choices of the batch wait, in order.
const (
	// GatherStart picks whether the run waits at all.
	GatherStart GatherStage = iota
	// GatherClock judges the deadline.
	GatherClock
	// GatherOwnEntry judges the run's own queue entry.
	GatherOwnEntry
	// GatherOtherEntry judges whether another run's entry may count toward a full batch.
	GatherOtherEntry
	// GatherCount judges whether the queue holds a full batch.
	GatherCount
	// GatherRunCheck judges whether one in-flight run is waited for.
	GatherRunCheck
	// GatherDue judges the runs waited for.
	GatherDue
	// GatherPause judges a pause and times the next sleep.
	GatherPause
)

// GatherAction is what the batch wait does next.
type GatherAction int

// The actions of the batch wait.
const (
	// GatherProceed goes on to the next step of the wait.
	GatherProceed GatherAction = iota
	// GatherEnd ends the wait, or leaves a run or entry out of it.
	GatherEnd
	// GatherSleep sleeps and reads again.
	GatherSleep
)

// GatherFacts is what has been read by the time a choice of the batch wait is made.
// A field not yet read holds its zero value.
type GatherFacts struct {
	Stage GatherStage

	// Window is the longest the wait lasts.
	Window time.Duration
	// RunsWired, QueueWired and MemberSeams are the seams the wait needs.
	RunsWired, QueueWired, MemberSeams bool
	// BatchSize is the most runs a batch holds.
	BatchSize int

	// Now is the time of this read and Deadline the end of the wait.
	Now, Deadline time.Time

	// Found marks a queue entry, and HasOutcome one that holds an outcome.
	Found, HasOutcome bool
	// Own marks the caller's own entry or run.
	Own bool
	// Queued is how many runs a batch could take now, the caller's included.
	Queued int

	// SameParent, Running and PastReview describe an in-flight run.
	SameParent, Running, PastReview bool
	// HasEntry marks an in-flight run with a queue entry.
	HasEntry bool
	// Left is the run's estimated time to Finalize, and Known marks that there is an estimate.
	Left  time.Duration
	Known bool

	// Due holds the runs waited for now, and WaitedFor those of the last sleep, nil before the first.
	Due, WaitedFor []string
	// Paused marks a pause covering the caller.
	Paused bool
	// PriorPause is the last sleep's poll spacing.
	PriorPause time.Duration
}

// GatherAnswer is what a choice of the batch wait picks.
type GatherAnswer struct {
	Action GatherAction
	// Pause is the poll spacing of a sleep, and Sleep how long it lasts, which never passes the deadline.
	Pause, Sleep time.Duration
	// DueChanged marks a sleep for another set of runs than the last one.
	DueChanged bool
}

// GatherStep returns what the batch wait does at the facts' stage.
// A run waits only with a window, its seams and a batch of two or more.
// The wait ends at the deadline, and when the caller's entry is gone or has an outcome.
// It also ends when the queue holds a full batch, when no run is due and when a pause covers the caller.
// A run is due when it runs on the same parent, is past its last review row, has no entry and arrives by the deadline.
// The poll spacing doubles to its ceiling while the due runs are unchanged.
func GatherStep(f GatherFacts) GatherAnswer {
	var ends bool
	switch f.Stage {
	case GatherStart:
		ends = f.Window <= 0 || !f.RunsWired || !f.QueueWired || !f.MemberSeams || f.BatchSize < 2
	case GatherClock:
		ends = !f.Now.Before(f.Deadline)
	case GatherOwnEntry:
		ends = !f.Found || f.HasOutcome
	case GatherOtherEntry:
		ends = f.Own || f.HasOutcome
	case GatherCount:
		ends = f.Queued >= f.BatchSize
	case GatherRunCheck:
		ends = f.Own || !f.SameParent || !f.Running || !f.PastReview || f.HasEntry ||
			!f.Known || f.Now.Add(f.Left).After(f.Deadline)
	case GatherDue:
		ends = len(f.Due) == 0
	case GatherPause:
		if f.Paused {
			return GatherAnswer{Action: GatherEnd}
		}
		changed := !slices.Equal(f.Due, f.WaitedFor)
		pause := gatherPollBase
		if !changed {
			pause = min(2*f.PriorPause, gatherPollCeiling)
		}
		return GatherAnswer{Action: GatherSleep, Pause: pause, Sleep: min(pause, f.Deadline.Sub(f.Now)), DueChanged: changed}
	}
	if ends {
		return GatherAnswer{Action: GatherEnd}
	}
	return GatherAnswer{Action: GatherProceed}
}
