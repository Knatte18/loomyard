// resumerules_test.go tables what a status write records about a run resumed from a halt.

package shedengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestResumeMarks covers where the resume caller's label goes on one status write.
func TestResumeMarks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		state       State
		pending     string
		appended    Outcome
		markResume  bool
		wantPending string
		// wantBy is the label on the appended entry.
		wantBy string
	}{
		{name: "PendingLabelMovesOntoADoneEntry", state: StateRunning, pending: "orch", appended: Done, wantBy: "orch"},
		{name: "SkippedEntryKeepsTheLabelPending", state: StateRunning, pending: "orch", appended: OutcomeSkipped, wantPending: "orch"},
		{name: "MarkedResumeOverBlocked", state: StateBlocked, markResume: true, wantPending: "me"},
		{name: "MarkedResumeOverFailed", state: StateFailed, markResume: true, wantPending: "me"},
		{name: "MarkedResumeOverAwaiting", state: StateAwaiting, markResume: true, wantPending: "me"},
		{name: "ResumeFromPausedRecordsNothing", state: StatePaused, markResume: true},
		{name: "ExistingLabelStands", state: StateBlocked, pending: "orch", markResume: true, wantPending: "orch"},
		{name: "UnmarkedWriteRecordsNothing", state: StateBlocked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cur := Status{State: tt.state, PendingBy: tt.pending}
			var next []HistoryEntry
			if tt.appended != "" {
				next = []HistoryEntry{{Producer: "A", Outcome: tt.appended}}
			}

			got, history := resumeMarks(cur, next, tt.markResume, "me")

			if got.PendingBy != tt.wantPending {
				t.Errorf("resumeMarks() PendingBy = %q; want %q", got.PendingBy, tt.wantPending)
			}
			if tt.appended != "" {
				if history[0].By != tt.wantBy {
					t.Errorf("resumeMarks() entry By = %q; want %q", history[0].By, tt.wantBy)
				}
				if next[0].By != "" {
					t.Errorf("resumeMarks() wrote By = %q into the history it was told", next[0].By)
				}
			}
		})
	}
}

// TestResumeWriteDue covers which read states a step records as running before its producer call.
func TestResumeWriteDue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		state   State
		started bool
		want    bool
	}{
		{"RunningAndStarted", StateRunning, true, false},
		{"Paused", StatePaused, true, true},
		{"Blocked", StateBlocked, true, true},
		{"Failed", StateFailed, true, true},
		{"Awaiting", StateAwaiting, true, true},
		{"Cancelled", "cancelled", true, true},
		{"RunningButNotStarted", StateRunning, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := resumeWriteDue(tt.state, tt.started); got != tt.want {
				t.Errorf("resumeWriteDue(%q, %t) = %t; want %t", tt.state, tt.started, got, tt.want)
			}
		})
	}
}
