// testsupport_test.go is the one rig for every tier's tests in package shedverbs.
// It holds the fake shed, its status seeds, the step-record and step-trace helpers,
// and the step --until-stop loop fixture, with its fake children and clock, and the waiter's world.

package shedverbs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/spf13/cobra"
)

// testPaths bundles one fake shed's three told paths, anchored under a single t.TempDir().
type testPaths struct {
	StatusPath     string
	LockPath       string
	StatusLockPath string
}

// newTestPaths allocates a fresh testPaths anchored under a fresh t.TempDir().
func newTestPaths(t *testing.T) testPaths {
	t.Helper()
	dir := t.TempDir()
	return testPaths{
		StatusPath:     filepath.Join(dir, "status.json"),
		LockPath:       filepath.Join(dir, "run.lock"),
		StatusLockPath: filepath.Join(dir, "status.lock"),
	}
}

// seedStatus writes a status file at paths.StatusPath naming current as current_producer.
// The run reads running unless halted names another state,
// and a halted run carries the error "stuck".
func seedStatus(t *testing.T, paths testPaths, current string, halted ...shedengine.State) {
	t.Helper()
	seeded := shedengine.Status{CurrentProducer: current, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{}}
	if len(halted) > 0 {
		seeded.State, seeded.Error = halted[0], "stuck"
	}
	if err := state.WriteJSON(paths.StatusPath, paths.StatusLockPath, seeded); err != nil {
		t.Fatalf("seed status: %v", err)
	}
}

// stubRow returns a ProducerDef named name whose producer reports Done, terminal (empty OnDone):
// the fake shed's ordinary happy-path row, which needs no model and no external program.
func stubRow(name string) shedengine.ProducerDef {
	return shedengine.ProducerDef{Name: name, Producer: &funcProducer{
		call: func(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
			if err := ctx.Err(); err != nil {
				return "", shedengine.OutputPointer{}, err
			}
			return shedengine.Done, shedengine.OutputPointer{}, nil
		},
	}}
}

// funcProducer is a controllable fake ShedProducer: its call field decides what Call returns,
// such as a producer hard error or a Stuck outcome.
type funcProducer struct {
	call func(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error)
}

// Call implements shedengine.ShedProducer.
func (p *funcProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return p.call(ctx)
}

// erroringRow returns a ProducerDef named name whose Call always returns callErr as a hard error.
func erroringRow(name string, callErr error) shedengine.ProducerDef {
	return shedengine.ProducerDef{Name: name, Producer: &funcProducer{
		call: func(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
			return "", shedengine.OutputPointer{}, callErr
		},
	}}
}

// newFakeShed builds a *shedengine.Shed over producers and paths' three told fields, with no
// CommitStatus -- the tier-1 fake that stands in for a real hub.
func newFakeShed(paths testPaths, producers []shedengine.ProducerDef) *shedengine.Shed {
	return &shedengine.Shed{
		Producers:      producers,
		StatusPath:     paths.StatusPath,
		LockPath:       paths.LockPath,
		StatusLockPath: paths.StatusLockPath,
	}
}

// countingBuildShed returns build with its calls counted, and a pointer to the count.
func countingBuildShed(build func() (*shedengine.Shed, error)) (func() (*shedengine.Shed, error), *int) {
	calls := 0
	wrapped := func() (*shedengine.Shed, error) {
		calls++
		return build()
	}
	return wrapped, &calls
}

// execEnvelope runs cmd with args and returns the exit code and the envelope,
// decoded as JSON from the LAST non-empty printed line.
// Extra lines before it, such as those a test's own hooks or --watch might print, are tolerated.
func execEnvelope(t *testing.T, cmd *cobra.Command, args []string) (map[string]any, int) {
	t.Helper()
	var buf bytes.Buffer
	code := clihelp.Execute(cmd, &buf, args)
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	last := lines[len(lines)-1]
	var env map[string]any
	if err := json.Unmarshal([]byte(last), &env); err != nil {
		t.Fatalf("decode envelope from %q: %v", buf.String(), err)
	}
	return env, code
}

