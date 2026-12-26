// rig_test.go holds the harnesses, fakes and fixtures the package's tests share:
// a fake clock and the seams of every row, with what they recorded.

package battenshed

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
)

// fakeClock is the Sleep and Now seam of the passes a test drives:
// Sleep moves the clock by the interval and never blocks.
// It also owns the fake child's on-disk status file and the fake batten status's pause flag.
// A test changes them at the end of a pass, so no real time has to pass.
type fakeClock struct {
	sleepCalls int
	now        time.Time
	// t fails a run of passes that never ends.
	t *testing.T
	// statusPath is the fake child's status file, written when the fake deps are built,
	// and statusBumps counts the bumpStatus calls.
	statusPath  string
	statusBumps int
	// pauseAtSleep is the number of Sleep calls from which the fake batten status carries pause_requested; zero means never.
	// Building the fake deps sets it to 1, so passes that nothing else ends return at the first pass after a Sleep.
	pauseAtSleep int
	// onSleep runs at every Sleep, between two passes, with the number of Sleep calls so far.
	onSleep func(call int)
	// reasonFile, when set, is the stuck-reason file that pauseRequested reads at the end of every pass.
	// It appends the file's content to reasons, so a test reads the wait reason in force at each pass.
	reasonFile string
	reasons    []string
}

// testGrace is the driver-exit grace every test producer is built with unless it says otherwise.
const testGrace = 10 * time.Minute

// maxFakeSleeps bounds the passes of one test, so passes nothing ends fail instead of hanging.
const maxFakeSleeps = 500

// Now returns the fake clock's time, moved by advance and Sleep.
func (c *fakeClock) Now() time.Time {
	if c.now.IsZero() {
		c.now = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	}
	return c.now
}

// advance moves the fake clock forward by d.
func (c *fakeClock) advance(d time.Duration) { c.now = c.Now().Add(d) }

// Sleep counts the call, moves the fake clock forward by d without blocking and runs onSleep when set.
func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) {
	c.sleepCalls++
	c.advance(d)
	if c.sleepCalls > maxFakeSleeps {
		if c.t != nil {
			c.t.Fatalf("the run made %d passes without ending", c.sleepCalls)
		}
		panic("the run made too many passes without ending")
	}
	if c.onSleep != nil {
		c.onSleep(c.sleepCalls)
	}
}

// producerFunc adapts a function to a shedengine.ShedProducer.
type producerFunc func(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error)

func (f producerFunc) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return f(ctx)
}

// freshPerCall returns a producer whose every Call builds a new producer with newProducer and calls it once.
// Only the memory record in the scratch directory carries state from one Call to the next.
// The same holds between two runs of `lym batten run`.
func freshPerCall(newProducer func() shedengine.ShedProducer) shedengine.ShedProducer {
	return producerFunc(func(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
		return newProducer().Call(ctx)
	})
}

// passDriver is a producer whose Call runs successive passes of the Run-Shed row, the way `lym batten run` does.
// Each pass is one Call of a producer that newProducer builds fresh over the same scratch directory.
// Only the memory record carries state from a pass to the next.
// Between two passes the clock advances by interval.
// Its Call returns the first pass that ends with something other than Yield.
type passDriver struct {
	clock       *fakeClock
	newProducer func() shedengine.ShedProducer
	interval    time.Duration
}

// passes returns a passDriver over newProducer that lets interval pass between two passes.
func (c *fakeClock) passes(newProducer func() shedengine.ShedProducer, interval time.Duration) shedengine.ShedProducer {
	return &passDriver{clock: c, newProducer: newProducer, interval: interval}
}

func (d *passDriver) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	for {
		outcome, pointer, err := d.newProducer().Call(ctx)
		if outcome != shedengine.Yield || err != nil {
			return outcome, pointer, err
		}
		d.clock.Sleep(ctx, d.interval)
	}
}

// watchReason makes the clock record the wait reason at the end of every check.
// It reads the stuck-reason file in scratchDir.
func (c *fakeClock) watchReason(scratchDir string) {
	c.reasonFile = StuckReasonFile(scratchDir, "innerrun")
}

// lastReason returns the wait reason in force at the end of the newest check.
func (c *fakeClock) lastReason() string {
	if len(c.reasons) == 0 {
		return ""
	}
	return c.reasons[len(c.reasons)-1]
}

// pauseRequested returns the fake batten status's pause_requested.
// When reasonFile is set and readable, it also appends the file's content to reasons.
func (c *fakeClock) pauseRequested() (bool, error) {
	if raw, err := os.ReadFile(c.reasonFile); err == nil {
		c.reasons = append(c.reasons, strings.TrimSuffix(string(raw), "\n"))
	}
	return c.pauseAtSleep > 0 && c.sleepCalls >= c.pauseAtSleep, nil
}

// bumpStatus moves the fake child's status file modification time, so the status counts as changed.
func (c *fakeClock) bumpStatus() {
	c.t.Helper()
	c.statusBumps++
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(c.statusBumps) * time.Second)
	if err := os.Chtimes(c.statusPath, at, at); err != nil {
		c.t.Fatal(err)
	}
}

