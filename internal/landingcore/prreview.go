// prreview.go holds the choices about a landing through a pull request.
// They cover the review's opening, wakes, verdicts and session, and the landing's use of the pull request.

package landingcore

import (
	"fmt"
	"time"
)

// PRState is a pull request's state as GitHub reports it.
type PRState int

// The states of a pull request.
const (
	// PRUnknown is a state that is none of the others.
	PRUnknown PRState = iota
	// PROpen is a pull request neither closed nor merged.
	PROpen
	// PRClosed is a pull request closed without a merge.
	PRClosed
	// PRMerged is a merged pull request.
	PRMerged
)

// PRStatus is what GitHub reports about a pull request.
type PRStatus struct {
	// State is the pull request's state.
	State PRState
	// Draft, Approved and ChangesRequested are its draft mark and standing review verdicts.
	Draft, Approved, ChangesRequested bool
	// HeadSHA is its head commit on GitHub, empty when not reported.
	HeadSHA string
}

// PRFacts is what a pull request under review is judged from.
type PRFacts struct {
	// ForeignOnly asks only whether the branch on GitHub holds a commit the task worktree lacks.
	ForeignOnly bool
	// Status is the pull request's status as read.
	Status PRStatus

	// ReviewEnded and Continue are the record's ended review and continue flag.
	ReviewEnded, Continue bool
	// GatedHead is the head the record has gated.
	GatedHead string
	// Number is the pull request's number.
	Number int

	// Head is the task head.
	Head string
	// DirtyList names the task worktree's uncommitted paths under a cap, empty for a clean tree.
	DirtyList string
	// StaleText marks an open pull request whose text could not be built or set.
	StaleText bool

	// Slug is the run's slug, and TaskBranch its branch.
	Slug, TaskBranch string

	// CommitsRead marks a read of the commits the last answer asked for.
	// Commits names them under a cap, empty for none, and CommitsError is the read's failure.
	CommitsRead  bool
	Commits      string
	CommitsError error
}

// PRVerdict is what a judged pull request calls for.
type PRVerdict int

// The verdicts on a pull request.
const (
	// PRWaitOn lets the review go on.
	PRWaitOn PRVerdict = iota
	// PRDone ends the call, since the review is over.
	PRDone
	// PREndReview records the operator's ending, then ends the call as PRDone does.
	PREndReview
	// PRHalt halts the row with the answer's Reason.
	PRHalt
	// PRReadLackedCommits reads the task commits the merged pull request lacks.
	PRReadLackedCommits
	// PRReadForeignCommits reads the pull request's commits the task worktree lacks.
	PRReadForeignCommits
)

// PRAnswer is what JudgePR answers.
type PRAnswer struct {
	// StopSession marks a read that may end the review or act on its ending,
	// so the session is stopped before the tree is read again.
	StopSession bool
	// Verdict is what the pull request calls for.
	Verdict PRVerdict
	// Reason is the halt's reason with its way forward, when Verdict is PRHalt.
	Reason string
}

// JudgePR judges a pull request's status against the record and the task worktree.
// A merged pull request takes the merged verdicts whatever the continue flag says, since nothing is left to merge.
// The operator's ending leaves the pull request as GitHub has it, so the landing merges it there.
// An open pull request whose branch on GitHub holds a commit the task worktree lacks halts before any ending.
// A stale text holds an open pull request's review open.
func JudgePR(f PRFacts) PRAnswer {
	answer := judgePRVerdict(f)
	answer.StopSession = !f.ForeignOnly && stopsSession(f)
	return answer
}

// stopsSession reports whether the read may end the review or act on its ending.
// A wake that can only keep waiting leaves the session at work instead of stopping and resuming it at every poll.
func stopsSession(f PRFacts) bool {
	ready := f.DirtyList == "" && f.Head == f.GatedHead
	switch {
	case f.Status.State == PRMerged, f.ReviewEnded:
		return true
	case f.Status.State == PRClosed:
		return f.Continue && ready
	case f.StaleText:
		return false
	}
	approved := f.Status.Approved && !f.Status.ChangesRequested && f.Status.HeadSHA == f.GatedHead
	return ready && (f.Continue || approved)
}

