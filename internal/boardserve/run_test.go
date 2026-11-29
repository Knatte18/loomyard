// run_test.go pins the board server's lifecycle, driven in process.
// It covers the lock, state, launcher and log, the exits and the watch loop.
// The clock and the event source are injected, so no test waits out a production interval.

package boardserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runTimeout bounds each wait a test makes on the server, so a stalled server fails the test instead of hanging it.
const runTimeout = 30 * time.Second

// idleBound is the idle bound the tests inject.
const idleBound = time.Minute

// tokenPattern matches a token of 128 bits as 32 lower-case hex characters.
var tokenPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// TestRun drives Run in process over a loopback port, with an injected clock, watch, replacement check and registration.
func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("LiveIsFalseWithoutStateDirectory", liveIsFalseWithoutStateDirectory)
	t.Run("HeldLockRefusesWithErrRunning", heldLockRefusesWithErrRunning)
	t.Run("LeftoverFilesAreReplaced", leftoverFilesAreReplaced)
	t.Run("LiveTracksTheServer", liveTracksTheServer)
	t.Run("IdleExitFreesTheLock", idleExitFreesTheLock)
	t.Run("IdleBoundCountsFromTheLastAPIRequest", idleBoundCountsFromTheLastAPIRequest)
	t.Run("ReplacedEndsTheServer", replacedEndsTheServer)
	t.Run("WriteInFlightCompletesBeforeExit", writeInFlightCompletesBeforeExit)
	t.Run("WaitingPollAnswersUnchangedAtExit", waitingPollAnswersUnchangedAtExit)
	t.Run("ChangeWakesWaitingPollThroughWatch", changeWakesWaitingPollThroughWatch)
	t.Run("ChangeWakesWaitingPollThroughTimer", changeWakesWaitingPollThroughTimer)
	t.Run("WatchWaitDoublesToItsCeilingAndAChangeResetsIt", watchWaitDoublesAndResets)
}

// watchWaitDoublesAndResets checks the watch loop's timer waits over an unchanged board, then after a change.
func watchWaitDoublesAndResets(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.start(t)
	timer := f.awaitTimer(t, r)
	if got := f.clock.lastWait(); got != time.Second {
		t.Fatalf("first wait = %s; want 1s", got)
	}
	for _, want := range []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second} {
		timer <- testClock()
		timer = f.awaitTimer(t, r)
		if got := f.clock.lastWait(); got != want {
			t.Fatalf("wait over an unchanged board = %s; want %s", got, want)
		}
	}
	f.changeBoard(t)
	timer <- testClock()
	f.awaitTimer(t, r)
	if got := f.clock.lastWait(); got != time.Second {
		t.Errorf("wait after a change = %s; want 1s", got)
	}

	r.cancel()
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
}

// liveIsFalseWithoutStateDirectory checks a missing state directory reads as no server.
// It also checks the read creates nothing.
func liveIsFalseWithoutStateDirectory(t *testing.T) {
	t.Parallel()
	paths := Paths(filepath.Join(t.TempDir(), "absent"))
	live, err := Live(paths)
	if err != nil || live {
		t.Errorf("Live = %v, %v; want false, nil", live, err)
	}
	if _, err := os.Stat(paths.Dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Live left %s behind", paths.Dir)
	}
}

// heldLockRefusesWithErrRunning checks Run returns ErrRunning under a held lock.
// It also checks Run writes neither the state nor the log.
func heldLockRefusesWithErrRunning(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	held, acquired, err := lock.TryAcquireWriteLock(f.paths.Lock)
	if err != nil || !acquired {
		t.Fatalf("hold the lock: acquired %v, err %v", acquired, err)
	}
	defer func() { _ = held.Release() }()

	if err := Run(context.Background(), f.options()); !errors.Is(err, ErrRunning) {
		t.Fatalf("Run = %v; want ErrRunning", err)
	}
	if _, err := os.Stat(f.paths.State); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Run wrote a state file under a held lock")
	}
	if info, err := os.Stat(f.paths.Log); err != nil || info.Size() != 0 {
		t.Errorf("Run wrote to the log under a held lock")
	}
	if f.registered != 0 {
		t.Errorf("Register was called %d times under a held lock; want none", f.registered)
	}
}

