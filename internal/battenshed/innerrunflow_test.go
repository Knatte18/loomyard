// innerrunflow_test.go drives the inner-run producer's life, failures and notices, one flow each.
// The flows run over fake seams and a fake clock.

package battenshed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestInnerRunFlow_SpawnsRunsHaltsAwaitsAndEnds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	clock := &fakeClock{}
	_, _, deps := newInnerRunDeps(t, nil, nil, []statusResult{{found: true}}, clock)
	clock.pauseAtSleep = 0
	scratchDir := t.TempDir()
	clock.watchReason(scratchDir)

	var status shedengine.Status
	found, alive := false, true
	spawns := 0
	spawnErrs := []error{fmt.Errorf("%w: exit status 1", ErrChildDriverStarting)}
	var decision *ChildDecision
	deps.NoticeProbe = time.Second
	deps.ReadStatus = func(string, string) (shedengine.Status, bool, error) { return status, found, nil }
	deps.Spawn = func(context.Context) error {
		spawns++
		if len(spawnErrs) > 0 {
			err := spawnErrs[0]
			spawnErrs = spawnErrs[1:]
			return err
		}
		if !found {
			status, found = shedengine.Status{State: shedengine.StateRunning}, true
		}
		return nil
	}
	strand, revives := ChildDriverNone, 0
	deps.DriverStrand = func(context.Context) (ChildDriverStrand, error) { return strand, nil }
	deps.ReviveStrands = func(context.Context) error {
		revives++
		strand = ChildDriverLive
		return nil
	}
	deps.DriverAlive = func(context.Context) (bool, error) { return alive, nil }
	deps.ChildBuildChanged = func() (string, bool, error) { return "build-1", true, nil }
	deps.ChildDirtyPaths = func() ([]string, error) { return nil, nil }
	deps.HandBack = func(shedengine.Status) bool { return false }
	deps.ReadDecision = func() (ChildDecision, bool, error) {
		if decision == nil {
			return ChildDecision{}, false, nil
		}
		return *decision, true, nil
	}

	// pass runs one pass as a new process and checks its outcome, the spawns so far and the wait reason.
	// The reason of a Yield is the one in the reason file, and the reason of any other outcome is the pointer's.
	pass := func(step string, wantOutcome shedengine.Outcome, wantSpawns int, wantReason string) {
		t.Helper()
		clock.advance(2 * time.Second)
		outcome, ptr, err := NewInnerRun("innerrun", "myslug", deps, time.Second, scratchDir, testGrace).Call(context.Background())
		if err != nil || outcome != wantOutcome {
			t.Fatalf("%s: Call() = %q, %v; want %q", step, outcome, err, wantOutcome)
		}
		reason := ptr.Reason
		if outcome == shedengine.Yield {
			reason = clock.lastReason()
		}
		if spawns != wantSpawns {
			t.Errorf("%s: spawns = %d; want %d", step, spawns, wantSpawns)
		}
		if !strings.Contains(reason, wantReason) {
			t.Errorf("%s: reason = %q; want it to contain %q", step, reason, wantReason)
		}
		if outcome == shedengine.Stuck && !ptr.BudgetExempt {
			t.Errorf("%s: pointer = %+v; want a budget-exempt Stuck", step, ptr)
		}
	}
	setStatus := func(next shedengine.Status) {
		t.Helper()
		status = next
		clock.bumpStatus()
	}
	requireFile := func(step, path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s: %s = %q, %v; want %q", step, path, got, err, want)
		}
	}
	confirmed := string(pidMarker(os.Getpid()))

	pass("driver still starting", shedengine.Yield, 1, "")
	if _, err := os.Stat(SpawnConfirmedFile(scratchDir, "innerrun")); !os.IsNotExist(err) {
		t.Errorf("spawn marker after a refused spawn: %v; want none", err)
	}
	pass("spawn confirmed", shedengine.Yield, 2, "inner shed run still running")
	requireFile("spawn confirmed", SpawnConfirmedFile(scratchDir, "innerrun"), confirmed)
	// A done-seen marker left by an earlier done child would cut the next done wait's grace short.
	if err := os.WriteFile(doneSeenFile(scratchDir, "innerrun"), []byte("2020-01-01T00:00:00Z\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pass("running", shedengine.Yield, 2, "inner shed run still running")
	if _, err := os.Stat(doneSeenFile(scratchDir, "innerrun")); !os.IsNotExist(err) {
		t.Errorf("done-seen marker of a running child: %v; want it removed", err)
	}

	setStatus(haltedStatus(shedengine.StateBlocked, 2).status)
	pass("halt seen", shedengine.Stuck, 2, "child running → blocked at loom-side-producer")
	pass("halted on a changed build", shedengine.Yield, 3, `"lym loom start" in the task worktree when no driver can be woken`)
	requireFile("re-step", binaryRestepFile(scratchDir, "innerrun"), "blocked|loom-side-producer|2\nbuild-1\n")
	requireFile("halt warned", haltWarnedFile(scratchDir, "innerrun"), "2\n")
	pass("still halted", shedengine.Yield, 3, "inner shed run is blocked")

	setStatus(awaitingStatus()[0].status)
	pass("awaiting seen", shedengine.Stuck, 3, "child blocked → awaiting at Publish")
	strand = ChildDriverDead
	pass("awaiting with no decision", shedengine.Yield, 3,
		`awaiting a human hand-off (waiting on review); at a review segment's escalation run "lym loom circling accept <slug>" `+
			`or "lym loom circling continue <slug>" and then "lym loom resume" in the task worktree`)
	strand = ChildDriverDead
	pass("driver dead again", shedengine.Yield, 3, "awaiting a human hand-off")
	if revives != 1 {
		t.Errorf("revives of a dead driver over one episode = %d; want 1", revives)
	}
	strand = ChildDriverNone

	decision = &ChildDecision{Kind: DecisionApprove, At: "2026-01-01T10:00:00Z", HeadSHA: "abc"}
	pass("approved", shedengine.Yield, 4, "was acted on: the child was resumed")
	requireFile("approved", decisionActedFile(scratchDir, "innerrun"), decision.Kind+" 2026-01-01T10:00:00Z abc\n0\n")
	requireFile("approved", SpawnConfirmedFile(scratchDir, "innerrun"), confirmed)
	pass("approval delivered", shedengine.Yield, 4, "the resume was delivered")

	setStatus(doneStatus()[0].status)
	pass("done seen", shedengine.Stuck, 4, "child awaiting → done")
	pass("driver still live", shedengine.Yield, 4, "waiting for its driver to finish its stop report")
	if _, err := os.Stat(doneSeenFile(scratchDir, "innerrun")); err != nil {
		t.Errorf("done-seen marker: %v; want it written", err)
	}
	alive = false
	pass("driver exited", shedengine.Done, 4, "")
	if _, err := os.Stat(doneSeenFile(scratchDir, "innerrun")); !os.IsNotExist(err) {
		t.Errorf("done-seen marker after Done: %v; want it removed", err)
	}
}

// TestInnerRunFailureFlow_SeamErrorsCancelsAndTheRespawnCap captures the process-global logger, so it is not parallel.
func TestInnerRunFailureFlow_SeamErrorsCancelsAndTheRespawnCap(t *testing.T) {
	tiergate.Require(t, 0)
	logs := logcapture.CaptureVerbose(t)

	clock := &fakeClock{}
	_, _, deps := newInnerRunDeps(t, nil, nil, []statusResult{{found: true}}, clock)
	clock.pauseAtSleep = 0
	scratchDir := t.TempDir()

	found := false
	spawns := 0
	spawnErr := errors.New("bootstrap exited 1")
	var readErr, lockErr error
	var cancelRead context.CancelFunc
	deps.NoticeProbe = time.Second
	deps.ReadStatus = func(string, string) (shedengine.Status, bool, error) {
		if cancelRead != nil {
			cancelRead()
		}
		return shedengine.Status{State: shedengine.StateRunning}, found, readErr
	}
	deps.Spawn = func(context.Context) error {
		spawns++
		if spawnErr == nil {
			found = true
		}
		return spawnErr
	}
	lock := failureLockSeams()
	read := lock.Read
	lock.Read = func() (parentlock.Record, bool, error) {
		record, held, _ := read()
		return record, held, lockErr
	}
	deps.ParentLock = lock

	call := func(ctx context.Context) (shedengine.Outcome, error) {
		clock.advance(2 * time.Second)
		outcome, _, err := NewInnerRun("innerrun", "myslug", deps, time.Second, scratchDir, testGrace).Call(ctx)
		return outcome, err
	}

	if outcome, err := call(context.Background()); !errors.Is(err, spawnErr) || outcome != "" {
		t.Fatalf("failed spawn: Call() = %q, %v; want the spawn's error", outcome, err)
	}
	spawnErr = nil
	if outcome, err := call(context.Background()); err != nil || outcome != shedengine.Yield || spawns != 2 {
		t.Fatalf("retried spawn: Call() = %q, %v after %d spawns; want a Yield after 2", outcome, err, spawns)
	}

	readErr = errors.New("decode failed")
	if outcome, err := call(context.Background()); !errors.Is(err, readErr) || outcome != "" {
		t.Errorf("status read error: Call() = %q, %v; want the read's error", outcome, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancelRead = cancel
	if _, err := call(ctx); err == nil || !strings.Contains(err.Error(), "context cancelled during run") {
		t.Errorf("cancel during a seam error: Call() error = %v; want the cancelled-during-run diagnosis", err)
	}
	readErr, cancelRead = nil, nil

	lockErr = errors.New("record boom")
	for range 3 {
		if outcome, err := call(context.Background()); err != nil || outcome != shedengine.Yield {
			t.Fatalf("lock record error: Call() = %q, %v; want a Yield", outcome, err)
		}
	}
	const failure = "parent lock record unreadable"
	if got := countLogLines(logs.String(), "WARN", failure); got != 1 {
		t.Errorf("WARN lines of %q = %d; want 1 for one episode\n%s", failure, got, logs.String())
	}

	h := newRespawnHarness(t)
	for range 5 {
		h.pass()
	}
	if *h.spawns != 3 {
		t.Errorf("spawns of a running child with no driver = %d; want the cap of 3", *h.spawns)
	}
}

func TestNoticeFlow_StateChangesHandBacksAndHolds(t *testing.T) {
	tiergate.Require(t, 0)
	// The dropped-notice warning goes to the process-global logger, so the test is not parallel.
	var logs bytes.Buffer
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })

	h := newNoticeHarness(t)
	p := h.producer()
	requireNotices := func(step string, want int) {
		t.Helper()
		if len(h.notified) != want {
			t.Fatalf("%s: notified = %q; want %d notice(s)", step, h.notified, want)
		}
	}

	h.call(p)
	requireNotices("running", 0)
	h.setStatus(parked(shedengine.StateBlocked))
	h.writeReport(h.clock.Now())
	h.call(p)
	h.call(p)
	requireNotices("blocked", 1)
	if !strings.Contains(h.notified[0], "task: blocked at Publish;") {
		t.Errorf("notice = %q; want the blocked state change", h.notified[0])
	}

	handBack := RowNoticeDeps{
		Notify: func(_ context.Context, line string) (bool, error) {
			h.notified = append(h.notified, line)
			return true, nil
		},
		OrchStrandRecorded: func() (bool, error) { return h.strand, nil },
	}
	for range 2 {
		HandBackNotice(context.Background(), handBack, "task", h.scratch, "Run-Shed", 2, "", "hand-back line")
	}
	requireNotices("hand-back of one stop", 2)

	// blockedWithReport leaves a blocked stop with its report written, so only a marker in flight can hold its notice.
	blockedWithReport := func() {
		t.Helper()
		h.leaveRunning(p, parked(shedengine.StateBlocked))
		h.writeReport(h.clock.Now())
	}
	// inFlight is a live agent whose hold ends noticeReportWait after a deadline two minutes into the stop.
	inFlight := func() ChildArbiter {
		return ChildArbiter{Deadline: h.touched.Add(2 * time.Minute), Alive: true}
	}

	blockedWithReport()
	h.arbiter, h.arbiterFound = inFlight(), true
	h.clock.advance(time.Minute)
	h.call(p)
	requireNotices("live arbiter", 2)
	h.clock.advance(5 * time.Minute)
	h.call(p)
	requireNotices("arbiter past its deadline", 3)
	h.arbiterFound = false

	blockedWithReport()
	h.tackler, h.tacklerFound = inFlight(), true
	h.clock.advance(time.Minute)
	h.call(p)
	requireNotices("live tackler", 3)
	h.clock.advance(5 * time.Minute)
	h.call(p)
	requireNotices("tackler past its deadline", 4)
	h.tacklerFound = false

	blockedWithReport()
	h.arbiter, h.arbiterFound, h.arbiterErr = inFlight(), true, errors.New("marker unreadable")
	h.call(p)
	requireNotices("unreadable arbiter marker", 5)
	h.arbiterFound, h.arbiterErr = false, nil

	h.arbiterStop = ChildArbiterStop{Eligible: true, On: true, Timeout: 30 * time.Minute, SpawnsLeft: true}
	h.leaveRunning(p, parked(shedengine.StateAwaiting))
	since := h.touched
	h.clock.advance(6 * time.Minute)
	h.call(p)
	requireNotices("stop hold with no hand-on", 5)
	h.arbiterStop.Attempt, h.arbiterStop.AttemptDeadline = true, since.Add(30*time.Minute)
	h.arbiterStop.HandOnAt = since.Add(5 * time.Minute)
	h.clock.advance(3 * time.Minute)
	h.call(p)
	requireNotices("handed on", 6)

	h.leaveRunning(p, parked(shedengine.StateFailed))
	h.writeReport(h.clock.Now())
	h.probe, h.poll = 30*time.Second, 10*time.Second
	h.notifyErr, h.notifyTimes = errors.New("queue unavailable"), nil
	h.run(p, 15)
	requireNotices("failing delivery", 6)
	if len(h.notifyTimes) != 3 {
		t.Fatalf("Notify calls at %v; want 3, then the notice dropped", h.notifyTimes)
	}
	for i := 1; i < len(h.notifyTimes); i++ {
		if gap := h.notifyTimes[i].Sub(h.notifyTimes[i-1]); gap < 30*time.Second {
			t.Errorf("Notify calls %d and %d are %s apart; want at least the notice probe", i-1, i, gap)
		}
	}
	if !strings.Contains(logs.String(), "notice dropped") {
		t.Errorf("log lacks the drop warning: %s", logs.String())
	}
}