// judgePRVerdict returns the verdict of JudgePR.
func judgePRVerdict(f PRFacts) PRAnswer {
	verdict := func(v PRVerdict) PRAnswer { return PRAnswer{Verdict: v} }
	halt := func(reason string) PRAnswer { return PRAnswer{Verdict: PRHalt, Reason: reason} }
	if f.ForeignOnly {
		return judgeForeignHead(f)
	}
	clean := f.DirtyList == ""
	gated := f.Head == f.GatedHead
	dirty := func() PRAnswer {
		return halt(fmt.Sprintf("pull request #%d ended the review, but the task worktree has uncommitted changes: %s; way forward: discard them in the task worktree, after filing any worth keeping as a board note, then run lym loom resume", f.Number, f.DirtyList))
	}

	switch f.Status.State {
	case PRMerged:
		switch {
		case !f.CommitsRead:
			return verdict(PRReadLackedCommits)
		case f.Commits != "":
			return halt(fmt.Sprintf("pull request #%d was merged on GitHub without these task commits: %s; way forward: file them as a board note, then run lym batten cancel %s, then lym board set-status %s done, since the pull request's work is on the parent and the cancel leaves the entry cleared", f.Number, f.Commits, f.Slug, f.Slug))
		case f.Status.HeadSHA != f.GatedHead:
			return halt(fmt.Sprintf("pull request #%d was merged on GitHub at %s, but the head this row gated is %s; way forward: run lym loom goto Finalize, which fast-forwards the local parent to the merge under the lock and lands through the already-landed path, marking the task done, then run the gate over the parent branch in its worktree and file a board note for any fix it needs", f.Number, f.Status.HeadSHA, f.GatedHead))
		case !clean:
			return dirty()
		}
		return verdict(PRDone)

	case PRClosed:
		switch {
		case f.ReviewEnded && clean:
			return verdict(PRDone)
		case f.ReviewEnded:
			return dirty()
		case f.Continue && clean && gated:
			return verdict(PREndReview)
		case f.Continue:
			return verdict(PRWaitOn)
		}
		return halt(fmt.Sprintf("pull request #%d was closed on GitHub without being merged; way forward: reopen it on GitHub and run lym loom resume, or run lym batten cancel %s", f.Number, f.Slug))

	case PROpen:
		if f.ReviewEnded {
			if clean {
				return verdict(PRDone)
			}
			return dirty()
		}
		if foreign := judgeForeignHead(f); foreign.Verdict != PRWaitOn {
			return foreign
		}
		if f.StaleText {
			return verdict(PRWaitOn)
		}
		if f.Continue {
			if !clean || !gated {
				return verdict(PRWaitOn)
			}
			return verdict(PREndReview)
		}
		if f.Status.Approved && !f.Status.ChangesRequested && f.Status.HeadSHA == f.GatedHead && f.Status.HeadSHA == f.Head && clean {
			return verdict(PRDone)
		}
	}
	return verdict(PRWaitOn)
}

// judgeForeignHead halts when the pull request's branch on GitHub holds a commit pushed there by hand.
// A head the row gated or the task worktree holds, or an older one GitHub has not caught up from, waits on.
// A head the task worktree cannot read is foreign too, since every commit the run pushes is in that worktree.
func judgeForeignHead(f PRFacts) PRAnswer {
	head := f.Status.HeadSHA
	switch {
	case head == "" || head == f.GatedHead || head == f.Head:
		return PRAnswer{Verdict: PRWaitOn}
	case !f.CommitsRead:
		return PRAnswer{Verdict: PRReadForeignCommits}
	case f.CommitsError == nil && f.Commits == "":
		return PRAnswer{Verdict: PRWaitOn}
	}
	held := "these commits the task worktree lacks: " + f.Commits
	if f.CommitsError != nil {
		held = fmt.Sprintf("commits the task worktree cannot read (%v)", f.CommitsError)
	}
	return PRAnswer{Verdict: PRHalt, Reason: fmt.Sprintf("pull request #%d's branch %s on GitHub is at %s and holds %s, pushed there by hand, so the run never gated them; way forward: bring them into the task branch in the task worktree, or drop them from the branch on GitHub, then run lym loom resume, which gates a task head not yet gated before it pushes it", f.Number, f.TaskBranch, head, held)}
}

// PRWakeAsk names the choice of a review's wake that PRWake answers.
type PRWakeAsk int

// The choices of a wake.
const (
	// PRAskGateDue asks whether the task head is to be gated.
	PRAskGateDue PRWakeAsk = iota
	// PRAskPoll asks whether the status is read.
	PRAskPoll
	// PRAskAfterPoll asks what a due gate does with the status read.
	PRAskAfterPoll
	// PRAskPollFailure asks what a failed GitHub call of the wait does.
	PRAskPollFailure
	// PRAskNextWait asks how long the wait sleeps next.
	PRAskNextWait
	// PRAskGate asks what the gate's result on a head does.
	PRAskGate
)

// PRGate is what a gate's result on a task head calls for.
type PRGate int

