// guard.go holds the choices of the parent lock wait and of the merge-in a landing row clears before it merges.

package landingcore

import "fmt"

// LockWaitFacts are what one question about the parent lock wait reads.
// The zero value is a lock that was taken, a stretch behind another run's lock and no pause asked.
type LockWaitFacts struct {
	// Producer is the waiting row's name, and Branch the parent branch whose lock it waits for.
	Producer, Branch string
	// HolderSlug names the holder the wait last saw, empty when its last attempt found the lock free.
	HolderSlug string
	// AcquirePaused marks a wait the operator's pause ended.
	AcquirePaused bool
	// UnreadableError is set when the lock record could not be read.
	UnreadableError error
	// AcquireFailed marks every other failure to take the lock.
	AcquireFailed bool

	// LockFree marks an attempt that found the lock free but another run's turn first.
	LockFree bool
	// LockQueueKind and ParentLockKind are the landing wait kinds of the two stretches.
	LockQueueKind, ParentLockKind string

	// PauseSet is what the pause read answered, and PauseError is why it could not be read.
	PauseSet   bool
	PauseError error
}

// LockWaitAnswer is what the facts of a parent lock wait say.
type LockWaitAnswer struct {
	// Stop is how the taken or failed lock ends the call.
	// A StopFail carries no reason: the caller reports its own error.
	Stop Stop
	// WaitKind is the landing wait kind of the stretch.
	WaitKind string
	// Paused reports whether the wait ends for a pause; a pause that cannot be read counts as not asked.
	Paused bool
}

// LockWait judges how a try to take the parent lock ends the call.
// It also names the kind of wait a stretch is, and says whether a pause ends the wait.
func LockWait(f LockWaitFacts) LockWaitAnswer {
	answer := LockWaitAnswer{WaitKind: f.ParentLockKind, Paused: f.PauseError == nil && f.PauseSet}
	if f.LockFree {
		answer.WaitKind = f.LockQueueKind
	}
	switch {
	case f.AcquirePaused && f.HolderSlug == "":
		answer.Stop = Stop{Kind: StopHalt, Reason: fmt.Sprintf("halted while waiting in the parent lock queue on %q behind other runs, as \"lym loom pause --after %s\" asked, and that pause is now cleared; way forward: run \"lym loom resume\", which waits in the queue again until its turn comes", f.Branch, f.Producer)}
	case f.AcquirePaused:
		answer.Stop = Stop{Kind: StopHalt, Reason: fmt.Sprintf("halted while waiting for the parent lock on %q held by %s, as \"lym loom pause --after %s\" asked, and that pause is now cleared; way forward: run \"lym loom resume\", which waits in the queue again until %s frees the lock", f.Branch, f.HolderSlug, f.Producer, f.HolderSlug)}
	case f.UnreadableError != nil:
		answer.Stop = Stop{Kind: StopHalt, Reason: fmt.Sprintf("the parent lock record of %q is unreadable: %v; way forward: run \"lym batten lock release %s\" from the prime, then \"lym loom resume\" in the task worktree", f.Branch, f.UnreadableError, f.Branch)}
	case f.AcquireFailed:
		answer.Stop = Stop{Kind: StopFail}
	}
	return answer
}

// PreMergeStep is a step of clearing the merge state a landing row finds before it merges.
type PreMergeStep int

// The steps of the pre-merge clearing.
const (
	// PreMergeStart is the start of the clearing.
	PreMergeStart PreMergeStep = iota
	// PreMergeReadState probes the pair's merge state.
	PreMergeReadState
	// PreMergeStopSession stops every live conflict session of the run.
	PreMergeStopSession
	// PreMergeAbort aborts the parked merge-in.
	PreMergeAbort

	// PreMergeFree leaves the pair as it was found, free for a fresh merge-in.
	PreMergeFree
	// PreMergeCleared leaves the pair free with the parked merge-in discarded.
	PreMergeCleared

	// PreMergeFailProbe reports that the merge state could not be probed.
	PreMergeFailProbe
	// PreMergeFailStop reports that the run's conflict sessions could not be listed.
	PreMergeFailStop

	// PreMergeStuckParked refuses a parked merge of another verb or source.
	PreMergeStuckParked
	// PreMergeStuckForeign refuses merge state fabric did not start.
	PreMergeStuckForeign
	// PreMergeStuckStop refuses over a conflict session that is still live.
	PreMergeStuckStop
	// PreMergeStuckAbort refuses over a parked merge-in that could not be aborted.
	PreMergeStuckAbort
)