// gotoTexts returns verb texts that fill in the goto verb alone, for the operator audience.
func gotoTexts() VerbTexts {
	return VerbTexts{Goto: VerbText{Use: "goto", Short: "move the fake shed onto a row", Audience: clihelp.AudienceOperator}}
}

// gotoSpec returns a spec over paths that routes two rows reporting Done, A and B, with A as the entry.
func gotoSpec(paths testPaths) *Spec {
	return &Spec{
		StatusPath:     paths.StatusPath,
		LockPath:       paths.LockPath,
		StatusLockPath: paths.StatusLockPath,
		RunID:          "run-1",
		Routing: shedengine.Routing{
			Entry:     "A",
			Producers: []shedengine.ProducerDef{stubRow("A"), stubRow("B")},
		},
	}
}

// sortedKeys returns m's keys in sorted order.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// awaitingRow returns a ProducerDef named name whose Call halts the run as awaiting with parentNotice.
func awaitingRow(name, parentNotice string) shedengine.ProducerDef {
	return shedengine.ProducerDef{Name: name, Producer: &funcProducer{
		call: func(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
			return shedengine.Awaiting, shedengine.OutputPointer{Reason: "hand-off", ParentNotice: parentNotice}, nil
		},
	}}
}

// loopFixture is one loop run's fake world: a seeded status file, a steps directory and a Runner.
// The Runner plays the scripted children in order.
type loopFixture struct {
	t        *testing.T
	paths    testPaths
	stepsDir string
	spec     *Spec
	scripts  []childScript
	// mu guards requests, which a detached loop running beside its waiter appends to.
	mu       sync.Mutex
	requests []ChildRequest
	// traces maps a child's trace id to the trace files the fake lister reports for it.
	traces map[string][]string
}

// childScript plays one child: it writes what the child would leave behind and returns what Wait reports.
type childScript func(fx *loopFixture, traceID string, req ChildRequest) error

// fakeChild is the Child a scripted run returns;
// the script has already run when it is built.
type fakeChild struct{ waitErr error }

func (c fakeChild) Wait() error             { return c.waitErr }
func (c fakeChild) Quit() error             { return nil }
func (c fakeChild) Kill() error             { return nil }
func (c fakeChild) Record() proc.TreeRecord { return proc.TreeRecord{PID: 4242} }

// newLoopFixture returns a fixture whose status file reads running at A and whose Runner plays scripts in order.
func newLoopFixture(t *testing.T, scripts ...childScript) *loopFixture {
	t.Helper()
	paths := newTestPaths(t)
	seedStatus(t, paths, "A")
	dir := t.TempDir()
	fx := &loopFixture{t: t, paths: paths, stepsDir: filepath.Join(dir, "steps"), scripts: scripts, traces: map[string][]string{}}
	fx.spec = &Spec{
		StatusPath:     paths.StatusPath,
		LockPath:       paths.LockPath,
		StatusLockPath: paths.StatusLockPath,
		RunID:          "run-1",
		StepsDir:       fx.stepsDir,
		ScratchDir:     filepath.Join(dir, "scratch"),
		FrictionDir:    filepath.Join(dir, "friction"),
		Hooks:          Hooks{InterruptPolicyFor: func(row string) string { return "policy-" + row }},
		Loop: LoopSpec{
			LockPath:     filepath.Join(fx.stepsDir, "loop.lock"),
			PIDPath:      filepath.Join(fx.stepsDir, "loop.pid"),
			EnvelopePath: filepath.Join(fx.stepsDir, "loop-envelope.json"),
			LogPath:      filepath.Join(fx.stepsDir, "loop.log"),
			Delivered: func(loopID string) string {
				return filepath.Join(fx.stepsDir, "loop-envelope."+loopID+".delivered.json")
			},
			Executable: "lym-fake",
			StopFiles: func(traceID string) (string, string) {
				return filepath.Join(fx.stepsDir, traceID+".trace.log"), filepath.Join(fx.stepsDir, traceID+".stderr.log")
			},
			TraceFiles:     func(traceID string) ([]string, error) { return fx.traces[traceID], nil },
			LiveTraceFiles: func(traceID string) ([]string, error) { return fx.traces[traceID], nil },
			Runner:         fx.run,
			Signals:        func() (<-chan os.Signal, func()) { return nil, func() {} },
		},
	}
	return fx
}