// The answers on a gate's result.
const (
	// PRGateDiscard drops the verdict, since the head moved or the tree changed during the gate.
	PRGateDiscard PRGate = iota
	// PRGateHalt halts the row with the answer's Reason.
	PRGateHalt
	// PRGatePass pushes the head and records it as gated.
	PRGatePass
	// PRGateMailed waits on, since the head's failure was mailed already.
	PRGateMailed
	// PRGateMail mails the answer's Mail to the session, and asks again with the post's outcome.
	PRGateMail
	// PRGateRecordMailed records the head as mailed.
	PRGateRecordMailed
)

// PRPoll is whether a wake reads the pull request's status.
type PRPoll int

// The answers on a poll.
const (
	// PRPollSkip leaves the wake without a status.
	PRPollSkip PRPoll = iota
	// PRPollPending takes the status read before the wait.
	PRPollPending
	// PRPollRead reads the status.
	PRPollRead
)

// PRFailure is what a failed GitHub call of the wait does.
type PRFailure int

// The answers on a failed call.
const (
	// PRFailureQuiet lets the wait go on, the episode already logged.
	PRFailureQuiet PRFailure = iota
	// PRFailureWarn logs the episode's one warning and lets the wait go on.
	PRFailureWarn
	// PRFailureEnd ends the call on the failure.
	PRFailureEnd
)

// PRWakeFacts is what one choice of a wake is made from; each Ask reads the fields of its own group.
type PRWakeFacts struct {
	// Ask is the choice asked for.
	Ask PRWakeAsk

	// Head is the task head the wake read, and Dirty marks uncommitted paths.
	Head  string
	Dirty bool
	// GatedHead and MailedHead are the record's gated and mailed heads.
	GatedHead, MailedHead string

	// Now and LastPoll are the clock and the last status read, zero before the first.
	Now, LastPoll time.Time
	// PollInterval is the least time between two reads.
	PollInterval time.Duration
	// Pending marks a status read before the wait that no wake has taken.
	Pending bool
	// Force marks a wake that needs the status whatever the interval says.
	Force bool
	// Continue is the record's continue flag, and ContinueSeen the flag the last wake read.
	Continue, ContinueSeen bool

	// GateDue is the answer to PRAskGateDue, and Polled marks a wake that has the status.
	GateDue, Polled bool
	// State is the pull request's state.
	State PRState
	// ReviewEnded marks an ended review, and KeepsSession a call that keeps a session.
	ReviewEnded, KeepsSession bool

	// TokenFailure and Transient classify a failed call, and Warned marks an episode already logged.
	TokenFailure, Transient, Warned bool

	// Current is the last sleep, Floor and Ceiling bound the next, and Moved marks a task head that moved.
	Current, Floor, Ceiling time.Duration
	Moved                   bool

	// HeadAfter is the task head read after the gate.
	HeadAfter string
	// Halting marks a gate result that judges no code, and GateReason is its refusal, empty for a pass.
	Halting    bool
	GateReason string
	// Mailable marks a failure the session may be told of.
	// MailTried marks a post made, and MailPosted one that succeeded.
	Mailable, MailTried, MailPosted bool
	// Number is the pull request's number.
	Number int
}

// PRWakeAnswer answers one choice of a wake; each Ask sets the fields of its own group.
type PRWakeAnswer struct {
	// GateDue marks a head to gate.
	GateDue bool
	// Poll is whether the status is read.
	Poll PRPoll
	// CheckForeign reads GitHub's head for a hand commit before the gate's push.
	CheckForeign bool
	// Gate runs the gate, and Mailable marks a failure of it the session may be told of.
	Gate, Mailable bool
	// Failure is what a failed call does.
	Failure PRFailure
	// Wait is the next sleep.
	Wait time.Duration
	// GateStep is what the gate's result calls for.
	GateStep PRGate
	// Reason is the halt's reason, and Mail the text the session is told.
	Reason, Mail string
}

// gateRetryHint closes the mail of a gate failure, naming the way to gate the same head again and what else it does.
const gateRetryHint = "; when the failure lies outside the change, such as a file another process held open, lym loom pr-continue gates this head again, " +
	"but it also ends the review once a head passes the gate, so run it only on the operator's word"

// GateRefusalReason is the Stuck reason for a head the gate refused that the row does not mail to a session.
func GateRefusalReason(number int, head, reason string) string {
	return fmt.Sprintf("the pr-review gate refused task head %s of pull request #%d, committed in the task worktree while the review waited: %s; "+
		"way forward: commit a fix in the task worktree, or leave the head as it is when the failure lies outside the change, "+
		"then run lym loom resume, which gates the task head again before the row pushes it", head, number, reason)
}

