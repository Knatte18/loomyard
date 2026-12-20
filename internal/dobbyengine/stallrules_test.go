// stallrules_test.go pins the stalls a stop or a driver stands in, the row-overrun bound and verdict,
// and the staleness of the timing medians.

package dobbyengine

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStallRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Hour)

	t.Run("StopStalls", func(t *testing.T) {
		t.Parallel()
		reading := ChildReading{State: "blocked", CurrentProducer: "Code-Review", HistoryLen: 4}
		arbiter := StallState{Key: "arbiter-Code-Review-2", Kind: stallKindArbiter, Row: "Code-Review", Since: now}
		unsettled := StallState{Key: "unsettled-Code-Review-4-0", Kind: stallKindUnsettled, Row: "Code-Review", Since: now}
		tests := []struct {
			name                          string
			orphaned, unstamped, settling bool
			want                          []StallState
		}{
			{name: "AnOrphanedArbiterAttempt", orphaned: true, want: []StallState{arbiter}},
			{name: "AnUnsettledHalt", unstamped: true, want: []StallState{unsettled}},
			{name: "BothWithTheArbiterFirst", orphaned: true, unstamped: true, want: []StallState{arbiter, unsettled}},
			{name: "ALiveSettleHoldsBoth", orphaned: true, unstamped: true, settling: true},
		}
		for _, tt := range tests {
			got := stopStalls(now, stopStallFacts{
				reading: reading, attempt: ArbiterAttemptReading{Number: 2},
				orphaned: tt.orphaned, unstamped: tt.unstamped, settling: tt.settling,
			})
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(StallState{})); diff != "" {
				t.Errorf("%s: stopStalls() mismatch (-want +got):\n%s", tt.name, diff)
			}
		}
	})

	t.Run("RunStalls", func(t *testing.T) {
		t.Parallel()
		halted := ChildReading{
			State: "blocked", CurrentProducer: "Code-Review", HistoryLen: 4, Modified: earlier,
			Halt: HaltReading{Settle: "orch", Key: "Code-Review/k1"},
		}
		running := ChildReading{State: childStateRunning, CurrentProducer: "Code-Fix", HistoryLen: 5, Modified: earlier, RespawnCap: 3}
		halt := StallState{Key: "Code-Review/k1", Kind: stallKindHalt, Row: "Code-Review", Place: "stop-Code-Review-4-0", Since: earlier}
		chased := halt
		chased.ChasedAt = earlier
		driver := StallState{
			Key: "driver-Code-Fix-1767355200", Kind: stallKindDriver, Row: "Code-Fix", Place: "row-Code-Fix-5",
			Since: now, StatusModified: earlier,
		}
		tests := []struct {
			name  string
			facts runStallFacts
			want  []StallState
		}{
			{
				name:  "AHaltHandedToTheOrchStandsSinceItsStatusWrite",
				facts: runStallFacts{reading: halted, haltKey: "Code-Review/k1"},
				want:  []StallState{halt},
			},
			{
				name:  "ARecordedStallGoesOnAsRecorded",
				facts: runStallFacts{reading: halted, haltKey: "Code-Review/k1", recorded: []StallState{chased}},
				want:  []StallState{chased},
			},
			{
				name:  "ADeadDriverOfARunningChild",
				facts: runStallFacts{reading: running},
				want:  []StallState{driver},
			},
			{name: "ALiveDriverIsNoStall", facts: runStallFacts{reading: running, driverAlive: true}},
		}
		for _, tt := range tests {
			got := runStalls(now, tt.facts)
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(StallState{})); diff != "" {
				t.Errorf("%s: runStalls() mismatch (-want +got):\n%s", tt.name, diff)
			}
		}
	})

	t.Run("OverrunBound", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			median      PhaseMedianReading
			found, held bool
			want        time.Duration
		}{
			{name: "ThreeMediansOfFiveLandedRuns", median: PhaseMedianReading{Seconds: 1800, Runs: 5}, found: true, held: true, want: 90 * time.Minute},
			{name: "NeverUnderSixtyMinutes", median: PhaseMedianReading{Seconds: 600, Runs: 5}, found: true, held: true, want: time.Hour},
			{name: "AThinPhase", median: PhaseMedianReading{Seconds: 1800, Runs: 4}, found: true, held: true, want: 3 * time.Hour},
			{name: "NoMedianOfThePhase", held: true, want: 3 * time.Hour},
			{name: "ARowNoPhaseHolds", want: 3 * time.Hour},
		}
		for _, tt := range tests {
			if got := overrunBoundOf(tt.median, tt.found, tt.held); got != tt.want {
				t.Errorf("%s: overrunBoundOf() = %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("JudgeOverrun", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                   string
			stood                  time.Duration
			unread, atWork, chased bool
			want                   overrunVerdict
		}{
			{name: "UnjudgedWorkKeepsTheRecord", stood: 2 * time.Hour, unread: true, atWork: true, want: overrunKeepRecorded},
			{name: "WorkUnderWayHoldsOff", stood: 2 * time.Hour, atWork: true, want: overrunNone},
			{name: "AChasedStallIsKeptAtWork", stood: 2 * time.Hour, atWork: true, chased: true, want: overrunKeepChased},
			{name: "UnderTheFloor", stood: 59 * time.Minute, want: overrunNone},
			{name: "AtTheFloor", stood: time.Hour, want: overrunOpenPastBound},
		}
		for _, tt := range tests {
			if got := judgeOverrun(tt.stood, tt.unread, tt.atWork, tt.chased); got != tt.want {
				t.Errorf("%s: judgeOverrun() = %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("MediansFresh", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                 string
			computedAt, triedAt  time.Time
			wantFresh, wantRetry bool
		}{
			{name: "NeverComputed", wantRetry: true},
			{name: "UnderSixHoursOld", computedAt: now.Add(-6*time.Hour + time.Second), triedAt: earlier, wantFresh: true, wantRetry: true},
			{name: "SixHoursOld", computedAt: now.Add(-6 * time.Hour), wantRetry: true},
			{name: "TriedJustNow", triedAt: now.Add(-29 * time.Minute)},
			{name: "TriedHalfAnHourAgo", triedAt: now.Add(-30 * time.Minute), wantRetry: true},
		}
		for _, tt := range tests {
			fresh, retry := mediansFresh(tt.computedAt, tt.triedAt, now)
			if fresh != tt.wantFresh || retry != tt.wantRetry {
				t.Errorf("%s: mediansFresh() = %v, %v; want %v, %v", tt.name, fresh, retry, tt.wantFresh, tt.wantRetry)
			}
		}
	})
}
