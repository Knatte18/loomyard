// rig_test.go holds the shared test support of the package: the harnesses, their fakes,
// and the rig that wires them into one pass harness.

package dobbyengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// rig is one pass harness and the fake of each seam family wired into it.
// A nil fake field means its family is not wired.
type rig struct {
	*passHarness

	notices   *noticeFake
	reminders *reminderFake

	archiveTags *archiveTagExpiryHarness
	boltSquash  *boltSquashHarness
	cacheTrim   *cacheTrimHarness
	teardown    *teardownFake
	// doneCleared holds the slugs the done-run clear was called for, in order.
	doneCleared *[]string

	intake *intakeHarness
	triage *triageAgentFake
}

// rigOption wires one family of seams into a rig.
type rigOption func(*rig)

// newRig returns a pass harness over runs with the seams of each option wired.
func newRig(t *testing.T, runs []RunView, opts ...rigOption) *rig {
	t.Helper()
	r := &rig{passHarness: newPassHarness(t, runs...)}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// withNotices wires the run notice seams, unless they are wired already.
func withNotices() rigOption {
	return func(r *rig) {
		r.t.Helper()
		if r.notices == nil {
			r.notices = wireNotices(r.t, r.passHarness)
		}
	}
}

// withReminders wires the wait reminder seams, and the run notice seams they read the child through.
func withReminders() rigOption {
	return func(r *rig) {
		r.t.Helper()
		withNotices()(r)
		r.reminders = wireReminders(r.passHarness, r.notices)
	}
}

// withDailyJobs wires the archive tag expiry, Bolt squash, cache trim, leftover teardown and done-run clear seams.
func withDailyJobs() rigOption {
	return func(r *rig) {
		tags := &archiveTagExpiryHarness{t: r.t, d: r.d, enabled: true, report: ArchiveTagExpiryReport{Listed: true}}
		squash := &boltSquashHarness{t: r.t, d: r.d, enabled: true, report: BoltSquashReport{Outcome: BoltSquashSquashed}}
		trim := &cacheTrimHarness{t: r.t, d: r.d, result: "removed 3 entries"}
		teardown := &teardownFake{}
		cleared := &[]string{}
		r.archiveTags, r.boltSquash, r.cacheTrim, r.teardown, r.doneCleared = tags, squash, trim, teardown, cleared

		r.d.deps.Owner = func() (string, bool, error) { return "", tags.elsewhere || squash.elsewhere, nil }
		covers := r.d.deps.PauseCovers
		r.d.deps.PauseCovers = func(slug string) (bool, error) {
			if tags.paused || squash.paused {
				return true, nil
			}
			return covers(slug)
		}
		r.d.deps.ArchiveTagExpiry = tags.seams()
		r.d.deps.BoltSquash = squash.seams()
		r.d.deps.Landings = trim.landings
		r.d.deps.MachineLandings = trim.machineLandings
		r.d.deps.TrimBuildCache = trim.trim
		r.d.deps.TearDownLeftovers = teardown.tearDown
		r.d.deps.ClearDoneRun = func(slug string) (bool, error) {
			*cleared = append(*cleared, slug)
			return true, nil
		}
	}
}

// withIntake wires the intake and triage agent seams, with the dobby at level.
func withIntake(level AutonomyLevel) rigOption {
	return func(r *rig) {
		r.t.Helper()
		h := newIntakeHarness(r.t, 60)
		h.level = level
		from := h.d
		h.d = r.d

		r.d.geom.IntakeRecord = from.geom.IntakeRecord
		r.d.geom.TriageRecord = filepath.Join(r.t.TempDir(), "triage.json")
		r.d.deps.StencilsDir = from.deps.StencilsDir
		r.d.deps.NearestOrch = from.deps.NearestOrch
		r.d.deps.Intake = from.deps.Intake
		r.d.deps.Triage = from.deps.Triage
		load := r.d.deps.LoadConfig
		r.d.deps.LoadConfig = func() (Config, error) {
			cfg, err := load()
			cfg.IntakeIntervalMin, cfg.TriageWaitH = h.cfg.IntakeIntervalMin, h.cfg.TriageWaitH
			return cfg, err
		}

		f := &triageAgentFake{shuttle: &triageAgentShuttleFake{tidyShuttleFake: &tidyShuttleFake{}}}
		tasks, record := r.d.deps.Tasks, r.d.deps.RecordEvents
		f.wire(h)
		r.d.deps.Tasks = tasks
		if record != nil {
			drafted := r.d.deps.RecordEvents
			r.d.deps.RecordEvents = func(drafts ...hubevents.Draft) error {
				return errors.Join(record(drafts...), drafted(drafts...))
			}
		}
		hand := r.d.deps.Module.Hand
		r.d.deps.Module.Hand = func(ctx context.Context, line autonomyengine.Line) autonomyengine.Outcome {
			h.now = r.clock.now()
			return hand(ctx, line)
		}
		r.d.deps.Module.Tick = from.deps.Module.Tick
		r.intake, r.triage = h, f
	}
}

// actVerdict is the act rule's answer for a run that may be driven.
var actVerdict = runfsm.Verdict{Answer: runfsm.AnswerAct}

// waitVerdict returns the act rule's wait for reason.
func waitVerdict(reason runfsm.Reason) runfsm.Verdict {
	return runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: reason}
}

// runningRun returns the view of a running run named slug that may be driven.
func runningRun(slug string) RunView {
	return RunView{Slug: slug, State: runStateRunning, Run: runfsm.Running, Verdict: actVerdict, Producer: producerRunShed}
}

// passFake is the runs listing, the pass spawner and the notice seam of one scheduling test.
type passFake struct {
	runs    []RunView
	spawned []spawnedPass
	exits   []PassExit
	// open holds the exit channel of a pass held in flight, by slug, when hold is set.
	open    map[string]chan PassExit
	hold    bool
	notices []string

	// releases counts the parent lock releases.
	releases int
	// owner is what the local Bolt reads as the run's owner.
	owner string
	// subject is what the local Bolt reads as the run's adopt subject,
	// and subjectErr fails that read.
	subject    string
	subjectErr error

	// tasks is the local board, maxRuns the beam.yaml cap, statuses the slugs with a status file, covers the paused slugs.
	tasks    []TaskView
	maxRuns  int
	statuses map[string]bool
	covers   map[string]bool
	// failSpawn holds the slugs whose pass spawn fails.
	failSpawn map[string]bool

	// settleErr is the front settle seam's error;
	// settles counts calls,
	// and spawnedAtSettle holds the spawn count at each.
	settleErr       error
	settles         int
	spawnedAtSettle []int

	// taskHeadroom is beam.task_headroom, and limit and limitFound what the task-limit seam reads.
	taskHeadroom int
	limit        proc.TaskLimit
	limitFound   bool
}

// listed returns the runs as the listing reads them: a covered run's verdict waits on the pause, as the act rule has it.
func (f *passFake) listed() []RunView {
	runs := append([]RunView(nil), f.runs...)
	for i := range runs {
		if runs[i].Covered {
			runs[i].Verdict = waitVerdict(runfsm.ReasonPauseCovers)
		}
	}
	return runs
}

// spawnedPass is one pass spawn: the run's slug and the flags it was spawned with.
type spawnedPass struct {
	slug         string
	continuePass bool
	noReopen     bool
}

// spawn records a pass for slug and returns its exit channel.
// With hold set the pass stays in flight, its channel kept in open.
// Otherwise it has exited with the next of exits, or with a zero exit when none is left.
func (f *passFake) spawn(slug string, continuePass, noReopen bool) (<-chan PassExit, error) {
	f.spawned = append(f.spawned, spawnedPass{slug, continuePass, noReopen})
	if f.failSpawn[slug] {
		return nil, errors.New("spawn failed")
	}
	exit := make(chan PassExit, 1)
	if f.hold {
		f.open[slug] = exit
		return exit, nil
	}
	next := PassExit{}
	if len(f.exits) > 0 {
		next, f.exits = f.exits[0], f.exits[1:]
	}
	exit <- next
	return exit, nil
}

// spawnsOf returns the passes spawned for slug.
func (f *passFake) spawnsOf(slug string) []spawnedPass {
	var out []spawnedPass
	for _, s := range f.spawned {
		if s.slug == slug {
			out = append(out, s)
		}
	}
	return out
}

// passHarness drives a daemon's ticks over a passFake.
type passHarness struct {
	t     *testing.T
	d     *daemon
	clock *loopClock
	fake  *passFake
}

// newPassHarness returns a pass harness over runs for the prime's dobby, already started, with a run cap of 3.
func newPassHarness(t *testing.T, runs ...RunView) *passHarness {
	t.Helper()
	fake := &passFake{runs: runs, open: map[string]chan PassExit{}, maxRuns: 3, statuses: map[string]bool{}, covers: map[string]bool{}}
	clock := newLoopClock()
	h := &passHarness{t: t, clock: clock, fake: fake}
	h.d = &daemon{
		geom: Geometry{StatePath: filepath.Join(t.TempDir(), StateFileName), WorktreeName: "prime"},
		deps: Deps{
			Now: clock.now, Awake: clock.awake, Sleep: clock.sleep,
			Runs:      func() ([]RunView, error) { return fake.listed(), nil },
			SpawnPass: fake.spawn,
			Notice: func(_ context.Context, line string) error {
				fake.notices = append(fake.notices, line)
				return nil
			},
			SettleFronts: func() error {
				fake.settles++
				fake.spawnedAtSettle = append(fake.spawnedAtSettle, len(fake.spawned))
				return fake.settleErr
			},
			Tasks:             func() ([]TaskView, error) { return append([]TaskView(nil), fake.tasks...), nil },
			LoadConfig:        func() (Config, error) { return Config{MaxRuns: fake.maxRuns, TaskHeadroom: fake.taskHeadroom}, nil },
			TaskLimit:         func() (proc.TaskLimit, bool) { return fake.limit, fake.limitFound },
			StatusExists:      func(slug string) (bool, error) { return fake.statuses[slug], nil },
			PauseCovers:       func(slug string) (bool, error) { return fake.covers[slug], nil },
			ReleaseParentLock: func(context.Context, string) error { fake.releases++; return nil },
			SlugOwner:         func(string) (string, error) { return fake.owner, nil },
			AdoptSubject:      func(string) (string, error) { return fake.subject, fake.subjectErr },
		},
		probe:   10 * time.Second,
		flights: map[string]flight{}, childSeen: map[string]time.Time{}, wasCovered: map[string]bool{}, liftPending: map[string]bool{},
		handedOver: map[string]bool{}, pausedSettled: map[string]bool{},
	}
	// A record with a pid is a dobby already started, so a tick finds no start to owe passes for.
	if err := UpdateState(h.d.geom.StatePath, func(s *State) error { s.PID = 1; return nil }); err != nil {
		t.Fatalf("UpdateState() = %v; want nil", err)
	}
	return h
}

// tick advances the clock one probe interval and runs one tick, a probe tick when probe is set.
func (h *passHarness) tick(probe bool) {
	h.t.Helper()
	h.clock.sleep(context.Background(), 10*time.Second)
	h.d.probeDue = probe
	if err := h.d.tick(context.Background(), h.clock.now()); err != nil {
		h.t.Fatalf("tick() = %v; want nil", err)
	}
}

// failingTick advances the clock one probe interval and runs one tick that must fail, a probe tick when probe is set.
func (h *passHarness) failingTick(probe bool) {
	h.t.Helper()
	h.clock.sleep(context.Background(), 10*time.Second)
	h.d.probeDue = probe
	if err := h.d.tick(context.Background(), h.clock.now()); err == nil {
		h.t.Fatalf("tick() = nil; want the listing's error")
	}
}

// state returns the recorded state of the run task.
func (h *passHarness) state() RunState {
	h.t.Helper()
	return h.stateOf("task")
}

// stateOf returns the recorded state of the run slug.
func (h *passHarness) stateOf(slug string) RunState {
	h.t.Helper()
	return h.stateRecord().Runs[slug]
}

// stateRecord returns the harness's state record.
func (h *passHarness) stateRecord() State {
	h.t.Helper()
	record, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return record
}

// recordLog makes the harness's daemon record each log line it writes without its timestamp, and returns the recording.
func (h *passHarness) recordLog() *[]string {
	var lines []string
	h.d.geom.LogPath = "/beam/dobby.log"
	h.d.deps.Log = func(path, line string, rotate bool) {
		if path != "/beam/dobby.log" || !rotate {
			h.t.Errorf("Log(%q, _, %v); want the log path with rotate set", path, rotate)
		}
		_, text, _ := strings.Cut(line, " ")
		lines = append(lines, text)
	}
	return &lines
}

// recordOwnLog makes the harness's daemon record its own log lines without their timestamps, and returns the recording.
// It takes either rotate value, since the daemon rotates its own lines only while it holds its lock.
func (h *passHarness) recordOwnLog() *[]string {
	var lines []string
	h.d.deps.Log = func(_, line string, _ bool) {
		_, text, _ := strings.Cut(line, " ")
		lines = append(lines, text)
	}
	return &lines
}