// newInnerRunDeps builds an InnerRunDeps whose ReadStatus returns the next entry of statuses on each call.
// Once the entries run out, ReadStatus keeps returning the last one.
// Its Spawn returns spawnErr and counts its calls.
// The fake child keeps a real status file,
// and the deps' pause seam ends the wait at its first check unless the clock says otherwise.
func newInnerRunDeps(t *testing.T, spawnErr error, resolveErr error, statuses []statusResult, clock *fakeClock) (*int, *int, InnerRunDeps) {
	t.Helper()
	clock.t = t
	clock.statusPath = filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(clock.statusPath, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.bumpStatus()
	clock.pauseAtSleep = 1
	readCalls := 0
	spawnCalls := 0
	deps := InnerRunDeps{
		Spawn: func(ctx context.Context) error {
			spawnCalls++
			return spawnErr
		},
		ResolveStatus: func() (string, string, error) {
			if resolveErr != nil {
				return "", "", resolveErr
			}
			return clock.statusPath, "/status/lock/path", nil
		},
		PauseRequested: clock.pauseRequested,
		// The wait does its probe work at entry only, unless a test lowers this;
		// a status decode then happens only after bumpStatus.
		NoticeProbe: time.Hour,
		ReadStatus: func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
			idx := readCalls
			readCalls++
			if idx >= len(statuses) {
				t := statuses[len(statuses)-1]
				return t.status, t.found, t.err
			}
			r := statuses[idx]
			return r.status, r.found, r.err
		},
		Now:          clock.Now,
		ReadDecision: func() (ChildDecision, bool, error) { return ChildDecision{}, false, nil },
		DriverAlive:  func(ctx context.Context) (bool, error) { return false, nil },
	}
	return &readCalls, &spawnCalls, deps
}

// statusResult is one reading of a child's status: the status, whether one was found, and the read error.
type statusResult struct {
	status shedengine.Status
	found  bool
	err    error
}

// pidMarker renders a spawn-confirmation marker holding pid.
func pidMarker(pid int) []byte { return []byte(strconv.Itoa(pid) + "\n") }

// awaitingStatus returns the readings of a child that is awaiting review.
func awaitingStatus() []statusResult {
	return []statusResult{{
		status: shedengine.Status{State: shedengine.StateAwaiting, Error: "waiting on review", CurrentProducer: "Publish"},
		found:  true,
	}}
}

// doneStatus returns the readings of a child that is done.
func doneStatus() []statusResult {
	return []statusResult{{status: shedengine.Status{State: shedengine.StateDone}, found: true}}
}

// haltedStatus returns the reading of a child halted in state, with a history of historyLen empty entries.
func haltedStatus(state shedengine.State, historyLen int) statusResult {
	return statusResult{
		status: shedengine.Status{
			State:           state,
			Error:           "loom session halted",
			CurrentProducer: "loom-side-producer",
			History:         make([]shedengine.HistoryEntry, historyLen),
		},
		found: true,
	}
}

// waitChild is a fake child whose status the test rewrites between passes.
type waitChild struct {
	current shedengine.Status
	reads   int
}

// read returns current as a found status and counts the call in reads.
func (c *waitChild) read(string, string) (shedengine.Status, bool, error) {
	c.reads++
	return c.current, true, nil
}

// restepHarness holds the fake child, the fake seams of the binary re-step and what they recorded.
type restepHarness struct {
	t          *testing.T
	scratchDir string
	clock      *fakeClock
	status     shedengine.Status

	strand     ChildDriverStrand
	runLock    bool
	driverLock bool
	build      string
	changed    bool
	dirty      []string
	// handBack, when set, is the check the binary re-step asks about the halted status.
	handBack func(status shedengine.Status) bool
	// resumeStop, when set, is the check the resume re-step asks about the failed status.
	resumeStop func(status shedengine.Status) bool
	// spawnErrs is consumed one per spawn; a spawn past the end succeeds.
	spawnErrs []error
	spawns    int
	// spawnAt is when each spawn happened, as an offset from the clock's start.
	spawnAt []time.Duration
	// buildReads is when each read of the build seam happened, as an offset from the clock's start.
	buildReads []time.Duration
	started    time.Time
	probe      time.Duration
	poll       time.Duration
	// deps is built on the first producer and shared by every later one, since passes share the seams.
	deps *InnerRunDeps
}

// newRestepHarness builds a harness over a driverless child blocked at a row, with a changed build and a clean tree.
func newRestepHarness(t *testing.T) *restepHarness {
	t.Helper()
	h := &restepHarness{
		t:          t,
		scratchDir: t.TempDir(),
		clock:      &fakeClock{},
		strand:     ChildDriverNone,
		build:      "build-1",
		changed:    true,
		probe:      2 * time.Second,
		poll:       time.Second,
	}
	h.started = h.clock.Now()
	h.status = haltedStatus(shedengine.StateBlocked, 2).status
	return h
}

// producer builds a new producer over the harness's scratch directory;
// only the memory record carries state from one pass to the next.
func (h *restepHarness) producer() shedengine.ShedProducer {
	if h.deps == nil {
		_, _, deps := newInnerRunDeps(h.t, nil, nil, []statusResult{{found: true}}, h.clock)
		h.clock.pauseAtSleep = 0
		deps.ReadStatus = func(string, string) (shedengine.Status, bool, error) { return h.status, true, nil }
		deps.Spawn = func(context.Context) error {
			h.spawns++
			h.spawnAt = append(h.spawnAt, h.clock.Now().Sub(h.started))
			if len(h.spawnErrs) == 0 {
				return nil
			}
			err := h.spawnErrs[0]
			h.spawnErrs = h.spawnErrs[1:]
			return err
		}
		deps.DriverStrand = func(context.Context) (ChildDriverStrand, error) { return h.strand, nil }
		deps.ChildRunLockHeld = func() (bool, error) { return h.runLock, nil }
		deps.ChildDriverLockHeld = func() (bool, error) { return h.driverLock, nil }
		deps.ChildBuildChanged = func() (string, bool, error) {
			h.buildReads = append(h.buildReads, h.clock.Now().Sub(h.started))
			return h.build, h.changed, nil
		}
		deps.ChildDirtyPaths = func() ([]string, error) { return h.dirty, nil }
		deps.HandBack = h.handBack
		deps.ResumeStop = h.resumeStop
		h.deps = &deps
		// The child's own driver ran before it halted, so a spawn is already confirmed,
		// and the pass that sees it running spawns nothing.
		recordSpawnConfirmed("innerrun", "myslug", h.scratchDir, SpawnConfirmedFile(h.scratchDir, "innerrun"))
	}
	h.deps.NoticeProbe = h.probe
	return NewInnerRun("innerrun", "myslug", *h.deps, h.poll, h.scratchDir, testGrace)
}