// PRWake answers one choice of a wake of the review.
// A clean head that is neither gated nor mailed is due for the gate, which forces a read of the status first.
// Otherwise the status is read once an interval, and at once on the wake that first sees the continue flag.
// A transient failure of a call that is no token failure is waited out, logged once per episode.
// The wait doubles between Floor and Ceiling and returns to Floor when the head moved.
// A gate's verdict counts only for the head it ran over, and a refusal is mailed once per head.
func PRWake(f PRWakeFacts) PRWakeAnswer {
	switch f.Ask {
	case PRAskGateDue:
		return PRWakeAnswer{GateDue: !f.Dirty && f.Head != f.GatedHead && f.Head != f.MailedHead}
	case PRAskPoll:
		due := f.LastPoll.IsZero() || f.Now.Sub(f.LastPoll) >= f.PollInterval
		switch {
		case f.Pending && !due:
			return PRWakeAnswer{Poll: PRPollPending}
		case !due && !f.Force && !(f.Continue && !f.ContinueSeen):
			return PRWakeAnswer{Poll: PRPollSkip}
		}
		return PRWakeAnswer{Poll: PRPollRead}
	case PRAskAfterPoll:
		if !f.GateDue || !f.Polled {
			return PRWakeAnswer{}
		}
		// A failure is mailed only while the call keeps a session and the review goes on with it.
		// A pull request closed with no continue flag halts at this wake, and a mailed head would not be gated again.
		return PRWakeAnswer{
			CheckForeign: f.State == PROpen && !f.ReviewEnded,
			Gate:         f.State != PRMerged,
			Mailable:     f.KeepsSession && !f.ReviewEnded && (f.State != PRClosed || f.Continue),
		}
	case PRAskPollFailure:
		switch {
		case f.TokenFailure || !f.Transient:
			return PRWakeAnswer{Failure: PRFailureEnd}
		case !f.Warned:
			return PRWakeAnswer{Failure: PRFailureWarn}
		}
		return PRWakeAnswer{Failure: PRFailureQuiet}
	case PRAskNextWait:
		if f.Moved {
			return PRWakeAnswer{Wait: f.Floor}
		}
		return PRWakeAnswer{Wait: min(max(f.Current*2, f.Floor), f.Ceiling)}
	}
	return judgeGatedHead(f)
}

// judgeGatedHead answers PRAskGate.
func judgeGatedHead(f PRWakeFacts) PRWakeAnswer {
	step := func(s PRGate) PRWakeAnswer { return PRWakeAnswer{GateStep: s} }
	refused := PRWakeAnswer{GateStep: PRGateHalt, Reason: GateRefusalReason(f.Number, f.Head, f.GateReason)}
	switch {
	case f.HeadAfter != f.Head || f.Dirty:
		return step(PRGateDiscard)
	case f.Halting:
		return PRWakeAnswer{GateStep: PRGateHalt, Reason: f.GateReason}
	case f.GateReason == "":
		return step(PRGatePass)
	case f.MailedHead == f.Head:
		return step(PRGateMailed)
	// Judging an ended review would pass the refused head.
	case !f.Mailable:
		return refused
	case !f.MailTried:
		return PRWakeAnswer{GateStep: PRGateMail, Mail: fmt.Sprintf("the pr-review gate refused task head %s of pull request #%d, so it is not pushed: %s%s", f.Head, f.Number, f.GateReason, gateRetryHint)}
	case !f.MailPosted:
		return refused
	}
	return step(PRGateRecordMailed)
}

// PROpenStep names a step of the review's opening: the one the caller has made, or the one it is to make next.
type PROpenStep int

