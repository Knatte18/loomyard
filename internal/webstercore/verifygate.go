// verifygate.go decides the verify gate's arrival, rerun, routing, takeover and pass-record choices.

package webstercore

// VerifyArrivalFacts are the facts of one arrival at the verify gate, before it verifies.
// A fact read later stays unset until it is read.
type VerifyArrivalFacts struct {
	// Done is set when the outcome file read and names done.
	Done bool
	// EarlierRead is set once an earlier run's pre-fix head has been read.
	EarlierRead bool
	// DirtyRead is set once Dirty holds the worktree's dirty paths.
	DirtyRead bool
	Dirty     []string
	// PreFixHead is the commit the fixes start from, or "" when none is recorded.
	PreFixHead string
	// Rejected is the first rejected fix commit above PreFixHead, "" for none, nil until read.
	Rejected *string
}

// VerifyArrivalStep is what an arrival at the verify gate does next.
type VerifyArrivalStep int

// The steps of an arrival, in the order they come due.
const (
	// ArrivalPassUnverified passes the gate without verifying.
	ArrivalPassUnverified VerifyArrivalStep = iota
	// ArrivalReadEarlierPreFix reads the pre-fix head an earlier run left.
	ArrivalReadEarlierPreFix
	// ArrivalReadDirtyPaths reads the worktree's dirty paths.
	ArrivalReadDirtyPaths
	// ArrivalFailDirtyPaths fails the gate on the dirty paths.
	ArrivalFailDirtyPaths
	// ArrivalReadRejection reads the first rejected fix commit.
	ArrivalReadRejection
	// ArrivalFailRejectedCommit fails the gate terminally on the rejected fix commit.
	ArrivalFailRejectedCommit
	// ArrivalRunVerify runs the verify command.
	ArrivalRunVerify
)

// StepVerifyArrival returns the next step of the arrival f describes.
func StepVerifyArrival(f VerifyArrivalFacts) VerifyArrivalStep {
	switch {
	case !f.Done:
		return ArrivalPassUnverified
	case !f.EarlierRead:
		return ArrivalReadEarlierPreFix
	case !f.DirtyRead:
		return ArrivalReadDirtyPaths
	case len(f.Dirty) > 0:
		return ArrivalFailDirtyPaths
	case f.PreFixHead == "":
		return ArrivalRunVerify
	case f.Rejected == nil:
		return ArrivalReadRejection
	case *f.Rejected != "":
		return ArrivalFailRejectedCommit
	}
	return ArrivalRunVerify
}

// VerifyRunFacts are the facts of one verify run's result.
// A run with none of Passed, Skipped and Dirty set failed.
type VerifyRunFacts struct {
	Passed   bool
	Skipped  bool
	Dirty    bool
	TimedOut bool
	// Unjudged is set when the run judged no code.
	Unjudged bool
	// BudgetOnly is set when the run's only failures are over budget.
	BudgetOnly bool
	// Hung is whether the run's log reads as a hang, nil until the log is read.
	Hung *bool
}

// VerifyRunChoice is what the verify gate does with one run's result.
type VerifyRunChoice int

// The choices after a verify run.
const (
	// RunPass passes the gate.
	RunPass VerifyRunChoice = iota
	// RunFailDirty fails the gate on the paths the run found dirty.
	RunFailDirty
	// RunFailTimedOut fails the gate on a run that outlived its timeout.
	RunFailTimedOut
	// RunFailUnjudged fails the gate terminally on a run that judged no code.
	RunFailUnjudged
	// RunFailBudget fails the gate terminally on the run's budget findings.
	RunFailBudget
	// RunReadLog reads the run's log to learn whether it hung.
	RunReadLog
	// RunFailHung fails the gate on a hung run.
	RunFailHung
	// RunRerun runs the verify command once more.
	RunRerun
	// RunFlakyPass passes the gate on a rerun, noting the first run's failures as flaky.
	RunFlakyPass
	// RunFailFirstBudget fails the gate terminally on the first run's budget findings after a rerun passed.
	// The first run's failures are noted as flaky and the rerun's pass is dropped.
	RunFailFirstBudget
	// RunFail fails the gate on the failures the rerun names.
	RunFail
)

// ChooseAfterVerifyRun returns what the gate does with run.
// rerun is set for the second run of an arrival, and firstBudget when the first run had budget findings.
func ChooseAfterVerifyRun(run VerifyRunFacts, rerun bool, firstBudget bool) VerifyRunChoice {
	switch {
	case run.Passed || run.Skipped:
		switch {
		case !rerun:
			return RunPass
		case firstBudget:
			return RunFailFirstBudget
		}
		return RunFlakyPass
	case run.Dirty:
		return RunFailDirty
	case run.TimedOut:
		return RunFailTimedOut
	case run.Unjudged:
		return RunFailUnjudged
	case run.BudgetOnly:
		return RunFailBudget
	case run.Hung == nil:
		return RunReadLog
	case *run.Hung:
		return RunFailHung
	case rerun:
		return RunFail
	}
	return RunRerun
}

