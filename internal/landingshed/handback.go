// handback.go holds the predicates every driver reads to sort a blocked stop: HandsBack and EscalateHalt.
// HandsBack marks a landing halt that goes to the orch.
// EscalateHalt marks a tapestry, arras, darn or sampler merge fixer's escalate halt that goes to the arbiter first.
// Other stops are routed by the recipe itself.
// It also holds the landing-halt kinds a run's status records.
// TransientHalt names the kinds a re-run may pass.

package landingshed

import "strings"

// HandsBack reports whether a blocked stop at producer with the persisted reason is a landing halt for the orch.
// A stop at Finalize whose reason opens with LandingStopPrefix is one.
// The fixer and its caps raise such stops.
func HandsBack(producer, reason string) bool {
	return producer == finalizeName && strings.HasPrefix(reason, LandingStopPrefix)
}

// EscalateHalt reports whether a blocked stop at producer with the persisted reason is an escalate halt.
// The tapestry, arras, darn or sampler merge fixer raises such a halt.
// A stop at Finalize whose reason opens with EscalateStopPrefix is one.
// An escalate halt is no hand-back: the arbiter judges it first, and batten's binary re-step leaves it alone.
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
	// HaltConfigRefused is a landing gate call that ran no test, as its gate config did not load.
	HaltConfigRefused HaltKind = "config-refused"
	// HaltPrebuiltLost is a landing gate run whose prebuilt lym binary vanished while its tests used it, as in its one rerun.
	HaltPrebuiltLost HaltKind = "prebuilt-lost"
	// HaltBudgetOnly is a landing gate whose only failures are test packages over time budget, cost baseline or test count.
	HaltBudgetOnly HaltKind = "budget-only"
	// HaltNoFailingRun is a landing gate whose call failed with no failed run.
	// A farm that takes no run of the hub stops a call so.
	HaltNoFailingRun HaltKind = "no-failing-run"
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
	// HaltEscalate is a pawl run's fixer escalate, which no arbiter judges first.
	HaltEscalate HaltKind = "escalate"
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
	// HaltTented is a PR-Review or Finalize call inside a tent that would push the task branch or write on GitHub.
	// A re-run in the same tent halts again, so the operator steps the run from a host shell.
	HaltTented HaltKind = "tented"
)

// Transient reports whether a landing halt of kind k can pass when the landing gate runs again, with nothing changed.
// It is true for a gate whose only failures are test packages over their time budget, cost baseline or test count.
// A test count finding shares that kind, and a second run finds it again.
// It is true for a memory pressure stop too:
// load on the machine causes both, and neither judges the code.
// It is true too for a lost prebuilt binary, which judges no code and which another gate's store prune causes.
// So is a landing gate whose call failed with no failed run, which a farm back to taking the hub's runs passes.
func (k HaltKind) Transient() bool {
	return k == HaltBudgetOnly || k == HaltMemoryPressure || k == HaltPrebuiltLost || k == HaltNoFailingRun
}

// TransientHalt reports whether kind, a halt kind as a run's status records it, is a transient landing-halt kind.
// An empty or unknown kind is none.
func TransientHalt(kind string) bool {
	return HaltKind(kind).Transient()
}