// tickAfter advances the harness's clock by gap and runs one tick that is no probe tick.
func (h *passHarness) tickAfter(gap time.Duration) {
	h.t.Helper()
	h.clock.sleep(context.Background(), gap)
	h.d.probeDue = false
	if err := h.d.tick(context.Background(), h.clock.now()); err != nil {
		h.t.Fatalf("tick() = %v; want nil", err)
	}
}

// tickAt runs one probe tick at the wall time since past start.
func (h *passHarness) tickAt(start time.Time, since time.Duration) {
	h.t.Helper()
	// tick itself advances the clock by one probe interval.
	h.advance(start.Add(since).Sub(h.clock.now()) - 10*time.Second)
	h.tick(true)
}

// advance moves the harness's wall clock forward by d with the machine awake.
func (h *passHarness) advance(d time.Duration) {
	h.clock.sleep(context.Background(), d)
}

// restartDobby replaces the harness's dobby with a fresh one over the same state record and seams.
// The fresh dobby keeps the probe interval, as a re-exec does.
func (h *passHarness) restartDobby() {
	h.d = &daemon{geom: h.d.geom, deps: h.d.deps, probe: h.d.probe, flights: map[string]flight{}, childSeen: map[string]time.Time{}, wasCovered: map[string]bool{}, liftPending: map[string]bool{}}
}

// runNotices returns the run notices the harness's dobby posted.
func (h *passHarness) runNotices() []string {
	var out []string
	for _, line := range h.fake.notices {
		if strings.HasPrefix(line, runNoticePrefix) {
			out = append(out, line)
		}
	}
	return out
}

// minutes runs n ticks one minute apart, each one wait check.
func (h *passHarness) minutes(n int) {
	h.t.Helper()
	for range n {
		h.advance(50 * time.Second)
		h.tick(false)
	}
}

// probeAfter moves the clock by d and runs one probe tick, which moves it ten seconds more.
func (h *passHarness) probeAfter(d time.Duration) {
	h.t.Helper()
	h.advance(d)
	h.tick(true)
}

// listAs makes the harness's one run list in batten state state.
func (h *passHarness) listAs(state string) {
	run := runningRun("task")
	run.State = state
	h.fake.runs = []RunView{run}
}

// loopClock is a fake wall clock and awake clock.
// Sleep advances both;
// suspend advances only the wall clock, as a machine sleep does.
type loopClock struct {
	mu        sync.Mutex
	wall      time.Time
	suspended time.Duration
	waits     []time.Duration
}

// newLoopClock returns a loop clock standing at 2026-10-25 12:00 UTC.
func newLoopClock() *loopClock {
	return &loopClock{wall: time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)}
}

// now returns the wall time.
func (c *loopClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.wall
}

// awake returns how long the machine has been awake since the clock's start.
func (c *loopClock) awake() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.wall.Sub(time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)) - c.suspended
}

// sleep advances the wall and awake clocks by d without waiting, and records d.
func (c *loopClock) sleep(_ context.Context, d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wall = c.wall.Add(d)
	c.waits = append(c.waits, d)
}

// suspend advances only the wall clock by d.
func (c *loopClock) suspend(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wall = c.wall.Add(d)
	c.suspended += d
}

// loopLogCall is one call of the Log seam.
type loopLogCall struct {
	path, line string
	rotate     bool
}

// loopStartTicks is the start ticks the harness tells the dobby.
const loopStartTicks = "4242"

// loopTick is what the dobby owed at one tick: every run a full pass, and a probe.
type loopTick struct {
	owesAll, probeDue bool
}

// loopHarness runs the loop and stops it on the tick named by stopAt.
type loopHarness struct {
	clock *loopClock
	geom  Geometry
	deps  Deps
	// d is the dobby of the running loop, and ticks what it owed at each tick.
	d      *daemon
	ticks  []loopTick
	cancel context.CancelFunc
	stopAt int
	// perTick runs inside the tick seam with the 1-based tick count,
	// and its error is the tick's.
	perTick func(n int) error

	mu      sync.Mutex
	logs    []loopLogCall
	notices []string
	locked  int
	// checkBinary is the CheckBinary fake;
	// nil does nothing.
	checkBinary func(beforeExec func(), failed func(error))
}

// logged returns the Log calls so far.
func (h *loopHarness) logged() []loopLogCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.logs)
}

// noticed returns the notices posted so far.
func (h *loopHarness) noticed() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.notices)
}

// loggedLine returns the first logged call whose line ends with suffix.
func (h *loopHarness) loggedLine(suffix string) (loopLogCall, bool) {
	for _, call := range h.logged() {
		if strings.HasSuffix(call.line, suffix) {
			return call, true
		}
	}
	return loopLogCall{}, false
}

// countLogged counts the logged lines whose text, after the timestamp, starts with prefix.
func (h *loopHarness) countLogged(prefix string) int {
	count := 0
	for _, call := range h.logged() {
		if _, text, _ := strings.Cut(call.line, " "); strings.HasPrefix(text, prefix) {
			count++
		}
	}
	return count
}

// loggedContaining reports whether any logged line contains text.
func (h *loopHarness) loggedContaining(text string) bool {
	return slices.ContainsFunc(h.logged(), func(call loopLogCall) bool { return strings.Contains(call.line, text) })
}

// newLoopHarness returns a loop harness for the prime over no runs, whose loop is stopped on tick stopAt.
// Its seams record the log calls and notices.
func newLoopHarness(t *testing.T, stopAt int) *loopHarness {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "beam")
	h := &loopHarness{
		clock: newLoopClock(),
		geom: Geometry{
			WorktreeName: "prime", LockPath: filepath.Join(dir, LockFileName), StatePath: filepath.Join(dir, StateFileName),
			LogPath: filepath.Join(dir, "dobby.log"),
		},
		stopAt: stopAt,
	}
	h.deps = Deps{
		Now:        h.clock.now,
		Awake:      h.clock.awake,
		Sleep:      h.clock.sleep,
		Owner:      func() (string, bool, error) { return "", false, nil },
		StartTicks: func() string { return loopStartTicks },
		CheckBinary: func(beforeExec func(), failed func(error)) {
			if h.checkBinary != nil {
				h.checkBinary(beforeExec, failed)
			}
		},
		Log: func(path, line string, rotate bool) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.logs = append(h.logs, loopLogCall{path, line, rotate})
		},
		Notice: func(_ context.Context, line string) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.notices = append(h.notices, line)
			return nil
		},
		Locked: func() error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.locked++
			return nil
		},
		ProbeInterval: 10 * time.Second,
		Runs:          func() ([]RunView, error) { return nil, nil },
		LoadConfig:    func() (Config, error) { return Config{}, nil },
		Tasks:         func() ([]TaskView, error) { return nil, nil },
		Tick: func(context.Context, TickInput) (bool, error) {
			h.ticks = append(h.ticks, loopTick{owesAll: h.d.owesAll, probeDue: h.d.probeDue})
			var err error
			if h.perTick != nil {
				err = h.perTick(len(h.ticks))
			}
			if len(h.ticks) >= h.stopAt {
				h.cancel()
			}
			return false, err
		},
	}
	return h
}

// run runs the loop until it stops, for at most one minute, and returns its error.
func (h *loopHarness) run(t *testing.T) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ctx, h.cancel = context.WithCancel(ctx)
	h.d = newDaemon(h.geom, h.deps)
	return h.d.serve(ctx)
}

// holdLoopLock takes the harness's dobby lock until the test ends.
func holdLoopLock(t *testing.T, h *loopHarness) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(h.geom.LockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll() = %v; want nil", err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(h.geom.LockPath)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock() = %v, %v; want it acquired", acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// writeLoopRecord writes a state record holding pid and startTicks at the harness's state path.
func writeLoopRecord(t *testing.T, h *loopHarness, pid int, startTicks string) {
	t.Helper()
	if err := UpdateState(h.geom.StatePath, func(s *State) error { s.PID, s.StartTicks = pid, startTicks; return nil }); err != nil {
		t.Fatalf("UpdateState() = %v; want nil", err)
	}
}

// fakeCatchUpDeps returns catch-up seams over no runs whose Bolt pull is pull.
// Its other seams succeed and do nothing.
func fakeCatchUpDeps(pull func() error) CatchUpDeps {
	return CatchUpDeps{
		PullBolt:          pull,
		Register:          func() error { return nil },
		Runs:              func() ([]string, error) { return nil, nil },
		FetchRun:          func(string) error { return nil },
		ReadRun:           func(string) (CatchUpRun, error) { return CatchUpRun{}, nil },
		PushOwed:          func(string) error { return nil },
		HandOver:          func(string, string) error { return nil },
		ApplyPauseIntents: func([]string) error { return nil },
	}
}

// handOverRun returns a running run whose verdict hands it over to another machine, its pair present or not.
func handOverRun(slug string, pairPresent bool) RunView {
	run := runningRun(slug)
	run.Verdict = runfsm.Verdict{Answer: runfsm.AnswerHandOver, Reason: runfsm.ReasonOwnedElsewhere}
	run.PairPresent = pairPresent
	return run
}

// goneRig is a loop harness over an on-disk worktree, with log writes going to files and a counted end of its session.
type goneRig struct {
	h        *loopHarness
	root     string
	primeLog string
	events   chan struct{}
	checks   int
	// sessionEnds counts the ends of the worktree's session, each of which answers sessionEnded and sessionErr.
	sessionEnds  int
	sessionEnded bool
	sessionErr   error
}

// newGoneRig builds a rig for the dobby of slug, empty for the prime.
func newGoneRig(t *testing.T, slug string) *goneRig {
	t.Helper()
	base := t.TempDir()
	r := &goneRig{
		h:        newLoopHarness(t, 3),
		root:     filepath.Join(base, "worktree"),
		primeLog: filepath.Join(base, "prime", "dobby.log"),
		events:   make(chan struct{}, 1),
	}
	beamDir := filepath.Join(r.root, ".lym", "beam")
	for _, dir := range []string{beamDir, filepath.Dir(r.primeLog)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll() = %v; want nil", err)
		}
	}
	if err := os.WriteFile(filepath.Join(r.root, ".git"), []byte("gitdir: elsewhere\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() = %v; want nil", err)
	}
	r.h.geom = Geometry{
		WorktreeName: "beam", Slug: slug, WorktreeRoot: r.root, PrimeLogPath: r.primeLog,
		LockPath: filepath.Join(beamDir, LockFileName), StatePath: filepath.Join(beamDir, StateFileName), LogPath: filepath.Join(beamDir, "dobby.log"),
	}
	r.h.deps.Log = func(path, line string, rotate bool) { _ = AppendLog(path, line, rotate) }
	r.h.deps.EndGoneSession = func() (bool, error) { r.sessionEnds++; return r.sessionEnded, r.sessionErr }
	r.h.deps.Watch = func() (<-chan struct{}, func() WatchChanges, func(), error) { return r.events, nil, func() {}, nil }
	r.h.checkBinary = func(func(), func(error)) { r.checks++ }
	return r
}

// removeWorktree removes the whole worktree, as a teardown does.
func (r *goneRig) removeWorktree(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(r.root); err != nil {
		t.Fatalf("RemoveAll() = %v; want nil", err)
	}
}

// removeOnFirstSleep makes the loop's first wait remove the worktree and send one watch event, then return.
func (r *goneRig) removeOnFirstSleep(t *testing.T) {
	t.Helper()
	var once sync.Once
	fake := r.h.deps.Sleep
	r.h.deps.Sleep = func(ctx context.Context, d time.Duration) {
		once.Do(func() {
			r.removeWorktree(t)
			r.events <- struct{}{}
		})
		fake(ctx, d)
	}
}

// primeLogText returns what the prime's log holds.
func (r *goneRig) primeLogText(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(r.primeLog)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadFile() = %v; want nil", err)
	}
	return string(data)
}

// noticeFake is the child reading of one run notice test, and what its seams report.
type noticeFake struct {
	child ChildReading
	// childMissing and childErr are what ReadChild reports besides the child: no status file, and a read error.
	childMissing bool
	childErr     error
	alive        bool
	runs         []AgentRun
	waitLive     bool
	workLive     bool
	agentsErr    error
	// newestEnd and endErr are what NewestAgentEnd reports.
	newestEnd time.Time
	endErr    error
	pause     pauserecord.Coverage
	marker    string
	revives   int
	// postedSlugs is the slug each run notice post named, in order.
	postedSlugs []string
}

// newNoticeHarness returns a pass harness over one running run, task, and the fake its notice seams read.
// The run's child is running at Plan-Write with a live driver and no agent run.
func newNoticeHarness(t *testing.T) (*passHarness, *noticeFake) {
	t.Helper()
	h := newPassHarness(t, runningRun("task"))
	return h, wireNotices(t, h)
}