// leftoverFilesAreReplaced checks a leftover state file and log are replaced.
// The state names this process, a 128-bit token and a port that answers the token.
// The log opens with the pid.
// Register is called once.
// The launcher names the loopback address with the token after its fragment.
func leftoverFilesAreReplaced(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := os.WriteFile(f.paths.State, []byte(`{"pid":1,"port":2,"token":"old","extra":true}`), 0o600); err != nil {
		t.Fatalf("write the leftover state: %v", err)
	}
	if err := os.WriteFile(f.paths.Log, []byte("old line\n"), 0o600); err != nil {
		t.Fatalf("write the leftover log: %v", err)
	}
	leftover, found, err := ReadState(f.paths)
	if err != nil || !found || leftover != (State{PID: 1, Port: 2, Token: "old"}) {
		t.Fatalf("ReadState over the leftover = %+v, found %v, err %v; want pid 1, port 2, token old", leftover, found, err)
	}

	r := f.start(t)
	f.awaitTimer(t, r)
	state, found, err := ReadState(f.paths)
	if err != nil || !found {
		t.Fatalf("ReadState while serving: found %v, err %v", found, err)
	}
	if state.PID != os.Getpid() {
		t.Errorf("state pid = %d; want %d", state.PID, os.Getpid())
	}
	if !tokenPattern.MatchString(state.Token) {
		t.Errorf("state token %q is not 32 lower-case hex characters", state.Token)
	}
	if !Probe(state.Port, state.Token) {
		t.Errorf("Probe on port %d refused the state's token", state.Port)
	}
	checkOwnerOnly(t, f.paths.State)

	logText, err := os.ReadFile(f.paths.Log)
	if err != nil {
		t.Fatalf("read the log: %v", err)
	}
	if !strings.HasPrefix(string(logText), fmt.Sprintf("lym board serve pid %d\n", os.Getpid())) || strings.Contains(string(logText), "old line") {
		t.Errorf("log = %q; want it to open with this process's pid and hold no leftover line", logText)
	}

	launcher, err := WriteLauncher(f.paths, state.Port, state.Token)
	if err != nil {
		t.Fatalf("WriteLauncher: %v", err)
	}
	page, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatalf("read the launcher: %v", err)
	}
	if want := PageAddress(state.Port) + "#t=" + state.Token; !strings.Contains(string(page), want) {
		t.Errorf("launcher does not hold the address %q", want)
	}
	if strings.Contains(string(page), "localhost") {
		t.Errorf("launcher names localhost; want the loopback address")
	}
	checkOwnerOnly(t, launcher)

	r.cancel()
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
	if f.registered != 1 {
		t.Errorf("Register was called %d times; want 1", f.registered)
	}
}

// liveTracksTheServer checks Live reads the lock as held while Run serves, and free after Run returns.
func liveTracksTheServer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.start(t)
	f.awaitTimer(t, r)
	if live, err := Live(f.paths); err != nil || !live {
		t.Errorf("Live while serving = %v, %v; want true", live, err)
	}
	r.cancel()
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
	if live, err := Live(f.paths); err != nil || live {
		t.Errorf("Live after Run = %v, %v; want false", live, err)
	}
}

// idleExitFreesTheLock checks the server exits with nil once no API request has come for the idle bound.
// It also checks the exit frees the server's lock.
func idleExitFreesTheLock(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.start(t)
	timer := f.awaitTimer(t, r)
	exit := testClock().Add(idleBound)
	f.clock.set(exit)
	timer <- exit
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil at the idle exit", err)
	}
	if live, err := Live(f.paths); err != nil || live {
		t.Errorf("Live after the idle exit = %v, %v; want false", live, err)
	}
}

// idleBoundCountsFromTheLastAPIRequest checks the idle bound counts from the last request.
func idleBoundCountsFromTheLastAPIRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.start(t)
	timer := f.awaitTimer(t, r)

	request := testClock().Add(idleBound / 2)
	f.clock.set(request)
	if status, _, err := fetch(f.paths, http.MethodGet, routeBoard, "", nil); err != nil || status != http.StatusOK {
		t.Fatalf("GET %s = %d, %v; want 200", routeBoard, status, err)
	}

	// A wake a full bound after the start finds the request half a bound old, so the server serves on.
	woke := testClock().Add(idleBound)
	f.clock.set(woke)
	timer <- woke
	timer = f.awaitTimer(t, r)

	exit := request.Add(idleBound)
	f.clock.set(exit)
	timer <- exit
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil once the bound passes from the request", err)
	}
}