// run is the fixture's ChildRunner: it plays the next script under the trace id req's environment carries.
func (fx *loopFixture) run(_ context.Context, req ChildRequest) (Child, error) {
	fx.t.Helper()
	fx.mu.Lock()
	index := len(fx.requests)
	fx.requests = append(fx.requests, req)
	fx.mu.Unlock()
	if index >= len(fx.scripts) {
		fx.t.Fatalf("the loop started child %d; the test scripted %d", index+1, len(fx.scripts))
	}
	return fakeChild{waitErr: fx.scripts[index](fx, traceIDOf(req), req)}, nil
}

// traceIDOf returns the LYM_TRACE_ID the request's environment carries.
func traceIDOf(req ChildRequest) string {
	for _, entry := range req.Env {
		if id, found := strings.CutPrefix(entry, logger.TraceIDEnv+"="); found {
			return id
		}
	}
	return ""
}

// detachedLoopID is the loop id the fixture's detached half runs under.
const detachedLoopID = "loop-1"

// detachedArgs returns the command line of the detached loop process for loopID.
func detachedArgs(loopID string) []string {
	return []string{"--" + UntilStopFlag, "--" + LoopDetachedFlag + "=" + loopID}
}

// execute runs the detached half of `step --until-stop` over the fixture and decodes the envelope it printed.
func (fx *loopFixture) execute() (map[string]any, int) {
	fx.t.Helper()
	return execEnvelope(fx.t, stepCmd(stepTexts(), fx.spec), detachedArgs(detachedLoopID))
}

// childIDs lists the trace ids of the children the loop started, in order.
func (fx *loopFixture) childIDs() []string {
	var ids []string
	for _, req := range fx.requests {
		ids = append(ids, traceIDOf(req))
	}
	return ids
}

// historyOf returns a history of length entries, each of producer A reporting Done.
func historyOf(length int) []shedengine.HistoryEntry {
	history := make([]shedengine.HistoryEntry, length)
	for i := range history {
		history[i] = shedengine.HistoryEntry{Producer: "A", Outcome: shedengine.Done}
	}
	return history
}

// setStatus rewrites the status file to current, st and a history of the given length, as after a step.
func (fx *loopFixture) setStatus(current string, st shedengine.State, history int) {
	fx.t.Helper()
	if err := state.WriteJSON(fx.paths.StatusPath, fx.paths.StatusLockPath, shedengine.Status{CurrentProducer: current, State: st, History: historyOf(history)}); err != nil {
		fx.t.Fatalf("write status: %v", err)
	}
}

// readStatus returns the content of the status file, which must exist.
func (fx *loopFixture) readStatus() shedengine.Status {
	fx.t.Helper()
	st, found, err := state.ReadJSON[shedengine.Status](fx.paths.StatusPath, fx.paths.StatusLockPath)
	if err != nil || !found {
		fx.t.Fatalf("read status = %v, found %v; want the file", err, found)
	}
	return st
}