// wireNotices gives the harness's dobby the run notice seams and returns the fake they read.
func wireNotices(t *testing.T, h *passHarness) *noticeFake {
	t.Helper()
	f := &noticeFake{
		child:  ChildReading{State: childStateRunning, CurrentProducer: "Plan-Write", Modified: h.clock.now(), PairDir: "/wt/task"},
		alive:  true,
		marker: filepath.Join(t.TempDir(), "notice-episode"),
	}
	h.d.deps.RunNotices = RunNoticeDeps{
		ReadChild:   func(string) (ChildReading, bool, error) { return f.child, !f.childMissing, f.childErr },
		DriverAlive: func(context.Context, string) (bool, error) { return f.alive, nil },
		Agents: func(context.Context, string) ([]AgentRun, bool, bool, error) {
			return f.runs, f.waitLive, f.workLive, f.agentsErr
		},
		NewestAgentEnd: func(context.Context, string) (time.Time, error) { return f.newestEnd, f.endErr },
		Pause:          func(string) (pauserecord.Coverage, error) { return f.pause, nil },
		MarkerPath:     func(string) string { return f.marker },
		Post: func(_ context.Context, slug, line string) error {
			f.postedSlugs = append(f.postedSlugs, slug)
			h.fake.notices = append(h.fake.notices, line)
			return nil
		},
		Quiet: 45 * time.Minute,
	}
	return f
}

// wireRevive makes the harness's dobby revive API-error stalls through a seam that counts its calls.
func (f *noticeFake) wireRevive(h *passHarness) {
	h.d.deps.RunNotices.ReviveAPIError = func(context.Context, string) error {
		f.revives++
		return nil
	}
}

// knockOffFake is what the knock-off seams of one test read, and what they sent.
type knockOffFake struct {
	reach SlackReach
	// orchReading and orchReadingErr are what the reading of how the orch stands reports.
	orchReading    OrchReading
	orchReadingErr error
	decision       bool
	questions      []QuestionReading
	// attempts and battenAttempts are the arbiter attempts of the run's child and of the batten run itself.
	attempts, battenAttempts []ArbiterAttemptReading
	// arbiterLive and childLocked are what the arbiter strand lookup and the child's driver lock read.
	arbiterLive, childLocked bool
	// arbitersErr and arbiterLiveErr fail the arbiter attempt and arbiter strand reads while set.
	arbitersErr, arbiterLiveErr error
	// battenHalt is the halt facts of the batten run's own stop.
	battenHalt HaltReading
	// questionsErr fails the open questions' read while set.
	questionsErr error
	// slackFails, orchFails and noticeFails are consumed one per call of their send, a nil entry succeeding.
	slackFails, orchFails, noticeFails []error
	// slack and orch are the lines sent to the hub's Slack program and to the dobby's orch, in order.
	slack, orch []string
}

// failNext takes the next scripted failure off queue.
func failNext(queue *[]error) error {
	if len(*queue) == 0 {
		return nil
	}
	err := (*queue)[0]
	*queue = (*queue)[1:]
	return err
}

// newKnockOffHarness returns a notice harness whose dobby runs the knock-off posts with a ten-minute beam.halt_chase_min,
// and the fakes its seams read.
// The orch's slack button is on with an operator configured, and the orch is down.
func newKnockOffHarness(t *testing.T) (*passHarness, *noticeFake, *knockOffFake) {
	t.Helper()
	h, f := newNoticeHarness(t)
	return h, f, wireKnockOffs(h)
}

// wireKnockOffs gives a harness with the run notice seams the knock-off seams and returns the fake they read.
func wireKnockOffs(h *passHarness) *knockOffFake {
	s := &knockOffFake{reach: SlackReach{ButtonOn: true, Operator: true}, orchReading: OrchReading{Worktree: "prime"}}
	load := h.d.deps.LoadConfig
	h.d.deps.LoadConfig = func() (Config, error) {
		cfg, err := load()
		cfg.HaltChaseMin = 10
		return cfg, err
	}
	notice := h.d.deps.Notice
	h.d.deps.Notice = func(ctx context.Context, line string) error {
		if err := failNext(&s.noticeFails); err != nil {
			return err
		}
		return notice(ctx, line)
	}
	h.d.deps.KnockOff = KnockOffDeps{
		Slack: func(_ context.Context, line string) error {
			if err := failNext(&s.slackFails); err != nil {
				return err
			}
			s.slack = append(s.slack, line)
			return nil
		},
		Orch: func(_ context.Context, _, line string) error {
			if err := failNext(&s.orchFails); err != nil {
				return err
			}
			s.orch = append(s.orch, line)
			return nil
		},
		Reach:       func() (SlackReach, error) { return s.reach, nil },
		OrchReading: func(context.Context) (OrchReading, error) { return s.orchReading, s.orchReadingErr },
		Questions: func(context.Context, string) ([]QuestionReading, error) {
			return s.questions, s.questionsErr
		},
		DecisionAfter: func(string, time.Time) (bool, error) { return s.decision, nil },
		Arbiters: func(_ string, battenRun bool) ([]ArbiterAttemptReading, error) {
			if s.arbitersErr != nil {
				return nil, s.arbitersErr
			}
			if battenRun {
				return s.battenAttempts, nil
			}
			return s.attempts, nil
		},
		ArbiterLive:     func(context.Context, string, bool) (bool, error) { return s.arbiterLive, s.arbiterLiveErr },
		ChildDriverLock: func(string) (bool, error) { return s.childLocked, nil },
		BattenHalt:      func(string) (HaltReading, error) { return s.battenHalt, nil },
	}
	return s
}

// haltAt makes the harness's child halted at Code-Review under key, with settle as its verdict, written now.
func haltAt(h *passHarness, f *noticeFake, key, settle string) {
	f.child = ChildReading{
		State: "blocked", CurrentProducer: "Code-Review", Modified: h.clock.now(), PairDir: "/wt/task",
		Halt: HaltReading{Class: "unnamed", Settle: settle, HaltsAtRow: 3, Key: key},
	}
}

// stallFake is what the running-run stall seams of one test read.
type stallFake struct {
	// declared holds the rows the run's records declare a wait at.
	declared map[string]bool
	// verify and verifyRunning are what the verify marker read reports.
	verify        VerifyReading
	verifyRunning bool
	// phases maps each row to the phase holding it.
	phases map[string]string
	// medians and mediansErr are what each computation of the timing medians returns;
	// medianCalls counts them.
	medians     map[string]map[string]PhaseMedianReading
	mediansErr  error
	medianCalls int
}

// newStallHarness returns a knock-off harness whose dobby reads the running-run stall seams of the returned stallFake.
// Beam-Await is an await row,
// and only Darn-Write is held by a phase, write.
func newStallHarness(t *testing.T) (*passHarness, *noticeFake, *knockOffFake, *stallFake) {
	t.Helper()
	h, f, s := newKnockOffHarness(t)
	return h, f, s, wireStalls(h)
}

// wireStalls gives a harness with the knock-off seams the running-run stall seams and returns the fake they read.
func wireStalls(h *passHarness) *stallFake {
	st := &stallFake{declared: map[string]bool{}, phases: map[string]string{"Darn-Write": "write"}}
	h.d.deps.KnockOff.AwaitRows = []string{"Beam-Await"}
	h.d.deps.KnockOff.DeclaredWait = func(_, row string) (bool, error) { return st.declared[row], nil }
	h.d.deps.KnockOff.VerifyMarker = func(string) (VerifyReading, bool, error) { return st.verify, st.verifyRunning, nil }
	h.d.deps.KnockOff.TimingMedians = func(context.Context, time.Time) (map[string]map[string]PhaseMedianReading, error) {
		st.medianCalls++
		if st.mediansErr != nil {
			return nil, st.mediansErr
		}
		return st.medians, nil
	}
	h.d.deps.KnockOff.RowPhase = func(_, row string) (string, bool) {
		phase, held := st.phases[row]
		return phase, held
	}
	return st
}

// chaseKeys returns the slug and stall key each chase line names, in order.
func chaseKeys(lines []string) []string {
	var keys []string
	for _, line := range lines {
		head, _, _ := strings.Cut(strings.TrimPrefix(line, chasePrefix+" "), ":")
		keys = append(keys, head)
	}
	return keys
}

// firstChaseLines returns the lines of lines that are a stall's first chase, leaving out the chases sent again.
func firstChaseLines(lines []string) []string {
	var first []string
	for _, line := range lines {
		if !strings.Contains(line, rechaseMarker) {
			first = append(first, line)
		}
	}
	return first
}

// firstChaseKeys returns the slug and stall key each first chase line names, in order.
func firstChaseKeys(lines []string) []string {
	return chaseKeys(firstChaseLines(lines))
}

// requireLines fails the test unless the orch got exactly want chase lines so far, the chases sent again included.
func requireLines(t *testing.T, s *knockOffFake, want int) {
	t.Helper()
	if len(s.orch) != want {
		t.Errorf("orch lines = %q; want %d", s.orch, want)
	}
}

// requireChases fails the test unless the orch got exactly want first chase lines so far.
func requireChases(t *testing.T, s *knockOffFake, want int) {
	t.Helper()
	if got := firstChaseLines(s.orch); len(got) != want {
		t.Fatalf("orch lines = %q; want %d first chases", s.orch, want)
	}
}

// piecerStrand is the full agent name the fake shuttle gives every piecer's strand.
const piecerStrand = "ly:piecer"

// piecerShuttleFake starts piecers as the tidy fake starts agents, naming each strand piecerStrand.
type piecerShuttleFake struct {
	*tidyShuttleFake
}

// StartNamed starts the agent of spec and returns its guid and the piecer's strand name.
func (f piecerShuttleFake) StartNamed(spec shuttleengine.Spec) (string, string, error) {
	guid, err := f.Start(spec)
	return guid, piecerStrand, err
}

// piecerFake is what the piecer's seams of one test report, and what they were asked.
type piecerFake struct {
	shuttle *tidyShuttleFake
	// timeoutMin is the beam.piecer_timeout_min the dobby reads.
	timeoutMin int
	// events are the hub events the dobby recorded, as kind/actor/class/delivery.
	events []string
}

// wirePiecer gives the harness's dobby the piecer's seams.
// It sets beam.orch_wake_batched to landing,lym-settle, so a lym settle is recorded as batched.
func wirePiecer(t *testing.T, h *passHarness) *piecerFake {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	p := &piecerFake{shuttle: &tidyShuttleFake{}, timeoutMin: 10}
	h.d.deps.StencilsDir = stencils
	h.d.geom.PiecerDir = filepath.Join(t.TempDir(), PiecerDirName)
	h.d.deps.Piecer = PiecerDeps{
		Shuttle: piecerShuttleFake{p.shuttle},
		Resolve: func(string) (shuttleengine.ModelChoice, error) {
			return shuttleengine.ModelChoice{Engine: "claude"}, nil
		},
		KeepWarmCap: func(string) time.Duration { return 4 * time.Minute },
	}
	load := h.d.deps.LoadConfig
	h.d.deps.LoadConfig = func() (Config, error) {
		cfg, err := load()
		cfg.Piecer, cfg.PiecerTimeoutMin, cfg.OrchWakeBatched = "haiku", p.timeoutMin, "landing,lym-settle"
		return cfg, err
	}
	h.d.deps.RecordEvents = func(drafts ...hubevents.Draft) error {
		for _, draft := range drafts {
			p.events = append(p.events, fmt.Sprintf("%s/%s/%s/%s", draft.Kind, draft.Actor, draft.Class, draft.Delivery))
		}
		return nil
	}
	return p
}

// reminderFake is what the wait reminder seams of one test read, and what they posted.
type reminderFake struct {
	away        bool
	awayErr     error
	awayReads   int
	intervalErr error
	resumed     time.Time
	resumeErr   error
	postErr     error
	posts       []string
	// filed and closed are the slugs of the user notes of rows filed and closed.
	filed, closed []string
	// lifts are the holds lifted, each as its run and the landed entry.
	lifts []string
}

// newReminderHarness returns a notice harness and the fake its reminder seams read.
// The child waits at PR-Review with the operator away and a thirty-minute interval.
func newReminderHarness(t *testing.T) (*passHarness, *noticeFake, *reminderFake) {
	t.Helper()
	h, f := newNoticeHarness(t)
	return h, f, wireReminders(h, f)
}

// wireReminders puts the child of f at PR-Review and gives the harness's dobby the wait and hold reminder seams.
// It returns the fake those seams read.
func wireReminders(h *passHarness, f *noticeFake) *reminderFake {
	f.child.CurrentProducer = "PR-Review"
	r := &reminderFake{away: true}
	h.d.deps.LiftLandedHold = func(slug, landed string) (bool, error) {
		r.lifts = append(r.lifts, slug+" on "+landed)
		f.pause = pauserecord.Coverage{}
		return true, nil
	}
	h.d.deps.WaitReminders = WaitReminderDeps{
		Rows:     []string{"PR-Review", "Other-Review"},
		NoteRows: map[string]string{"Sampler-Session": "work the session"},
		FileNote: func(_ context.Context, note UserNote) error {
			r.filed = append(r.filed, note.Slug)
			return nil
		},
		CloseNote: func(_ context.Context, slug string) error {
			r.closed = append(r.closed, slug)
			return nil
		},
		LatestResume: func(string) (time.Time, error) { return r.resumed, r.resumeErr },
		Away: func() (bool, error) {
			r.awayReads++
			return r.away, r.awayErr
		},
		Interval: func() (time.Duration, error) { return 30 * time.Minute, r.intervalErr },
		Post: func(_ context.Context, line string) error {
			if r.postErr != nil {
				return r.postErr
			}
			r.posts = append(r.posts, line)
			return nil
		},
	}
	return r
}

