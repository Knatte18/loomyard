// fixer.go holds the merge fixer's choices:
// the steps around its session and its fix review, the verdict of a turn and the operator's acceptance.

package landingcore

// FixStep names a step of the fixer choices: one the caller has made, or the one it is to make next.
type FixStep int

// The steps of the fixer choices.
const (
	// FixReadRecord is the read of the attempt record.
	FixReadRecord FixStep = iota
	// FixHaltRecord halts on a record that does not decode.
	FixHaltRecord
	// FixClearHalt clears the noted halt of an accepted change.
	FixClearHalt
	// FixClearReviews clears the noted halt and runs the fix reviews afresh.
	FixClearReviews
	// FixGate runs the gate over the merged tree.
	FixGate
	// FixStandDown leaves the landing to whoever took it, running nothing.
	FixStandDown
	// FixHaltGate halts on a gate no fixer can mend.
	FixHaltGate
	// FixCleanTree checks the tree after a passing gate.
	FixCleanTree
	// FixEndSpent ends the entry, its attempts spent.
	FixEndSpent
	// FixEndSpentRepaired ends the entry, its attempts spent on an earlier failure.
	FixEndSpentRepaired
	// FixNameCommits names the fixer's commits in the spent halt.
	FixNameCommits
	// FixNoCommits leaves them out.
	FixNoCommits
	// FixRun is the start of a fixer run.
	FixRun
	// FixSpawn prepares the fixer session.
	FixSpawn
	// FixReadBaseline keeps the task head as the baseline.
	FixReadBaseline
	// FixRan is the end of a fixer session.
	FixRan
	// FixDropFindings clears the fix review findings the fixer fixed, then judges its change.
	FixDropFindings
	// FixHaltEnd halts on how the fixer session ended.
	FixHaltEnd
	// FixJudge judges the fixer's change.
	FixJudge
	// FixDone has no change to judge.
	FixDone
	// FixReadHead reads the task head.
	FixReadHead
	// FixReadChange reads the fixer's change.
	FixReadChange
	// FixLetThrough lets the change land.
	FixLetThrough
	// FixResetAcceptance drops an acceptance given at another head.
	FixResetAcceptance
	// FixReviewDue sends the change to the fix review.
	FixReviewDue
	// FixRunReview runs one fix review.
	FixRunReview
	// FixApprove keeps the approved head and lets the change land.
	FixApprove
	// FixHaltChanged halts on a review that changed the task branch.
	FixHaltChanged
	// FixHaltCapped halts for the operator, the review rounds spent.
	FixHaltCapped
	// FixRefix hands the review's findings to the fixer.
	FixRefix
	// FixReviewAgain runs the review once more.
	FixReviewAgain
)

// FixFacts is what has been read since the step Last.
// A field a step does not ask for is left at its zero value.
type FixFacts struct {
	Last FixStep

	Undecodable  bool
	ReviewCapped bool
	// Accepted is set when the record holds an accepted head.
	Accepted bool

	// Joined is set when a run joining the batch stopped the gate.
	Joined     bool
	Halting    bool
	GatePassed bool
	Spent      int
	Cap        int
	// PendingReview is set when a fix review's findings are yet to be fixed.
	PendingReview bool
	// Judged is set when a change was let through earlier.
	Judged bool
	// ChargedSinceJudged is set when a fixer turn was charged after that.
	ChargedSinceJudged bool

	NoBaseline          bool
	NoFixerHead         bool
	FixerHeadIsBaseline bool

	// Landed is set when a lock holder's batch landed the run during a lock-free gate.
	Landed bool
	// Fixed and TurnsSpent say how the fixer session ended.
	Fixed      bool
	TurnsSpent bool

	BaselineIsHead bool
	WithinCaps     bool
	ReviewedAtHead bool
	AcceptedAtHead bool

	ReviewApproved bool
	ReviewChanged  bool
	ReviewRejected bool
	Rounds         int
	RoundCap       int
}