// writeRecord stores fields as the child's own record, <traceID>.json in the steps directory.
func (fx *loopFixture) writeRecord(traceID string, fields map[string]any) {
	fx.t.Helper()
	if err := os.MkdirAll(fx.stepsDir, 0o755); err != nil {
		fx.t.Fatalf("mkdir steps: %v", err)
	}
	data, err := json.Marshal(fields)
	if err != nil {
		fx.t.Fatalf("marshal record: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fx.stepsDir, traceID+".json"), data, 0o644); err != nil {
		fx.t.Fatalf("write record: %v", err)
	}
}

// writeSuccess stores the record of a child whose step succeeded with res.
func (fx *loopFixture) writeSuccess(traceID string, res shedengine.StepResult) {
	fx.t.Helper()
	fields := StepEnvelope(res, "", fx.paths.StatusPath, StepLocations{TraceID: traceID, RunID: "run-1"}, nil)
	fields["ok"] = true
	fx.writeRecord(traceID, fields)
}

// writeError stores the record of a child whose step ended in an error of kind,
// with the transient class transient and the text msg.
func (fx *loopFixture) writeError(traceID, kind, transient, msg string) {
	fx.t.Helper()
	fields := stepErrFields(kind, transient, "", StepLocations{TraceID: traceID, RunID: "run-1"})
	fields["ok"] = false
	fields["error"] = msg
	fx.writeRecord(traceID, fields)
}

// continuing returns a child whose step succeeded and left the run running at next.
func continuing(next string, history int) childScript {
	return func(fx *loopFixture, traceID string, _ ChildRequest) error {
		fx.writeSuccess(traceID, shedengine.StepResult{Producer: "A", Outcome: shedengine.Done, Next: next, State: shedengine.StateRunning, History: historyOf(history)})
		fx.setStatus(next, shedengine.StateRunning, history)
		return nil
	}
}

// halting returns a child whose step succeeded and left the run in st, with reason.
func halting(st shedengine.State, reason string, history int) childScript {
	return func(fx *loopFixture, traceID string, _ ChildRequest) error {
		fx.writeSuccess(traceID, shedengine.StepResult{Producer: "A", Outcome: shedengine.Done, Next: "B", State: st, Reason: reason, History: historyOf(history)})
		fx.setStatus("B", st, history)
		return nil
	}
}

// yielding returns a child whose step yielded: it succeeded and left the status file running at the row it found.
func yielding() childScript {
	return func(fx *loopFixture, traceID string, _ ChildRequest) error {
		fx.writeSuccess(traceID, shedengine.StepResult{Producer: "A", Outcome: shedengine.Yield, Next: "A", State: shedengine.StateRunning, History: historyOf(0)})
		return nil
	}
}

// failing returns a child whose step ended in an error of kind, leaving the status file running.
func failing(kind, transient, msg string) childScript {
	return func(fx *loopFixture, traceID string, _ ChildRequest) error {
		fx.writeError(traceID, kind, transient, msg)
		return nil
	}
}

// childArgvs lists the command line of each request.
func childArgvs(requests []ChildRequest) [][]string {
	var argvs [][]string
	for _, req := range requests {
		argvs = append(argvs, req.Argv)
	}
	return argvs
}

// fakeClock is a clock whose Sleep advances it at once, so a watch of minutes runs in no time.
// Sleep advances the awake reading with wall time,
// and asleep moves wall time alone, the way a machine suspend does.
// onAdvance, when set, runs after each advance with the time elapsed since the clock's start.
type fakeClock struct {
	mu        sync.Mutex
	start     time.Time
	now       time.Time
	awake     time.Duration
	sleeps    int
	onAdvance func(elapsed time.Duration)
}

// newFakeClock returns a clock at a fixed start time with a zero awake reading.
func newFakeClock() *fakeClock {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &fakeClock{start: start, now: start}
}

// Now returns the wall-time reading.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Sleep advances the wall and awake readings by delay without blocking.
func (c *fakeClock) Sleep(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.now = c.now.Add(delay)
	c.awake += delay
	c.sleeps++
	elapsed := c.now.Sub(c.start)
	hook := c.onAdvance
	c.mu.Unlock()
	if hook != nil {
		hook(elapsed)
	}
	return ctx.Err()
}

// Awake returns the awake-clock reading, which a machine sleep does not advance.
func (c *fakeClock) Awake() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.awake
}

// asleep moves wall time by d alone.
func (c *fakeClock) asleep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// sleepCount returns the number of sleeps that advanced the clock.
func (c *fakeClock) sleepCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sleeps
}

// hangingChild is a child step that never exits until it is released.
// Kill releases it, as does the test,
// and Quit does when exitOnQuit is set.
type hangingChild struct {
	exitOnQuit bool
	mu         sync.Mutex
	calls      []string
	exit       chan struct{}
	once       sync.Once
}