// call runs passes, one poll interval apart, until the child reads as running, checks intervals after the call began.
// It leaves the child halted again afterwards.
// A call after an earlier one begins with the pass that sees the child back in its halt;
// that pass ends on the change of state and counts as one of the checks.
func (h *restepHarness) call(checks int) {
	h.t.Helper()
	halted := h.status
	end := h.clock.sleepCalls + checks
	h.clock.onSleep = func(call int) {
		if call == end {
			h.status = shedengine.Status{State: shedengine.StateRunning}
			h.clock.bumpStatus()
		}
	}
	for first := true; ; first = false {
		outcome, ptr, err := h.producer().Call(context.Background())
		intoTheHalt := outcome == shedengine.Stuck && strings.HasSuffix(ptr.Path, "→ "+string(halted.State)+" at "+halted.CurrentProducer)
		switch {
		case err != nil:
			h.t.Fatalf("Call() error = %v", err)
		case outcome == shedengine.Stuck && h.status.State == shedengine.StateRunning:
			h.status = halted
			return
		case outcome == shedengine.Yield || (first && intoTheHalt):
		default:
			h.t.Fatalf("Call() = %v %+v; want a Yield, or the Stuck of the child leaving its halt", outcome, ptr)
		}
		h.clock.Sleep(context.Background(), h.poll)
	}
}

// marker returns the binary re-step marker's content, empty when there is none.
func (h *restepHarness) marker() string {
	raw, err := os.ReadFile(binaryRestepFile(h.scratchDir, "innerrun"))
	if err != nil {
		return ""
	}
	return string(raw)
}

const (
	lockLoopPID  = 100
	lockBound    = 10 * time.Minute
	lockCheckGap = time.Minute
)

// lockHarness holds the fake child, the fake lock seams of InnerRun and what they recorded.
// Every pass is a new producer over one scratch directory;
// each advances the fake clock by lockCheckGap and is a probe check.
type lockHarness struct {
	t     *testing.T
	clock *fakeClock

	status   shedengine.Status
	decision *ChildDecision
	record   *parentlock.Record
	released []parentlock.Record

	agents    []parentlock.AgentState
	agentsErr error
	// keeps is the fake KeepsLock's answer to its nth call, counted from one; nil never keeps the lock.
	keeps      func(n int) (bool, error)
	keepsCalls int
	spawns     *int
	notices    []string
	// coveredThrough makes the fake pause record cover the slug until that many Sleep calls have run; zero never covers it.
	coveredThrough int
	// coverage, when set, is the fake pause record's reading after that many Sleep calls, instead of the other two fakes.
	coverage func(call int) pauserecord.Coverage
	// scratchDir is the producer's scratch directory.
	scratchDir string

	// verdict is the fake owner check's answer to its nth call, counted from one; nil reads as owned here.
	verdict    func(n int) (OwnerVerdict, error)
	ownerCalls int
	// parentHolds, restepped and their errors answer the Finalize carve-out seams.
	parentHolds    bool
	parentHoldsErr error
	restepped      bool
	restepErr      error
	// spawnErr is what the fake spawn returns.
	spawnErr error

	// newProducer builds the producer of one pass; producer runs passes until one ends with something other than a Yield.
	newProducer func() shedengine.ShedProducer
	producer    shedengine.ShedProducer
}

// newLockHarness builds a producer over a child at status, with the parent lock seams wired to the harness.
func newLockHarness(t *testing.T, status shedengine.Status) *lockHarness {
	t.Helper()
	h := &lockHarness{t: t, clock: &fakeClock{}, status: status}
	started := h.clock.Now()
	_, spawns, deps := newInnerRunDeps(t, nil, nil, []statusResult{{found: true}}, h.clock)
	h.spawns = spawns
	deps.NoticeProbe = lockCheckGap
	deps.Awake = func() time.Duration { return h.clock.Now().Sub(started) }
	deps.Spawn = func(context.Context) error {
		*h.spawns++
		return h.spawnErr
	}
	deps.OwnerCheck = func(context.Context) (OwnerVerdict, error) {
		h.ownerCalls++
		if h.verdict == nil {
			return OwnerVerdict{}, nil
		}
		return h.verdict(h.ownerCalls)
	}
	deps.ParentHoldsTaskWork = func() (bool, error) { return h.parentHolds, h.parentHoldsErr }
	deps.Restepped = func(shedengine.Status) (bool, error) { return h.restepped, h.restepErr }
	deps.ReadStatus = func(string, string) (shedengine.Status, bool, error) { return h.status, true, nil }
	deps.ReadDecision = func() (ChildDecision, bool, error) {
		if h.decision == nil {
			return ChildDecision{}, false, nil
		}
		return *h.decision, true, nil
	}
	deps.PairDir = func() (string, error) { return "/pair", nil }
	deps.Pause = func() (pauserecord.Coverage, error) {
		if h.coverage != nil {
			return h.coverage(h.clock.sleepCalls), nil
		}
		return pauserecord.Coverage{Covered: h.clock.sleepCalls < h.coveredThrough, Entry: pauserecord.Entry{Scope: pauserecord.ScopeHub}}, nil
	}
	deps.Notify = func(_ context.Context, line string) (bool, error) {
		h.notices = append(h.notices, line)
		return true, nil
	}
	deps.ParentLock = &ChildParentLock{
		Read: func() (parentlock.Record, bool, error) {
			if h.record == nil {
				return parentlock.Record{}, false, nil
			}
			return *h.record, true, nil
		},
		Release: func(record parentlock.Record) (bool, error) {
			if h.record == nil || h.record.Owner != record.Owner {
				return false, nil
			}
			h.released = append(h.released, record)
			h.record = nil
			return true, nil
		},
		Agents:    func() ([]parentlock.AgentState, error) { return h.agents, h.agentsErr },
		IdleBound: lockBound,
		KeepsLock: func() (bool, error) {
			h.keepsCalls++
			if h.keeps == nil {
				return false, nil
			}
			return h.keeps(h.keepsCalls)
		},
	}
	h.scratchDir = t.TempDir()
	h.newProducer = func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, lockCheckGap, h.scratchDir, testGrace)
	}
	h.producer = h.clock.passes(h.newProducer, lockCheckGap)
	return h
}

