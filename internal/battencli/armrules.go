// armrules.go holds the pure rules of batten's pre-run, pre-step and window reopening.
// They answer the act refusal's kind, the pre-drive stop and the continue-pass and dobby-run reasons.
// They also answer the pre-step refusal kind and whether the window reopens.

package battencli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// actAnswer is what the act rule answered about a run.
type actAnswer struct {
	// refuses reports whether the answer holds a refusal.
	refuses bool
	// handsOver reports whether another machine owns the run.
	handsOver bool
	// pauseCovers reports whether a live pause covers the run.
	pauseCovers bool
	// landedTerminal reports whether the run waits because it ended by landing.
	landedTerminal bool
}

// actAnswerOf maps the act rule's verdict to an actAnswer; refuses reports whether the verdict holds a refusal.
func actAnswerOf(verdict runfsm.Verdict, refuses bool) actAnswer {
	return actAnswer{
		refuses:        refuses,
		handsOver:      verdict.Answer == runfsm.AnswerHandOver,
		pauseCovers:    verdict.Reason == runfsm.ReasonPauseCovers,
		landedTerminal: verdict.Reason == runfsm.ReasonTerminal && verdict.State == runfsm.Landed,
	}
}

// actRefusalKind is the kind of refusal a pass gives for the act rule's answer.
type actRefusalKind int

const (
	actRefusalNone actRefusalKind = iota
	actRefusalOwnedElsewhere
	actRefusalCovered
	actRefusalDoneSlug
	actRefusalPlain
)

// actRefusalKindOf returns the refusal kind for a.
// statusFound reports whether the run's status file exists, and is consulted only for a landed terminal run.
func actRefusalKindOf(a actAnswer, statusFound bool) actRefusalKind {
	switch {
	case !a.refuses:
		return actRefusalNone
	case a.handsOver:
		return actRefusalOwnedElsewhere
	case a.pauseCovers:
		return actRefusalCovered
	case a.landedTerminal && statusFound:
		return actRefusalDoneSlug
	}
	return actRefusalPlain
}

// preDriveStop is why a run that passed the arm-time checks may not be driven.
type preDriveStop int

const (
	preDriveGo preDriveStop = iota
	preDriveStopCancel
	preDriveStopNoSeed
)

// preDriveStopOf returns what stops the drive; a held cancel lock stops before an absent seed.
// seedFound is consulted only when no cancel lock is held.
func preDriveStopOf(cancelHeld, seedFound bool) preDriveStop {
	switch {
	case cancelHeld:
		return preDriveStopCancel
	case !seedFound:
		return preDriveStopNoSeed
	}
	return preDriveGo
}

// continuePassFacts is what decides whether a continue pass may continue a run.
// The zero value of every field after producer admits the pass.
type continuePassFacts struct {
	statusFound bool
	state       shedengine.State
	producer    string
	// goneError is the error text of a failed check of the task worktree.
	goneError string
	gone      bool
	// undriven says why the parent's dobby does not drive the run.
	undriven     string
	fullPassOwed bool
}

// continuePassReason returns the first condition of a continue pass that f does not meet, or "" to admit the pass.
func continuePassReason(f continuePassFacts) string {
	switch {
	case !f.statusFound:
		return "it has no status file"
	case f.state != shedengine.StateRunning || f.producer != battenrecipe.NameRunShed:
		return fmt.Sprintf("its status reads %s at %s, not running at %s", f.state, f.producer, battenrecipe.NameRunShed)
	case f.goneError != "":
		return "whether its task worktree is gone does not read: " + f.goneError
	case f.gone:
		return "its task worktree is gone"
	case f.undriven != "":
		return f.undriven
	case f.fullPassOwed:
		return "its parent's dobby owes it a full pass"
	}
	return ""
}

// dobbyRunFacts is what a read of a run's entry in its parent's dobby state found.
type dobbyRunFacts struct {
	// parentError, geometryError and stateError are the error texts of the reads that failed.
	parentError   string
	geometryError string
	stateError    string
	// named reports whether the state names the run.
	named bool
}

// dobbyRunReason returns why the parent's dobby does not drive the run, or "" when it does.
func dobbyRunReason(f dobbyRunFacts) string {
	switch {
	case f.parentError != "":
		return "its parent worktree does not resolve: " + f.parentError
	case f.geometryError != "":
		return "its parent's dobby geometry does not resolve: " + f.geometryError
	case f.stateError != "":
		return "its parent's dobby state does not read: " + f.stateError
	case !f.named:
		return "its parent's dobby does not name it as a run it drives"
	}
	return ""
}

// preStepStage is the point at which a pre-step refused.
type preStepStage int

const (
	preStepRunLockProbe preStepStage = iota
	preStepRunLockHeld
	preStepActRule
	preStepStatusDecode
	preStepFoundStatus
	preStepSeedRefused
	preStepSeedCommit
	preStepSeed
)

// preStepKindOf returns the refusal kind a step reports for a pre-step that refused at stage.
func preStepKindOf(stage preStepStage) string {
	switch stage {
	case preStepRunLockHeld, preStepSeedRefused:
		return shedverbs.KindBusy
	case preStepStatusDecode, preStepSeed:
		return shedverbs.KindUnseeded
	}
	return shedverbs.KindBootstrap
}

// windowReopens reports whether a resume opens the run's terminal window again.
// switchOn is the open-window setting, and past reports whether the run is past Open-Window.
// attachChecked reports whether the check for an attached client answered.
// closed reports whether the window is closed for good.
func windowReopens(switchOn, past, attachChecked, attached, closed bool) bool {
	return switchOn && past && attachChecked && !attached && !closed
}

// closesWindowAt reports whether producer is a row at which a run's window may be closed for good.
func closesWindowAt(producer string) bool {
	switch producer {
	case battenrecipe.NameCloseWindow, battenrecipe.NameLand, battenrecipe.NameWorktreeTeardown:
		return true
	}
	return false
}