// The steps of the opening.
const (
	// PROpenStart is the start, after the read of beam.pull_request.
	PROpenStart PROpenStep = iota
	// PROpenHaltMode halts on an unreadable beam.pull_request.
	PROpenHaltMode
	// PROpenResolve reads whether the landing goes through a pull request.
	PROpenResolve
	// PROpenHaltResolver halts with the resolver's reason.
	PROpenHaltResolver
	// PROpenDone ends the call Done.
	PROpenDone

	// The close of a recorded pull request the landing does not go through.
	PROpenCloseRecorded
	PROpenReadToClose
	PROpenClose
	PROpenDropRecord

	// PROpenOpen starts the opening of the landing's pull request.
	PROpenOpen
	// PROpenHold follows the hold while a pause covers the run, and the reads of the head and record.
	PROpenHold
	// PROpenGate gates a head past an ended review's gated head.
	PROpenGate
	// PROpenHaltGate halts with a gate result that judges no code, and PROpenHaltRefused with the refusal of the head.
	PROpenHaltGate
	PROpenHaltRefused
	// PROpenPush pushes the task branch before the GitHub client is opened.
	PROpenPush
	// PROpenClient follows the opening of the GitHub client.
	PROpenClient
	// PROpenWaitEnded waits on an ended review whose gated head is the task head.
	PROpenWaitEnded
	// PROpenDropEnded drops the record of an ended review the task head passed, so the review starts afresh.
	PROpenDropEnded
	// PROpenText follows the build of the pull request's text.
	PROpenText
	// PROpenReadStatus reads the recorded pull request's status.
	PROpenReadStatus
	// PROpenJudgeForeign judges GitHub's head for a hand commit.
	PROpenJudgeForeign
	// PROpenPushFound pushes the task branch of a recorded pull request.
	PROpenPushFound
	// PROpenMarkReady marks a recorded draft ready.
	PROpenMarkReady
	// PROpenWaitClosed waits on a recorded pull request that is not open, with no session.
	PROpenWaitClosed
	// PROpenSessionClosed starts the session of a closed pull request under a continue flag, then waits.
	PROpenSessionClosed
	// PROpenEdit sets the pull request's title and body.
	PROpenEdit
	// PROpenFindOrOpen finds or opens the pull request.
	PROpenFindOrOpen
	// PROpenRecord records the pull request.
	PROpenRecord

	// PROpenSync starts the compare of an open pull request's text in the wait.
	PROpenSync
	// PROpenSyncWarnText logs the episode's one warning of a text that could not be built.
	PROpenSyncWarnText
	// PROpenSyncUnbuilt leaves such a text for a later poll.
	PROpenSyncUnbuilt
	// PROpenSyncCurrent leaves a text GitHub already holds.
	PROpenSyncCurrent
	// PROpenSyncEdit sets the text again.
	PROpenSyncEdit
)

// PROpenFacts is what has been read for the review's opening.
// A field not yet read holds its zero value.
type PROpenFacts struct {
	// Last is the step the caller has just made.
	Last PROpenStep

	// ModeUnreadable marks a failed read of beam.pull_request.
	ModeUnreadable bool
	// ResolverHalt marks a resolver answer that halts.
	// Open and MergeAtOnce are its answer otherwise.
	ResolverHalt, Open, MergeAtOnce bool

	// Found marks a pull request record, and ReviewEnded and Continue are its ended review and continue flag.
	Found, ReviewEnded, Continue bool
	// Head is the task head, and GatedHead the record's gated head.
	Head, GatedHead string
	// GateHalting marks a gate result that judges no code, and GateRefused a refusal of the head.
	GateHalting, GateRefused bool
	// Status is the recorded pull request's status.
	Status PRStatus
	// FoundOpen marks an open pull request found on the task branch rather than opened now.
	FoundOpen bool

	// TextFailed marks a text that could not be built.
	// TextWarned marks an episode already logged.
	// TextCurrent marks a pull request that already holds the text.
	TextFailed, TextWarned, TextCurrent bool
}

// NextPROpenStep returns the step of the review's opening that follows f.Last, given what has been read.
// A landing without a pull request closes a recorded one, and one that merges at once is left to the landing.
// A head past an ended review's gated head is gated before anything pushes it.
// A recorded review not yet ended is pushed only after GitHub's head has been judged, and only at the gated head.
// The wait's compare of the text warns once while the text cannot be built.
func NextPROpenStep(f PROpenFacts) PROpenStep {
	pick := func(holds bool, then, otherwise PROpenStep) PROpenStep {
		if holds {
			return then
		}
		return otherwise
	}
	// afterStatus follows the push of a recorded pull request, or its skip.
	afterStatus := func() PROpenStep {
		switch {
		case f.Status.State == PROpen:
			return PROpenEdit
		case f.Status.State == PRClosed && f.Continue:
			return PROpenSessionClosed
		}
		return PROpenWaitClosed
	}
	afterPush := func() PROpenStep {
		return pick(f.Status.State == PROpen && f.Status.Draft, PROpenMarkReady, afterStatus())
	}

	switch f.Last {
	case PROpenStart:
		return pick(f.ModeUnreadable, PROpenHaltMode, PROpenResolve)
	case PROpenResolve:
		switch {
		case f.ResolverHalt:
			return PROpenHaltResolver
		case !f.Open:
			return PROpenCloseRecorded
		case f.MergeAtOnce:
			return PROpenDone
		}
		return PROpenOpen

	case PROpenCloseRecorded:
		return pick(f.Found, PROpenReadToClose, PROpenDone)
	case PROpenReadToClose:
		return pick(f.Status.State == PROpen, PROpenClose, PROpenDropRecord)

	case PROpenHold:
		if f.Found && f.ReviewEnded && f.Head != f.GatedHead {
			return PROpenGate
		}
		return pick(!f.Found || f.ReviewEnded, PROpenPush, PROpenClient)
	case PROpenGate:
		switch {
		case f.GateHalting:
			return PROpenHaltGate
		case f.GateRefused:
			return PROpenHaltRefused
		}
		return PROpenPush
	case PROpenClient:
		if f.Found && f.ReviewEnded {
			return pick(f.Head == f.GatedHead, PROpenWaitEnded, PROpenDropEnded)
		}
		return PROpenText
	case PROpenText:
		return pick(f.Found, PROpenReadStatus, PROpenFindOrOpen)
	case PROpenReadStatus:
		if f.Status.State == PROpen {
			return PROpenJudgeForeign
		}
		return pick(f.GatedHead == "" || f.Head == f.GatedHead, PROpenPushFound, afterPush())
	case PROpenJudgeForeign:
		return pick(f.GatedHead == "" || f.Head == f.GatedHead, PROpenPushFound, afterPush())
	case PROpenPushFound:
		return afterPush()
	case PROpenMarkReady:
		return afterStatus()
	case PROpenFindOrOpen:
		return pick(f.FoundOpen, PROpenEdit, PROpenRecord)

	case PROpenSync:
		switch {
		case f.TextFailed:
			return pick(f.TextWarned, PROpenSyncUnbuilt, PROpenSyncWarnText)
		case f.TextCurrent:
			return PROpenSyncCurrent
		}
		return PROpenSyncEdit
	}
	return PROpenDone
}

