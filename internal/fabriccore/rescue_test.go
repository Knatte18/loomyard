// rescue_test.go tests the rules of a rescue push.

package fabriccore_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRescueChoice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name  string
		facts fabriccore.RescueFacts
		want  fabriccore.RescueAnswer
	}{
		{"LockNotTaken", fabriccore.RescueFacts{}, fabriccore.RescueAnswer{Defer: true}},
		{"NewBranch", fabriccore.RescueFacts{LockTaken: true, Branch: "task", Now: now},
			fabriccore.RescueAnswer{Name: fabriclayout.RescueBranchPrefix + "task/20260102T030405Z"}},
		{"NamedBranchKept", fabriccore.RescueFacts{LockTaken: true, Name: "kept", Branch: "task", Now: now},
			fabriccore.RescueAnswer{Name: "kept"}},
		{"Rejected", fabriccore.RescueFacts{LockTaken: true, PushRejected: true, TransportFailure: true},
			fabriccore.RescueAnswer{Moved: true}},
		{"OriginUnreached", fabriccore.RescueFacts{LockTaken: true, TransportFailure: true}, fabriccore.RescueAnswer{Defer: true}},
		{"NamespacedRef", fabriccore.RescueFacts{LockTaken: true, NamespacedRef: "refs/lym/heads/r", PlainRef: "refs/heads/r"},
			fabriccore.RescueAnswer{Ref: "refs/lym/heads/r"}},
		{"PlainRef", fabriccore.RescueFacts{LockTaken: true, NamespacedRef: "refs/heads/r", PlainRef: "refs/heads/r"},
			fabriccore.RescueAnswer{}},
	}
	for _, tt := range tests {
		if got := fabriccore.RescueChoice(tt.facts); got != tt.want {
			t.Errorf("RescueChoice(%s) = %+v; want %+v", tt.name, got, tt.want)
		}
	}

	branches := []struct {
		name                     string
		codeSide, marked, stands bool
		want                     string
	}{
		{"StandingMarkerWins", true, true, true, "marked"},
		{"NoMarker", true, true, false, "checked-out"},
		{"RecordsSide", false, false, false, "checked-out"},
	}
	for _, tt := range branches {
		if got := fabriccore.RescuedBranch(tt.codeSide, tt.marked, tt.stands, "marked", "checked-out"); got != tt.want {
			t.Errorf("RescuedBranch(%s) = %q; want %q", tt.name, got, tt.want)
		}
	}
}
