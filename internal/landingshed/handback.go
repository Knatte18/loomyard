// handback.go holds the predicates that sort a blocked stop: a landing halt, which goes to the orch,
// and a merge fixer's escalate halt, which goes to the arbiter first.
// It also holds the landing-halt kinds a run's status records, and which of them a re-run may pass.

package landingshed

import "strings"

// HandsBack reports whether a blocked stop at producer with the persisted reason is a landing halt for the orch.
// A stop at Finalize whose reason opens with LandingStopPrefix is one.
func HandsBack(producer, reason string) bool {
	return producer == finalizeName && strings.HasPrefix(reason, LandingStopPrefix)
}

// EscalateHalt reports whether a blocked stop at producer with the persisted reason is an escalate halt.
// A stop at Finalize whose reason opens with EscalateStopPrefix is one.
// An escalate halt is no hand-back: the arbiter judges it first.
func EscalateHalt(producer, reason string) bool {
	return producer == finalizeName && strings.HasPrefix(reason, EscalateStopPrefix)
}

// HaltKind names the cause of a landing halt.
// A landing halt is a blocked stop at Finalize whose reason opens with LandingStopPrefix.
// Its values are the strings a run's status records as its halt kind, so a reader never sorts a halt by its reason text.
type HaltKind string

// The landing-halt kinds, one per cause.
const (
	// HaltRunnerCrash is a landing gate whose test runner crashed in its run and its one rerun.
	HaltRunnerCrash HaltKind = "runner-crash"
	// HaltMemoryPressure is a landing gate run stopped for a memory limit other load filled, as was its one rerun.
	HaltMemoryPressure HaltKind = "memory-pressure"
	// HaltTempSpace is a landing gate whose failed runs were short of space for their temporary files.
	HaltTempSpace HaltKind = "temp-space"
	// HaltConfigRefused is a landing gate call that ran no test, as its gate config did not load.
	HaltConfigRefused HaltKind = "config-refused"
	// HaltPrebuiltLost is a landing gate run whose prebuilt lym binary vanished while its tests used it, as in its one rerun.
	HaltPrebuiltLost HaltKind = "prebuilt-lost"
	// HaltMissingToolchain is a landing gate that needs a program not found on its PATH, or a pinned one not fetched.
	HaltMissingToolchain HaltKind = "missing-toolchain"
	// HaltFarmLack is a landing gate run that the farm failed twice for want of the same dependency.
	HaltFarmLack HaltKind = "farm-lack"
	// HaltTentRefused is a landing gate with a run or build that no tent started for.
	HaltTentRefused HaltKind = "tent-refused"
	// HaltQuotaUsedUp is a landing gate whose every failed test met a used-up quota of an outside service.
	HaltQuotaUsedUp HaltKind = "quota-used-up"
	// HaltServiceDown is a landing gate whose failed tests got a server error or no answer from an outside service.
	HaltServiceDown HaltKind = "service-down"
	// HaltBudgetOnly is a landing gate whose only failures are test packages over time budget, cost baseline or test count.
	HaltBudgetOnly HaltKind = "budget-only"
	// HaltNoFailingRun is a gate after a fixer's turn that the farm gave no verdict,
	// or a run of a failed gate's tests on the parent commit that got none.
	HaltNoFailingRun HaltKind = "no-failing-run"
	// HaltParentFails is a landing gate whose failed tests all fail on the parent commit with no run's work on it.
	HaltParentFails HaltKind = "parent-fails"
	// HaltFixerSpent is a landing gate that still fails once the fixer spent every attempt.
	HaltFixerSpent HaltKind = "fixer-spent"
	// HaltFixReviewRounds is a fix review that did not approve the fixer's change within its rounds.
	HaltFixReviewRounds HaltKind = "fix-review-rounds"
	// HaltFixReviewChanged is a fix review session that changed the task branch.
	HaltFixReviewChanged HaltKind = "fix-review-changed"
	// HaltUnusableTurn is a fixer session that ended without a usable turn: one that timed out or left no report.
	HaltUnusableTurn HaltKind = "unusable-turn"
	// HaltDirtyTree is a fixer session that left the task worktree dirty after its last turn.
	HaltDirtyTree HaltKind = "dirty-tree"
	// HaltRemoteMoved is a change to the task branch's remote ref during a fixer session.
	// The ref was deleted, or it moved to commits the task head lacks.
	HaltRemoteMoved HaltKind = "remote-moved"
	// HaltEscalate is a merge fixer's escalate on a run whose Deps.EscalateJudgedFirst is unset, so no arbiter judges it.
	HaltEscalate HaltKind = "escalate"
	// HaltOpenConflict is a merge of the parent with a conflict handed back, which needs a decision or missing content.
	HaltOpenConflict HaltKind = "open-conflict"
	// HaltAttemptRecord is a fixer attempt record that does not decode.
	HaltAttemptRecord HaltKind = "attempt-record"
	// HaltLockNotOwned is a parent lock record that no longer names the run just before the landing.
	HaltLockNotOwned HaltKind = "lock-not-owned"
	// HaltLockUnreadable is a parent lock record that cannot be read just before the landing.
	HaltLockUnreadable HaltKind = "lock-unreadable"
	// HaltParentPushRefused is a refused push of the parent branch, which a merge on GitHub waits behind.
	HaltParentPushRefused HaltKind = "parent-push-refused"
	// HaltGitHub is a GitHub call that failed with no transient cause.
	HaltGitHub HaltKind = "github"
	// HaltTaskPush is a push of the task branch that failed with no transient cause.
	HaltTaskPush HaltKind = "task-push"
	// HaltPullRequest is a landing that cannot go through its pull request as things stand:
	// its mode unreadable, none recorded, one closed without a merge, or a merge GitHub refused.
	HaltPullRequest HaltKind = "pull-request"
	// HaltParentNotPulled is a pull request merged on GitHub whose merge the parent pair could not take.
	HaltParentNotPulled HaltKind = "parent-not-pulled"
)

// Transient reports whether a landing halt of kind k can pass when the landing gate runs again, with nothing changed.
// It is true for a gate whose only failures are test packages over their time budget, cost baseline or test count.
// A test count finding shares that kind, and a second run finds it again.
// It is true for a memory pressure stop and for a shortage of temporary space too:
// load on the machine causes all three, and none judges the code.
// It is true too for a lost prebuilt binary, which judges no code.
// So is a gate the farm gave no verdict, which a farm back to taking the hub's runs passes.
// So is one that met a used-up quota, which the quota's reset ends.
// So is one that met an outside service that was down.
func (k HaltKind) Transient() bool {
	switch k {
	case HaltBudgetOnly, HaltMemoryPressure, HaltTempSpace, HaltPrebuiltLost, HaltNoFailingRun, HaltQuotaUsedUp, HaltServiceDown:
		return true
	}
	return false
}

// TransientHalt reports whether kind, a halt kind as a run's status records it, is a transient landing-halt kind.
// An empty or unknown kind is none.
func TransientHalt(kind string) bool {
	return HaltKind(kind).Transient()
}