// NextFixStep answers the step after f.Last.
func NextFixStep(f FixFacts) FixStep {
	spent := f.Spent >= f.Cap
	switch f.Last {
	case FixReadRecord:
		switch {
		case f.Undecodable:
			return FixHaltRecord
		case f.ReviewCapped && f.Accepted:
			return FixClearHalt
		case f.ReviewCapped:
			return FixClearReviews
		}
		return FixGate
	case FixGate, FixCleanTree:
		switch {
		case f.Joined:
			return FixStandDown
		case f.Halting:
			return FixHaltGate
		case f.Last == FixGate && f.GatePassed:
			return FixCleanTree
		case f.GatePassed && (!f.PendingReview || spent):
			return FixJudge
		case spent && f.Judged && !f.ChargedSinceJudged:
			return FixEndSpentRepaired
		case spent:
			return FixEndSpent
		}
		return FixRun
	case FixEndSpent:
		if f.NoBaseline || f.NoFixerHead || f.FixerHeadIsBaseline {
			return FixNoCommits
		}
		return FixNameCommits
	case FixRun:
		if f.Landed {
			return FixStandDown
		}
		return FixSpawn
	case FixSpawn:
		if f.NoBaseline {
			return FixReadBaseline
		}
		return FixRan
	case FixRan:
		switch {
		case f.Fixed && f.PendingReview:
			return FixDropFindings
		case f.Fixed:
			return FixJudge
		case f.TurnsSpent:
			return FixEndSpent
		}
		return FixHaltEnd
	case FixJudge:
		if f.NoBaseline {
			return FixDone
		}
		return FixReadHead
	case FixReadHead:
		if f.BaselineIsHead {
			return FixLetThrough
		}
		return FixReadChange
	case FixReadChange:
		switch {
		case f.WithinCaps || f.ReviewedAtHead || f.AcceptedAtHead:
			return FixLetThrough
		case f.Accepted:
			return FixResetAcceptance
		}
		return FixReviewDue
	case FixReviewDue:
		if f.Landed {
			return FixStandDown
		}
		return FixRunReview
	case FixRunReview:
		switch {
		case f.ReviewApproved:
			return FixApprove
		case f.ReviewChanged:
			return FixHaltChanged
		case f.Rounds >= f.RoundCap:
			return FixHaltCapped
		case f.ReviewRejected:
			return FixRefix
		}
		return FixReviewAgain
	}
	return FixDone
}

// FixerStage names how far a fixer turn or its session has come.
type FixerStage int

// The stages of a fixer turn and of the session's end.
const (
	// TurnEnded is a turn that has ended.
	TurnEnded FixerStage = iota
	// TurnTreeRead is that turn with the tree read.
	TurnTreeRead
	// TurnReportRead is that turn with its report read.
	TurnReportRead
	// TurnGateRan is that turn with the gate run.
	TurnGateRan
	// SessionEnded is the end of the session.
	SessionEnded
	// SessionRemoteRead is the session with the task branch's remote tip read.
	SessionRemoteRead
	// SessionHeldRead is the session with the task head's hold on that tip read.
	SessionHeldRead
)

// FixerStep is what follows a stage of a fixer turn or of its session.
type FixerStep int

// The answers of FixerTurn.
const (
	// TurnReadTree checks the tree.
	TurnReadTree FixerStep = iota
	// TurnReadReport reads the turn's report.
	TurnReadReport
	// TurnRunGate runs the landing gate.
	TurnRunGate
	// TurnRepromptDirty charges a turn to clean the tree.
	TurnRepromptDirty
	// TurnRepromptGate charges a turn on the failing gate.
	TurnRepromptGate
	// TurnPass is a turn the gate passed.
	TurnPass
	// TurnHaltTimeout ends the run on a turn that ran too long.
	TurnHaltTimeout
	// TurnHaltDirty ends the run on a dirty tree with no turn left.
	TurnHaltDirty
	// TurnHaltNoReport ends the run on a report that cannot be read.
	TurnHaltNoReport
	// TurnHaltEscalate ends the run on an escalate report, whose turn is taken back.
	TurnHaltEscalate
	// TurnHaltGate ends the run on a gate no turn mends.
	TurnHaltGate
	// TurnHaltSpent ends the run on a failing gate with no turn left.
	TurnHaltSpent
	// SessionHalted ends the session as the halting turn ended it.
	SessionHalted
	// SessionFixed ends it fixed.
	SessionFixed
	// SessionTimedOut ends it on a timeout.
	SessionTimedOut
	// SessionNoReport ends it with no usable report.
	SessionNoReport
	// SessionReadHeld reads whether the task head holds the moved remote tip.
	SessionReadHeld
	// SessionPushed ends it pushed.
	SessionPushed
	// SessionRemoteHeld keeps its end over a remote tip the task head holds.
	SessionRemoteHeld
	// SessionRemoteStill keeps its end over a remote tip that did not move.
	SessionRemoteStill
)

// FixerTurnFacts is what has been read of a fixer turn or of its session.
// A field a stage does not ask for is left at its zero value.
type FixerTurnFacts struct {
	Stage FixerStage
	Spent int
	Cap   int

	OverTime bool
	// TimeoutKey names the config key that bounds a turn.
	TimeoutKey string
	Dirty      bool
	NoReport   bool
	Escalate   bool
	GateHalts  bool
	GatePassed bool

	// Halted is set when a turn ended the run on a halt.
	Halted bool
	// Passed is set when a turn passed the gate.
	Passed    bool
	TimedOut  bool
	Moved     bool
	Deleted   bool
	HeadHolds bool
}

// FixerTurnAnswer is what follows a stage, with the findings of a halt the rule words itself.
type FixerTurnAnswer struct {
	Step     FixerStep
	Findings string
}