// runChecks runs passes, one check gap apart, up to the pass that ends at check n, the pause the fake clock raises.
func (h *lockHarness) runChecks(n int) {
	h.t.Helper()
	h.clock.pauseAtSleep = n
	shedfake.CallOK(h.t, h.producer)
}

// respawnHarness drives passes of a running child with no driver at work.
type respawnHarness struct {
	t          *testing.T
	clock      *fakeClock
	scratchDir string
	spawns     *int
	deps       InnerRunDeps
	// driverUp is what the fake driver liveness reads, and strand what the fake driver strand reads.
	driverUp bool
	strand   ChildDriverStrand
	notified []string
}

// newRespawnHarness builds a harness whose spawn rewrites the child's status file.
func newRespawnHarness(t *testing.T) *respawnHarness {
	t.Helper()
	h := &respawnHarness{t: t, clock: &fakeClock{}, scratchDir: t.TempDir(), driverUp: true, strand: ChildDriverNone}
	_, spawns, deps := newInnerRunDeps(t, nil, nil, []statusResult{{status: shedengine.Status{State: shedengine.StateRunning}, found: true}}, h.clock)
	h.spawns = spawns
	deps.NoticeProbe = time.Second
	deps.Spawn = func(context.Context) error {
		*spawns++
		h.clock.bumpStatus()
		return nil
	}
	deps.DriverAlive = func(context.Context) (bool, error) { return h.driverUp, nil }
	deps.DriverStrand = func(context.Context) (ChildDriverStrand, error) { return h.strand, nil }
	deps.Notify = func(_ context.Context, line string) (bool, error) {
		h.notified = append(h.notified, line)
		return true, nil
	}
	deps.PairDir = func() (string, error) { return "/wt/task", nil }
	h.deps = deps
	return h
}

// pass runs one pass as a new process.
func (h *respawnHarness) pass() {
	h.t.Helper()
	h.passOf(h.producer())
}

// producer builds the row over the harness's deps as they stand, as a new process does.
func (h *respawnHarness) producer() shedengine.ShedProducer {
	return NewInnerRun("innerrun", "myslug", h.deps, time.Second, h.scratchDir, testGrace)
}

// passOf runs one pass of producer; the spawn marker names a foreign pid, so the child reads as not spawned here.
func (h *respawnHarness) passOf(producer shedengine.ShedProducer) {
	h.t.Helper()
	if err := os.WriteFile(SpawnConfirmedFile(h.scratchDir, "innerrun"), []byte(strconv.Itoa(os.Getpid()+1)+"\n"), 0o644); err != nil {
		h.t.Fatal(err)
	}
	h.clock.advance(2 * time.Second)
	outcome, _, err := producer.Call(context.Background())
	if err != nil || outcome != shedengine.Yield {
		h.t.Fatalf("pass = %q, %v; want a Yield", outcome, err)
	}
}

// noticeHarness drives passes of the Run-Shed row.
// A test sets the status, driver liveness, stop report and orch strand between passes.
// Every pass is a new producer over the harness's one scratch directory;
// only the memory record carries state from one pass to the next.
type noticeHarness struct {
	t          *testing.T
	scratch    string
	statusPath string
	clock      *fakeClock
	status     shedengine.Status
	alive      bool
	// touched is the status file's modification time as the test last set it.
	touched time.Time

	notified     []string
	notifyTimes  []time.Time
	notifyErr    error
	notifyQueued bool
	strand       bool

	reportPath  string
	reportAt    time.Time
	reportFound bool
	decided     bool
	watched     bool

	// arbiter, arbiterFound and arbiterErr are what the fake ArbiterInFlight seam reports.
	arbiter      ChildArbiter
	arbiterFound bool
	arbiterErr   error

	// arbiterStop and arbiterStopErr are what the fake ArbiterStop seam reports; the zero reading is not eligible.
	arbiterStop    ChildArbiterStop
	arbiterStopErr error

	// driverLock is what the fake ChildDriverLockHeld seam reports;
	// tackler and tacklerFound are what the fake TacklerInFlight seam reports.
	driverLock   bool
	tackler      ChildArbiter
	tacklerFound bool

	probe time.Duration
	poll  time.Duration
}