// intakeKitEngine is the engine name the test runner registers its fake engine under.
const intakeKitEngine = "claude"

// intakePost is one line the dobby posted to the orch, with the autonomy it was stamped with.
type intakePost struct {
	line  string
	level AutonomyLevel
}

// intakeHarness drives the prime's dobby's intake step and triage step over a temp state record and a fake shuttle.
type intakeHarness struct {
	t       *testing.T
	d       *daemon
	shuttle *shuttleengine.RoleShuttle
	// runner is the shuttle runner under shuttle.
	runner *shuttleengine.Runner
	engine *shuttlefake.Engine
	reed   *shuttlefake.Reed
	cfg    Config
	level  AutonomyLevel
	// moduleRuns is what the autonomy module's Runs answers.
	moduleRuns bool
	// handed holds the lines the module mailed,
	// and failHands is how many of the next hands it does not send.
	handed    []autonomyengine.Line
	failHands int
	// tickInputs holds what each module tick was given,
	// and tickOwes is whether a tick owes triage its line.
	tickInputs []autonomyengine.TickInput
	tickOwes   bool
	// notes are the open notes of the board, whatever beam they belong to.
	notes []NoteView
	// entries maps each board entry other than the notes to when it was created.
	entries map[string]time.Time
	// recorded maps each issue number the board's entries record to their slugs.
	recorded map[int][]string
	posts    []intakePost
	// failPosts is how many of the next posts fail, recording nothing.
	failPosts int
	// orchDown makes every post fail, as when the dobby's own orch is not live.
	orchDown bool
	// failLevel makes every post stamped with it fail, while it is set.
	failLevel AutonomyLevel
	now       time.Time
}

// newIntakeHarness returns an intake harness for the prime over an empty board,
// with an intake interval of intervalMin minutes and a triage wait of 24 hours.
func newIntakeHarness(t *testing.T, intervalMin int) *intakeHarness {
	t.Helper()
	engine := &shuttlefake.Engine{}
	reed := &shuttlefake.Reed{Shortname: "ly"}
	engines := shuttleengine.NewEngineSet(intakeKitEngine, map[string]shuttleengine.Engine{intakeKitEngine: engine})
	runDir := t.TempDir()
	runner := shuttleengine.NewRunner(reed, engines, runDir, runDir,
		shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	h := &intakeHarness{
		t: t, shuttle: shuttleengine.NewRoleShuttle(runner, reed, intakeagent.Role), runner: runner, engine: engine, reed: reed,
		cfg:     Config{IntakeIntervalMin: intervalMin, TriageWaitH: 24},
		entries: map[string]time.Time{},
	}
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	root := t.TempDir()
	h.d = h.daemonOver(Geometry{
		WorktreeName: "prime",
		StatePath:    filepath.Join(root, StateFileName),
		IntakeRecord: filepath.Join(root, "intake.json"),
	}, stencils)
	return h
}

// post records a line the dobby posts, or fails it as the harness is told to.
func (h *intakeHarness) post(line string, level AutonomyLevel) error {
	switch {
	case h.orchDown:
		return errors.New("the orch is not live")
	case h.failLevel == level:
		return errors.New("post refused at " + string(level))
	case h.failPosts > 0:
		h.failPosts--
		return errors.New("post refused")
	}
	h.posts = append(h.posts, intakePost{line: line, level: level})
	return nil
}

// daemonOver builds a prime's dobby over geom, as a restarted dobby would build one over the same record.
func (h *intakeHarness) daemonOver(geom Geometry, stencils string) *daemon {
	return &daemon{
		geom:  geom,
		probe: 30 * time.Second,
		deps: Deps{
			Now:         func() time.Time { return h.now },
			LoadConfig:  func() (Config, error) { return h.cfg, nil },
			StencilsDir: stencils,
			NearestOrch: func() (string, error) { return "ly:orch", nil },
			Log:         func(string, string, bool) {},
			Module: ModuleDeps{
				Runs: func() bool { return h.moduleRuns },
				Hand: func(_ context.Context, line autonomyengine.Line) autonomyengine.Outcome {
					if h.failHands > 0 {
						h.failHands--
						return autonomyengine.Outcome{Kind: autonomyengine.OutcomeNotSent, Err: errors.New("hand refused")}
					}
					h.handed = append(h.handed, line)
					return autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed}
				},
				Tick: func(_ context.Context, in autonomyengine.TickInput) (autonomyengine.TickOutcome, error) {
					h.tickInputs = append(h.tickInputs, in)
					return autonomyengine.TickOutcome{OwesTriageLine: h.tickOwes}, nil
				},
			},
			Intake: IntakeDeps{
				Level: func() (AutonomyLevel, error) { return h.level, nil },
				EntriesCreated: func() (map[string]time.Time, error) {
					created := map[string]time.Time{}
					for slug, at := range h.entries {
						created[slug] = at
					}
					for _, note := range h.notes {
						created[note.Slug] = note.Created
					}
					return created, nil
				},
				RecordedIssues: func() (map[int][]string, error) { return h.recorded, nil },
				Post: func(_ context.Context, line string, level AutonomyLevel) error {
					return h.post(line, level)
				},
				Shuttle: h.shuttle,
			},
			Triage: TriageDeps{
				Notes: func() ([]NoteView, error) { return slices.Clone(h.notes), nil },
				Level: func() (AutonomyLevel, error) { return h.level, nil },
				Post: func(_ context.Context, line string, level AutonomyLevel) error {
					return h.post(line, level)
				},
			},
		},
	}
}

// restart replaces the daemon with a fresh one over the same record, as a dobby started again after an outage.
func (h *intakeHarness) restart() {
	h.d = h.daemonOver(h.d.geom, h.d.deps.StencilsDir)
}

// wireTriageModule makes the autonomy module run with the triage agent's seams wired,
// so every triage line is handed to the module in place of a post.
func (h *intakeHarness) wireTriageModule() {
	h.t.Helper()
	h.moduleRuns = true
	h.d.geom.TriageRecord = filepath.Join(h.t.TempDir(), "triage.json")
	h.d.deps.Triage.Agent = TriageAgentDeps{Shuttle: &tidyShuttleFake{}}
}

// handedTriage returns the triage lines the module was handed, as posts stamped with the level of their notes.
func (h *intakeHarness) handedTriage() []intakePost {
	var lines []intakePost
	for _, line := range h.handed {
		if line.Kind == autonomyengine.LineTriage {
			lines = append(lines, intakePost{line: line.Text, level: line.Reading.Level})
		}
	}
	return lines
}

// tick runs the intake step, then the triage step, at at, and records the tick;
// it is a probe tick when probe is set.
func (h *intakeHarness) tick(at time.Time, probe bool) {
	h.t.Helper()
	h.now = at
	h.d.probeDue = probe
	if err := h.d.intakeStep(context.Background(), at); err != nil {
		h.t.Fatalf("intakeStep(%s) = %v; want nil", at.Format(time.TimeOnly), err)
	}
	recorded, err := h.d.triageStep(context.Background(), at)
	if err != nil {
		h.t.Fatalf("triageStep(%s) = %v; want nil", at.Format(time.TimeOnly), err)
	}
	if err := h.d.recordTriageTick(recorded); err != nil {
		h.t.Fatalf("recordTriageTick(%s) = %v; want nil", at.Format(time.TimeOnly), err)
	}
}

// state returns the harness's state record.
func (h *intakeHarness) state() State {
	h.t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current
}

// record reads the intake record, failing the test when none stands.
func (h *intakeHarness) record() intakeagent.Record {
	h.t.Helper()
	record, found, err := intakeagent.ReadRecord(h.d.geom.IntakeRecord)
	if err != nil || !found {
		h.t.Fatalf("ReadRecord() = %v, %v; want a record", found, err)
	}
	return record
}

// startAgent starts an intake agent over issues at at, as the operator's verb would;
// none names issue #5.
func (h *intakeHarness) startAgent(at time.Time, issues ...intakeagent.ListedIssue) {
	h.t.Helper()
	if len(issues) == 0 {
		issues = []intakeagent.ListedIssue{{Number: 5}}
	}
	_, err := intakeagent.Start(h.shuttle, intakeagent.StartRequest{
		RecordPath: h.d.geom.IntakeRecord, ReportDir: filepath.Join(filepath.Dir(h.d.geom.IntakeRecord), "intake"), StencilsDir: h.d.deps.StencilsDir,
		Parent: "ly:orch", Model: shuttleengine.ModelChoice{Engine: intakeKitEngine, Model: "sonnet"}, Starter: "operator",
		Issues: issues, Now: at,
	})
	if err != nil {
		h.t.Fatalf("Start() = %v; want nil", err)
	}
}

// writeReport writes the report of the agent of record.
func (h *intakeHarness) writeReport(text string) {
	h.t.Helper()
	path := h.record().ReportPath
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		h.t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// postsWith returns the lines posted that open with prefix.
func (h *intakeHarness) postsWith(prefix string) []intakePost {
	var matching []intakePost
	for _, post := range h.posts {
		if strings.HasPrefix(post.line, prefix) {
			matching = append(matching, post)
		}
	}
	return matching
}

var intakeStart = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// triageAgentStrand is the full agent name the fake shuttle gives every triage agent's strand.
const triageAgentStrand = "ly:triage"

// triageAgentShuttleFake starts triage agents as the tidy fake starts agents, naming each strand triageAgentStrand.
type triageAgentShuttleFake struct {
	*tidyShuttleFake
	// startErr is what StartNamed returns in place of a start.
	startErr error
	// recordPath is the triage record, read at each stop.
	recordPath string
	// endedAtStop holds, for each stop, whether the triage record then marked the strand ended.
	endedAtStop []bool
}

// StartNamed starts the agent of spec and returns its guid and the triage agent's strand name.
func (f *triageAgentShuttleFake) StartNamed(spec shuttleengine.Spec) (string, string, error) {
	if f.startErr != nil {
		return "", "", f.startErr
	}
	guid, err := f.Start(spec)
	return guid, triageAgentStrand, err
}

// StopStrand stops the strand guid, and records whether the triage record marked it ended at the stop.
func (f *triageAgentShuttleFake) StopStrand(guid string) error {
	record, _, _ := triageagent.ReadRecord(f.recordPath)
	f.endedAtStop = append(f.endedAtStop, record.Ended)
	return f.tidyShuttleFake.StopStrand(guid)
}

// triageAgentFake holds what the triage agent's seams of one test answer, and what the dobby recorded through them.
type triageAgentFake struct {
	shuttle *triageAgentShuttleFake
	// payloads are the start verb's payloads, in order.
	payloads []triageagent.StartPayload
	// refusal, when set, is the verb's output in place of a start.
	refusal *triageagent.StartOutput
	// handed are the triage and sweep lines handed to the module, in order.
	handed []autonomyengine.Line
	// moduleOff makes the module's Runs answer false.
	moduleOff bool
	// entries are the board entries the board reading answers.
	entries []TaskView
	events  []hubevents.Draft
	// settled are the tasks the module was told triage settled, in order.
	settled []string
	// taken are the notes of every start the fake tried, a failed start included.
	taken []NoteView
}

// wire gives the daemon of h the triage agent's seams, a module, the board reading and an event recorder.
// The module's Hand settles each line as the module would.
func (f *triageAgentFake) wire(h *intakeHarness) {
	d := h.d
	f.shuttle.recordPath = d.geom.TriageRecord
	d.deps.Triage.Agent = TriageAgentDeps{Shuttle: f.shuttle}
	d.deps.Module = ModuleDeps{
		Runs: func() bool { return !f.moduleOff },
		Hand: func(_ context.Context, line autonomyengine.Line) autonomyengine.Outcome { return f.hand(h, line) },
		TriageSettled: func(ctx context.Context, slugs []string, at time.Time) ([]string, error) {
			f.settled = append(f.settled, slugs...)
			return f.releaseModule(h.t).TriageSettled(ctx, slugs, at)
		},
	}
	d.deps.Tasks = func() ([]TaskView, error) { return slices.Clone(f.entries), nil }
	d.deps.RecordEvents = func(drafts ...hubevents.Draft) error {
		f.events = append(f.events, drafts...)
		return nil
	}
}

// releaseModule returns an autonomy module that reads its release plan from a board holding the fake's entries.
// The board labels each entry bug.
// An entry's autonomy reading is that of the note of its slug a start took.
func (f *triageAgentFake) releaseModule(t *testing.T) *autonomyengine.Module {
	t.Helper()
	config := boardengine.Config{
		Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true,
		Types: []boardengine.Label{{Name: "bug"}},
	}
	board := boardengine.New(config)
	for _, entry := range f.entries {
		fields := map[string]any{"slug": entry.Slug, "title": entry.Slug, "kind": entry.Kind, "labels": []string{"bug"}}
		if entry.Status != nil {
			fields["status"] = *entry.Status
		}
		if _, err := board.UpsertTask(fields); err != nil {
			t.Fatalf("UpsertTask(%s) = %v; want nil", entry.Slug, err)
		}
		if entry.Kind == boardengine.KindTask && entry.Status == nil {
			if err := board.SetStatus(entry.Slug, nil); err != nil {
				t.Fatalf("SetStatus(%s, released) = %v; want nil", entry.Slug, err)
			}
		}
	}
	level := func(slug string) stopclass.Reading {
		at := slices.IndexFunc(f.taken, func(note NoteView) bool { return note.Slug == slug })
		if at < 0 {
			return stopclass.Reading{}
		}
		return f.taken[at].Cells.Reading(f.taken[at].Level, true)
	}
	verb := func(_ context.Context, envelope any, args ...string) error {
		if !slices.Equal(args, []string{"board", "release-offers"}) {
			t.Fatalf("the module ran lym %v; want only the board's release-offers", args)
		}
		plan, err := boardengine.PlanReleases(board, config, "", level)
		if err != nil {
			t.Fatalf("PlanReleases() = %v; want nil", err)
		}
		raw, err := json.Marshal(map[string]any{"ok": true, "offers": plan.Offers, "drafts": plan.Drafts, "parked": plan.Parked})
		if err != nil {
			t.Fatalf("Marshal(plan) = %v; want nil", err)
		}
		return json.Unmarshal(raw, envelope)
	}
	return autonomyengine.New(autonomyengine.Deps{Verb: verb, Paths: autonomyengine.PathsAt(t.TempDir())})
}

// mail records the text of a line the module mails the orch as a post stamped with level, as a post of the dobby is.
func (f *triageAgentFake) mail(h *intakeHarness, text string, level AutonomyLevel) autonomyengine.Outcome {
	if err := h.post(text, level); err != nil {
		return autonomyengine.Outcome{Kind: autonomyengine.OutcomeNotSent, Err: err}
	}
	return autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed}
}