// FixerTurn answers what follows the stage of f.
// A turn is judged on its duration, then the tree, then the report, then the landing gate.
func FixerTurn(f FixerTurnFacts) FixerTurnAnswer {
	step := func(s FixerStep) FixerTurnAnswer { return FixerTurnAnswer{Step: s} }
	spent := f.Spent >= f.Cap
	switch f.Stage {
	case TurnEnded:
		if f.OverTime {
			return FixerTurnAnswer{Step: TurnHaltTimeout, Findings: "the fixer's turn ran past " + f.TimeoutKey}
		}
		return step(TurnReadTree)
	case TurnTreeRead:
		switch {
		case !f.Dirty:
			return step(TurnReadReport)
		case spent:
			return step(TurnHaltDirty)
		}
		return step(TurnRepromptDirty)
	case TurnReportRead:
		switch {
		case f.NoReport:
			return step(TurnHaltNoReport)
		case f.Escalate:
			return step(TurnHaltEscalate)
		}
		return step(TurnRunGate)
	case TurnGateRan:
		switch {
		case f.GateHalts:
			return step(TurnHaltGate)
		case f.GatePassed:
			return step(TurnPass)
		case spent:
			return step(TurnHaltSpent)
		}
		return step(TurnRepromptGate)
	case SessionEnded:
		switch {
		case f.Halted:
			return step(SessionHalted)
		case f.Passed:
			return step(SessionFixed)
		case f.TimedOut:
			return step(SessionTimedOut)
		}
		return step(SessionNoReport)
	case SessionRemoteRead:
		switch {
		case !f.Moved:
			return step(SessionRemoteStill)
		case f.Deleted:
			return step(SessionPushed)
		}
		return step(SessionReadHeld)
	default:
		if f.HeadHolds {
			return step(SessionRemoteHeld)
		}
		return step(SessionPushed)
	}
}

// FixReviewFacts is what has been read of a fix review session.
type FixReviewFacts struct {
	Dirty     bool
	HeadMoved bool
	TimedOut  bool
	// ReportRead is set once the report was read, which ParseFailed and Approved describe.
	ReportRead  bool
	ParseFailed bool
	Approved    bool
}

// FixReviewEnd is how a fix review session ended.
type FixReviewEnd int

// The ends of a fix review.
const (
	// ReviewReadReport is a review whose report is due to be read.
	ReviewReadReport FixReviewEnd = iota
	// ReviewChanged left the tree dirty or moved the task head.
	ReviewChanged
	// ReviewNoVerdict timed out or left no report that parses.
	ReviewNoVerdict
	// ReviewApproved approves the change.
	ReviewApproved
	// ReviewRejected rejects the change with findings.
	ReviewRejected
)

// JudgeFixReview answers how a fix review session ended.
func JudgeFixReview(f FixReviewFacts) FixReviewEnd {
	switch {
	case f.Dirty || f.HeadMoved:
		return ReviewChanged
	case f.TimedOut:
		return ReviewNoVerdict
	case !f.ReportRead:
		return ReviewReadReport
	case f.ParseFailed:
		return ReviewNoVerdict
	case f.Approved:
		return ReviewApproved
	}
	return ReviewRejected
}

// AcceptStep is what an acceptance does next.
type AcceptStep int

// The steps of an acceptance.
const (
	// AcceptRefused writes nothing and returns the refusal.
	AcceptRefused AcceptStep = iota
	// AcceptNothing has nothing to do, the entry being accepted already.
	AcceptNothing
	// AcceptReadDescription reads the task head and the change description.
	AcceptReadDescription
	// AcceptAppend appends the open findings to the description and records the head.
	AcceptAppend
	// AcceptRecord records the head over a description that holds the findings.
	AcceptRecord
)

// AcceptFacts is what has been read for an acceptance.
type AcceptFacts struct {
	// ReviewCapped is set for an entry halted at its fix review round cap.
	ReviewCapped bool
	Accepted     bool
	// DescriptionRead is set once the description was read, which SectionPresent describes.
	DescriptionRead bool
	SectionPresent  bool
	// NotHalted is the refusal of an entry that is not halted at its round cap.
	NotHalted string
}

// AcceptAnswer is an acceptance's next step, with its refusal.
type AcceptAnswer struct {
	Step    AcceptStep
	Refusal string
}

// FixReviewAcceptance answers what an acceptance of the fixer's change does next.
func FixReviewAcceptance(f AcceptFacts) AcceptAnswer {
	switch {
	case !f.ReviewCapped:
		return AcceptAnswer{Step: AcceptRefused, Refusal: f.NotHalted}
	case f.Accepted:
		return AcceptAnswer{Step: AcceptNothing}
	case !f.DescriptionRead:
		return AcceptAnswer{Step: AcceptReadDescription}
	case f.SectionPresent:
		return AcceptAnswer{Step: AcceptRecord}
	}
	return AcceptAnswer{Step: AcceptAppend}
}
