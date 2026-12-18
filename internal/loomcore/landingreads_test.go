// landingreads_test.go covers what the landing wiring makes of its git, status and lock reads.

package loomcore_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRefNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"LocalBranch", loomcore.LocalBranchRef("task"), "refs/heads/task"},
		{"OriginTracking", loomcore.OriginTrackingRef("task"), "refs/remotes/origin/task"},
		{"FirstParent", loomcore.FirstParentRevision("abc123"), "abc123^1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("got %q; want %q", tt.got, tt.want)
			}
		})
	}
}

func TestCommitLacksUpstream(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name              string
		noUpstream        bool
		trackingRefPruned bool
		onUpstream        bool
		wantRead          loomcore.UpstreamRead
		wantLacks         bool
	}{
		{"ABranchWithNoUpstreamLacksEveryCommit", true, false, true, loomcore.UpstreamAbsent, true},
		{"ABranchWhoseTrackingRefWasPrunedLacksNone", false, true, false, loomcore.UpstreamPruned, false},
		{"AnUpstreamHoldingTheCommitDoesNotLackIt", false, false, true, loomcore.UpstreamPresent, false},
		{"AnUpstreamNotHoldingTheCommitLacksIt", false, false, false, loomcore.UpstreamPresent, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			read := loomcore.ClassifyUpstreamRead(tt.noUpstream, tt.trackingRefPruned)
			if read != tt.wantRead {
				t.Errorf("ClassifyUpstreamRead(%t, %t) = %d; want %d", tt.noUpstream, tt.trackingRefPruned, read, tt.wantRead)
			}
			if got := loomcore.CommitLacksUpstream(read, tt.onUpstream); got != tt.wantLacks {
				t.Errorf("CommitLacksUpstream(%d, %t) = %t; want %t", read, tt.onUpstream, got, tt.wantLacks)
			}
		})
	}
}

func TestHeldCommitRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	readFailed := errors.New("read failed")
	tests := []struct {
		name     string
		held     bool
		readErr  error
		exists   bool
		wantHeld bool
		wantErr  error
	}{
		{"AHeldCommit", true, nil, true, true, nil},
		{"ACommitNotHeld", false, nil, true, false, nil},
		{"AFailedReadOfAPrunedCommitReadsAsNotHeld", false, readFailed, false, false, nil},
		{"AFailedReadOfAnExistingCommitKeepsItsError", false, readFailed, true, false, readFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			held, err := loomcore.HeldCommitRead(tt.held, tt.readErr, func() bool { return tt.exists })
			if held != tt.wantHeld || err != tt.wantErr {
				t.Errorf("HeldCommitRead(%t, %v) = %t, %v; want %t, %v", tt.held, tt.readErr, held, err, tt.wantHeld, tt.wantErr)
			}
		})
	}
}

func TestTrackingTipRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	readFailed := errors.New("read failed")
	tests := []struct {
		name        string
		tip         string
		readErr     error
		refNotFound bool
		wantTip     string
		wantErr     error
	}{
		{"APresentRefGivesItsTip", "abc123", nil, false, "abc123", nil},
		{"AnAbsentRefIsNoTip", "", readFailed, true, "", nil},
		{"AnyOtherFailedReadKeepsItsError", "", readFailed, false, "", readFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tip, err := loomcore.TrackingTipRead(tt.tip, tt.readErr, tt.refNotFound)
			if tip != tt.wantTip || err != tt.wantErr {
				t.Errorf("TrackingTipRead(%q, %v, %t) = %q, %v; want %q, %v", tt.tip, tt.readErr, tt.refNotFound, tip, err, tt.wantTip, tt.wantErr)
			}
		})
	}
}

// TestRowEntryIndex pins the history index just after the last entry another producer made.
func TestRowEntryIndex(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		producers []string
		want      int
	}{
		{"EmptyHistory", nil, 0},
		{"OwnResumedEntries", []string{"Weave", "Finalize", "Finalize"}, 1},
		{"ReachedAgainFromAnotherRow", []string{"Finalize", "Describe", "Finalize"}, 2},
		{"OnlyOwnEntries", []string{"Finalize", "Finalize"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.RowEntryIndex(tt.producers, "Finalize"); got != tt.want {
				t.Errorf("RowEntryIndex(%q, Finalize) = %d; want %d", tt.producers, got, tt.want)
			}
		})
	}
}

func TestHoldsLockAsLoop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		readFailed   bool
		found        bool
		teardownMark bool
		alive        bool
		want         bool
		wantAsked    bool
	}{
		{"ALiveLoopIsHeldAsTheLoop", false, true, false, true, true, true},
		{"ADeadLoopIsHeldAsTheCallingProcess", false, true, false, false, false, true},
		{"AnUnreadableRecordIsHeldAsTheCallingProcess", true, true, false, true, false, false},
		{"NoRecordIsHeldAsTheCallingProcess", false, false, false, true, false, false},
		{"TheTeardownMarkNamesNoLoop", false, true, true, true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			asked := false
			alive := func() bool {
				asked = true
				return tt.alive
			}
			if got := loomcore.HoldsLockAsLoop(tt.readFailed, tt.found, tt.teardownMark, alive); got != tt.want {
				t.Errorf("HoldsLockAsLoop() = %t; want %t", got, tt.want)
			}
			if asked != tt.wantAsked {
				t.Errorf("HoldsLockAsLoop() probed the loop = %t; want %t", asked, tt.wantAsked)
			}
		})
	}
}