// RouteFailure reports whether a failure of the verify gate goes to the cold fixer.
// cold is the previous failure's answer, which once set stays set.
// failures counts this one against the attempts cap.
// fixCommits and lastFixCommits count the commits above the pre-fix head now and at the previous failure.
func RouteFailure(cold bool, failures, attempts, fixCommits, lastFixCommits int) bool {
	return cold || failures >= attempts || (failures > 1 && fixCommits == lastFixCommits)
}

// FixedHeadOnPass returns head when a pre-fix head is recorded and head moved off it, and "" otherwise.
func FixedHeadOnPass(preFix, head string) string {
	if preFix == "" || head == preFix {
		return ""
	}
	return head
}

// EarlierPreFixFacts are the facts that decide whether an earlier run's pre-fix head still bounds its fixes.
// A fact read later is nil until it is read.
type EarlierPreFixFacts struct {
	// Recorded is set when a pre-fix head is recorded.
	Recorded bool
	Exists   *bool
	// OnHead is whether the pre-fix head is on HEAD's history.
	OnHead *bool
	// Missing is whether a recorded batch commit is missing from the repository.
	Missing *bool
	// HasLastBatch is set, along with Missing, when a last batch head is recorded.
	HasLastBatch bool
	// AboveLastBatch is whether the pre-fix head lies above the last batch head.
	AboveLastBatch *bool
	// Rejected is whether a commit above the pre-fix head is no acceptable fix commit.
	Rejected *bool
}

// EarlierPreFixStep is what the gate does next about an earlier run's pre-fix head.
type EarlierPreFixStep int

// The reads of an earlier pre-fix head, in the order they come due, and the two ends.
const (
	// EarlierReadExists reads whether the pre-fix head exists.
	EarlierReadExists EarlierPreFixStep = iota
	// EarlierReadOnHead reads whether it is on HEAD's history.
	EarlierReadOnHead
	// EarlierReadBatchBases reads the recorded batch heads and whether any commit is missing.
	EarlierReadBatchBases
	// EarlierReadAboveLastBatch reads whether it lies above the last batch head.
	EarlierReadAboveLastBatch
	// EarlierReadRejection reads whether a commit above it is rejected.
	EarlierReadRejection
	// EarlierTakeOver starts the run's fixes from the earlier pre-fix head.
	EarlierTakeOver
	// EarlierStartWithNone starts the run with no pre-fix head.
	EarlierStartWithNone
)

// StepEarlierPreFix returns the next step for the earlier pre-fix head f describes.
func StepEarlierPreFix(f EarlierPreFixFacts) EarlierPreFixStep {
	switch {
	case !f.Recorded:
		return EarlierStartWithNone
	case f.Exists == nil:
		return EarlierReadExists
	case !*f.Exists:
		return EarlierStartWithNone
	case f.OnHead == nil:
		return EarlierReadOnHead
	case !*f.OnHead:
		return EarlierStartWithNone
	case f.Missing == nil:
		return EarlierReadBatchBases
	case *f.Missing:
		return EarlierStartWithNone
	case f.HasLastBatch && f.AboveLastBatch == nil:
		return EarlierReadAboveLastBatch
	case f.HasLastBatch && !*f.AboveLastBatch:
		return EarlierStartWithNone
	case f.Rejected == nil:
		return EarlierReadRejection
	case *f.Rejected:
		return EarlierStartWithNone
	}
	return EarlierTakeOver
}

// GatePassWalk is the outcome of walking from the recorded fixed head to a pass's fixed base.
type GatePassWalk int

// The outcomes of that walk.
const (
	// GatePassUnwalked means the walk has not run.
	GatePassUnwalked GatePassWalk = iota
	// GatePassWalkClean means only clean parent merges, or nothing, lie between them.
	GatePassWalkClean
	// GatePassWalkMismatch means other commits lie between them.
	GatePassWalkMismatch
	// GatePassWalkFailed means the history could not be read.
	GatePassWalkFailed
)

// GatePassFacts are the facts of a passing verify gate over the recorded fix range.
type GatePassFacts struct {
	RecordedPreFixHead string
	RecordedFixedHead  string
	RecordedFixedBase  string
	// FixedBase and FixedHead are the range this pass fixed, with FixedHead "" when it fixed nothing.
	FixedBase string
	FixedHead string
	Walk      GatePassWalk
}

// GatePassRecord is what a passing verify gate records.
type GatePassRecord struct {
	// WalkDue asks for the walk before the rest of the record is decided.
	WalkDue   bool
	FixedBase string
	FixedHead string
	// Changed is set when the record differs from the recorded one, the cleared pre-fix head included.
	Changed bool
}

// RecordGatePass returns what the pass f describes records.
// It keeps the recorded fixed base when the walk to this pass's range is clean.
// A failed walk changes nothing.
func RecordGatePass(f GatePassFacts) GatePassRecord {
	record := GatePassRecord{FixedBase: f.RecordedFixedBase, FixedHead: f.RecordedFixedHead, Changed: f.RecordedPreFixHead != ""}
	if f.FixedHead == "" || f.FixedHead == f.RecordedFixedHead {
		return record
	}
	switch f.Walk {
	case GatePassUnwalked:
		record.WalkDue = true
		return record
	case GatePassWalkFailed:
		record.Changed = false
		return record
	case GatePassWalkMismatch:
		record.FixedBase = f.FixedBase
	}
	record.FixedHead = f.FixedHead
	record.Changed = true
	return record
}
