// startrules.go decides the outcome of a first pass, account admission, hold episodes, backoff and the fast-lane order.
// Each rule is a function of the values it is given.

package dobbyengine

import (
	"slices"
	"time"
)

// firstPassFacts is what the outcome of a task's first pass is decided from.
type firstPassFacts struct {
	// claimed reports whether the pass left a status file; it is true too when that does not read.
	claimed bool
	// exitCode is the pass's exit code.
	exitCode int
}

// passOutcome is what a first pass came to.
type passOutcome int

const (
	// passClaimed is a pass that claimed the task, so its exit reads as any pass's.
	passClaimed passOutcome = iota
	// passCovered is a pass a pause refused.
	passCovered
	// passDriverLive is a pass a live driver of the run refused, which backs off with no notice.
	passDriverLive
	// passOriginWait is a pass whose catch-up could not reach origin.
	passOriginWait
	// passBoardPushDeferred is a pass whose board push a held lock deferred.
	passBoardPushDeferred
	// passSucceeded is a pass that succeeded and left no status file.
	passSucceeded
	// passRefused is a refused start, which backs off and is noticed.
	passRefused
)

// firstPassOutcome returns what a first pass came to.
// A claimed task decides it whatever the exit code.
func firstPassOutcome(facts firstPassFacts) passOutcome {
	switch {
	case facts.claimed:
		return passClaimed
	case facts.exitCode == PassExitCovered:
		return passCovered
	case facts.exitCode == PassExitDriverLive:
		return passDriverLive
	case facts.exitCode == PassExitOriginWait:
		return passOriginWait
	case facts.exitCode == PassExitBoardPushDeferred:
		return passBoardPushDeferred
	case facts.exitCode == 0:
		return passSucceeded
	default:
		return passRefused
	}
}

// admission is what a start does with the answer to its request for an account.
type admission struct {
	// admit lets the start go ahead.
	admit bool
	// backoff refuses the start and schedules its retry.
	backoff bool
	// clearWait removes the account wait the start record holds.
	clearWait bool
	// wait is the account wait to record, nil when the record stays as it is.
	wait *AccountWait
	// logWait logs the hold once wait is recorded.
	logWait bool
}

// admissionOf decides a start from the answer to its request for an account.
// failed reports that the request returned an error, and attempt is the task's start record.
// A refusal is recorded when it differs from the recorded wait, and logged only when no wait was recorded.
func admissionOf(answer StartAdmission, failed bool, attempt StartState) admission {
	if failed {
		return admission{backoff: true}
	}
	if answer.Admitted {
		return admission{admit: true, clearWait: attempt.AccountWait != nil}
	}
	wait := AccountWait{Account: answer.Account, Forecast: answer.Forecast, Reason: answer.Reason}
	if attempt.AccountWait != nil && *attempt.AccountWait == wait {
		return admission{}
	}
	return admission{wait: &wait, logWait: attempt.AccountWait == nil}
}

// holdTransition reports whether a hold episode opens or ends, from whether a start is held now and was before.
func holdTransition(held, wasHeld bool) (opens, ends bool) {
	return held && !wasHeld, !held && wasHeld
}

// backoffWaits weighs a start record against the fingerprint of the task's entry.
// reset reports that the entry changed since the recorded attempt, so the record no longer counts.
// wait reports that the next try of the record that does count is still ahead of now.
func backoffWaits(attempt StartState, fingerprint string, now time.Time) (reset, wait bool) {
	reset = attempt.EntryFingerprint != "" && attempt.EntryFingerprint != fingerprint
	if reset {
		attempt = StartState{}
	}
	return reset, now.Before(attempt.NextTry)
}

// fastLaneOrder returns tasks with the ready tasks of the projects in lanes put first, in queue order.
// It also returns the count put first.
// worktree names the worktree whose dobby starts them, and a task put first also keeps its own place further on.
func fastLaneOrder(tasks []TaskView, lanes []string, worktree string) ([]TaskView, int) {
	var first []TaskView
	for _, task := range tasks {
		if slices.Contains(lanes, task.Project) && readyToStart(task, worktree, false) {
			first = append(first, task)
		}
	}
	return append(first, tasks...), len(first)
}