// newHangingChild returns an unreleased child with the given exitOnQuit.
func newHangingChild(exitOnQuit bool) *hangingChild {
	return &hangingChild{exitOnQuit: exitOnQuit, exit: make(chan struct{})}
}

// release lets the child exit; repeated calls are safe.
func (c *hangingChild) release() { c.once.Do(func() { close(c.exit) }) }

// record appends call to the recorded calls.
func (c *hangingChild) record(call string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, call)
}

// Wait blocks until the child is released and returns a "signal: killed" error.
func (c *hangingChild) Wait() error {
	<-c.exit
	return errors.New("signal: killed")
}

// Quit records "quit" and releases the child when exitOnQuit is set.
func (c *hangingChild) Quit() error {
	c.record("quit")
	if c.exitOnQuit {
		c.release()
	}
	return nil
}

// Kill records "kill" and releases the child.
func (c *hangingChild) Kill() error {
	c.record("kill")
	c.release()
	return nil
}

func (c *hangingChild) Record() proc.TreeRecord { return proc.TreeRecord{PID: 4242, PGID: 4242} }

// recorded returns a copy of the calls recorded so far, in order.
func (c *hangingChild) recorded() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

// waitWorld is a loop fixture armed for the waiter.
// Spawning starts the detached half beside the waiter,
// and waiting records its sleeps.
type waitWorld struct {
	*loopFixture
	mu     sync.Mutex
	sleeps []time.Duration
	// onSleep, when set, runs in the waiter at each wait with the 1-based number of the wait.
	onSleep func(call int)
	// onSleepEnded reports that an onSleep call ended its goroutine instead of returning.
	onSleepEnded bool
	// events is the watch on the loop's files.
	events chan struct{}
	// cut makes the wait it is set in last until its context ends.
	cut bool
	// spawned lists the loop ids the fake spawn started.
	spawned []string
	exits   sync.WaitGroup
}

// newWaitWorld returns a world whose loop plays scripts in order.
// The test's cleanup waits for every detached half the world spawned.
func newWaitWorld(t *testing.T, scripts ...childScript) *waitWorld {
	t.Helper()
	w := &waitWorld{loopFixture: newLoopFixture(t, scripts...), events: make(chan struct{})}
	if err := os.MkdirAll(w.stepsDir, 0o755); err != nil {
		t.Fatalf("create the steps directory: %v", err)
	}
	w.spec.Loop.Spawn = w.spawnDetached
	w.spec.Loop.Sleep = w.sleep
	w.spec.Loop.Watch = func(string, ...string) (<-chan struct{}, func(), error) {
		return w.events, func() {}, nil
	}
	t.Cleanup(w.exits.Wait)
	return w
}

// fileEvent delivers a file event that cuts the current wait short; only onSleep may call it.
func (w *waitWorld) fileEvent() {
	w.events <- struct{}{}
	w.cut = true
}

// loopIDOf returns the loop id a spawned keeper's or loop's command line carries.
func loopIDOf(argv []string) string {
	for _, arg := range argv {
		for _, flag := range []string{LoopKeeperFlag, LoopDetachedFlag} {
			if id, found := strings.CutPrefix(arg, "--"+flag+"="); found {
				return id
			}
		}
	}
	return ""
}

// spawnDetached is the fake Spawn: it starts the detached half without waiting for it,
// and returns a channel that closes when that half returns.
func (w *waitWorld) spawnDetached(argv []string) (<-chan struct{}, error) {
	w.mu.Lock()
	w.spawned = append(w.spawned, loopIDOf(argv))
	w.mu.Unlock()
	done := make(chan struct{})
	w.exits.Add(1)
	go func() {
		defer w.exits.Done()
		defer close(done)
		w.runDetached(argv)
	}()
	return done, nil
}