// hand settles one line as the module does.
// A line of a kind other than triage or sweep, or one whose note-to-task row gives the module no step, is mailed.
// Any other line records its start payload and answers by the refusal the fake is set to give.
// With none it starts the agent over the notes h.notes holds and leaves out the rest.
// A refusal other than an agent that lives or a start that left out every note is mailed with the refusal quoted.
func (f *triageAgentFake) hand(h *intakeHarness, line autonomyengine.Line) autonomyengine.Outcome {
	level := line.Reading.Level
	if line.Kind != autonomyengine.LineTriage && line.Kind != autonomyengine.LineSweep {
		return f.mail(h, line.Text, h.level)
	}
	f.handed = append(f.handed, line)
	if stopclass.Decide(stopclass.ActionNoteToTask, line.Reading) != stopclass.VerdictModule {
		return f.mail(h, line.Text, level)
	}
	payload := triageagent.StartPayload{Sweep: line.Kind == autonomyengine.LineSweep, Level: level}
	for _, listed := range line.Notes {
		payload.Notes = append(payload.Notes, triageagent.PayloadNote{Slug: listed.Slug, New: listed.New, Due: listed.Due})
	}
	f.payloads = append(f.payloads, payload)
	if f.refusal != nil {
		switch f.refusal.Refusal {
		case triageagent.RefusalAgentLive:
			return autonomyengine.Outcome{Kind: autonomyengine.OutcomeDroppedAgentLive}
		case triageagent.RefusalNoNote:
			var leftOut []string
			for _, note := range f.refusal.LeftOut {
				leftOut = append(leftOut, note.Slug)
			}
			return autonomyengine.Outcome{Kind: autonomyengine.OutcomeDroppedNoNote, LeftOut: leftOut}
		}
		return f.mail(h, line.Text+"; the triage agent did not start: "+f.refusal.Error, level)
	}
	var taken []NoteView
	var leftOut, fresh, due []string
	for _, listed := range payload.Notes {
		if at := slices.IndexFunc(h.notes, func(note NoteView) bool { return note.Slug == listed.Slug }); at >= 0 {
			taken = append(taken, h.notes[at])
		} else {
			leftOut = append(leftOut, listed.Slug)
		}
		if listed.New {
			fresh = append(fresh, listed.Slug)
		}
		if listed.Due {
			due = append(due, listed.Slug)
		}
	}
	f.taken = append(f.taken, taken...)
	notes := make([]triageagent.Note, len(taken))
	for i, note := range taken {
		notes[i] = note.TriageNote()
	}
	_, err := triageagent.Start(f.shuttle, triageagent.StartRequest{
		RecordPath: h.d.geom.TriageRecord, AttemptsDir: filepath.Join(filepath.Dir(h.d.geom.TriageRecord), TriageAgentDirName), StencilsDir: h.d.deps.StencilsDir,
		Model: shuttleengine.ModelChoice{Engine: "claude"}, Timeout: 20 * time.Minute, Level: level,
		Notes: notes, New: fresh, Due: due, Sweep: payload.Sweep, Releases: TriageReleases(taken), Now: h.now,
	})
	if err != nil {
		return f.mail(h, line.Text+"; the triage agent did not start: "+err.Error(), level)
	}
	return autonomyengine.Outcome{Kind: autonomyengine.OutcomeStarted, LeftOut: leftOut}
}

// eventsOf returns the recorded events of kind.
func (f *triageAgentFake) eventsOf(kind string) []hubevents.Draft {
	return slices.DeleteFunc(slices.Clone(f.events), func(draft hubevents.Draft) bool { return draft.Kind != kind })
}

// newTriageAgentHarness returns a prime's dobby with auto on, wired with the triage agent's seams.
// Its first triage ran with no note on the board.
func newTriageAgentHarness(t *testing.T) (*intakeHarness, *triageAgentFake) {
	t.Helper()
	h := newIntakeHarness(t, 60)
	h.level = AutonomyOn
	h.d.geom.TriageRecord = filepath.Join(t.TempDir(), "triage.json")
	f := &triageAgentFake{shuttle: &triageAgentShuttleFake{tidyShuttleFake: &tidyShuttleFake{}}}
	f.wire(h)
	triageTick(h, triageMinute(0))
	return h, f
}

// triageMinute returns the time n minutes after the harness's start.
func triageMinute(n int) time.Time {
	return intakeStart.Add(time.Duration(n) * time.Minute)
}

// triageTick runs the end of a tick at at: the triage agent's conclusion, then the triage step.
func triageTick(h *intakeHarness, at time.Time) {
	h.now = at
	h.d.probeDue = false
	h.d.runTriage(context.Background(), at)
}

// tidyShuttleFake records the agents started and the strands stopped.
type tidyShuttleFake struct {
	started []shuttleengine.Spec
	stopped []string
	// stopErr is what StopStrand returns after recording the guid.
	stopErr error
	// engineErr is what EngineName returns in place of an engine name.
	engineErr error
	// engines maps a choice's Engine to the engine it resolves to;
	// a choice absent from it resolves to claude.
	engines map[string]string
	// usageWait and usageWaitErr are what UsageLimitWaitWithin answers for every strand.
	usageWait    time.Duration
	usageWaitErr error
	// reading is what every agent's line reads as: the zero value is a held session with its line never started.
	reading AgentLineReading
	// onStart and onStop, when set, run after each start and each stop has been recorded.
	onStart, onStop func()
}

// LineUndelivered returns reading for every strand.
func (f *tidyShuttleFake) LineUndelivered(string) (AgentLineReading, error) {
	return f.reading, nil
}

// UsageLimitWaitWithin returns usageWait and usageWaitErr for every strand.
func (f *tidyShuttleFake) UsageLimitWaitWithin(string, time.Time, time.Time) (time.Duration, error) {
	return f.usageWait, f.usageWaitErr
}

// EngineName returns the name of the engine choice resolves to.
func (f *tidyShuttleFake) EngineName(choice shuttleengine.ModelChoice) (string, error) {
	if f.engineErr != nil {
		return "", f.engineErr
	}
	if engine, ok := f.engines[choice.Engine]; ok {
		return engine, nil
	}
	return "claude", nil
}

// Start records spec and returns a strand guid numbered by the start.
func (f *tidyShuttleFake) Start(spec shuttleengine.Spec) (string, error) {
	f.started = append(f.started, spec)
	if f.onStart != nil {
		f.onStart()
	}
	return "strand-" + string(rune('0'+len(f.started))), nil
}

// StopStrand records guid and returns stopErr.
func (f *tidyShuttleFake) StopStrand(guid string) error {
	f.stopped = append(f.stopped, guid)
	if f.onStop != nil {
		f.onStop()
	}
	return f.stopErr
}

// tidyHarness drives a daemon's landing count and tidy step over fakes.
type tidyHarness struct {
	t       *testing.T
	d       *daemon
	shuttle *tidyShuttleFake
	notices []string
	// logged holds the dobby log lines written, without their timestamps.
	logged []string
	landed []string
	every  int
	now    time.Time
}

// newTidyHarness returns a tidy harness for the prime with no landing,
// a tidy due every `every` landings and a 30-minute tidy timeout.
func newTidyHarness(t *testing.T, every int) *tidyHarness {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	root := t.TempDir()
	h := &tidyHarness{t: t, shuttle: &tidyShuttleFake{}, every: every, now: time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)}
	h.d = h.daemonOver(filepath.Join(root, StateFileName), filepath.Join(root, TidyDirName), stencils)
	return h
}

// daemonOver builds a daemon over a state path, as a restarted dobby would build one over the same record.
func (h *tidyHarness) daemonOver(statePath, tidyDir, stencils string) *daemon {
	return &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: statePath, TidyDir: tidyDir},
		deps: Deps{
			LoadConfig:  func() (Config, error) { return Config{BoardTidyEvery: h.every, BoardTidyTimeoutMin: 30}, nil },
			Landings:    func() ([]string, error) { return slices.Clone(h.landed), nil },
			TidyShuttle: h.shuttle,
			TidyModel:   shuttleengine.ModelChoice{Engine: "b", Model: "sonnet"},
			StencilsDir: stencils,
			NearestOrch: func() (string, error) { return "ly:orch", nil },
			Log: func(_, line string, _ bool) {
				_, text, _ := strings.Cut(line, " ")
				h.logged = append(h.logged, text)
			},
			Notice: func(_ context.Context, line string) error {
				h.notices = append(h.notices, line)
				return nil
			},
		},
	}
}

// restart replaces the daemon with a fresh one over the same state record.
func (h *tidyHarness) restart() {
	h.d = h.daemonOver(h.d.geom.StatePath, h.d.geom.TidyDir, h.d.deps.StencilsDir)
}

// step runs the landing count and the tidy step at the harness's clock.
func (h *tidyHarness) step() {
	h.t.Helper()
	if err := h.d.countLandings(h.now); err != nil {
		h.t.Fatalf("countLandings() = %v; want nil", err)
	}
	if err := h.d.tidyStep(context.Background(), h.now); err != nil {
		h.t.Fatalf("tidyStep() = %v; want nil", err)
	}
}

// state returns the harness's state record.
func (h *tidyHarness) state() State {
	h.t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current
}

// writeReport writes the in-flight agent's report file.
func (h *tidyHarness) writeReport() {
	h.t.Helper()
	path := h.state().Tidy.ReportPath
	if err := os.WriteFile(path, []byte("changed nothing\n"), 0o644); err != nil {
		h.t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// teardownFake answers the TearDownLeftovers seam with its next result, delivered at once, and records each call's pairs.
type teardownFake struct {
	calls   [][]LeftoverPair
	results []map[string]error
}

// tearDown records pairs and returns a channel that already holds the next of results.
// results must hold one for the call.
func (f *teardownFake) tearDown(pairs []LeftoverPair) <-chan map[string]error {
	f.calls = append(f.calls, slices.Clone(pairs))
	result := make(chan map[string]error, 1)
	next, rest := f.results[0], f.results[1:]
	f.results = rest
	result <- next
	return result
}

// archiveTagExpiryHarness drives a daemon's archive tag expiry step over a fake verb.
type archiveTagExpiryHarness struct {
	t *testing.T
	d *daemon
	// enabled, elsewhere and paused are what the retention, owner and pause seams read.
	enabled, elsewhere, paused bool
	// report and err are what each attempt returns,
	// and calls counts the attempts started.
	report ArchiveTagExpiryReport
	err    error
	calls  int
	// pauseBeforeProceed makes each attempt start a hub pause and then ask to proceed;
	// proceedErr is the answer.
	pauseBeforeProceed bool
	proceedErr         error
	// drafts holds the events recorded.
	drafts []hubevents.Draft
	now    time.Time
}

// newArchiveTagExpiryHarness returns a harness for the prime at 2026-12-05 12:00 UTC,
// with expiry enabled and a fake verb that lists and succeeds.
func newArchiveTagExpiryHarness(t *testing.T) *archiveTagExpiryHarness {
	t.Helper()
	h := &archiveTagExpiryHarness{
		t: t, enabled: true, report: ArchiveTagExpiryReport{Listed: true},
		now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
	}
	h.d = &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)},
		deps: Deps{
			Owner:       func() (string, bool, error) { return "", h.elsewhere, nil },
			PauseCovers: func(string) (bool, error) { return h.paused, nil },
			RecordEvents: func(drafts ...hubevents.Draft) error {
				h.drafts = append(h.drafts, drafts...)
				return nil
			},
			ArchiveTagExpiry: h.seams(),
		},
	}
	return h
}