// newNoticeHarness returns a harness over a running child with a live driver, a recorded orch strand
// and a status file written at the clock's time.
// Its notices are queued, and its poll interval is one second.
func newNoticeHarness(t *testing.T) *noticeHarness {
	t.Helper()
	dir := t.TempDir()
	h := &noticeHarness{
		t:            t,
		scratch:      filepath.Join(dir, "scratch"),
		statusPath:   filepath.Join(dir, "status.json"),
		clock:        &fakeClock{t: t},
		status:       shedengine.Status{State: shedengine.StateRunning},
		alive:        true,
		notifyQueued: true,
		strand:       true,
		poll:         time.Second,
	}
	h.touch(h.clock.Now())
	return h
}

// touch sets the status file's modification time, creating the file when absent.
func (h *noticeHarness) touch(at time.Time) {
	h.t.Helper()
	h.touched = at
	if err := os.WriteFile(h.statusPath, []byte("{}"), 0o644); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Chtimes(h.statusPath, at, at); err != nil {
		h.t.Fatal(err)
	}
}

// setStatus makes the child read as status, with its status file written now.
func (h *noticeHarness) setStatus(status shedengine.Status) {
	h.t.Helper()
	h.status = status
	h.touch(h.clock.Now())
}

// parked returns a child halted in state, with a history of two entries.
func parked(state shedengine.State) shedengine.Status {
	return shedengine.Status{State: state, Error: "stuck", CurrentProducer: "Publish", History: make([]shedengine.HistoryEntry, 2)}
}

// writeReport makes the driver's park marker read as holding a stop report written at the time at.
func (h *noticeHarness) writeReport(at time.Time) {
	h.reportPath, h.reportAt, h.reportFound = "/wt/task/_lym/stop-report.md", at, true
}

// producer returns a producer whose every Call is one pass;
// each pass runs on a producer built anew over the harness's scratch directory.
func (h *noticeHarness) producer() shedengine.ShedProducer {
	return freshPerCall(h.newProducer)
}

// newProducer builds a producer over the harness's scratch directory.
func (h *noticeHarness) newProducer() shedengine.ShedProducer {
	deps := InnerRunDeps{
		Spawn:         func(context.Context) error { return nil },
		ResolveStatus: func() (string, string, error) { return h.statusPath, "", nil },
		ReadStatus: func(string, string) (shedengine.Status, bool, error) {
			return h.status, true, nil
		},
		Now:            h.clock.Now,
		PauseRequested: h.clock.pauseRequested,
		Pause:          func() (pauserecord.Coverage, error) { return pauserecord.Coverage{}, nil },
		NoticeProbe:    h.probe,
		ReadDecision: func() (ChildDecision, bool, error) {
			return ChildDecision{Kind: DecisionApprove, At: "2026-01-01T10:00:00Z"}, h.decided, nil
		},
		DriverAlive: func(context.Context) (bool, error) { return h.alive, nil },
		Notify: func(_ context.Context, line string) (bool, error) {
			h.notifyTimes = append(h.notifyTimes, h.clock.Now())
			if h.notifyErr != nil {
				return false, h.notifyErr
			}
			if h.notifyQueued {
				h.notified = append(h.notified, line)
			}
			return h.notifyQueued, nil
		},
		OrchStrandRecorded: func() (bool, error) { return h.strand, nil },
		StopReport: func() (string, time.Time, bool, error) {
			return h.reportPath, h.reportAt, h.reportFound, nil
		},
		MarkWatched: func(context.Context) (bool, error) { return h.watched, nil },
		ArbiterInFlight: func(context.Context) (ChildArbiter, bool, error) {
			return h.arbiter, h.arbiterFound, h.arbiterErr
		},
		ArbiterStop: func(context.Context, shedengine.Status) (ChildArbiterStop, error) {
			return h.arbiterStop, h.arbiterStopErr
		},
		ChildDriverLockHeld: func() (bool, error) { return h.driverLock, nil },
		TacklerInFlight: func(context.Context) (ChildArbiter, bool, error) {
			return h.tackler, h.tacklerFound, nil
		},
		PairDir: func() (string, error) { return "/wt/task", nil },
	}
	return NewInnerRun("Run-Shed", "task", deps, h.poll, h.scratch, testGrace)
}

// drive runs passes of p, one poll interval apart, until one ends with a Stuck.
// It requires that Stuck whatever the notice step did.
// A change of state the child made before the first pass ends that pass at once.
// That change, back into the state the memory left, counts as no check, and the passes go on.
func (h *noticeHarness) drive(p shedengine.ShedProducer) {
	h.t.Helper()
	for first := true; ; first = false {
		outcome, ptr, err := p.Call(context.Background())
		switch {
		case err != nil:
			h.t.Fatalf("Call() error = %v", err)
		case outcome == shedengine.Yield:
			h.clock.Sleep(context.Background(), h.poll)
		case outcome == shedengine.Stuck && first && isStateChange(ptr.Path):
		case outcome == shedengine.Stuck:
			return
		default:
			h.t.Fatalf("Call() = %v %+v; want a Yield or a Stuck", outcome, ptr)
		}
	}
}

// isStateChange reports whether path names a change of the child's state.
func isStateChange(path string) bool {
	_, ok := ParseStateChange(path)
	return ok
}

// untilEnd runs passes of p, one poll interval apart, and returns the first that does not yield.
func (h *noticeHarness) untilEnd(p shedengine.ShedProducer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	for {
		outcome, ptr, err := p.Call(context.Background())
		if outcome != shedengine.Yield || err != nil {
			return outcome, ptr, err
		}
		h.clock.Sleep(context.Background(), h.poll)
	}
}