// runDetached runs the loop process of the loop argv names to its end.
// A keeper's command line runs the loop process the keeper would start, since the fake spawn stands in for the keeper.
func (w *waitWorld) runDetached(argv []string) {
	clihelp.Execute(stepCmd(stepTexts(), w.spec), io.Discard, detachedArgs(loopIDOf(argv)))
}

// sleep is the fake Sleep: it records the wait and yields for a millisecond so the loops beside the waiter progress.
func (w *waitWorld) sleep(ctx context.Context, delay time.Duration) error {
	w.mu.Lock()
	w.sleeps = append(w.sleeps, delay)
	call := len(w.sleeps)
	ended := w.onSleepEnded
	w.mu.Unlock()
	if !ended && w.onSleep != nil {
		// A failing helper ends its goroutine, and the wait runs on one whose result its reader needs.
		completed := make(chan bool, 1)
		go func() {
			finished := false
			defer func() { completed <- finished }()
			w.onSleep(call)
			finished = true
		}()
		if ended = !<-completed; ended {
			w.mu.Lock()
			w.onSleepEnded = true
			w.mu.Unlock()
		}
	}
	// Every later wait fails too, since a wait cut short by a change drops its error.
	if ended {
		return errors.New("the test's onSleep ended early")
	}
	if w.cut {
		w.cut = false
		<-ctx.Done()
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Millisecond):
		return nil
	}
}

// recordedSleeps returns a copy of the waits recorded so far, in order.
func (w *waitWorld) recordedSleeps() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]time.Duration(nil), w.sleeps...)
}

// spawnedIDs returns a copy of the loop ids spawned so far, in order.
func (w *waitWorld) spawnedIDs() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.spawned...)
}

// waitFor runs `step --until-stop` over spec and decodes the envelope it printed;
// it is safe to call from a goroutine.
func waitFor(spec *Spec) (map[string]any, int, error) {
	var buf bytes.Buffer
	code := clihelp.Execute(stepCmd(stepTexts(), spec), &buf, []string{"--" + UntilStopFlag})
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	var env map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &env); err != nil {
		return nil, code, errors.New("decode envelope from " + buf.String() + ": " + err.Error())
	}
	return env, code, nil
}

// wait runs `step --until-stop` over the world's spec and decodes the envelope it printed;
// it must be called from the test's goroutine.
func (w *waitWorld) wait() (map[string]any, int) {
	w.t.Helper()
	env, code, err := waitFor(w.spec)
	if err != nil {
		w.t.Fatal(err)
	}
	return env, code
}

// envelopeAt returns a halted loop's envelope describing st.
func envelopeAt(st shedengine.Status) []byte {
	var buf bytes.Buffer
	obj := loopObject{Stop: LoopStopHalted, CurrentProducer: st.CurrentProducer, HistoryLength: len(st.History), State: string(st.State)}
	output.Ok(&buf, loopEnvelope(map[string]any{"run_id": "run-1"}, obj))
	return buf.Bytes()
}

// liveLoop is a loop the test plays by hand: it holds the loop lock and has recorded itself in the pid file.
type liveLoop struct {
	w    *waitWorld
	id   string
	held *lock.FileLock
}

// startLiveLoop returns a live loop under id, which holds the loop lock until it finishes or the test ends.
func (w *waitWorld) startLiveLoop(id string) *liveLoop {
	w.t.Helper()
	held, locked, err := lock.TryAcquireWriteLock(w.spec.Loop.LockPath)
	if err != nil || !locked {
		w.t.Fatalf("hold the loop lock = %v, locked %v; want held", err, locked)
	}
	l := &liveLoop{w: w, id: id, held: held}
	w.writePID(LoopPIDRecord{LoopID: id, Loop: proc.TreeRecord{PID: 1}})
	w.t.Cleanup(func() { _ = l.held.Release() })
	return l
}

// writePID stores rec as the loop's pid file.
func (w *waitWorld) writePID(rec LoopPIDRecord) {
	w.t.Helper()
	if err := WriteLoopPIDRecord(w.spec.Loop.PIDPath, rec); err != nil {
		w.t.Fatalf("write the pid file: %v", err)
	}
}

