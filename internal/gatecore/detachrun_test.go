// detachrun_test.go covers the decisions of a detached runner: its lease, its exit and its card line.

package gatecore_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLeaseDeadline(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	earlier := time.Date(2026, time.March, 4, 10, 0, 0, 0, time.UTC)
	later := time.Date(2026, time.March, 4, 10, 10, 0, 0, time.UTC)
	tests := []struct {
		name     string
		stored   time.Time
		found    bool
		proposed time.Time
		want     time.Time
	}{
		{"AFirstDeadlineStands", time.Time{}, false, earlier, earlier},
		{"ALaterDeadlineReplacesAnEarlierOne", earlier, true, later, later},
		{"AnEarlierDeadlineLeavesALaterOne", later, true, earlier, later},
		{"AnEqualDeadlineStands", later, true, later, later},
		{"ADeadlineBeforeAnUnfoundStoredOneStands", later, false, earlier, earlier},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.LeaseDeadline(tt.stored, tt.found, tt.proposed); !got.Equal(tt.want) {
				t.Errorf("LeaseDeadline(%s, %v, %s) = %s; want %s", tt.stored, tt.found, tt.proposed, got, tt.want)
			}
		})
	}
}

func TestLeaseLapsed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, time.March, 4, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		found    bool
		deadline time.Time
		want     bool
	}{
		{"ALeaseAfterNowHolds", true, now.Add(time.Minute), false},
		{"ALeaseBeforeNowHasLapsed", true, now.Add(-time.Minute), true},
		{"ALeaseEndingNowHasLapsed", true, now, true},
		{"AnAbsentLeaseHasLapsed", false, time.Time{}, true},
		{"AnAbsentLeaseHasLapsedWhateverItsDeadline", false, now.Add(time.Hour), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.LeaseLapsed(tt.found, tt.deadline, now); got != tt.want {
				t.Errorf("LeaseLapsed(%v, %s, %s) = %v; want %v", tt.found, tt.deadline, now, got, tt.want)
			}
		})
	}
}

func TestCallExit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const sigterm = 15
	tests := []struct {
		name                  string
		signalNumber          int32
		code                  int
		leasePassedDuringCall bool
		want                  gatecore.Exit
	}{
		{"APlainCodeStands", 0, 7, false, gatecore.Exit{Code: 7}},
		{"ABusyCodeStandsAsTheTestsOwn", 0, 75, false, gatecore.Exit{Code: 75}},
		{"APassedLeaseAbandonsWithOne", 0, 0, true, gatecore.Exit{Code: 1, Abandoned: true}},
		{"ASignalAbandonsWith128PlusTheNumber", sigterm, 0, false, gatecore.Exit{Code: 143, Abandoned: true}},
		{"ASignalOutranksAPassedLease", sigterm, 3, true, gatecore.Exit{Code: 143, Abandoned: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.CallExit(tt.signalNumber, tt.code, tt.leasePassedDuringCall); got != tt.want {
				t.Errorf("CallExit(%d, %d, %v) = %+v; want %+v", tt.signalNumber, tt.code, tt.leasePassedDuringCall, got, tt.want)
			}
		})
	}
}

func TestCardLineExit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		how  string
		want int
	}{
		{"APassingLineExitsZero", "", 0},
		{"ALineThatExitedFourExitsFour", "exited 4", 4},
		{"ALineThatExitedWithANegativeCodeExitsThatCode", "exited -1", -1},
		{"ALineThatExitedZeroExitsOne", "exited 0", 1},
		{"ALineWhoseCodeIsNoNumberExitsOne", "exited many", 1},
		{"ALineThatTimedOutExitsOne", "timed out after 1m0s", 1},
		{"ALineThatCouldNotStartExitsOne", "could not start: no such file", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.CardLineExit(tt.how); got != tt.want {
				t.Errorf("CardLineExit(%q) = %d; want %d", tt.how, got, tt.want)
			}
		})
	}
}

func TestCardLinePhase(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		slotWait bool
		want     gatecore.LinePhase
	}{
		{"ALineWaitingForASlotIsInTheSlotsPhase", true, gatecore.LinePhase{State: "slots", Line: "make check"}},
		{"ALineThatRunsIsInTheRunningPhase", false, gatecore.LinePhase{State: "running", Line: "make check"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gatecore.CardLinePhase(tt.slotWait, "make check"); got != tt.want {
				t.Errorf("CardLinePhase(%v, %q) = %+v; want %+v", tt.slotWait, "make check", got, tt.want)
			}
		})
	}
}