// run drives passes that end after checks checks unless something else ends them first.
func (h *noticeHarness) run(p shedengine.ShedProducer, checks int) {
	h.t.Helper()
	h.clock.pauseAtSleep = h.clock.sleepCalls + checks
	h.drive(p)
}

// call drives passes that end at the first check after the first pass.
func (h *noticeHarness) call(p shedengine.ShedProducer) { h.t.Helper(); h.run(p, 1) }

// leaveRunning drives passes over a running child that turns into status at the first check.
// The run ends on the state change, before the new state's notice has had a pass of its own.
func (h *noticeHarness) leaveRunning(p shedengine.ShedProducer, status shedengine.Status) {
	h.t.Helper()
	h.setStatus(shedengine.Status{State: shedengine.StateRunning})
	h.clock.pauseAtSleep = 0
	h.clock.onSleep = func(int) { h.setStatus(status) }
	defer func() { h.clock.onSleep = nil }()
	for {
		outcome, ptr, err := h.untilEnd(p)
		if err != nil || outcome != shedengine.Stuck {
			h.t.Fatalf("Call() = %v %+v, %v; want the return for the change out of running", outcome, ptr, err)
		}
		if strings.HasPrefix(ptr.Path, "child running → ") {
			return
		}
		// The change into running from the state the memory left ends the first pass; the child leaves running at the next.
	}
}

// secondCheck runs fn at the second check of the passes the test drives next.
// fn runs after the first check has had its chance to send, and the passes end after four checks.
// It returns a function reporting how many notices had gone when fn ran.
func (h *noticeHarness) secondCheck(fn func()) (sentBefore func() int) {
	h.t.Helper()
	base := h.clock.sleepCalls
	before := -1
	h.clock.onSleep = func(call int) {
		if call == base+2 {
			before = len(h.notified)
			fn()
		}
	}
	h.clock.pauseAtSleep = base + 4
	return func() int { return before }
}

// landFixture holds the fake seams of one Land row and what they recorded.
// The knobs are set before Call; an answer list repeats its last entry once exhausted.
type landFixture struct {
	scratchDir string

	parent, prime       string
	parentErr, primeErr error
	// childLandedNothing makes the child read as having finished no Finalize.
	childLandedNothing bool
	childLandedErr     error
	dirty              [][]string
	dirtyErr           error
	pullErr            error
	// pullErrs answers the pulls in order when set, in place of pullErr.
	pullErrs     []error
	pulls        int
	recordsStop  string
	landing      LandingSettings
	landingErr   error
	deployResult DeployResult
	deployErr    error
	// deployResults answers the deploys in order when set, in place of deployResult.
	deployResults []DeployResult
	// onOrigin answers the reads of whether origin holds the landed tip, in order; empty reads held.
	onOrigin         []bool
	onOriginErr      error
	pushErr          error
	pruneErr         error
	pauseAfterSleeps int
	pauseErr         error
	landLockBusy     int
	landLockErr      error
	primeLockBusy    int
	historyLen       int
	onSleep          func()
	// orchUnrecorded makes the orch read as having no strand recorded to receive a notice.
	orchUnrecorded bool

	calls           []string
	notices         []string
	slept           []time.Duration
	now             time.Time
	primeHeld       bool
	deployWithPrime bool
	// pulledWithoutPrime is set by a pull run with the prime lock free.
	pulledWithoutPrime bool
	dirtyReads         int
	originReads        int
	deployedCommands   []string
}