// PRSessionStep names a step of the review's session: the one the caller has made, or the one it is to make next.
type PRSessionStep int

// The steps of the session.
const (
	// PRSessionEnsure starts making sure the run has a live session.
	PRSessionEnsure PRSessionStep = iota
	// PRSessionReadRecorded reads whether the recorded strand is live.
	PRSessionReadRecorded
	// PRSessionReuse keeps the live strand.
	PRSessionReuse
	// PRSessionResume resumes the recorded session, and PRSessionStart starts a new one.
	PRSessionResume
	PRSessionStart
	// PRSessionStartFailed follows a failed start or resume.
	PRSessionStartFailed
	// PRSessionError returns the failure as an error, and PRSessionHalt halts on it.
	PRSessionError
	PRSessionHalt

	// PRSessionCallEnd is the end of the row's call.
	PRSessionCallEnd
	// PRSessionStop stops the session, and PRSessionLeave leaves it running.
	PRSessionStop
	PRSessionLeave

	// PRSessionCheck starts the wake's check that a kept session is live.
	PRSessionCheck
	// PRSessionReadKept reads whether the kept session is live.
	PRSessionReadKept
	// PRSessionWarnUnread logs the episode's one warning of a failed read.
	PRSessionWarnUnread
	// PRSessionWaitOn lets the wait go on.
	PRSessionWaitOn
	// PRSessionHaltEnded halts, since the session ended while the review was open.
	PRSessionHaltEnded
)

// PRSessionFacts is what has been read for the review's session.
type PRSessionFacts struct {
	// Last is the step the caller has just made.
	Last PRSessionStep
	// Strand and SessionID mark a recorded strand and session id.
	Strand, SessionID bool
	// Live marks a live strand.
	Live bool
	// Transient marks a transient start failure, or a call ending on a transient error.
	Transient bool
	// Cancelled marks a call ending on a cancellation.
	Cancelled bool
	// Keeps marks a call that keeps a session.
	Keeps bool
	// ReadFailed marks a failed read of whether the session is live, and Warned an episode already logged.
	ReadFailed, Warned bool
}

// NextPRSessionStep returns the step of the session that follows f.Last, given what has been read.
// A live strand is reused, a recorded session is resumed, and otherwise a session starts.
// The session is left running when the call is cancelled or ends on a transient error.
// A wait whose kept session is not live halts.
func NextPRSessionStep(f PRSessionFacts) PRSessionStep {
	pick := func(holds bool, then, otherwise PRSessionStep) PRSessionStep {
		if holds {
			return then
		}
		return otherwise
	}
	begin := pick(f.SessionID, PRSessionResume, PRSessionStart)

	switch f.Last {
	case PRSessionEnsure:
		return pick(f.Strand, PRSessionReadRecorded, begin)
	case PRSessionReadRecorded:
		return pick(f.Live, PRSessionReuse, begin)
	case PRSessionStartFailed:
		return pick(f.Transient, PRSessionError, PRSessionHalt)
	case PRSessionCallEnd:
		return pick(f.Cancelled || f.Transient, PRSessionLeave, PRSessionStop)
	case PRSessionCheck:
		return pick(f.Keeps, PRSessionReadKept, PRSessionWaitOn)
	case PRSessionReadKept:
		if f.ReadFailed {
			return pick(f.Warned, PRSessionWaitOn, PRSessionWarnUnread)
		}
		return pick(f.Live, PRSessionWaitOn, PRSessionHaltEnded)
	}
	return PRSessionWaitOn
}

