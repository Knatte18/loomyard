// innerrun_awaiting_test.go covers the inner-run watch's decide-again hint and its refused and failed resumes.
// It also covers the decision read error and a done-seen marker that does not parse.

package battenshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// awaitingStatusWithHistory returns an awaiting child whose history holds n entries.
func awaitingStatusWithHistory(n int) statusResult {
	return statusResult{
		status: shedengine.Status{
			State:           shedengine.StateAwaiting,
			Error:           "waiting on review",
			CurrentProducer: "Publish",
			History:         make([]shedengine.HistoryEntry, n),
		},
		found: true,
	}
}

func TestInnerRun_AwaitingAgainAfterResumeGetsReapproveHint(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	clock := &fakeClock{}
	// The child awaits again after a resume; the wait sees it as a longer history in the same state.
	statuses := []statusResult{awaitingStatusWithHistory(4), awaitingStatusWithHistory(5)}
	_, spawnCalls, deps := newInnerRunDeps(t, nil, nil, statuses, clock)
	clock.watchReason(scratchDir)
	clock.pauseAtSleep = 2
	clock.onSleep = func(call int) {
		if call == 1 {
			clock.bumpStatus()
		}
	}
	approval := ChildDecision{Kind: DecisionApprove, At: "2026-01-01T10:00:00Z", HeadSHA: "abc"}
	deps.ReadDecision = func() (ChildDecision, bool, error) { return approval, true, nil }
	producer := clock.passes(func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	}, time.Second)

	outcome, ptr, err := producer.Call(context.Background())
	if err != nil || outcome != shedengine.Stuck || !ptr.BudgetExempt {
		t.Fatalf("Call() = %v %+v %v; want an exempt Stuck", outcome, ptr, err)
	}
	if *spawnCalls != 1 {
		t.Errorf("Spawn calls = %d; want still 1", *spawnCalls)
	}
	for _, want := range []string{"already acted on", approval.At, "lym loom circling accept", "lym loom resume"} {
		if !strings.Contains(clock.reasons[1], want) {
			t.Errorf("wait reason at the pass that saw the longer history = %q; want substring %q", clock.reasons[1], want)
		}
	}
}

func TestInnerRun_AwaitingSpawnErrorWritesNoMarkerAndRetries(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	clock := &fakeClock{}
	spawnErr := errors.New("bootstrap exited 1")
	_, spawnCalls, deps := newInnerRunDeps(t, nil, nil, awaitingStatus(), clock)
	deps.ReadDecision = func() (ChildDecision, bool, error) {
		return ChildDecision{Kind: DecisionApprove, At: "2026-01-01T10:00:00Z", HeadSHA: "abc"}, true, nil
	}
	failing := deps
	failing.Spawn = func(ctx context.Context) error {
		*spawnCalls++
		return spawnErr
	}

	_, _, err := NewInnerRun("innerrun", "myslug", failing, time.Millisecond, scratchDir, testGrace).Call(context.Background())
	if !errors.Is(err, spawnErr) {
		t.Fatalf("first Call() error = %v; want it to wrap %v", err, spawnErr)
	}
	if _, statErr := os.Stat(decisionActedFile(scratchDir, "innerrun")); !os.IsNotExist(statErr) {
		t.Errorf("decision-acted marker stat = %v; want absent after a failed spawn", statErr)
	}
	outcome, _, err := clock.passes(func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	}, time.Second).Call(context.Background())
	if err != nil || outcome != shedengine.Stuck {
		t.Fatalf("second Call() = %v %v; want an exempt Stuck", outcome, err)
	}
	if *spawnCalls != 2 {
		t.Errorf("Spawn calls = %d; want 2 -- the next Call retries the spawn", *spawnCalls)
	}
}