func TestPauseRequested(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		found      bool
		pauseAfter string
		want       bool
	}{
		{"NoStatusFile", false, "Publish", false},
		{"NoPauseCondition", true, "", false},
		{"PauseAfterNamingAnotherRow", true, "Finalize", false},
		{"PauseAfterNamingTheRunningRow", true, "Publish", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.PauseRequested(tt.found, tt.pauseAfter, "Publish"); got != tt.want {
				t.Errorf("PauseRequested(%t, %q, Publish) = %t; want %t", tt.found, tt.pauseAfter, got, tt.want)
			}
		})
	}
}

func TestNextErrorReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		last       string
		failure    string
		failed     bool
		wantReport bool
		wantNext   string
	}{
		{"AFirstFailureIsReported", "", "locks unreadable", true, true, "locks unreadable"},
		{"TheSameFailureAgainIsNot", "locks unreadable", "locks unreadable", true, false, "locks unreadable"},
		{"ADifferentFailureIsReported", "locks unreadable", "disk full", true, true, "disk full"},
		{"ASuccessClearsTheLastFailure", "locks unreadable", "", false, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			report, next := loomcore.NextErrorReport(tt.last, tt.failure, tt.failed)
			if report != tt.wantReport || next != tt.wantNext {
				t.Errorf("NextErrorReport(%q, %q, %t) = %t, %q; want %t, %q", tt.last, tt.failure, tt.failed, report, next, tt.wantReport, tt.wantNext)
			}
		})
	}
}

func TestFailedTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		failures []loomcore.VerifyFailure
		want     []loomcore.FailedTestName
	}{
		{"NoFailures", nil, nil},
		{"APackageFailureNamesNoTest", []loomcore.VerifyFailure{{Package: "p/a", ID: "p/a"}}, nil},
		{
			"TestsKeepFirstSeenOrderWithThePackagePrefixTrimmed",
			[]loomcore.VerifyFailure{
				{IsTest: true, Package: "p/b", ID: "p/b.TestB/Sub"},
				{Package: "p/a", ID: "p/a"},
				{IsTest: true, Package: "p/a", ID: "p/a.TestA"},
			},
			[]loomcore.FailedTestName{{Package: "p/b", Test: "TestB/Sub"}, {Package: "p/a", Test: "TestA"}},
		},
		{"AnIdentityWithoutThePackagePrefixStaysWhole", []loomcore.VerifyFailure{{IsTest: true, Package: "p/a", ID: "TestA"}}, []loomcore.FailedTestName{{Package: "p/a", Test: "TestA"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.FailedTests(tt.failures); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("FailedTests() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestStepAfterRecordCommit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                               string
		stopped, failed, committed, tented bool
		want                               loomcore.RecordCommitStep
	}{
		{"AStoppedCommitLeavesTheRecordsLocal", true, true, false, false, loomcore.RecordCommitStopped},
		{"AFailedCommitIsReturned", false, true, false, false, loomcore.RecordCommitFailed},
		{"ACommitThatChangedNothingPushesNothing", false, false, false, false, loomcore.RecordCommitUnchanged},
		{"ACommitInATentStaysLocal", false, false, true, true, loomcore.RecordCommitStaysLocal},
		{"ACommitOutsideATentIsPushed", false, false, true, false, loomcore.RecordCommitPush},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.StepAfterRecordCommit(tt.stopped, tt.failed, tt.committed, tt.tented); got != tt.want {
				t.Errorf("StepAfterRecordCommit(%t, %t, %t, %t) = %d; want %d", tt.stopped, tt.failed, tt.committed, tt.tented, got, tt.want)
			}
		})
	}
}

func TestOutcomeOfRecordPush(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name          string
		stopped, owed bool
		want          loomcore.RecordPushOutcome
	}{
		{"APushThatEndedPlainlyIsSettled", false, false, loomcore.RecordPushSettled},
		{"AStoppedPushLeavesTheCommitLocal", true, false, loomcore.RecordPushStopped},
		{"AnOwedPushLeavesTheCommitForTheNextPush", false, true, loomcore.RecordPushOwed},
		{"AStopTakesPrecedenceOverAnOwedPush", true, true, loomcore.RecordPushStopped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.OutcomeOfRecordPush(tt.stopped, tt.owed); got != tt.want {
				t.Errorf("OutcomeOfRecordPush(%t, %t) = %d; want %d", tt.stopped, tt.owed, got, tt.want)
			}
		})
	}
}

func TestRetriesDeferredWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		attempt  int
		deferred bool
		want     bool
	}{
		{"ADeferredPushBeforeTheLastAttemptIsRetried", 1, true, true},
		{"ADeferredPushOnTheLastAttemptEndsTheRetries", 4, true, false},
		{"AWriteThatWasNotDeferredEndsAtOnce", 1, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.RetriesDeferredWrite(tt.attempt, 4, tt.deferred); got != tt.want {
				t.Errorf("RetriesDeferredWrite(%d, 4, %t) = %t; want %t", tt.attempt, tt.deferred, got, tt.want)
			}
		})
	}
}