// PRLandingStep names a step of the landing's pull-request decision: the one made, or the one to make next.
type PRLandingStep int

// The steps of the decision.
const (
	// PRNeedStart starts the lock-free read of whether the landing needs GitHub.
	PRNeedStart PRLandingStep = iota
	// PRNeedReadRecord reads the run's pull request record.
	PRNeedReadRecord
	// PRNeedReadBeam reads the beam's landing record.
	PRNeedReadBeam
	// PRNeedReadMode reads beam.pull_request.
	PRNeedReadMode
	// PRNeedResolve reads the origin and task commits and asks the resolver.
	PRNeedResolve
	// PRNeedYes and PRNeedNo answer the read.
	PRNeedYes
	PRNeedNo

	// PRLandStart starts the decision under the parent lock.
	PRLandStart
	// PRLandReads reads beam.pull_request, the origin, the task commits and the records.
	PRLandReads
	// PRLandEntry follows those reads.
	PRLandEntry
	// PRLandReadStanding reads the status of the recorded pull request of a beam with none recorded.
	PRLandReadStanding
	// PRLandResolve asks the resolver with the parent's rules.
	PRLandResolve
	// PRLandHaltResolver halts with the resolver's reason.
	PRLandHaltResolver
	// PRLandRecordedBeam decides for the pull request the beam's landing record holds.
	PRLandRecordedBeam
	// PRLandDecision decides for the run's record against the resolver's yes or no.
	PRLandDecision
	// PRLandDropRecorded closes and drops a recorded pull request the landing does not go through.
	PRLandDropRecorded
	// PRLandHalt halts with the answer's Reason.
	PRLandHalt
	// PRLandOpenClient opens the GitHub client.
	PRLandOpenClient
	// PRLandReadStatus reads the recorded pull request's status.
	PRLandReadStatus
	// PRLandReopen reopens the recorded pull request now.
	PRLandReopen
	// PRLandSettle takes the landing the answer's flags describe.
	PRLandSettle

	// PRLandBeam starts the decision for the beam's recorded pull request.
	PRLandBeam
	// PRLandReadBeamStatus reads its status.
	PRLandReadBeamStatus
	// PRLandReadHead reads the task head.
	PRLandReadHead
	// PRLandReadLacked reads the task commits the merged pull request lacks.
	PRLandReadLacked
	// PRLandAsNone decides the landing as with no pull request recorded in the beam.
	PRLandAsNone
)

// PRLandingFacts is what has been read for the landing's pull-request decision.
// A field not yet read holds its zero value.
type PRLandingFacts struct {
	// Last is the step the caller has just made.
	Last PRLandingStep

	// ModeWired and BeamWired mark the reads of beam.pull_request and of a beam's landing record.
	ModeWired, BeamWired bool
	// Found marks a run's pull request record, and Recorded a pull request in the beam's landing record.
	Found, Recorded bool
	// Mode is beam.pull_request, and TrailMode and ReviewMode are its values of those names.
	Mode, TrailMode, ReviewMode string

	// Open and MergeAtOnce are the resolver's answer, Halt marks one that halts, and Why names what it read.
	Open, MergeAtOnce, Halt bool
	Why                     string

	// Status is the pull request's status, and ReviewEnded the record's ended review.
	Status      PRStatus
	ReviewEnded bool
	// URL is the web address of the pull request the step is about.
	URL string
	// Head is the task head.
	Head string
	// Lacked marks a merged pull request that lacks a task commit.
	Lacked bool

	// Prefix opens every halt's reason, and Slug is the run's slug.
	Prefix, Slug string
}

// PRLandingAnswer is what the landing's pull-request decision calls for next.
type PRLandingAnswer struct {
	// Step is the step that is due.
	Step PRLandingStep
	// Merge, Opens, AtOnce, Reopens and DropBeamRecord describe the landing of a PRLandSettle or PRLandReopen step.
	// Merge marks a merge on GitHub, Opens a pull request still to open and AtOnce a landing with no review.
	// Reopens marks a pull request reopened when it merges.
	// DropBeamRecord marks a landing dropped from the beam's landing record once landed.
	Merge, Opens, AtOnce, Reopens, DropBeamRecord bool
	// Reason is the halt's reason with its way forward, when Step is PRLandHalt.
	Reason string
}