func TestInnerRun_AwaitingRefusedResumeRetriesWithoutMarkerThenResumes(t *testing.T) {
	tiergate.Require(t, 0)
	const draft = "half-typed operator draft"
	busy := fmt.Errorf("%w: the input box holds a draft: %s", ErrChildDriverBusy, draft)
	notParked := fmt.Errorf("%w: exit status 1", ErrChildNotParked)
	tests := []struct {
		name string
		// refusals answers the spawn attempts in order, nil for a landed resume, and the last answer repeats.
		refusals []error
		// secondStall switches to a new decision once the first resume landed, so the next resume is refused as a new stall.
		secondStall  bool
		checks       int
		wantAttempts []time.Duration
		wantReason   string
		wantNotices  int
	}{
		{
			name:         "not parked",
			refusals:     []error{notParked, notParked, nil},
			checks:       8,
			wantAttempts: []time.Duration{0, 30 * time.Second, 60 * time.Second},
			wantReason:   "not parked",
		},
		{
			name:         "busy pane",
			refusals:     []error{busy, busy, nil},
			checks:       8,
			wantAttempts: []time.Duration{0, 30 * time.Second, 60 * time.Second},
			wantReason:   "clear the draft in the driver's pane and batten resumes it",
			wantNotices:  1,
		},
		{
			name:         "a second stall after the resume landed queues a second notice",
			refusals:     []error{busy, busy, nil, busy, nil},
			secondStall:  true,
			checks:       11,
			wantAttempts: []time.Duration{0, 30 * time.Second, 60 * time.Second, 70 * time.Second, 100 * time.Second},
			wantReason:   "clear the draft in the driver's pane and batten resumes it",
			wantNotices:  2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testInnerRunRefusedResume(t, draft, tt.refusals, tt.secondStall, tt.checks, tt.wantAttempts, tt.wantReason, tt.wantNotices)
		})
	}
}

// testInnerRunRefusedResume checks a watch over an awaiting child whose resume is refused before it lands.
// refusals answers the resume attempts in order, nil for one that lands, and the last answer repeats.
// secondStall switches to a new decision after the first resume landed.
// The watch is paused from sleep number checks, which is above zero.
// wantAttempts holds the time of each resume attempt since the start,
// wantReason is text the first wait reason must contain,
// and wantNotices is the number of driver-busy notices, each of which must quote draft.
func testInnerRunRefusedResume(t *testing.T, draft string, refusals []error, secondStall bool, checks int, wantAttempts []time.Duration, wantReason string, wantNotices int) {
	scratchDir := t.TempDir()
	clock := &fakeClock{}
	_, _, deps := newInnerRunDeps(t, nil, nil, awaitingStatus(), clock)
	clock.watchReason(scratchDir)
	deps.NoticeProbe = 30 * time.Second
	decisionAt := "2026-01-01T10:00:00Z"
	deps.ReadDecision = func() (ChildDecision, bool, error) {
		return ChildDecision{Kind: DecisionApprove, At: decisionAt, HeadSHA: "abc"}, true, nil
	}
	var busyNotices []string
	deps.Notify = func(_ context.Context, line string) (bool, error) {
		if strings.Contains(line, "driver pane busy") {
			busyNotices = append(busyNotices, line)
		}
		return true, nil
	}
	deps.PairDir = func() (string, error) { return "/wt/task", nil }
	// The child's driver takes the resume once the scripted refusals end.
	var attempts []time.Duration
	start := clock.Now()
	deps.Spawn = func(ctx context.Context) error {
		attempts = append(attempts, clock.Now().Sub(start))
		return refusals[min(len(attempts), len(refusals))-1]
	}
	producer := clock.passes(func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, 10*time.Second, scratchDir, testGrace)
	}, 10*time.Second)

	// A pass every 10s; a refused decision is retried once per notice probe.
	clock.pauseAtSleep = checks
	actedBeforeCheck6 := true
	clock.onSleep = func(call int) {
		if call == 6 {
			_, statErr := os.Stat(decisionActedFile(scratchDir, "innerrun"))
			actedBeforeCheck6 = statErr == nil
		}
		if secondStall && call == 7 {
			decisionAt = "2026-01-01T11:00:00Z"
		}
	}
	outcome, ptr, err := producer.Call(context.Background())
	if err != nil || outcome != shedengine.Stuck || !ptr.BudgetExempt {
		t.Fatalf("Call() = %v %+v %v; want an exempt Stuck", outcome, ptr, err)
	}
	if !slices.Equal(attempts, wantAttempts) {
		t.Errorf("resume attempts at %v; want %v, one per notice probe", attempts, wantAttempts)
	}
	if actedBeforeCheck6 {
		t.Error("decision-acted marker written before the driver took the resume; want it absent while the resume is refused")
	}
	if !strings.Contains(clock.reasons[0], wantReason) {
		t.Errorf("wait reason while refused = %q; want it to contain %q", clock.reasons[0], wantReason)
	}
	if len(busyNotices) != wantNotices {
		t.Errorf("driver-busy notices = %d; want %d", len(busyNotices), wantNotices)
	}
	for _, line := range busyNotices {
		if want := noticePrefix + " myslug: awaiting at Publish; driver pane busy"; !strings.HasPrefix(line, want) {
			t.Errorf("notice %q; want it to lead with %q", line, want)
		}
		if !strings.Contains(line, draft) {
			t.Errorf("notice %q; want it to quote the refusal's draft text %q", line, draft)
		}
	}
	if !strings.Contains(clock.lastReason(), "resume was delivered") {
		t.Errorf("wait reason after the resume = %q; want it to say the resume was delivered", clock.lastReason())
	}
	if _, statErr := os.Stat(decisionActedFile(scratchDir, "innerrun")); statErr != nil {
		t.Errorf("decision-acted marker: %v; want it written once the resume succeeded", statErr)
	}
}