// seams returns the archive tag expiry seams over the harness's fake verb.
func (h *archiveTagExpiryHarness) seams() ArchiveTagExpiryDeps {
	return ArchiveTagExpiryDeps{
		Enabled: func() (bool, error) { return h.enabled, nil },
		Expire: func(_ context.Context, _ time.Time, proceed func() error) (ArchiveTagExpiryReport, error) {
			h.calls++
			if h.pauseBeforeProceed {
				h.paused = true
				h.proceedErr = proceed()
			}
			return h.report, h.err
		},
	}
}

// step runs the expiry step at the harness's clock.
// It waits for an attempt it started and finishes that attempt's outcome.
func (h *archiveTagExpiryHarness) step() {
	h.t.Helper()
	if err := h.d.expireArchiveTags(context.Background(), h.now); err != nil {
		h.t.Fatalf("expireArchiveTags() = %v; want nil", err)
	}
	if h.d.archiveTagExpiry == nil {
		return
	}
	outcome := <-h.d.archiveTagExpiry
	kept := make(chan dailyJobResult, 1)
	kept <- outcome
	h.d.archiveTagExpiry = kept
	if err := h.d.expireArchiveTags(context.Background(), h.now); err != nil {
		h.t.Fatalf("expireArchiveTags() = %v; want nil", err)
	}
}

// boltSquashHarness drives a daemon's board squash step over a fake verb.
type boltSquashHarness struct {
	t *testing.T
	d *daemon
	// enabled, elsewhere and paused are what the switch, owner and pause seams read.
	enabled, elsewhere, paused bool
	// report and err are what each attempt returns,
	// and calls counts the attempts started.
	report BoltSquashReport
	err    error
	calls  int
	// drafts holds the events recorded.
	drafts []hubevents.Draft
	now    time.Time
}

// newBoltSquashHarness returns a harness for the prime at 2026-12-05 12:00 UTC,
// with the squash enabled and a fake verb that squashes.
func newBoltSquashHarness(t *testing.T) *boltSquashHarness {
	t.Helper()
	h := &boltSquashHarness{
		t: t, enabled: true, report: BoltSquashReport{Outcome: BoltSquashSquashed},
		now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
	}
	h.d = &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)},
		deps: Deps{
			Owner:       func() (string, bool, error) { return "", h.elsewhere, nil },
			PauseCovers: func(string) (bool, error) { return h.paused, nil },
			RecordEvents: func(drafts ...hubevents.Draft) error {
				h.drafts = append(h.drafts, drafts...)
				return nil
			},
			BoltSquash: h.seams(),
		},
	}
	return h
}

// seams returns the board squash seams over the harness's fake verb.
func (h *boltSquashHarness) seams() BoltSquashDeps {
	return BoltSquashDeps{
		Enabled: func() (bool, error) { return h.enabled, nil },
		Squash: func(context.Context, time.Time) (BoltSquashReport, error) {
			h.calls++
			return h.report, h.err
		},
	}
}

// step runs the squash step at the harness's clock.
// It waits for an attempt it started and finishes that attempt's outcome.
func (h *boltSquashHarness) step() {
	h.t.Helper()
	if err := h.d.squashBoard(context.Background(), h.now); err != nil {
		h.t.Fatalf("squashBoard() = %v; want nil", err)
	}
	if h.d.boltSquash == nil {
		return
	}
	outcome := <-h.d.boltSquash
	kept := make(chan dailyJobResult, 1)
	kept <- outcome
	h.d.boltSquash = kept
	if err := h.d.squashBoard(context.Background(), h.now); err != nil {
		h.t.Fatalf("squashBoard() = %v; want nil", err)
	}
}

// cacheTrimHarness drives a daemon's landing count and build cache trim over a fake trim.
type cacheTrimHarness struct {
	t *testing.T
	d *daemon
	// trims counts the trims started,
	// and release, when set, holds each one until it is closed.
	trims   int
	release chan struct{}
	// result and err are what each trim returns.
	result string
	err    error
	// logged holds the dobby log lines written, without their timestamps.
	logged []string
	landed []string
	// machineLanded holds the landings on the machine under any parent.
	machineLanded []string
	now           time.Time
}

// newCacheTrimHarness returns a harness for the prime at 2026-12-05 12:00 UTC,
// with no landing and a fake trim that succeeds.
func newCacheTrimHarness(t *testing.T) *cacheTrimHarness {
	t.Helper()
	h := &cacheTrimHarness{t: t, result: "removed 3 entries", now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	h.d = &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)},
		deps: Deps{
			Landings:        h.landings,
			MachineLandings: h.machineLandings,
			TrimBuildCache:  h.trim,
			Log: func(_, line string, _ bool) {
				_, text, _ := strings.Cut(line, " ")
				h.logged = append(h.logged, text)
			},
		},
	}
	return h
}

// landings returns a copy of landed.
func (h *cacheTrimHarness) landings() ([]string, error) {
	return slices.Clone(h.landed), nil
}

// machineLandings returns a copy of machineLanded.
func (h *cacheTrimHarness) machineLandings() ([]string, error) {
	return slices.Clone(h.machineLanded), nil
}

// trim returns result and err, after release is closed when it is set.
func (h *cacheTrimHarness) trim(context.Context, time.Time) (string, error) {
	if h.release != nil {
		<-h.release
	}
	return h.result, h.err
}

// seed writes a baselined record whose last trim started ago before the harness's clock, and none when ago is zero.
func (h *cacheTrimHarness) seed(ago time.Duration) {
	h.t.Helper()
	err := UpdateState(h.d.geom.StatePath, func(s *State) error {
		s.LandingsBaselined = true
		if ago != 0 {
			s.CacheTrim.LastStart = h.now.Add(-ago)
		}
		return nil
	})
	if err != nil {
		h.t.Fatalf("UpdateState() = %v; want nil", err)
	}
}

// step runs the landing count and the trim step at the harness's clock, counting the trim it starts.
func (h *cacheTrimHarness) step() {
	h.t.Helper()
	if err := h.d.countLandings(h.now); err != nil {
		h.t.Fatalf("countLandings() = %v; want nil", err)
	}
	inFlight := h.d.cacheTrim
	if err := h.d.trimBuildCache(context.Background(), h.now); err != nil {
		h.t.Fatalf("trimBuildCache() = %v; want nil", err)
	}
	if h.d.cacheTrim != nil && h.d.cacheTrim != inFlight {
		h.trims++
	}
}

// awaitTrim waits for the trim in flight to end and leaves its outcome for the next step to read.
func (h *cacheTrimHarness) awaitTrim() {
	h.t.Helper()
	outcome := <-h.d.cacheTrim
	kept := make(chan cacheTrimOutcome, 1)
	kept <- outcome
	h.d.cacheTrim = kept
}

// state returns the harness's state record.
func (h *cacheTrimHarness) state() State {
	h.t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current
}

// catchUpFake is a set of seams over in-memory runs that records each act in calls.
type catchUpFake struct {
	boltErr     error
	registerErr error
	// slugs is what the Runs seam lists, in order.
	slugs []string
	runs  map[string]CatchUpRun
	// fetchErrs, pushErrs and handOverErrs fail the call for the named slug.
	fetchErrs    map[string]error
	pushErrs     map[string]error
	handOverErrs map[string]error
	calls        []string
}

// deps returns the catch-up seams over the fake.
func (f *catchUpFake) deps() CatchUpDeps {
	return CatchUpDeps{
		PullBolt: func() error {
			f.calls = append(f.calls, "pull")
			return f.boltErr
		},
		Register: func() error {
			f.calls = append(f.calls, "register")
			return f.registerErr
		},
		Runs: func() ([]string, error) { return f.slugs, nil },
		FetchRun: func(slug string) error {
			f.calls = append(f.calls, "fetch "+slug)
			return f.fetchErrs[slug]
		},
		ReadRun: func(slug string) (CatchUpRun, error) { return f.runs[slug], nil },
		PushOwed: func(slug string) error {
			f.calls = append(f.calls, "push "+slug)
			return f.pushErrs[slug]
		},
		HandOver: func(slug, owner string) error {
			f.calls = append(f.calls, fmt.Sprintf("handover %s %s", slug, owner))
			return f.handOverErrs[slug]
		},
		ApplyPauseIntents: func(slugs []string) error {
			f.calls = append(f.calls, "pauses "+strings.Join(slugs, ","))
			return nil
		},
	}
}

// gateHoldFake is what the gate-hold seams of one test report, and what they were given.
type gateHoldFake struct {
	holders     []GateHolder
	holdersErr  error
	holderCalls int
	trees       map[int][]proc.ProcessSample
	treeErr     error
	marked      []int
	markedErr   error
	worktreeErr error
	cfg         Config
	cfgErr      error
	postErr     error
	posted      []string
}

// newGateHoldHarness returns a pass harness over one running run, task, whose task worktree is /hub/task,
// and a fake holding one tier3 slot under it since the harness clock's start.
func newGateHoldHarness(t *testing.T) (*passHarness, *gateHoldFake) {
	t.Helper()
	h := newPassHarness(t, runningRun("task"))
	f := wireGateHolds(h)
	h.d.deps.LoadConfig = func() (Config, error) { return f.cfg, f.cfgErr }
	return h, f
}

// wireGateHolds gives the harness's dobby gate-hold seams over a fake holding one tier3 slot under /hub/task.
// The slot is held since the harness clock's now.
// It returns the fake;
// the config it loads is left to the caller.
func wireGateHolds(h *passHarness) *gateHoldFake {
	f := &gateHoldFake{
		holders: []GateHolder{{
			Slot: 1, Worktree: "/hub/task/sub", Site: "gate test tier3", Tier: "tier3", Marker: "LYM_GATE_TEST_PID=100",
			PID: 100, Started: h.clock.now(), TierTimeout: 35 * time.Minute,
		}},
		trees: map[int][]proc.ProcessSample{
			100: {
				{PID: 100, Path: "/bin/lym", CPU: time.Second},
				{PID: 101, Parent: 100, Path: "/bin/go", CPU: 2 * time.Second},
				{PID: 102, Parent: 101, Path: "/tmp/x.test", CPU: 3 * time.Second},
			},
			200: {{PID: 200, Path: "/usr/bin/tmux", CPU: 4 * time.Second}},
		},
		marked: []int{101, 200},
		cfg:    Config{GateHoldFactor: 1.5, GateHoldMin: 30},
	}
	h.d.deps.GateHolds = GateHoldDeps{
		Holders: func() ([]GateHolder, error) {
			f.holderCalls++
			return slices.Clone(f.holders), f.holdersErr
		},
		TaskWorktree: func(slug string) (string, error) { return "/hub/" + slug, f.worktreeErr },
		Tree:         func(pid int) ([]proc.ProcessSample, error) { return f.trees[pid], f.treeErr },
		MarkedPIDs:   func(string) ([]int, error) { return f.marked, f.markedErr },
		Post: func(_ context.Context, _, line string) error {
			if f.postErr != nil {
				return f.postErr
			}
			f.posted = append(f.posted, line)
			return nil
		},
	}
	return f
}

// landStep is one scripted answer of the fake CanLand seam.
type landStep struct {
	reading LandReading
	err     error
}

// landHarness is a pass harness over the beam b with scripted CanLand answers and a fake Land seam.
type landHarness struct {
	*passHarness
	// reads counts the CanLand calls and lands the Land calls.
	reads, lands int
	// landed lists the beam of each Land call.
	landed []string
	// refusal is what the fake Land seam returns.
	refusal error
}

// newLandHarness returns a landHarness whose CanLand answers follow script in order, then repeat its last step.
func newLandHarness(t *testing.T, script ...landStep) *landHarness {
	t.Helper()
	h := &landHarness{passHarness: newPassHarness(t)}
	h.d.geom.Slug = "b"
	h.d.deps.CanLand = func(string) (LandReading, error) {
		step := script[min(h.reads, len(script)-1)]
		h.reads++
		return step.reading, step.err
	}
	h.d.deps.Land = func(slug string) error {
		h.lands++
		h.landed = append(h.landed, slug)
		return h.refusal
	}
	return h
}