// PreMergeFacts are what the pre-merge clearing has read so far.
type PreMergeFacts struct {
	// Last is the step the caller has just made.
	Last PreMergeStep
	// ProbeWired, StopWired and AbortWired mark what the row can read and do.
	ProbeWired, StopWired, AbortWired bool
	// ParentBranch is the branch the row merges in, and MergeInVerb the verb its own parked record carries.
	ParentBranch, MergeInVerb string

	// ProbeFailed marks a merge state that could not be read.
	ProbeFailed bool
	// NoMerge marks a pair with no merge state, and Parked one holding a fabric merge record.
	NoMerge, Parked bool
	// Verb and Source are the parked record's.
	Verb, Source string

	// StopError is why the sessions were not stopped, and StopGUID names the strand still live, empty when none is known.
	StopError error
	StopGUID  string
	// AbortError is why the abort failed.
	AbortError error
}

// NextPreMergeStep returns the step due after f.Last.
// Only the row's own parked merge-in is discarded: its sessions are stopped first, and a failed stop leaves it parked.
func NextPreMergeStep(f PreMergeFacts) PreMergeStep {
	abort := PreMergeCleared
	if f.AbortWired {
		abort = PreMergeAbort
	}
	switch f.Last {
	case PreMergeStart:
		if !f.ProbeWired {
			return PreMergeFree
		}
		return PreMergeReadState
	case PreMergeReadState:
		switch {
		case f.ProbeFailed:
			return PreMergeFailProbe
		case f.NoMerge:
			return PreMergeFree
		case !f.Parked:
			return PreMergeStuckForeign
		case f.Verb != f.MergeInVerb || f.Source != f.ParentBranch:
			return PreMergeStuckParked
		case f.StopWired:
			return PreMergeStopSession
		}
		return abort
	case PreMergeStopSession:
		switch {
		case f.StopError == nil:
			return abort
		case f.StopGUID == "":
			return PreMergeFailStop
		}
		return PreMergeStuckStop
	default:
		if f.AbortError != nil {
			return PreMergeStuckAbort
		}
		return PreMergeCleared
	}
}

// PreMergeRefusal returns the reason, with its way forward, of a step that refuses the merge state.
// It returns "" for every other step.
func PreMergeRefusal(step PreMergeStep, f PreMergeFacts) string {
	const mergeWayForward = `conclude it with "lym fabric merge --continue" or discard it with "lym fabric merge --abort", then resume; a session lym refuses the verb from reports status: FAILED and the orch runs it`
	switch step {
	case PreMergeStuckParked:
		return fmt.Sprintf("a fabric merge (%s of %s) is in progress in the task worktree; way forward: %s", f.Verb, f.Source, mergeWayForward)
	case PreMergeStuckForeign:
		return "a git merge, cherry-pick or squash that fabric did not start is in progress in the task worktree; way forward: conclude or abort it with git, then resume"
	case PreMergeStuckStop:
		return fmt.Sprintf("a conflict session of this run (strand %s) is still live and could not be stopped: %v; way forward: run \"lym reed remove %s\", then \"lym loom resume\"", f.StopGUID, f.StopError, f.StopGUID)
	case PreMergeStuckAbort:
		return fmt.Sprintf("the parked merge-in of parent branch %q could not be aborted: %v; way forward: %s", f.ParentBranch, f.AbortError, mergeWayForward)
	}
	return ""
}
