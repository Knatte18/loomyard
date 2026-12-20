// chaserules_test.go pins which stalls a probe tick leaves unchased and what it does about each of the others.

package dobbyengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNextChaseMove(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	ago := func(minutes int) time.Time { return now.Add(-time.Duration(minutes) * time.Minute) }
	const place = "row-Darn-Write-4"
	// due is a stall of kind at place that has stood past the chase interval and was never chased.
	due := func(key, kind string) StallState {
		return StallState{Key: key, Kind: kind, Place: place, Since: ago(11)}
	}
	// chased is a stall at place chased five minutes ago.
	chased := func(key, kind string) StallState {
		return StallState{Key: key, Kind: kind, Place: place, Since: ago(16), ChasedAt: ago(5), Chases: 1}
	}
	first := chaseMove{step: chaseFirst, piecer: true}
	// orchOnly is the first chase of a halt or a question, which no piecer takes.
	orchOnly := chaseMove{step: chaseFirst}

	tests := []struct {
		name string
		// stalls are the run's stalls, the judged one last.
		stalls      []StallState
		unasked     bool
		unreadKinds []string
		waits       []ChaseWait
		sleeps      []pauserecord.Interval
		wantSkipped bool
		// want is the move on a stall that is not skipped.
		want chaseMove
	}{
		{name: "AStallPastTheIntervalIsFirstChased", stalls: []StallState{due("k", stallKindIdle)}, want: first},
		{name: "AStallInsideTheIntervalIsHeld", stalls: []StallState{{Key: "k", Kind: stallKindIdle, Since: ago(9)}}},
		{
			name:   "AMachineSleepIsNotCounted",
			stalls: []StallState{due("k", stallKindIdle)},
			sleeps: []pauserecord.Interval{{Start: ago(8), End: ago(3)}},
		},
		{
			name:   "AStallAPauseHoldsIsHeld",
			stalls: []StallState{{Key: "k", Kind: stallKindIdle, Since: ago(60), HeldAt: ago(30)}},
		},
		{
			name:   "ALiftedHoldStartsTheIntervalAnew",
			stalls: []StallState{{Key: "k", Kind: stallKindIdle, Since: ago(60), LiftedAt: ago(9)}},
		},
		{
			name:        "AGateChaseCoversAnOverrun",
			stalls:      []StallState{chased("gate", stallKindGate), due("overrun", stallKindOverrun)},
			wantSkipped: true,
		},
		{
			name:        "AStopStallChaseCoversTheHalt",
			stalls:      []StallState{chased("arbiter", stallKindArbiter), due("halt", stallKindHalt)},
			wantSkipped: true,
		},
		{
			name:   "AnIdleChaseCoversNoQuestion",
			stalls: []StallState{chased("idle", stallKindIdle), due("question", stallKindQuestion)},
			want:   orchOnly,
		},
		{
			name:   "AnEndedCoverStartsTheIntervalAnew",
			stalls: []StallState{{Key: "k", Kind: stallKindUnsettled, Place: place, Since: ago(60), CoveredAt: ago(30)}},
		},
		{
			name:        "AStandingWaitKeepsItsStallQuiet",
			stalls:      []StallState{due("k", stallKindHalt)},
			waits:       []ChaseWait{{Key: "k", Until: now.Add(time.Minute)}},
			wantSkipped: true,
		},
		{
			name:   "AWaitRunOutKeepsNothingQuiet",
			stalls: []StallState{due("k", stallKindHalt)},
			waits:  []ChaseWait{{Key: "k", Until: now}},
			want:   orchOnly,
		},
		{
			name:   "AWaitOnAnotherKeyLeavesTheStallItsChase",
			stalls: []StallState{due("k", stallKindHalt)},
			waits:  []ChaseWait{{Key: "other", Until: now.Add(time.Minute)}},
			want:   orchOnly,
		},
		{
			name:        "AQuestionIsSkippedWhileTheQuestionsDoNotRead",
			stalls:      []StallState{due("question", stallKindQuestion)},
			unasked:     true,
			wantSkipped: true,
		},
		{
			name:        "AStallOfAnUnreadKindIsSkipped",
			stalls:      []StallState{due("k", stallKindGate)},
			unreadKinds: []string{stallKindGate},
			wantSkipped: true,
		},
		{
			name:   "AChasedStallWaitsOutItsInterval",
			stalls: []StallState{chased("k", stallKindHalt)},
			want:   chaseMove{step: chaseChased},
		},
		{
			name:   "AStallAnIntervalPastItsSecondChaseIsPostedAndChasedAgain",
			stalls: []StallState{{Key: "k", Kind: stallKindHalt, Since: ago(33), ChasedAt: ago(22), Chases: 2, LastChasedAt: ago(11)}},
			want:   chaseMove{step: chaseChased, post: true, again: true},
		},
		{
			name: "APostedStallIsChasedAgainAndNotPostedTwice",
			stalls: []StallState{{
				Key: "k", Kind: stallKindHalt, Since: ago(44), ChasedAt: ago(33), Chases: 3, LastChasedAt: ago(11), PostedAt: ago(11),
			}},
			want: chaseMove{step: chaseChased, again: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			judged := len(tt.stalls) - 1
			skipped := stallSkipped(tt.stalls, judged, tt.unasked, tt.unreadKinds, tt.waits, now)
			if skipped != tt.wantSkipped {
				t.Fatalf("stallSkipped() = %v; want %v", skipped, tt.wantSkipped)
			}
			if skipped {
				return
			}
			got := nextChaseMove(knockOffStop{}, tt.stalls[judged], now, 10*time.Minute, tt.sleeps)
			if got != tt.want {
				t.Errorf("nextChaseMove() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
