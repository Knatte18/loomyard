// anomaly_test.go holds table tests for DetectCrashResume and ClassifyHalt.
// The tests use hand-built observations, states and reasons.
// It is untagged (Tier 1): no spawn, no git, no filesystem I/O, since the classifier is pure.

package loomengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDetectCrashResume(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		entry EntryObservation
		want  bool
	}{
		{
			name: "RunningWithNonEmptyHistory_IsCrashResume",
			entry: EntryObservation{
				Observed:      true,
				RunLockHeld:   false,
				State:         shedengine.StateRunning,
				HistoryLength: 3,
			},
			want: true,
		},
		{
			name: "RunningWithEmptyHistory_None",
			entry: EntryObservation{
				Observed:      true,
				RunLockHeld:   false,
				State:         shedengine.StateRunning,
				HistoryLength: 0,
			},
			want: false,
		},
		{
			name: "Paused_None",
			entry: EntryObservation{
				Observed:      true,
				RunLockHeld:   false,
				State:         shedengine.StatePaused,
				HistoryLength: 3,
			},
			want: false,
		},
		{
			name: "Blocked_None",
			entry: EntryObservation{
				Observed:      true,
				RunLockHeld:   false,
				State:         shedengine.StateBlocked,
				HistoryLength: 3,
			},
			want: false,
		},
		{
			name: "Failed_None",
			entry: EntryObservation{
				Observed:      true,
				RunLockHeld:   false,
				State:         shedengine.StateFailed,
				HistoryLength: 3,
			},
			want: false,
		},
		{
			name: "RunningWithHistory_LockHeld_None",
			entry: EntryObservation{
				Observed:      true,
				RunLockHeld:   true,
				State:         shedengine.StateRunning,
				HistoryLength: 3,
			},
			want: false,
		},
		{
			name: "NotObserved_None",
			entry: EntryObservation{
				Observed:      false,
				RunLockHeld:   false,
				State:         shedengine.StateRunning,
				HistoryLength: 3,
			},
			want: false,
		},
		{
			// A completed `lym loom step` leaves exactly the crash signature: state running, no lock held, live history.
			// Only the voucher separates an operator's step-to-driver handoff from a mid-run driver death.
			name: "RunningWithHistory_Vouched_None",
			entry: EntryObservation{
				Observed:      true,
				RunLockHeld:   false,
				State:         shedengine.StateRunning,
				HistoryLength: 3,
				Vouched:       true,
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DetectCrashResume(tt.entry); got != tt.want {
				t.Errorf("DetectCrashResume(%+v) = %v; want %v", tt.entry, got, tt.want)
			}
		})
	}
}