// describeHarness drives a beam dobby's landing count and description rewrite over fakes.
type describeHarness struct {
	t       *testing.T
	d       *daemon
	shuttle *tidyShuttleFake
	notices []string
	// logged holds the dobby log lines written, without their timestamps.
	logged []string
	landed []string
	// parents maps a landed run to the beam it landed into,
	// and a run it lacks landed into the dobby's own beam b.
	// parentErr is what the RunParent seam fails with.
	parents   map[string]string
	parentErr error
	// pullRequest and pullRequestErr are what the PullRequestRecorded seam answers.
	pullRequest    bool
	pullRequestErr error
	// findings are what the Findings seam answers for a written draft.
	findings []string
	// recorded holds the draft path of each Record call, which fails with recordErr.
	// recordedDespiteErr is what Record reports as recorded beside that error.
	recorded           []string
	recordErr          error
	recordedDespiteErr bool
	// noticeErr is what the Notice seam fails with, posting nothing.
	noticeErr error
	now       time.Time
}

// fakeBeamDescribeDeps returns describe seams over shuttle.
// Its facts read, its draft has no findings and its record succeeds.
func fakeBeamDescribeDeps(shuttle AgentShuttle) BeamDescribeDeps {
	return BeamDescribeDeps{
		Shuttle: shuttle,
		Model:   shuttleengine.ModelChoice{Engine: "b", Model: "sonnet"},
		Timeout: describeTimeout,
		Facts: func() (BeamDescribeFacts, error) {
			return BeamDescribeFacts{
				DescriptionPath: "/hub/b/_lym/landing/summary.md",
				Branch:          "b",
				ParentBranch:    "main",
				Changes:         "- #266 Tool-joint pressure loss, merged 2026-10-30 13:05 UTC",
			}, nil
		},
		Findings: func(string) ([]string, error) { return nil, nil },
		Record:   func(context.Context, string) (bool, error) { return true, nil },
	}
}

// newDescribeHarness returns a harness for the dobby of beam b at 2026-11-22 12:00 UTC,
// with a pull request recorded and no landing.
func newDescribeHarness(t *testing.T) *describeHarness {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	root := t.TempDir()
	h := &describeHarness{t: t, shuttle: &tidyShuttleFake{}, pullRequest: true, now: time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)}
	describe := fakeBeamDescribeDeps(h.shuttle)
	describe.Findings = func(string) ([]string, error) { return h.findings, nil }
	describe.Record = func(_ context.Context, path string) (bool, error) {
		h.recorded = append(h.recorded, path)
		return h.recordedDespiteErr, h.recordErr
	}
	h.d = &daemon{
		geom: Geometry{WorktreeName: "b", Slug: "b", StatePath: filepath.Join(root, StateFileName), DescribeDir: filepath.Join(root, DescribeDirName)},
		deps: Deps{
			Landings:            func() ([]string, error) { return slices.Clone(h.landed), nil },
			PullRequestRecorded: func() (bool, error) { return h.pullRequest, h.pullRequestErr },
			RunParent: func(slug string) (string, error) {
				if parent, ok := h.parents[slug]; ok {
					return parent, h.parentErr
				}
				return "b", h.parentErr
			},
			StencilsDir: stencils,
			NearestOrch: func() (string, error) { return "ly:orch", nil },
			Log: func(_, line string, _ bool) {
				_, text, _ := strings.Cut(line, " ")
				h.logged = append(h.logged, text)
			},
			Notice: func(_ context.Context, line string) error {
				if h.noticeErr != nil {
					return h.noticeErr
				}
				h.notices = append(h.notices, line)
				return nil
			},
			BeamDescribe: describe,
		},
	}
	return h
}

// step runs the landing count and the description step at the harness's clock.
func (h *describeHarness) step() {
	h.t.Helper()
	if err := h.d.countLandings(h.now); err != nil {
		h.t.Fatalf("countLandings() = %v; want nil", err)
	}
	if err := h.d.describeStep(context.Background(), h.now); err != nil {
		h.t.Fatalf("describeStep() = %v; want nil", err)
	}
}

// state returns the harness's state record.
func (h *describeHarness) state() State {
	h.t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current
}

// writeDraft writes the in-flight agent's draft.
func (h *describeHarness) writeDraft() {
	h.t.Helper()
	path := h.state().Describe.DraftPath
	if err := os.WriteFile(path, []byte("# Ship the beam\n"), 0o644); err != nil {
		h.t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// summaryHarness drives one daemon's push summary over the ledger of a temp hub.
type summaryHarness struct {
	t       *testing.T
	hub     string
	start   time.Time
	d       *daemon
	notices []string
	postErr error
	waits   []RunView
	refused map[pushledger.Key]string
}

// newSummaryHarness returns a summary harness starting at 2026-11-01 12:00 UTC,
// with an empty ledger, no waits and a ten-minute threshold.
func newSummaryHarness(t *testing.T) *summaryHarness {
	t.Helper()
	h := &summaryHarness{
		t: t, hub: t.TempDir(), start: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
		refused: map[pushledger.Key]string{},
	}
	h.d = &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), "state.json")},
		deps: Deps{
			Notice: func(_ context.Context, line string) error {
				if h.postErr != nil {
					return h.postErr
				}
				h.notices = append(h.notices, line)
				return nil
			},
			PushSummary: PushSummaryDeps{
				Ledger: func() (map[pushledger.Key]pushledger.Entry, error) { return pushledger.List(h.hub) },
				Refused: func(key pushledger.Key, _ pushledger.Entry) (string, bool, error) {
					wayForward, refused := h.refused[key]
					return wayForward, refused, nil
				},
				Waits:     func() ([]RunView, error) { return h.waits, nil },
				Threshold: func() (time.Duration, error) { return 10 * time.Minute, nil },
				BoardSync: "`lym board sync` from the prime worktree",
			},
		},
	}
	return h
}

// write replaces the ledger entry of key;
// keep false removes it.
func (h *summaryHarness) write(key pushledger.Key, entry pushledger.Entry, keep bool) {
	h.t.Helper()
	err := pushledger.Update(h.hub, key, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
		return entry, keep, nil
	})
	if err != nil {
		h.t.Fatalf("pushledger.Update(%s) = %v; want nil", key, err)
	}
}

// tickAt runs the summary at minutes after the start and checks how many notices were posted so far.
func (h *summaryHarness) tickAt(minutes, wantNotices int) {
	h.t.Helper()
	h.d.pushSummary(h.t.Context(), h.start.Add(time.Duration(minutes)*time.Minute))
	if len(h.notices) != wantNotices {
		h.t.Fatalf("notices after the tick at %dm = %q; want %d", minutes, h.notices, wantNotices)
	}
}

// wantNotice checks that notice number n holds every one of parts.
func (h *summaryHarness) wantNotice(n int, parts ...string) {
	h.t.Helper()
	for _, part := range parts {
		if !strings.Contains(h.notices[n], part) {
			h.t.Errorf("notice %d = %q; want it to contain %q", n, h.notices[n], part)
		}
	}
}

// parkFake records the parked-run seams the harness's daemon calls.
type parkFake struct {
	// resumed holds the slug of each resume pass spawned, in order;
	// hold keeps those passes in flight.
	resumed []string
	hold    bool
	open    map[string]chan PassExit
	// closed holds the slug of each close, in order;
	// closeErrs answers the closes in turn.
	closed    []string
	closeErrs []error
	// posted holds each run notice posted, a failed post included;
	// postErrs answers the posts in turn.
	posted   []string
	postErrs []error
	// childReads holds each slug the run notices read.
	childReads []string
}

// withParkSeams wires the parked-run seams of h's daemon to a fresh parkFake under a resume cap of 3.
func withParkSeams(h *passHarness) *parkFake {
	fake := &parkFake{open: map[string]chan PassExit{}}
	h.d.deps.ParkResumeCap = 3
	h.d.deps.ResumePass = func(slug string) (<-chan PassExit, error) {
		fake.resumed = append(fake.resumed, slug)
		exit := make(chan PassExit, 1)
		if fake.hold {
			fake.open[slug] = exit
			return exit, nil
		}
		exit <- PassExit{}
		return exit, nil
	}
	h.d.deps.CloseParked = func(_ context.Context, slug string) error {
		fake.closed = append(fake.closed, slug)
		if len(fake.closeErrs) == 0 {
			return nil
		}
		err := fake.closeErrs[0]
		fake.closeErrs = fake.closeErrs[1:]
		return err
	}
	h.d.deps.RunNotices.Post = func(_ context.Context, _, line string) error {
		fake.posted = append(fake.posted, line)
		return failNext(&fake.postErrs)
	}
	h.d.deps.RunNotices.ReadChild = func(slug string) (ChildReading, bool, error) {
		fake.childReads = append(fake.childReads, slug)
		return ChildReading{}, false, nil
	}
	return fake
}

// watchFake is the seams of one run watch test, and the harness that ticks over them.
type watchFake struct {
	t *testing.T
	h *passHarness

	level    string
	levelErr error

	// child is the child reading, childMissing reports no status file,
	// and childErr is a read error.
	// childReads counts the reads.
	child        ChildReading
	childMissing bool
	childErr     error
	childReads   int
	// childWritten is the modification time of the child status, which the next listed view carries.
	childWritten time.Time

	// noOrch answers that no orch strand is recorded, postErr fails the post,
	// and postCalls counts the posts.
	noOrch    bool
	postErr   error
	postCalls int
	lines     []string

	// arbiterHolds is whether the arbiter holds the child's stop,
	// and arbiterErr fails that read.
	arbiterHolds bool
	arbiterErr   error
}

// newWatchFake returns a watch fake at the stops watch level over a pass harness with no run,
// its child running at Plan-Write.
func newWatchFake(t *testing.T) *watchFake {
	t.Helper()
	w := &watchFake{t: t, h: newPassHarness(t), level: RunWatchStops, childWritten: watchWritten}
	w.h.d.deps.RunNotices.ReadChild = func(string) (ChildReading, bool, error) {
		w.childReads++
		return w.child, !w.childMissing, w.childErr
	}
	w.h.d.deps.RunWatch = RunWatchDeps{
		Level: func(string) (string, error) { return w.level, w.levelErr },
		Post: func(_ context.Context, _, line string) (bool, error) {
			w.postCalls++
			if w.postErr != nil || w.noOrch {
				return false, w.postErr
			}
			w.lines = append(w.lines, line)
			return true, nil
		},
		ArbiterHolds: func(string, time.Time) (bool, error) { return w.arbiterHolds, w.arbiterErr },
	}
	w.writeChild("running", "Plan-Write")
	return w
}

// writeChild writes the child's status with state at row, one second after the last write.
func (w *watchFake) writeChild(state, row string, change ...func(*ChildReading)) {
	w.childWritten = w.childWritten.Add(time.Second)
	w.child = ChildReading{State: state, CurrentProducer: row, Modified: w.childWritten, PairDir: "/wt/task"}
	for _, apply := range change {
		apply(&w.child)
	}
}

// view returns the listing of the running run task, carrying the child status's write time, with change applied.
func (w *watchFake) view(change ...func(*RunView)) RunView {
	run := runningRun("task")
	run.StatusModified, run.ChildStatusModified = watchWritten, w.childWritten
	for _, apply := range change {
		apply(&run)
	}
	return run
}

// tick lists the run with change applied and runs one tick.
func (w *watchFake) tick(change ...func(*RunView)) {
	w.t.Helper()
	w.h.fake.runs = []RunView{w.view(change...)}
	w.h.tick(false)
}

// tickUnlisted runs one tick that lists no run.
func (w *watchFake) tickUnlisted() {
	w.t.Helper()
	w.h.fake.runs = nil
	w.h.tick(false)
}

// memory returns the watch state recorded for the run task, and whether one is recorded.
func (w *watchFake) memory() (RunWatchState, bool) {
	w.t.Helper()
	watch, found := w.h.stateRecord().Watches["task"]
	return watch, found
}

// reflectHarness drives the reflection step of dobbies that share one hub friction directory.
type reflectHarness struct {
	t        *testing.T
	shuttle  *tidyShuttleFake
	cfg      FrictionReflectConfig
	base     string
	hub      string
	stencils string
	now      time.Time
	// logged holds the dobby log lines written, without their timestamps.
	logged []string
}

// newReflectHarness returns a reflect harness at 2026-12-11 12:00 UTC over an empty hub friction directory,
// with a reflect-every setting of 2, a 30-minute timeout and agents that file issues themselves.
func newReflectHarness(t *testing.T) *reflectHarness {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	base := t.TempDir()
	return &reflectHarness{
		t: t, shuttle: &tidyShuttleFake{}, base: base, hub: filepath.Join(base, "hub-friction"), stencils: stencils,
		cfg: FrictionReflectConfig{AgentIssues: selfreportconfig.ModeSend, Model: "sonnet", TimeoutMin: 30, ReflectEvery: 2},
		now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	}
}