// newLandFixture returns a fixture whose parent and prime branches are main, with a deploy command set for main.
func newLandFixture(t *testing.T) *landFixture {
	t.Helper()
	return &landFixture{
		scratchDir: t.TempDir(),
		parent:     "main",
		prime:      "main",
		landing:    LandingSettings{Deploy: "deploy.sh", DeployBranches: []string{"main"}},
		now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// sleep records d in slept, moves now forward by d without blocking and runs onSleep when set.
func (f *landFixture) sleep(ctx context.Context, d time.Duration) {
	f.slept = append(f.slept, d)
	f.now = f.now.Add(d)
	if f.onSleep != nil {
		f.onSleep()
	}
}

// deps returns Land seams that answer from the fixture's fields and record into them.
func (f *landFixture) deps() LandDeps {
	return LandDeps{
		ChildLanded:  func() (bool, error) { return !f.childLandedNothing, f.childLandedErr },
		ParentBranch: func() (string, error) { return f.parent, f.parentErr },
		PrimeBranch:  func() (string, error) { return f.prime, f.primeErr },
		PrimeDirty: func() ([]string, error) {
			f.calls = append(f.calls, "dirty")
			i := min(f.dirtyReads, len(f.dirty)-1)
			f.dirtyReads++
			if i < 0 {
				return nil, f.dirtyErr
			}
			return f.dirty[i], f.dirtyErr
		},
		Pull: func(context.Context) (string, error) {
			f.calls = append(f.calls, "pull")
			f.pulledWithoutPrime = f.pulledWithoutPrime || !f.primeHeld
			f.pulls++
			if len(f.pullErrs) > 0 {
				return f.recordsStop, f.pullErrs[min(f.pulls, len(f.pullErrs))-1]
			}
			return f.recordsStop, f.pullErr
		},
		Landing: func() (LandingSettings, error) { return f.landing, f.landingErr },
		RunDeploy: func(_ context.Context, command, logPath string, timeout time.Duration) (DeployResult, error) {
			f.calls = append(f.calls, "deploy")
			f.deployedCommands = append(f.deployedCommands, command)
			f.deployWithPrime = f.deployWithPrime || f.primeHeld
			if !strings.HasPrefix(logPath, f.scratchDir) || timeout != DeployTimeout {
				return DeployResult{}, errors.New("deploy told the wrong log path or timeout")
			}
			if len(f.deployResults) > 0 {
				return f.deployResults[min(len(f.deployedCommands), len(f.deployResults))-1], f.deployErr
			}
			return f.deployResult, f.deployErr
		},
		LandedOnOrigin: func(parent string) (bool, error) {
			if parent != f.parent {
				return false, errors.New("origin read told the wrong branch")
			}
			i := min(f.originReads, len(f.onOrigin)-1)
			f.originReads++
			if i < 0 {
				return true, f.onOriginErr
			}
			return f.onOrigin[i], f.onOriginErr
		},
		PushLanded: func() error {
			f.calls = append(f.calls, "push")
			return f.pushErr
		},
		PruneBoard: func() error {
			f.calls = append(f.calls, "prune")
			return f.pruneErr
		},
		LandLock: PrimeLock{
			Path: "/lock/land",
			Acquire: func() (func() error, bool, error) {
				if f.landLockErr != nil {
					return nil, false, f.landLockErr
				}
				if f.landLockBusy != 0 {
					f.landLockBusy--
					return nil, false, nil
				}
				return func() error { return nil }, true, nil
			},
		},
		PauseRequested: func() (bool, error) {
			return f.pauseAfterSleeps > 0 && len(f.slept) >= f.pauseAfterSleeps, f.pauseErr
		},
		Sleep: f.sleep,
		Now:   func() time.Time { return f.now },
		Notices: RowNoticeDeps{
			Notify: func(_ context.Context, line string) (bool, error) {
				f.notices = append(f.notices, line)
				return true, nil
			},
			BattenHistoryLen:   func() (int, error) { return f.historyLen, nil },
			OrchStrandRecorded: func() (bool, error) { return !f.orchUnrecorded, nil },
			Sleep:              func(context.Context, time.Duration) {},
		},
	}
}

// producer returns the Land row over the fixture's seams and a fake prime lock.
func (f *landFixture) producer() shedengine.ShedProducer {
	primeLock := PrimeLock{
		Path: "/lock/prime",
		Acquire: func() (func() error, bool, error) {
			if f.primeLockBusy != 0 {
				if f.primeLockBusy > 0 {
					f.primeLockBusy--
				}
				return nil, false, nil
			}
			f.primeHeld = true
			return func() error {
				f.primeHeld = false
				return nil
			}, true, nil
		},
		Sleep: func(context.Context, time.Duration) {},
	}
	return NewLand("Land", "myslug", f.deps(), primeLock, f.scratchDir)
}

// frictionFixture is a task worktree's live friction directory and the run's subdirectory of the hub friction directory.
type frictionFixture struct {
	live, hubRun string
	// enabled answers whether the run's reflection is on.
	enabled bool
	// copyErr, when set, is what the copy answers in place of copying.
	copyErr error
	// lockBusy is the number of contended attempts on the hub friction lock before it is acquired; -1 never frees.
	lockBusy int
}

// newFrictionFixture returns a fixture whose live directory holds two notes and the reflection report.
// Beside the live directory stands an archive sibling holding a note an older reflection covered.
func newFrictionFixture(t *testing.T) *frictionFixture {
	t.Helper()
	durable := t.TempDir()
	f := &frictionFixture{
		live:    filepath.Join(durable, "friction"),
		hubRun:  filepath.Join(t.TempDir(), "friction", "runs", "myslug"),
		enabled: true,
	}
	writeNote(t, filepath.Join(f.live, "a.md"))
	writeNote(t, filepath.Join(f.live, "b.md"))
	writeNote(t, filepath.Join(f.live, friction.ReportFileName))
	writeNote(t, filepath.Join(durable, "friction-20260101-000000", "old.md"))
	return f
}

// writeNote writes a note at path, creating its directory.
func writeNote(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("note "+filepath.Base(path)), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// producer returns the Land row of land over the fixture's hand-off seams, recording the copy as "copy" in land.calls.
func (f *frictionFixture) producer(land *landFixture) shedengine.ShedProducer {
	deps := land.deps()
	deps.FrictionHandOff = FrictionHandOff{
		Enabled: func() (bool, error) { return f.enabled, nil },
		Copy: func(skip []string, handed func(string)) error {
			land.calls = append(land.calls, "copy")
			if f.copyErr != nil {
				return f.copyErr
			}
			return friction.CopyNotes(f.live, f.hubRun, skip, handed)
		},
		Lock: PrimeLock{
			Path: "/lock/friction",
			Acquire: func() (func() error, bool, error) {
				if f.lockBusy != 0 {
					if f.lockBusy > 0 {
						f.lockBusy--
					}
					return nil, false, nil
				}
				return func() error { return nil }, true, nil
			},
		},
	}
	primeLock := PrimeLock{Path: "/lock/prime", Acquire: func() (func() error, bool, error) { return func() error { return nil }, true, nil }}
	return NewLand("Land", "myslug", deps, primeLock, land.scratchDir)
}

// fakePrimeLock builds a PrimeLock whose Acquire reports the told disposition.
// Its release closure records whether it was invoked.
func fakePrimeLock(path string, ok bool, acquireErr error, releaseErr error, released *bool) PrimeLock {
	return PrimeLock{
		Path: path,
		Acquire: func() (func() error, bool, error) {
			if acquireErr != nil {
				return nil, false, acquireErr
			}
			if !ok {
				return nil, false, nil
			}
			return func() error {
				*released = true
				return releaseErr
			}, true, nil
		},
		Sleep: func(context.Context, time.Duration) {},
	}
}

// holdingCreate returns a create closure that takes the prime lock through its hold and then runs work.
func holdingCreate(work func() error) func(context.Context, HoldPrimeLock) error {
	return func(_ context.Context, hold HoldPrimeLock) error {
		if _, err := hold(); err != nil {
			return err
		}
		return work()
	}
}

// readStuckFile returns the content of producer's stuck-reason file in scratchDir.
// It marks the test failed unless ptr.Reason is non-empty and, with a newline added, equals that content.
func readStuckFile(t *testing.T, scratchDir, producer string, ptr shedengine.OutputPointer) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(scratchDir, producer+stuckFileSuffix))
	if err != nil {
		t.Fatalf("read stuck file: %v", err)
	}
	if ptr.Reason == "" || ptr.Reason+"\n" != string(data) {
		t.Errorf("returned Reason = %q; want the reason file's line %q", ptr.Reason, strings.TrimSuffix(string(data), "\n"))
	}
	return string(data)
}

// teardownCallRecorder records the order the teardown's seams were called in.
// Its Push returns pushErr, and its Level reads false levelFalseReads times, then true, unless levelErr fails it.
type teardownCallRecorder struct {
	calls           []string
	pushErr         error
	levelErr        error
	levelFalseReads int
}

// deps returns teardown seams that record each call in calls.
// Shutdown returns abandonedSession with shutdownErr, and Remove returns removeErr.
func (r *teardownCallRecorder) deps(shutdownErr error, abandonedSession string, removeErr error) TeardownDeps {
	return TeardownDeps{
		Shutdown: func(ctx context.Context) (string, error) {
			r.calls = append(r.calls, "shutdown")
			return abandonedSession, shutdownErr
		},
		Push: func(ctx context.Context) error {
			r.calls = append(r.calls, "push")
			return r.pushErr
		},
		Level: func() (bool, error) {
			r.calls = append(r.calls, "level")
			if r.levelErr != nil {
				return false, r.levelErr
			}
			if r.levelFalseReads > 0 {
				r.levelFalseReads--
				return false, nil
			}
			return true, nil
		},
		Remove: func(ctx context.Context) error {
			r.calls = append(r.calls, "remove")
			return removeErr
		},
	}
}

// recordingPrimeLock builds a free PrimeLock that notes each take as "lock" and each release as "release" in rec's calls.
func recordingPrimeLock(rec *teardownCallRecorder) PrimeLock {
	return PrimeLock{
		Path: "/lock/path",
		Acquire: func() (func() error, bool, error) {
			rec.calls = append(rec.calls, "lock")
			return func() error {
				rec.calls = append(rec.calls, "release")
				return nil
			}, true, nil
		},
		Sleep: func(context.Context, time.Duration) {},
	}
}

// seedChildCalls records what each closure of a SeedChildDeps received.
// It keeps the two-source split (recipe from the Board, driver from ChildDriver);
// never record the two as a single combined value, which would hide the split.
type seedChildCalls struct {
	driverRecipe string
	writeRecipe  string
	writeDriver  string
	// events records the run-settings closures and WriteSeed in call order.
	events []string
}

// withNoRunSettings fills the run-settings closures of deps with no-ops that report no settings.
func withNoRunSettings(deps SeedChildDeps) SeedChildDeps {
	deps.ReadRunSettings = func(context.Context) (RunSettings, error) { return RunSettings{}, nil }
	deps.PrepareRunSettings = func(RunSettings) (map[string][]byte, error) { return nil, nil }
	deps.LayLocalOverride = func(context.Context, string, []byte, [][]byte) ([]byte, []byte, bool, error) {
		return nil, nil, false, nil
	}
	deps.WriteLocalOverride = func(context.Context, string, []byte) error { return nil }
	deps.RemoveLocalOverrides = func(context.Context, []string) ([]string, error) { return nil, nil }
	return deps
}

// newSeedChildDeps returns seed-child seams that answer with the given values and report no run settings,
// along with the record of what they received.
func newSeedChildDeps(boardType string, boardErr error, driver string, driverErr error, writeErr error, commitErr error, pushErr error) (*seedChildCalls, SeedChildDeps) {
	calls := &seedChildCalls{}
	deps := SeedChildDeps{
		ReadBoardType: func(ctx context.Context) (string, error) {
			return boardType, boardErr
		},
		ChildDriver: func(recipe string) (string, error) {
			calls.driverRecipe = recipe
			calls.events = append(calls.events, "driver")
			return driver, driverErr
		},
		WriteSeed: func(ctx context.Context, recipe, drv string) error {
			calls.writeRecipe = recipe
			calls.writeDriver = drv
			calls.events = append(calls.events, "seed")
			return writeErr
		},
		CommitSeed: func(ctx context.Context) error { return commitErr },
		PushSeed:   func(ctx context.Context) error { return pushErr },
	}
	return calls, withNoRunSettings(deps)
}

// fakeLay returns a LayLocalOverride over layer.
// It takes each earlier addition out of the file's bytes and joins the document with the rest.
func fakeLay(layer map[string][]byte) func(context.Context, string, []byte, [][]byte) ([]byte, []byte, bool, error) {
	return func(_ context.Context, module string, document []byte, added [][]byte) ([]byte, []byte, bool, error) {
		own, found := layer[module]
		for _, earlier := range added {
			own = bytes.Replace(own, earlier, nil, 1)
		}
		return slices.Concat(document, own), document, found, nil
	}
}