// replacedEndsTheServer checks a replaced binary ends the server with nil.
func replacedEndsTheServer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.start(t)
	timer := f.awaitTimer(t, r)
	f.replaced.Store(true)
	timer <- testClock()
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil after the replacement", err)
	}
}

// writeInFlightCompletesBeforeExit checks an idle exit does not cut off a write held inside the board's write section.
// The server's lock is free while the write waits.
// The write answers 200 once the board's lock frees, and Run returns only after it.
func writeInFlightCompletesBeforeExit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.start(t)
	timer := f.awaitTimer(t, r)

	boardLockPath, err := fabricengine.BoltLockPath(f.dir, fabricengine.BoardWriteLockFile)
	if err != nil {
		t.Fatalf("board lock path: %v", err)
	}
	boardLock, err := lock.AcquireWriteLock(boardLockPath)
	if err != nil {
		t.Fatalf("hold the board lock: %v", err)
	}
	body := writeBody(t, opEdit, "alpha", map[string]any{"title": "Edited"}, currentRevision(t, f.board, "alpha"))
	answered := f.startRequest(t, http.MethodPost, routeWrite, body, map[string]string{"Content-Type": "application/json"})

	exit := testClock().Add(idleBound)
	f.clock.set(exit)
	timer <- exit
	awaitFree(t, f.paths)

	select {
	case got := <-answered:
		t.Fatalf("the write answered %d while the board's lock was held", got.status)
	default:
	}
	select {
	case err := <-r.done:
		t.Fatalf("Run returned before the write completed: %v", err)
	default:
	}

	if err := boardLock.Release(); err != nil {
		t.Fatalf("release the board lock: %v", err)
	}
	got := awaitReply(t, answered)
	if got.err != nil || got.status != http.StatusOK {
		t.Errorf("write = %d, %v: %s; want 200", got.status, got.err, got.body)
	}
	if !strings.Contains(boardJSON(t, f.dir), "Edited") {
		t.Errorf("board.json does not hold the edit")
	}
	if err := expectExit(t, r); err != nil {
		t.Errorf("Run = %v; want nil", err)
	}
}

// waitingPollAnswersUnchangedAtExit checks a waiting poll answers "unchanged" once the server drains.
func waitingPollAnswersUnchangedAtExit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.start(t)
	timer := f.awaitTimer(t, r)
	revision, err := boardengine.BoardRevision(f.dir)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}
	answered := f.startRequest(t, http.MethodGet, routeBoard+"?after="+revision, "", nil)

	exit := testClock().Add(idleBound)
	f.clock.set(exit)
	timer <- exit
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
	got := awaitReply(t, answered)
	var body struct {
		Unchanged bool `json:"unchanged"`
	}
	if err := json.Unmarshal([]byte(got.body), &body); got.err != nil || err != nil || got.status != http.StatusOK || !body.Unchanged {
		t.Errorf("poll = %d %s, %v; want unchanged at once", got.status, got.body, got.err)
	}
}

// changeWakesWaitingPollThroughWatch checks an event on board.json wakes a waiting poll with the new projection.
// An event inside the floor reads nothing until the floor timer fires, and the loop's regular timer never fires.
func changeWakesWaitingPollThroughWatch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.start(t)
	f.awaitTimer(t, r)
	before, err := boardengine.BoardRevision(f.dir)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}
	answered := f.startRequest(t, http.MethodGet, routeBoard+"?after="+before, "", nil)

	f.changeBoard(t)
	f.events <- fswatch.Event{Name: boardengine.BoardFileRel(), Op: "write"}
	floor := f.awaitTimer(t, r)
	if got := f.clock.lastWait(); got != time.Second {
		t.Errorf("floor wait = %s; want 1s with no time passed since the last wake", got)
	}
	// A wake calls Replaced before it reads the board.
	if got := f.checks.Load(); got != 0 {
		t.Errorf("the loop woke %d times before the floor timer fired; want none", got)
	}
	select {
	case got := <-answered:
		t.Fatalf("the poll answered %d before the floor timer fired", got.status)
	default:
	}
	floor <- testClock()
	checkChangedPoll(t, awaitReply(t, answered), before)

	r.cancel()
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
}