// dobby builds the daemon of the worktree name, whose root holds a `.git` directory, over the shared hub friction directory.
func (h *reflectHarness) dobby(name string) *daemon {
	h.t.Helper()
	root := filepath.Join(h.base, name)
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		h.t.Fatal(err)
	}
	return &daemon{
		geom: Geometry{
			WorktreeName: name, WorktreeRoot: root, LogPath: filepath.Join(root, "dobby.log"),
			HubFrictionRunsDir:    filepath.Join(h.hub, "runs"),
			HubFrictionLock:       filepath.Join(h.hub, "friction.lock"),
			FrictionReflectRecord: filepath.Join(h.hub, "reflection.json"),
			FrictionReflectRetry:  filepath.Join(h.hub, "retry.json"),
			FrictionReflectDir:    filepath.Join(root, "attempts"),
		},
		deps: Deps{
			FrictionReflect: FrictionReflectDeps{
				Shuttle: h.shuttle,
				Config:  func() (FrictionReflectConfig, error) { return h.cfg, nil },
				Resolve: func(spec string) (shuttleengine.ModelChoice, error) {
					return shuttleengine.ModelChoice{Engine: "b", Model: spec}, nil
				},
			},
			StencilsDir: h.stencils,
			NearestOrch: func() (string, error) { return "ly:orch", nil },
			Log: func(_, line string, _ bool) {
				_, text, _ := strings.Cut(line, " ")
				h.logged = append(h.logged, text)
			},
		},
	}
}

// handOn writes the notes names into the hub friction directory's run directory of slug, as Land hands them on.
func (h *reflectHarness) handOn(slug string, names ...string) {
	h.t.Helper()
	dir := filepath.Join(h.hub, "runs", slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		h.t.Fatal(err)
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("friction in "+slug+"\n"), 0o644); err != nil {
			h.t.Fatal(err)
		}
	}
}

// step runs the reflection step of d at the harness's clock.
func (h *reflectHarness) step(d *daemon) {
	h.t.Helper()
	if err := d.frictionReflectStep(h.now); err != nil {
		h.t.Fatalf("frictionReflectStep() = %v; want nil", err)
	}
}

// record returns the reflection record d reads.
func (h *reflectHarness) record(d *daemon) FrictionReflection {
	h.t.Helper()
	record, err := d.readReflection()
	if err != nil {
		h.t.Fatalf("readReflection() = %v; want nil", err)
	}
	return record
}

// retry returns the retry state d reads.
func (h *reflectHarness) retry(d *daemon) FrictionRetry {
	h.t.Helper()
	retry, _, err := state.ReadJSON[FrictionRetry](d.geom.FrictionReflectRetry, lockPath(d.geom.FrictionReflectRetry))
	if err != nil {
		h.t.Fatalf("read the retry state = %v; want nil", err)
	}
	return retry
}

// requireNotes fails unless each path under the hub's runs directory exists as present says.
func (h *reflectHarness) requireNotes(present bool, rels ...string) {
	h.t.Helper()
	for _, rel := range rels {
		_, err := os.Stat(filepath.Join(h.hub, "runs", rel))
		if exists := err == nil; exists != present {
			h.t.Errorf("note %s exists = %t; want %t", rel, exists, present)
		}
	}
}

// writeReport writes the report of the reflection d started.
func (h *reflectHarness) writeReport(d *daemon) {
	h.t.Helper()
	if err := os.WriteFile(h.record(d).ReportPath, []byte("filed nothing\n"), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// fakeStart is an in-memory stand-in for the hub.
// It serves the owners it holds with the flags that say whether each reads elsewhere.
// It records the claims and spawns, and reads a spawned worktree as live afterwards.
// A worktree in moving has an anchor change standing,
// and one in moveErr fails the read of whether it does.
type fakeStart struct {
	primeOwner     string
	primeElsewhere bool
	// machineErr fails the read of this machine's name.
	machineErr error
	claimErr   error
	claimLost  string
	beams      []BeamPair
	failSpawn  map[string]bool
	moving     map[string]bool
	moveErr    map[string]error
	// held are the worktrees whose landing hold stands,
	// and heldErr fails the hold read of one.
	held    map[string]bool
	heldErr map[string]error
	// noHoldSeam leaves LandingHeld nil.
	noHoldSeam bool

	claims  []string
	spawned []string
	live    map[string]bool
}

// deps returns the start seams over the fake, and resets live so that no worktree reads as live.
func (f *fakeStart) deps() StartDeps {
	f.live = map[string]bool{}
	deps := f.baseDeps()
	if !f.noHoldSeam {
		deps.LandingHeld = func(worktree string) (bool, error) {
			if err := f.heldErr[worktree]; err != nil {
				return false, err
			}
			return f.held[worktree], nil
		}
	}
	return deps
}

// allWorktrees names the prime and every beam the fake holds.
func (f *fakeStart) allWorktrees() []string {
	worktrees := []string{"hub-prime"}
	for _, beam := range f.beams {
		worktrees = append(worktrees, beam.Slug)
	}
	return worktrees
}

// baseDeps returns the start seams over the fake, all but LandingHeld.
func (f *fakeStart) baseDeps() StartDeps {
	return StartDeps{
		Machine:    func() (string, error) { return "here", f.machineErr },
		PrimeOwner: func() (string, bool, error) { return f.primeOwner, f.primeElsewhere, nil },
		ClaimPrime: func(machine string) (string, error) {
			f.claims = append(f.claims, machine)
			if f.claimErr == nil && f.claimLost == "" {
				f.primeOwner, f.primeElsewhere = machine, false
			}
			return f.claimLost, f.claimErr
		},
		PrimeName: "hub-prime",
		Beams:     func() ([]BeamPair, error) { return f.beams, nil },
		Geometry:  func(worktree string) (Geometry, error) { return Geometry{WorktreeName: worktree}, nil },
		MoveInProgress: func(worktree string) (string, bool, error) {
			if err := f.moveErr[worktree]; err != nil {
				return "", false, err
			}
			if f.moving[worktree] {
				return "run `lym fabric anchor " + worktree + " --set sub`", true, nil
			}
			return "", false, nil
		},
		Live: func(geom Geometry) (bool, error) { return f.live[geom.WorktreeName], nil },
		Spawn: func(geom Geometry) error {
			if f.failSpawn[geom.WorktreeName] {
				return errors.New("exec failed")
			}
			f.spawned = append(f.spawned, geom.WorktreeName)
			f.live[geom.WorktreeName] = true
			return nil
		},
	}
}

// reportHarness is a pass harness wired for the batched report, with what its seams were asked.
type reportHarness struct {
	*passHarness
	boltDir string
	// batched is the dobby's beam.orch_wake_batched.
	batched string
	// failPosts is how many report posts fail before one succeeds;
	// mails are the posted ones and posts every attempt.
	failPosts int
	mails     []string
	posts     int
	// failAppends makes every append to the event record fail.
	failAppends bool
}

// newReportHarness returns the prime's dobby, its events going to a record in a fresh Bolt checkout.
// The board holds running tasks a, b and c under the prime and other under beam-x.
func newReportHarness(t *testing.T) *reportHarness {
	t.Helper()
	h := &reportHarness{passHarness: newPassHarness(t), boltDir: t.TempDir(), batched: "landing,lym-settle"}
	h.d.geom.BoardDir = h.boltDir
	h.d.geom.ReportMarkPath = filepath.Join(t.TempDir(), lymdirs.ReportMarkName)
	stamps := 0
	recorder := hubevents.Recorder{BoltDir: h.boltDir, SkipGit: true, Machine: "neve", RetentionDays: 14, Now: func() time.Time {
		// Each append is a millisecond after the one before it, so the record's order is the order of the appends.
		stamps++
		return h.clock.now().Add(time.Duration(stamps) * time.Millisecond)
	}}
	h.d.deps.RecordEvents = func(drafts ...hubevents.Draft) error {
		if h.failAppends {
			return errors.New("the board lock is held")
		}
		for i := range drafts {
			drafts[i].Actor = "ly:DOBBY"
		}
		return recorder.Append(drafts...)
	}
	h.d.deps.LandNotice = func(string) (bool, error) { return true, nil }
	h.d.deps.LoadConfig = func() (Config, error) {
		return Config{MaxRuns: h.fake.maxRuns, OrchWakeBatched: h.batched, ReportBatchMin: 60}, nil
	}
	h.d.deps.Report = ReportDeps{
		Post: func(_ context.Context, mail string) error {
			h.posts++
			if h.posts <= h.failPosts {
				return errors.New("no orch strand is recorded")
			}
			h.mails = append(h.mails, mail)
			return nil
		},
	}
	running := "running · Run-Shed"
	for slug, parent := range map[string]string{"a": "prime", "b": "prime", "c": "prime", "other": "beam-x"} {
		h.fake.tasks = append(h.fake.tasks, TaskView{Slug: slug, Kind: "task", Status: &running, BoardParent: parent})
	}
	return h
}

// landTwo runs one tick with runs a and b ahead of Land and one with both past it, each as past builds it.
func (h *reportHarness) landTwo(past func(slug string) RunView) {
	h.t.Helper()
	h.fake.runs = []RunView{reportRunAhead("a"), reportRunAhead("b")}
	h.tick(false)
	h.fake.runs = []RunView{past("a"), past("b")}
	h.tick(false)
}

// mailLines returns the event lines of each posted mail, without its head line.
func (h *reportHarness) mailLines() [][]string {
	var mails [][]string
	for _, mail := range h.mails {
		lines := strings.Split(mail, "\n")
		mails = append(mails, lines[1:])
	}
	return mails
}

// narrowedHarness is a pass harness whose listing reads named runs through RunsOf and whose watch reports changes.
// Its changes are taken by the tick's listing,
// and runsOfErr fails RunsOf while set.
type narrowedHarness struct {
	*passHarness
	changes   WatchChanges
	runsOfErr error
}

// newNarrowedHarness returns a narrowed harness over runs with no change to take.
func newNarrowedHarness(t *testing.T, runs ...RunView) *narrowedHarness {
	t.Helper()
	h := &narrowedHarness{passHarness: newPassHarness(t, runs...)}
	h.d.changed = func() WatchChanges {
		taken := h.changes
		h.changes = WatchChanges{}
		return taken
	}
	h.d.deps.RunsOf = func(slugs []string) ([]RunView, error) {
		if h.runsOfErr != nil {
			return nil, h.runsOfErr
		}
		return slices.DeleteFunc(h.fake.listed(), func(run RunView) bool { return !slices.Contains(slugs, run.Slug) }), nil
	}
	return h
}

// countReads wires every engine seam a tick reads beside the board's entries.
// It returns the live count of each by name.
// It counts the calls of the seams, not the file reads behind them, and a listing counts one for each run it returns.
// The board gets one released task, which a full hub holds.
func (h *narrowedHarness) countReads() map[string]int {
	reads := map[string]int{}
	h.fake.maxRuns = 100
	h.fake.tasks = append(h.fake.tasks, readyTask("waiting"))
	h.d.deps.HubSlots = func() (HubSlots, error) { reads["hub slots"]++; return HubSlots{MaxRuns: 1}, nil }
	// The triage reads wired below look for agent records, which need paths of their own.
	records := filepath.Dir(h.d.geom.StatePath)
	h.d.geom.TriageRecord, h.d.geom.IntakeRecord = filepath.Join(records, "triage.json"), filepath.Join(records, "intake.json")
	listAll, listNamed := h.d.deps.Runs, h.d.deps.RunsOf
	h.d.deps.Runs = func() ([]RunView, error) {
		runs, err := listAll()
		reads["runs"] += len(runs)
		return runs, err
	}
	h.d.deps.RunsOf = func(slugs []string) ([]RunView, error) {
		runs, err := listNamed(slugs)
		reads["runs"] += len(runs)
		return runs, err
	}
	h.d.deps.Landings = func() ([]string, error) { reads["landings"]++; return nil, nil }
	h.d.deps.MachineLandings = func() ([]string, error) { reads["machine landings"]++; return nil, nil }
	h.d.deps.ForeignWaits = func() ([]ForeignWait, error) { reads["foreign waits"]++; return nil, nil }
	h.d.deps.LandNotice = func(string) (bool, error) { reads["land notices"]++; return false, nil }
	h.d.deps.RunWatch = RunWatchDeps{
		Level: func(string) (string, error) { reads["watch levels"]++; return RunWatchOff, nil },
		Post:  func(context.Context, string, string) (bool, error) { return true, nil },
	}
	h.d.deps.Triage = TriageDeps{
		Notes: func() ([]NoteView, error) { reads["notes"]++; return nil, nil },
		Level: func() (AutonomyLevel, error) { return AutonomyOff, nil },
		Post:  func(context.Context, string, AutonomyLevel) error { return nil },
	}
	return reads
}

// producers returns the producer of each run the last tick listed, by slug.
func (h *narrowedHarness) producers() map[string]string {
	listed := map[string]string{}
	for _, run := range h.d.listedRuns {
		listed[run.Slug] = run.Producer
	}
	return listed
}

// moveEveryRun moves every fake run to producer, so a listing that reads a run again shows it there.
func (h *narrowedHarness) moveEveryRun(producer string) {
	for i := range h.fake.runs {
		h.fake.runs[i].Producer = producer
	}
}