// finish ends the live loop the way a real one ends: envelope first, then the pid file, then the lock.
func (l *liveLoop) finish(envelope []byte) {
	l.w.t.Helper()
	if err := writeLoopEnvelopeFile(l.w.spec.Loop.EnvelopePath, l.id, envelope); err != nil {
		l.w.t.Fatalf("write the loop envelope: %v", err)
	}
	_ = os.Remove(l.w.spec.Loop.PIDPath)
	_ = l.held.Release()
}

// fileExists reports whether a file or directory exists at path.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// assertNoFailedWrite checks the status file was not written failed.
func (w *waitWorld) assertNotFailed() {
	w.t.Helper()
	if st := w.readStatus(); st.State == shedengine.StateFailed {
		w.t.Errorf("status state = failed (%q); want it left alone", st.Error)
	}
}

// finishAt ends the live loop on the call-th wait with a halted envelope describing a blocked run.
func finishAt(w *waitWorld, live *liveLoop, call, want int) {
	if call != want {
		return
	}
	w.setStatus("B", shedengine.StateBlocked, 1)
	live.finish(envelopeAt(w.readStatus()))
}

// runSecondWaiter runs a later invocation to its end.
func runSecondWaiter(t *testing.T, spec *Spec) {
	t.Helper()
	if _, _, err := waitFor(spec); err != nil {
		t.Fatal(err)
	}
}

// deadLoopWorld returns a world whose last loop died: the lock is free and its pid file stays.
// The recorded producer and history differ from the status file's, as after a step moved the run.
func deadLoopWorld(t *testing.T) *waitWorld {
	t.Helper()
	w := newWaitWorld(t)
	w.setStatus("B", shedengine.StateRunning, 1)
	w.writePID(LoopPIDRecord{LoopID: "dead-1", Child: proc.TreeRecord{PID: 4242}, CurrentProducer: "A", HistoryLength: 0})
	return w
}

// assertLoopExited checks env is the interrupted loop-exited stop and the status file records it.
func assertLoopExited(t *testing.T, w *waitWorld, env map[string]any, code int) {
	t.Helper()
	assertLoopStop(t, w, env, code, "loop-exited")
}

// assertLoopStop checks env is the interrupted stop of cause and the status file records it.
// Only a stop of cause loop-ended-by-lym carries deliberate_stop.
func assertLoopStop(t *testing.T, w *waitWorld, env map[string]any, code int, cause string) {
	t.Helper()
	deliberate := cause == "loop-ended-by-lym"
	wayForward := "read loop.trace_copy and loop.stderr_path, apply the interrupted rule under loop.interrupt_policy, then re-run lym shed step run-1 --until-stop"
	if deliberate {
		wayForward = "lym ended the loop on purpose, so re-run lym shed step run-1 --until-stop only when the run is meant to go on"
	}
	// The teardown's mark stays in the pid file,
	// and no re-run steps such a run.
	if record, found, err := ReadLoopPIDRecord(w.spec.Loop.PIDPath); err == nil && found && record.LoopID == TeardownLoopID {
		wayForward = "no re-run steps the run, since no loop runs until the pair is removed"
	}
	wantError := "shedverbs: step " + w.readStatus().CurrentProducer + " interrupted (" + cause + "); way forward: " + wayForward
	loop := loopOf(t, env)
	if code != 1 || env["kind"] != KindInterrupted || env["error"] != wantError || loop["stop"] != string(LoopStopInterrupted) {
		t.Errorf("exit/kind/error/stop = %d/%v/%v/%v; want the interrupted %s stop", code, env["kind"], env["error"], loop["stop"], cause)
	}
	if st := w.readStatus(); st.State != shedengine.StateFailed || st.Error != wantError {
		t.Errorf("status state/error = %s/%q; want failed with the stop's text", st.State, st.Error)
	}
	if got, set := loop["deliberate_stop"]; set != deliberate || (set && got != true) {
		t.Errorf("loop deliberate_stop = %v, present %v; want present and true only for a deliberate stop (%v)", got, set, deliberate)
	}
}