// changeWakesWaitingPollThroughTimer checks the timer alone wakes a waiting poll when the watch fails.
func changeWakesWaitingPollThroughTimer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.watchFails = true
	r := f.start(t)
	timer := f.awaitTimer(t, r)
	before, err := boardengine.BoardRevision(f.dir)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}
	answered := f.startRequest(t, http.MethodGet, routeBoard+"?after="+before, "", nil)

	f.changeBoard(t)
	timer <- testClock()
	checkChangedPoll(t, awaitReply(t, answered), before)

	r.cancel()
	if err := expectExit(t, r); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
}

// runFixture is one board with the state paths, the log and the injected seams a Run takes.
type runFixture struct {
	board      *boardengine.Board
	dir        string
	paths      StatePaths
	clock      *fakeClock
	events     chan fswatch.Event
	log        *os.File
	watchFails bool
	replaced   atomic.Bool
	// checks counts the calls of Replaced.
	checks     atomic.Int32
	registered int
}

// newFixture returns a fresh board, state directory and log for one test.
func newFixture(t *testing.T) *runFixture {
	t.Helper()
	board, dir := newBoard(t)
	paths := Paths(t.TempDir())
	if err := os.MkdirAll(paths.Dir, 0o755); err != nil {
		t.Fatalf("create the state directory: %v", err)
	}
	log, err := os.OpenFile(paths.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open the log: %v", err)
	}
	t.Cleanup(func() { _ = log.Close() })
	return &runFixture{
		board:  board,
		dir:    dir,
		paths:  paths,
		clock:  newFakeClock(),
		events: make(chan fswatch.Event),
		log:    log,
	}
}

// options returns the Options a Run takes from the fixture.
func (f *runFixture) options() Options {
	return Options{
		Paths:     f.paths,
		Board:     f.board,
		BoardPath: f.dir,
		LockWait:  10 * time.Millisecond,
		IdleBound: idleBound,
		PollBound: time.Minute,
		Log:       f.log,
		Register: func() error {
			f.registered++
			return nil
		},
		Replaced: func() bool {
			f.checks.Add(1)
			return f.replaced.Load()
		},
		Watch: f.watch,
		Now:   f.clock.Now,
		After: f.clock.After,
	}
}

// watch is the injected event source.
// It fails when the fixture says so, and otherwise delivers the events the test sends.
func (f *runFixture) watch(string, ...string) (EventSource, error) {
	if f.watchFails {
		return nil, errors.New("no file events in this test")
	}
	return fakeSource{events: f.events}, nil
}

// running is one Run in progress: its result, and the cancel that ends its context.
type running struct {
	done   chan error
	cancel context.CancelFunc
}

// start runs Run in a goroutine; the test's cleanup cancels it.
func (f *runFixture) start(t *testing.T) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- Run(ctx, f.options()) }()
	return &running{done: done, cancel: cancel}
}

// awaitTimer waits until the watch loop arms a timer, which it does once the server serves, and returns that timer.
func (f *runFixture) awaitTimer(t *testing.T, r *running) chan time.Time {
	t.Helper()
	select {
	case timer := <-f.clock.armed:
		return timer
	case err := <-r.done:
		t.Fatalf("Run returned before the watch loop armed a timer: %v", err)
	case <-time.After(runTimeout):
		t.Fatalf("the watch loop armed no timer within %s", runTimeout)
	}
	return nil
}

// startRequest sends one request to the server in a goroutine.
// It returns the channel the answer arrives on once the server has taken the request.
func (f *runFixture) startRequest(t *testing.T, method, path, body string, headers map[string]string) chan reply {
	t.Helper()
	reads := f.clock.readCount()
	answered := make(chan reply, 1)
	go func() {
		status, text, err := fetch(f.paths, method, path, body, headers)
		answered <- reply{status: status, body: text, err: err}
	}()
	f.awaitRead(t, reads)
	return answered
}

// awaitRead waits until the clock has been read after reads times, which the server does as it takes a request.
func (f *runFixture) awaitRead(t *testing.T, reads int) {
	t.Helper()
	deadline := time.Now().Add(runTimeout)
	for f.clock.readCount() <= reads {
		if time.Now().After(deadline) {
			t.Fatalf("the server took no request within %s", runTimeout)
		}
		time.Sleep(time.Millisecond)
	}
}