// PRLanding returns what follows f.Last in deciding how a landing relates to the run's pull request.
// A record, or a trail mode, needs GitHub without any GitHub call.
// Under the parent lock, a beam with no pull request recorded merges an open one the run's record holds as it stands.
// A landing through a pull request needs the recorded one, unless it merges at once.
// A closed pull request is reopened when its review ended or the landing merges at once, and halts otherwise.
// A beam's recorded pull request merged without a task commit is decided as with none recorded.
func PRLanding(f PRLandingFacts) PRLandingAnswer {
	step := func(s PRLandingStep) PRLandingAnswer { return PRLandingAnswer{Step: s} }
	pick := func(holds bool, then, otherwise PRLandingStep) PRLandingAnswer {
		if holds {
			return step(then)
		}
		return step(otherwise)
	}
	settle := func(a PRLandingAnswer) PRLandingAnswer {
		a.Step = PRLandSettle
		return a
	}
	halt := func(reason string) PRLandingAnswer {
		return PRLandingAnswer{Step: PRLandHalt, Reason: f.Prefix + reason}
	}

	switch f.Last {
	case PRNeedStart:
		return pick(f.ModeWired, PRNeedReadRecord, PRNeedNo)
	case PRNeedReadRecord:
		if f.Found {
			return step(PRNeedYes)
		}
		return pick(f.BeamWired, PRNeedReadBeam, PRNeedReadMode)
	case PRNeedReadBeam:
		return pick(f.Recorded, PRNeedYes, PRNeedReadMode)
	case PRNeedReadMode:
		switch f.Mode {
		case f.TrailMode:
			return step(PRNeedYes)
		case f.ReviewMode:
			return step(PRNeedResolve)
		}
		return step(PRNeedNo)
	case PRNeedResolve:
		return pick(f.Open, PRNeedYes, PRNeedNo)

	case PRLandStart:
		if !f.ModeWired {
			return settle(PRLandingAnswer{})
		}
		return step(PRLandReads)
	case PRLandEntry:
		return pick(f.BeamWired && !f.Recorded && f.Found, PRLandReadStanding, PRLandResolve)
	case PRLandReadStanding:
		if f.Status.State == PROpen {
			return settle(PRLandingAnswer{Merge: true, AtOnce: true})
		}
		return step(PRLandResolve)
	case PRLandResolve:
		if f.Halt {
			return step(PRLandHaltResolver)
		}
		return pick(f.BeamWired && f.Recorded, PRLandRecordedBeam, PRLandDecision)

	case PRLandDecision:
		switch {
		case !f.Open && !f.Found:
			return settle(PRLandingAnswer{})
		case !f.Open:
			return step(PRLandDropRecorded)
		case !f.Found && !f.MergeAtOnce:
			return halt(fmt.Sprintf("this landing goes through a pull request (%s) but the run has no pull request recorded; way forward: lym loom goto PR-Review, which opens it", f.Why))
		}
		return step(PRLandOpenClient)
	case PRLandOpenClient:
		if !f.Found {
			return settle(PRLandingAnswer{Merge: true, Opens: true, AtOnce: true})
		}
		return step(PRLandReadStatus)
	case PRLandReadStatus:
		switch f.Status.State {
		case PROpen:
			return settle(PRLandingAnswer{Merge: true, AtOnce: f.MergeAtOnce})
		case PRClosed:
			switch {
			case !f.ReviewEnded && !f.MergeAtOnce:
				return halt(fmt.Sprintf("the run's pull request %s was closed without a merge; way forward: reopen it on GitHub, then lym loom goto PR-Review, or lym batten cancel %s", f.URL, f.Slug))
			case f.MergeAtOnce:
				return settle(PRLandingAnswer{Merge: true, AtOnce: true, Reopens: true})
			}
			return PRLandingAnswer{Step: PRLandReopen, Merge: true}
		}
		// A merged pull request has no GitHub merge left, yet the parent-side merge still follows the parent's mode.
		return settle(PRLandingAnswer{AtOnce: f.MergeAtOnce})

	case PRLandBeam:
		if !f.Open {
			return settle(PRLandingAnswer{DropBeamRecord: true})
		}
		return step(PRLandReadBeamStatus)
	case PRLandReadBeamStatus:
		switch f.Status.State {
		case PROpen:
			return settle(PRLandingAnswer{Merge: true, AtOnce: true, DropBeamRecord: true})
		case PRClosed:
			return halt(fmt.Sprintf("the beam's pull request %s was closed without a merge; way forward: the operator reopens it on GitHub, then runs lym loom resume", f.URL))
		}
		return step(PRLandReadHead)
	case PRLandReadHead:
		if f.Status.HeadSHA != f.Head {
			return step(PRLandReadLacked)
		}
		return settle(PRLandingAnswer{AtOnce: true, DropBeamRecord: true})
	case PRLandReadLacked:
		if f.Lacked {
			return step(PRLandAsNone)
		}
		return settle(PRLandingAnswer{AtOnce: true, DropBeamRecord: true})
	}
	return settle(PRLandingAnswer{})
}
