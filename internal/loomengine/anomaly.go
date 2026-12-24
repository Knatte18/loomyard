// anomaly.go classifies the structural anomalies a tapestry run can show.
// Those are a crash-resume seen at entry and the halt kinds seen in a run's final state.
// It performs no reads, spawns nothing, derives no paths, and files no friction note.

package loomengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// AnomalyKind is the type of a structural anomaly.
type AnomalyKind string

// The anomaly kinds, each with the exact wire spelling a friction note carries as its kind token.
const (
	// AnomalyCrashResume marks an entry observation with a running state, a live history, and no held run lock.
	// Such an observation is a driver process that died mid-run, not one that exited cleanly.
	// A held run lock rules it out, since it means a live driver.
	AnomalyCrashResume AnomalyKind = "crash-resume"
	// AnomalyEscalation marks a blocked halt with no OnStuck target, which requires a human.
	AnomalyEscalation AnomalyKind = "escalation-to-human"
	// AnomalyBudgetExhausted marks a blocked halt after a producer exhausted its bounce budget.
	// Its persisted reason starts with shedengine.ReasonBounceBudgetExhausted.
	AnomalyBudgetExhausted AnomalyKind = "bounce-budget-exhausted"
	// AnomalyProducerFailure marks a failed halt, an engine-level producer error.
	AnomalyProducerFailure AnomalyKind = "producer-hard-failure"
	// AnomalyBuildSkew marks a failed halt of a step whose lym build is older than a board stencil or a config it read,
	// so no producer is at fault.
	AnomalyBuildSkew AnomalyKind = "build-skew"
	// AnomalyTransientStop marks a failed halt whose error carries a transient class:
	// an infrastructure failure classed transient, which a re-step can clear, so no producer is at fault.
	AnomalyTransientStop AnomalyKind = "transient-stop"
	// AnomalyInterrupted marks a non-blocked halt of a step that ended without an envelope, from outside its producer.
	// That covers a killed or crashed step, a stalled one the watchdog killed, or a loop that died under it.
	AnomalyInterrupted AnomalyKind = "interrupted-stop"
	// AnomalyDeliberateStop marks a non-blocked halt of a step whose loop lym ended on purpose.
	// A cancel, a teardown or a hand-over ends a loop that way, so neither a producer nor the infrastructure failed.
	AnomalyDeliberateStop AnomalyKind = "deliberate-stop"
)

// EntryObservation is the entry-time observation of a task, taken before any read.
// It is data only, so a check on it needs no read of its own.
// Observed is false when the entry step was skipped or its read failed.
// RunLockHeld is the result of a non-blocking run-lock probe.
// A held lock means a live driver, never a crash.
type EntryObservation struct {
	Observed        bool
	RunLockHeld     bool
	State           shedengine.State
	CurrentProducer string
	HistoryLength   int
	Slug            string
	Parent          string
	// Vouched is true when the observation matches the handoff voucher that `lym loom step` or `lym loom start` left.
	// Such a task is an operator's handoff to a driver, and it is byte-identical on disk to a mid-run driver death.
	// Crash-resume detection excludes it.
	Vouched bool
	// VoucherFound is true when a handoff voucher existed at entry, whether or not it matched.
	// VoucherHistoryLength and VoucherState are the values it recorded, meaningful only when VoucherFound is true.
	// They are for comparing the recorded reading with the observed one in the crash-resume note.
	// They play no part in crash-resume detection.
	VoucherFound         bool
	VoucherHistoryLength int
	VoucherState         shedengine.State
	// History is every history entry observed at entry.
	// It is for the crash-resume note, to show the whole of what the run had done.
	History []shedengine.HistoryEntry
}

// DetectCrashResume reports whether entry describes a driver that died mid-run rather than exiting cleanly.
// It reports true when, and only when, entry.Observed is true, entry.RunLockHeld and entry.Vouched are false,
// entry.State is shedengine.StateRunning, and entry.HistoryLength is above zero.
// An empty history is a fresh seed at the run's start, indistinguishable from a crash in the first row.
// It is not reported, since that would flag every ordinary first drive of every task.
// A vouched entry is excluded for a second reason.
// A completed `lym loom step` also leaves the state running with a live history and no lock held.
// Without its voucher, every operator handing a supervised task to a driver would read as a crash-resume.
// A paused, blocked, failed, or awaiting entry state is an ordinary human resume, not a crash.
func DetectCrashResume(entry EntryObservation) bool {
	return entry.Observed && !entry.RunLockHeld && entry.State == shedengine.StateRunning && entry.HistoryLength > 0 && !entry.Vouched
}

// ClassifyHalt names the kind of a run's final halt, and reports whether one applies.
// state is the run's final state, and reason is the reason it was persisted with.
// interrupted reports whether the stop was interrupted,
// and deliberate whether a lym end of the run's processes interrupted it on purpose.
// buildSkew reports whether the failure is a board stencil that a lym build newer than the running one wrote,
// or a config refusal of a hub such a build reconciled.
// transient reports whether the failure carries a transient class.
// A blocked state, interrupted or not, is AnomalyBudgetExhausted
// when reason starts with shedengine.ReasonBounceBudgetExhausted, even as a producer's own reason,
// and AnomalyEscalation otherwise.
// In every other state, such as a paused or a running one,
// an interrupted stop is AnomalyDeliberateStop when deliberate is set, and AnomalyInterrupted when it is not.
// An uninterrupted failed state is AnomalyBuildSkew when buildSkew is set,
// else AnomalyTransientStop when transient is set, else AnomalyProducerFailure.
// Any other uninterrupted state reports no kind.
func ClassifyHalt(state shedengine.State, reason string, interrupted, deliberate, buildSkew, transient bool) (AnomalyKind, bool) {
	switch {
	case state == shedengine.StateBlocked && strings.HasPrefix(reason, shedengine.ReasonBounceBudgetExhausted):
		return AnomalyBudgetExhausted, true
	case state == shedengine.StateBlocked:
		return AnomalyEscalation, true
	case interrupted && deliberate:
		return AnomalyDeliberateStop, true
	case interrupted:
		return AnomalyInterrupted, true
	case state == shedengine.StateFailed && buildSkew:
		return AnomalyBuildSkew, true
	case state == shedengine.StateFailed && transient:
		return AnomalyTransientStop, true
	case state == shedengine.StateFailed:
		return AnomalyProducerFailure, true
	default:
		return "", false
	}
}