// changeBoard writes a new entry to the board, as another writer would, so the board's revision changes.
func (f *runFixture) changeBoard(t *testing.T) {
	t.Helper()
	if _, err := f.board.UpsertTaskReporting(map[string]any{"slug": "gamma", "title": "Gamma", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("create gamma: %v", err)
	}
}

// fakeClock is the injected clock.
// Now returns the time the test sets and counts its reads, and After hands the watch loop a timer the test fires.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	reads int
	wait  time.Duration
	armed chan chan time.Time
}

// newFakeClock returns a clock that reads testClock's time.
func newFakeClock() *fakeClock {
	return &fakeClock{now: testClock(), armed: make(chan chan time.Time, 64)}
}

// Now returns the clock's time and counts the read.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	return c.now
}

// After returns a timer the test fires, and hands it to the test through armed.
func (c *fakeClock) After(wait time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.wait = wait
	c.mu.Unlock()
	timer := make(chan time.Time, 1)
	c.armed <- timer
	return timer
}

// lastWait returns the duration of the timer armed last.
func (c *fakeClock) lastWait() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.wait
}

// set sets the time Now returns.
func (c *fakeClock) set(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// readCount returns how many times Now has been read.
func (c *fakeClock) readCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

// fakeSource is the event source the injected watch returns; the test sends its events.
type fakeSource struct {
	events chan fswatch.Event
}

// Events returns the channel the test sends events on.
func (s fakeSource) Events() <-chan fswatch.Event {
	return s.events
}

// Close does nothing, since the test owns the channel.
func (s fakeSource) Close() error {
	return nil
}

// reply is one answer a request in flight received.
type reply struct {
	status int
	body   string
	err    error
}

// fetch sends one request to the server whose state file paths names, with its token, and returns the status and body.
func fetch(paths StatePaths, method, path, body string, headers map[string]string) (int, string, error) {
	state, found, err := ReadState(paths)
	if err != nil {
		return 0, "", err
	}
	if !found {
		return 0, "", errors.New("no state file")
	}
	request, err := http.NewRequest(method, serverURL(state.Port, path), strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	request.Header.Set("Authorization", bearerScheme+state.Token)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, "", err
	}
	return response.StatusCode, string(data), nil
}

// awaitReply waits for an answer, failing the test when none arrives within runTimeout.
func awaitReply(t *testing.T, answered chan reply) reply {
	t.Helper()
	select {
	case got := <-answered:
		return got
	case <-time.After(runTimeout):
		t.Fatalf("no answer within %s", runTimeout)
	}
	return reply{}
}

// awaitFree polls Live until it reads the lock free, the one signal a server's lock release leaves.
func awaitFree(t *testing.T, paths StatePaths) {
	t.Helper()
	deadline := time.Now().Add(runTimeout)
	for {
		live, err := Live(paths)
		if err != nil {
			t.Fatalf("Live: %v", err)
		}
		if !live {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server held its lock for %s after its exit began", runTimeout)
		}
		time.Sleep(time.Millisecond)
	}
}

// expectExit waits for Run to return and returns its error.
func expectExit(t *testing.T, r *running) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(runTimeout):
		t.Fatalf("Run did not return within %s", runTimeout)
	}
	return nil
}

// checkChangedPoll checks a poll answered a change.
// The change is a projection holding the entry gamma, at a revision other than before.
func checkChangedPoll(t *testing.T, got reply, before string) {
	t.Helper()
	if got.err != nil || got.status != http.StatusOK {
		t.Fatalf("poll = %d, %v: %s; want 200", got.status, got.err, got.body)
	}
	var body struct {
		Unchanged bool                  `json:"unchanged"`
		Revision  string                `json:"revision"`
		Board     boardengine.BoardView `json:"board"`
	}
	if err := json.Unmarshal([]byte(got.body), &body); err != nil {
		t.Fatalf("decode the poll: %v", err)
	}
	if body.Unchanged || body.Revision == before {
		t.Errorf("poll unchanged %v at revision %q; want the change", body.Unchanged, body.Revision)
	}
	if !hasEntry(body.Board, "gamma") {
		t.Errorf("the projection holds no entry gamma")
	}
}

// checkOwnerOnly checks the file at path holds mode 0600 where the mode bits apply.
func checkOwnerOnly(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("%s mode = %o; want 600", path, got)
	}
}