func TestInnerRun_ReadDecisionErrorIsHardError(t *testing.T) {
	tiergate.Require(t, 0)
	clock := &fakeClock{}
	readErr := errors.New("decision unreadable")
	_, _, deps := newInnerRunDeps(t, nil, nil, awaitingStatus(), clock)
	deps.ReadDecision = func() (ChildDecision, bool, error) { return ChildDecision{}, false, readErr }

	_, _, err := NewInnerRun("innerrun", "myslug", deps, time.Millisecond, t.TempDir(), testGrace).Call(context.Background())
	if !errors.Is(err, readErr) {
		t.Errorf("Call() error = %v; want it to wrap %v", err, readErr)
	}
}

func TestInnerRun_UnparseableDoneSeenMarkerRestartsTheGrace(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	clock := &fakeClock{}
	_, _, deps := newInnerRunDeps(t, nil, nil, doneStatus(), clock)
	deps.DriverAlive = func(ctx context.Context) (bool, error) { return true, nil }
	markerPath := doneSeenFile(scratchDir, "innerrun")
	if err := os.WriteFile(markerPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	producer := clock.passes(func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	}, time.Second)

	// The first pass rewrites the marker, and the run then sleeps, which advances the clock past the written time.
	written := clock.Now().Format(time.RFC3339)
	outcome, _, err := producer.Call(context.Background())
	if err != nil || outcome != shedengine.Stuck {
		t.Fatalf("Call() over an empty marker = %v %v; want an exempt Stuck, not a hard error", outcome, err)
	}
	raw, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatalf("read done-seen marker: %v", err)
	}
	if got, want := strings.TrimSpace(string(raw)), written; got != want {
		t.Errorf("done-seen marker = %q; want it rewritten with the current time %q", got, want)
	}

	clock.advance(testGrace)
	if outcome, _, err := producer.Call(context.Background()); err != nil || outcome != shedengine.Done {
		t.Errorf("Call() a full grace later = %v %v; want Done", outcome, err)
	}
}