func TestClassifyHalt(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name        string
		state       shedengine.State
		reason      string
		interrupted bool
		deliberate  bool
		buildSkew   bool
		transient   bool
		wantKind    AnomalyKind
		wantOK      bool
	}{
		{
			name:        "FailedInterruptedDeliberate_DeliberateStop",
			state:       shedengine.StateFailed,
			reason:      "loop-ended-by-lym: loop 1 ended without an envelope",
			interrupted: true,
			deliberate:  true,
			wantKind:    AnomalyDeliberateStop,
			wantOK:      true,
		},
		{
			name:        "BlockedInterruptedDeliberate_Escalation",
			state:       shedengine.StateBlocked,
			reason:      "webster stuck on batch 3",
			interrupted: true,
			deliberate:  true,
			wantKind:    AnomalyEscalation,
			wantOK:      true,
		},
		{
			name:     "BlockedGenericFallback_Escalation",
			state:    shedengine.StateBlocked,
			reason:   shedengine.ReasonNoOnStuckTarget,
			wantKind: AnomalyEscalation,
			wantOK:   true,
		},
		{
			name:     "BlockedBudgetExhausted",
			state:    shedengine.StateBlocked,
			reason:   shedengine.ReasonBounceBudgetExhausted,
			wantKind: AnomalyBudgetExhausted,
			wantOK:   true,
		},
		{
			name:     "BlockedBudgetExhaustedWithWayForward",
			state:    shedengine.StateBlocked,
			reason:   shedengine.ReasonBounceBudgetExhausted + ` for Plan-Write; way forward: run "lym loom resume" in the task worktree: the resume grants the row one more budget`,
			wantKind: AnomalyBudgetExhausted,
			wantOK:   true,
		},
		{
			name:     "BlockedProducerReason_Escalation",
			state:    shedengine.StateBlocked,
			reason:   "pull request review is still pending: https://github.com/o/r/pull/1",
			wantKind: AnomalyEscalation,
			wantOK:   true,
		},
		{
			name:     "FailedArbitraryError_ProducerHardFailure",
			state:    shedengine.StateFailed,
			reason:   "arbitrary failure text",
			wantKind: AnomalyProducerFailure,
			wantOK:   true,
		},
		{
			name:      "FailedBuildSkew_BuildSkew",
			state:     shedengine.StateFailed,
			reason:    "stencilstore: stencil \"burler-assist-consolidation\" was written by lym build newer",
			buildSkew: true,
			wantKind:  AnomalyBuildSkew,
			wantOK:    true,
		},
		{
			name:      "FailedTransient_TransientStop",
			state:     shedengine.StateFailed,
			reason:    "landingshed: Finalize: read GitHub's rules for the parent branch: dial tcp: lookup api.github.com: server misbehaving",
			transient: true,
			wantKind:  AnomalyTransientStop,
			wantOK:    true,
		},
		{
			name:      "FailedBuildSkewTransient_BuildSkew",
			state:     shedengine.StateFailed,
			buildSkew: true,
			transient: true,
			wantKind:  AnomalyBuildSkew,
			wantOK:    true,
		},
		{
			name:        "FailedInterruptedTransient_InterruptedStop",
			state:       shedengine.StateFailed,
			reason:      "loop-exited: loop 1 ended without an envelope",
			interrupted: true,
			transient:   true,
			wantKind:    AnomalyInterrupted,
			wantOK:      true,
		},
		{
			name:      "NotFailedTransient_NoKind",
			state:     shedengine.StateRunning,
			transient: true,
			wantKind:  "",
			wantOK:    false,
		},
		{
			name:      "NotFailedBuildSkew_NoKind",
			state:     shedengine.StateRunning,
			buildSkew: true,
			wantKind:  "",
			wantOK:    false,
		},
		{
			name:        "FailedInterruptedBuildSkew_InterruptedStop",
			state:       shedengine.StateFailed,
			reason:      "loop-exited: loop 1 ended without an envelope",
			interrupted: true,
			buildSkew:   true,
			wantKind:    AnomalyInterrupted,
			wantOK:      true,
		},
		{
			name:        "FailedInterrupted_InterruptedStop",
			state:       shedengine.StateFailed,
			reason:      "loop-exited: loop 1 ended without an envelope",
			interrupted: true,
			wantKind:    AnomalyInterrupted,
			wantOK:      true,
		},
		{
			name:        "BlockedInterrupted_Escalation",
			state:       shedengine.StateBlocked,
			reason:      "webster stuck on batch 3",
			interrupted: true,
			wantKind:    AnomalyEscalation,
			wantOK:      true,
		},
		{
			name:        "PausedInterrupted_InterruptedStop",
			state:       shedengine.StatePaused,
			reason:      "exited: exit status 2",
			interrupted: true,
			wantKind:    AnomalyInterrupted,
			wantOK:      true,
		},
		{
			name:        "RunningInterrupted_InterruptedStop",
			state:       shedengine.StateRunning,
			interrupted: true,
			wantKind:    AnomalyInterrupted,
			wantOK:      true,
		},
		{
			name:        "DoneInterrupted_InterruptedStop",
			state:       shedengine.StateDone,
			interrupted: true,
			wantKind:    AnomalyInterrupted,
			wantOK:      true,
		},
		{
			name:   "Running_None",
			state:  shedengine.StateRunning,
			reason: "",
		},
		{
			name:   "Paused_None",
			state:  shedengine.StatePaused,
			reason: "",
		},
		{
			name:   "Awaiting_None",
			state:  shedengine.StateAwaiting,
			reason: "waiting for PR review",
		},
		{
			name:   "Done_None",
			state:  shedengine.StateDone,
			reason: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, ok := ClassifyHalt(tt.state, tt.reason, tt.interrupted, tt.deliberate, tt.buildSkew, tt.transient)
			if kind != tt.wantKind || ok != tt.wantOK {
				t.Errorf("ClassifyHalt(%q, %q, %v, %v, %v, %v) = (%q, %v); want (%q, %v)", tt.state, tt.reason, tt.interrupted, tt.deliberate, tt.buildSkew, tt.transient, kind, ok, tt.wantKind, tt.wantOK)
			}
		})
	}
}
