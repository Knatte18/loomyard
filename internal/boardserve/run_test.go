// run_test.go drives Run in process over a loopback port, with an injected clock, replacement flag and watch.
// It covers the lock, the state and log files, the idle, replacement and drain exits, and the two ways a poll wakes.

package boardserve

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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

const (
	// testIdleBound is the idle bound a test server runs with.
	testIdleBound = 30 * time.Minute
	// testPollBound is the long-poll bound a test server runs with; the tests end polls through the idle bound instead.
	testPollBound = 10 * time.Second
)

// TestRun drives Run through its lock, state, log, exits and wake-ups.
func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("LiveReadsMissingDirectoryAsNoServer", liveReadsMissingDirectoryAsNoServer)
	t.Run("ErrRunningWhenTheLockIsHeld", errRunningWhenTheLockIsHeld)
	t.Run("ReplacesLeftoverStateAndLog", replacesLeftoverStateAndLog)
	t.Run("ServesUntilTheIdleBound", servesUntilTheIdleBound)
	t.Run("IdleBoundCountsFromTheLastRequest", idleBoundCountsFromTheLastRequest)
	t.Run("ExitsWhenTheBinaryIsReplaced", exitsWhenTheBinaryIsReplaced)
	t.Run("WriteInFlightCompletesBeforeExit", writeInFlightCompletesBeforeExit)
	t.Run("WaitingPollAnswersUnchangedOnExit", waitingPollAnswersUnchangedOnExit)
	t.Run("FileWatchWakesWaitingPoll", fileWatchWakesWaitingPoll)
	t.Run("TimerWakesWaitingPollWhenWatchFails", timerWakesWaitingPollWhenWatchFails)
	t.Run("FileEventsKeepTheFloor", fileEventsKeepTheFloor)
	t.Run("TimerBacksOffWhileTheBoardHolds", timerBacksOffWhileTheBoardHolds)
}

// fileEventsKeepTheFloor checks that an event arriving right after a read waits for the floor before the next read.
// The watch observes a directory of its own, so only the test's events reach the server.
func fileEventsKeepTheFloor(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	eventDir := t.TempDir()
	run.opts.Watch = func(_ string, names ...string) (*fswatch.Watcher, error) {
		return fswatch.Watch(eventDir, names...)
	}
	sendEvent := func() {
		staged := filepath.Join(t.TempDir(), "staged")
		writeTestFile(t, staged, "event")
		if err := os.Rename(staged, filepath.Join(eventDir, "board.json")); err != nil {
			t.Fatalf("send a board event: %v", err)
		}
	}
	startRun(t, run.opts)
	state := awaitServing(t, run.opts.Paths)
	revisionServed := func() string {
		var answer projectionAnswer
		got := awaitReply(t, sendAsync(state, http.MethodGet, routeBoard, nil))
		if err := json.Unmarshal(got.body, &answer); err != nil {
			t.Fatalf("decode the projection %q: %v", got.body, err)
		}
		return answer.Revision
	}
	before := revisionServed()

	awaitArms(t, run.clock, 1)
	run.clock.Advance(watchFloor)
	sendEvent()
	awaitArms(t, run.clock, 2)
	mustUpsert(t, run.opts.Board, map[string]any{"slug": "zeta", "kind": boardengine.KindTask, "title": "Zeta", "labels": []string{"bug"}})
	sendEvent()
	awaitArms(t, run.clock, 3)

	if got := revisionServed(); got != before {
		t.Errorf("the second event was read before the floor passed")
	}
	if waits := run.clock.Waits(); waits[2] != watchFloor {
		t.Errorf("the second event waits %s; want the floor %s", waits[2], watchFloor)
	}
	fireAndAwait(t, run.clock)
	if got := revisionServed(); got == before {
		t.Errorf("the second event was not read once the floor passed")
	}
}

// timerBacksOffWhileTheBoardHolds checks the watch timer's waits:
// they double from one second to eight while the board holds, and return to one second on a change.
func timerBacksOffWhileTheBoardHolds(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	startRun(t, run.opts)
	awaitServing(t, run.opts.Paths)

	awaitArms(t, run.clock, 1)
	for range 4 {
		fireAndAwait(t, run.clock)
	}
	mustUpsert(t, run.opts.Board, map[string]any{"slug": "zeta", "kind": boardengine.KindTask, "title": "Zeta", "labels": []string{"bug"}})
	fireAndAwait(t, run.clock)

	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second, time.Second}
	if got := run.clock.Waits(); !slices.Equal(got, want) {
		t.Errorf("timer waits = %v; want %v", got, want)
	}
}

// liveReadsMissingDirectoryAsNoServer checks that Live reads a missing state directory as no server and creates nothing.
func liveReadsMissingDirectoryAsNoServer(t *testing.T) {
	t.Helper()
	paths := Paths(t.TempDir())
	live, err := Live(paths)
	if err != nil || live {
		t.Fatalf("Live = %t, %v; want false, nil", live, err)
	}
	if _, err := os.Stat(paths.Dir); !os.IsNotExist(err) {
		t.Errorf("Live created %s; want nothing created", paths.Dir)
	}
}

// errRunningWhenTheLockIsHeld checks that a server finding the lock held exits with ErrRunning and writes nothing.
func errRunningWhenTheLockIsHeld(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	if err := os.MkdirAll(run.opts.Paths.Dir, 0o700); err != nil {
		t.Fatalf("create the state directory: %v", err)
	}
	held, err := lock.AcquireWriteLock(run.opts.Paths.Lock)
	if err != nil {
		t.Fatalf("hold the server lock: %v", err)
	}
	defer func() { _ = held.Release() }()

	if err := Run(context.Background(), run.opts); !errors.Is(err, ErrRunning) {
		t.Fatalf("Run = %v; want ErrRunning", err)
	}
	for _, path := range []string{run.opts.Paths.State, run.opts.Paths.Log} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s exists after a refused server; want none", path)
		}
	}
	if got := run.registered.Load(); got != 0 {
		t.Errorf("Register ran %d times for a refused server; want 0", got)
	}
}

// replacesLeftoverStateAndLog checks what a served run writes over a leftover state file and log.
// The new state names the run's pid and a token, and drops the leftover's unknown key.
// The log opens with the pid, and Register runs once.
// The files are owner-only, and the launcher opens a loopback address.
func replacesLeftoverStateAndLog(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	paths := run.opts.Paths
	writeTestFile(t, paths.State, `{"pid":1,"port":2,"token":"old","extra":true}`)
	writeTestFile(t, paths.Log, "old log\n")
	if left, found, err := ReadState(paths); err != nil || !found || left != (State{PID: 1, Port: 2, Token: "old"}) {
		t.Fatalf("ReadState over the leftover = %+v, %t, %v; want pid 1, port 2 and token old", left, found, err)
	}

	startRun(t, run.opts)
	state := awaitServing(t, paths)

	if state.PID != os.Getpid() {
		t.Errorf("state pid = %d; want the test process's %d", state.PID, os.Getpid())
	}
	if raw, err := hex.DecodeString(state.Token); err != nil || len(raw) != 16 {
		t.Errorf("token %q is not 128 bits of hex", state.Token)
	}
	stateBytes := readTestFile(t, paths.State)
	if bytes.Contains(stateBytes, []byte("extra")) {
		t.Errorf("the state file kept the leftover's unknown key")
	}
	logged := string(readTestFile(t, paths.Log))
	if first, _, _ := strings.Cut(logged, "\n"); first != fmt.Sprintf("lym board serve pid %d", os.Getpid()) {
		t.Errorf("the log's first line = %q; want the server's pid line", first)
	}
	if strings.Contains(logged, "old log") {
		t.Errorf("the log kept its leftover text")
	}
	if got := run.registered.Load(); got != 1 {
		t.Errorf("Register ran %d times; want 1", got)
	}
	if live, err := Live(paths); err != nil || !live {
		t.Errorf("Live while serving = %t, %v; want true", live, err)
	}

	launcher, err := WriteLauncher(paths, state.Port, state.Token)
	if err != nil {
		t.Fatalf("WriteLauncher: %v", err)
	}
	page := string(readTestFile(t, launcher))
	if !strings.Contains(page, PageAddress(state.Port)+"#t="+state.Token) {
		t.Errorf("the launcher does not open %s with the token in its fragment", PageAddress(state.Port))
	}
	if strings.Count(page, state.Token) != 1 || strings.Contains(page, "localhost") {
		t.Errorf("the launcher names the token more than once, or names localhost")
	}
	if runtime.GOOS != "windows" {
		assertMode(t, paths.State, 0o600)
		assertMode(t, launcher, 0o600)
	}
}

// servesUntilTheIdleBound checks that a server with no /api request exits nil once the idle bound passes.
// It also checks that the exit frees the server's lock.
func servesUntilTheIdleBound(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	served := startRun(t, run.opts)
	awaitServing(t, run.opts.Paths)
	if live, err := Live(run.opts.Paths); err != nil || !live {
		t.Fatalf("Live while serving = %t, %v; want true", live, err)
	}

	run.clock.Advance(testIdleBound)
	run.clock.Fire()
	if err := served.wait(t); err != nil {
		t.Fatalf("Run = %v; want nil after the idle exit", err)
	}
	if live, err := Live(run.opts.Paths); err != nil || live {
		t.Errorf("Live after the exit = %t, %v; want false", live, err)
	}
}

// idleBoundCountsFromTheLastRequest checks that the idle bound runs from the last /api request, not from the start.
func idleBoundCountsFromTheLastRequest(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	served := startRun(t, run.opts)
	state := awaitServing(t, run.opts.Paths)

	run.clock.Advance(testIdleBound - 10*time.Minute)
	if got := awaitReply(t, sendAsync(state, http.MethodGet, routeBoard, nil)); got.status != http.StatusOK {
		t.Fatalf("GET /api/board status = %d; want 200", got.status)
	}
	run.clock.Advance(15 * time.Minute)
	fireAndAwait(t, run.clock)
	if live, err := Live(run.opts.Paths); err != nil || !live {
		t.Fatalf("the server exited %s after the request, before the bound; Live = %t, %v", 15*time.Minute, live, err)
	}

	run.clock.Advance(15 * time.Minute)
	run.clock.Fire()
	if err := served.wait(t); err != nil {
		t.Fatalf("Run = %v; want nil once the bound passes from the request", err)
	}
}

// exitsWhenTheBinaryIsReplaced checks that a replaced binary ends the server with nil.
func exitsWhenTheBinaryIsReplaced(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	served := startRun(t, run.opts)
	awaitServing(t, run.opts.Paths)

	run.replaced.Store(true)
	run.clock.Fire()
	if err := served.wait(t); err != nil {
		t.Fatalf("Run = %v; want nil after a replaced binary", err)
	}
}

// writeInFlightCompletesBeforeExit checks that a write inside the write section finishes after the server's lock is free,
// and that Run returns only after the write has answered.
func writeInFlightCompletesBeforeExit(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	boardLockPath, err := fabricengine.BoltLockPath(run.boardPath, fabricengine.BoardWriteLockFile)
	if err != nil {
		t.Fatalf("board lock path: %v", err)
	}
	boardLock, err := lock.AcquireWriteLock(boardLockPath)
	if err != nil {
		t.Fatalf("hold the board's write lock: %v", err)
	}
	boardLockHeld := true
	releaseBoard := func() {
		if boardLockHeld {
			boardLockHeld = false
			_ = boardLock.Release()
		}
	}
	defer releaseBoard()

	served := startRun(t, run.opts)
	state := awaitServing(t, run.opts.Paths)
	body, err := json.Marshal(writeRequest{
		Op:       opEdit,
		Slug:     "alpha",
		Revision: revisionOf(t, run.opts.Board, "alpha"),
		Fields:   map[string]any{"title": "Alpha renamed"},
	})
	if err != nil {
		t.Fatalf("encode the write: %v", err)
	}
	before := run.clock.Reads()
	writes := sendAsync(state, http.MethodPost, routeWrite, body)
	awaitRequest(t, run.clock, before)

	run.clock.Advance(testIdleBound)
	run.clock.Fire()
	awaitNotLive(t, run.opts.Paths)
	if served.returned() {
		t.Fatalf("Run returned while the write was in flight")
	}

	releaseBoard()
	if got := awaitReply(t, writes); got.status != http.StatusOK {
		t.Errorf("the in-flight write answered %d: %s; want 200", got.status, got.body)
	}
	if err := served.wait(t); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
	if !bytes.Contains(readTestFile(t, filepath.Join(run.boardPath, "board.json")), []byte("Alpha renamed")) {
		t.Errorf("board.json does not hold the in-flight write")
	}
}

// waitingPollAnswersUnchangedOnExit checks that an exit answers unchanged to a poll waiting on an unchanged board.
func waitingPollAnswersUnchangedOnExit(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	served := startRun(t, run.opts)
	state := awaitServing(t, run.opts.Paths)
	revision, err := boardengine.BoardRevision(run.boardPath)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}

	before := run.clock.Reads()
	polls := sendAsync(state, http.MethodGet, routeBoard+"?after="+revision, nil)
	awaitRequest(t, run.clock, before)
	run.clock.Advance(testIdleBound)
	run.clock.Fire()

	got := awaitReply(t, polls)
	if got.status != http.StatusOK || !decodeUnchanged(t, got.body) {
		t.Errorf("the waiting poll answered %d %s; want 200 unchanged", got.status, got.body)
	}
	if err := served.wait(t); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
}

// fileWatchWakesWaitingPoll checks that an event on board.json wakes a waiting poll with the new projection.
// The clock first moves past the floor, and no timer fires before the poll answers.
func fileWatchWakesWaitingPoll(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	run.opts.Watch = fswatch.Watch
	served := startRun(t, run.opts)
	state := awaitServing(t, run.opts.Paths)
	revision, err := boardengine.BoardRevision(run.boardPath)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}

	before := run.clock.Reads()
	polls := sendAsync(state, http.MethodGet, routeBoard+"?after="+revision, nil)
	awaitRequest(t, run.clock, before)
	run.clock.Advance(watchFloor)
	mustUpsert(t, run.opts.Board, map[string]any{"slug": "zeta", "kind": boardengine.KindTask, "title": "Zeta", "labels": []string{"bug"}})

	assertPollSawZeta(t, awaitReply(t, polls), revision)
	run.clock.Advance(testIdleBound)
	run.clock.Fire()
	if err := served.wait(t); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
}

// timerWakesWaitingPollWhenWatchFails checks that the timer alone wakes a waiting poll when no file watch opens.
// The poll then answers with the change to board.json.
func timerWakesWaitingPollWhenWatchFails(t *testing.T) {
	t.Helper()
	run := newTestRun(t)
	served := startRun(t, run.opts)
	state := awaitServing(t, run.opts.Paths)
	revision, err := boardengine.BoardRevision(run.boardPath)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}

	before := run.clock.Reads()
	polls := sendAsync(state, http.MethodGet, routeBoard+"?after="+revision, nil)
	awaitRequest(t, run.clock, before)
	mustUpsert(t, run.opts.Board, map[string]any{"slug": "zeta", "kind": boardengine.KindTask, "title": "Zeta", "labels": []string{"bug"}})
	run.clock.Fire()

	assertPollSawZeta(t, awaitReply(t, polls), revision)
	run.clock.Advance(testIdleBound)
	run.clock.Fire()
	if err := served.wait(t); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}
}

// assertPollSawZeta checks that got is a changed projection, not the revision before, holding the entry zeta.
func assertPollSawZeta(t *testing.T, got reply, before string) {
	t.Helper()
	var answer projectionAnswer
	if err := json.Unmarshal(got.body, &answer); err != nil {
		t.Fatalf("decode the poll %q: %v", got.body, err)
	}
	if answer.Unchanged || answer.Revision == before || findEntry(answer.Board, "zeta") == nil {
		t.Errorf("the poll answered %s; want the changed projection holding zeta", got.body)
	}
}

// decodeUnchanged reports whether body is the unchanged answer of a poll.
func decodeUnchanged(t *testing.T, body []byte) bool {
	t.Helper()
	var answer projectionAnswer
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatalf("decode the poll %q: %v", body, err)
	}
	return answer.Unchanged
}

// fakeClock is the clock a test server runs on.
// Its time moves only when a test advances it, and its timers fire only when a test fires them.
// It counts its reads and records its timer arms, so a test can wait until the server reached a point.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	reads int
	// waits is the duration of each armed timer, in order.
	waits   []time.Duration
	pending []chan time.Time
	fired   bool
}

// newFakeClock returns a clock at the test clock's time.
func newFakeClock() *fakeClock {
	return &fakeClock{now: testClock}
}

// Now returns the fake time and counts the read.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	return c.now
}

// Reads returns how many times Now has been read.
func (c *fakeClock) Reads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

// Arms returns how many timers have been armed.
func (c *fakeClock) Arms() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waits)
}

// Waits returns the duration of each armed timer, in order.
func (c *fakeClock) Waits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.waits)
}

// Advance moves the fake time forward by d.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// After arms a timer; it fires when a test fires one that is pending, or at once when a test fired before it was armed.
func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits = append(c.waits, d)
	ch := make(chan time.Time, 1)
	if c.fired {
		c.fired = false
		ch <- c.now
		return ch
	}
	c.pending = append(c.pending, ch)
	return ch
}

// Fire fires every pending timer, or, when none is pending, makes the next timer fire at once.
func (c *fakeClock) Fire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pending) == 0 {
		c.fired = true
		return
	}
	for _, ch := range c.pending {
		ch <- c.now
	}
	c.pending = nil
}

// testRun is the options of one Run over a temp board, with the handles a test drives it through.
type testRun struct {
	opts       Options
	clock      *fakeClock
	boardPath  string
	registered *atomic.Int32
	replaced   *atomic.Bool
}

// newTestRun returns a Run over a temp board, on the fake clock, with no file watch and a replacement flag a test sets.
func newTestRun(t *testing.T) testRun {
	t.Helper()
	clock := newFakeClock()
	boardPath := t.TempDir()
	board := newBoard(boardPath)
	mustUpsert(t, board, map[string]any{"slug": "alpha", "kind": boardengine.KindTask, "title": "Alpha", "labels": []string{"bug"}})
	run := testRun{clock: clock, boardPath: boardPath, registered: new(atomic.Int32), replaced: new(atomic.Bool)}
	run.opts = Options{
		Paths:     Paths(t.TempDir()),
		Board:     board,
		BoardPath: boardPath,
		LockWait:  time.Second,
		IdleBound: testIdleBound,
		PollBound: testPollBound,
		Register: func() error {
			run.registered.Add(1)
			return nil
		},
		Replaced: run.replaced.Load,
		Watch:    noWatch,
		Now:      clock.Now,
		After:    clock.After,
	}
	return run
}

// noWatch is the watch of a test whose board changes reach the server through the timer alone.
func noWatch(string, ...string) (*fswatch.Watcher, error) {
	return nil, errors.New("no file watch in this test")
}

// running is one Run started in a goroutine.
type running struct {
	done   chan error
	result error
	ended  bool
}

// startRun runs Run in a goroutine, and cancels and awaits it when the test ends.
func startRun(t *testing.T, opts Options) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{done: make(chan error, 1)}
	go func() { r.done <- Run(ctx, opts) }()
	t.Cleanup(func() {
		if r.ended {
			return
		}
		cancel()
		select {
		case <-r.done:
		case <-time.After(waitLimit):
		}
	})
	return r
}

// wait returns Run's result once it has returned, and fails the test when it has not returned within waitLimit.
func (r *running) wait(t *testing.T) error {
	t.Helper()
	if !r.ended {
		select {
		case r.result = <-r.done:
			r.ended = true
		case <-time.After(waitLimit):
			t.Fatalf("Run did not return within %s", waitLimit)
		}
	}
	return r.result
}

// returned reports whether Run has returned, without waiting.
func (r *running) returned() bool {
	if r.ended {
		return true
	}
	select {
	case r.result = <-r.done:
		r.ended = true
		return true
	default:
		return false
	}
}

// reply is the answer to one request a test sent, or the error that ended it.
type reply struct {
	status int
	body   []byte
	err    error
}

// sendAsync sends one request to the server in a goroutine, and returns the channel its reply arrives on.
func sendAsync(state State, method, target string, body []byte) <-chan reply {
	replies := make(chan reply, 1)
	go func() {
		replies <- sendRequest(state, method, target, body)
	}()
	return replies
}

// sendRequest sends one request to the server at state's port with its token, and reads the answer whole.
func sendRequest(state State, method, target string, body []byte) reply {
	request, err := http.NewRequest(method, serverURL(state.Port, target), bytes.NewReader(body))
	if err != nil {
		return reply{err: err}
	}
	request.Header.Set("Authorization", "Bearer "+state.Token)
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return reply{err: err}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return reply{status: response.StatusCode, body: data, err: err}
}

// awaitReply returns the next reply from replies.
// It fails the test on a request error, or when no reply comes within waitLimit.
func awaitReply(t *testing.T, replies <-chan reply) reply {
	t.Helper()
	select {
	case got := <-replies:
		if got.err != nil {
			t.Fatalf("request: %v", got.err)
		}
		return got
	case <-time.After(waitLimit):
		t.Fatalf("no answer within %s", waitLimit)
		return reply{}
	}
}

// awaitServing waits until the state file names a server that answers the probe, and returns that state.
func awaitServing(t *testing.T, paths StatePaths) State {
	t.Helper()
	deadline := time.After(waitLimit)
	for {
		state, found, err := ReadState(paths)
		if err != nil {
			t.Fatalf("ReadState: %v", err)
		}
		if found && Probe(state.Port, state.Token) == nil {
			return state
		}
		select {
		case <-deadline:
			t.Fatalf("no server answered the probe within %s", waitLimit)
		case <-time.After(time.Millisecond):
		}
	}
}

// awaitNotLive waits until no server holds paths' lock.
func awaitNotLive(t *testing.T, paths StatePaths) {
	t.Helper()
	deadline := time.After(waitLimit)
	for {
		live, err := Live(paths)
		if err != nil {
			t.Fatalf("Live: %v", err)
		}
		if !live {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("the server still holds its lock after %s", waitLimit)
		case <-time.After(time.Millisecond):
		}
	}
}

// awaitRequest waits until the server has read the clock past before, which it does as each /api request arrives.
func awaitRequest(t *testing.T, clock *fakeClock, before int) {
	t.Helper()
	deadline := time.After(waitLimit)
	for clock.Reads() <= before {
		select {
		case <-deadline:
			t.Fatalf("the server read no request within %s", waitLimit)
		case <-time.After(time.Millisecond):
		}
	}
}

// fireAndAwait fires the server's timer and waits until its watch loop arms the next one, so the wake is judged.
func fireAndAwait(t *testing.T, clock *fakeClock) {
	t.Helper()
	arms := clock.Arms()
	clock.Fire()
	awaitArms(t, clock, arms+1)
}

// awaitArms waits until the server's watch loop has armed at least arms timers.
func awaitArms(t *testing.T, clock *fakeClock, arms int) {
	t.Helper()
	deadline := time.After(waitLimit)
	for clock.Arms() < arms {
		select {
		case <-deadline:
			t.Fatalf("the watch loop armed %d timers within %s; want %d", clock.Arms(), waitLimit, arms)
		case <-time.After(time.Millisecond):
		}
	}
}

// writeTestFile writes content to path, creating its directory.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("create the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// readTestFile returns the bytes of path.
func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// assertMode fails the test unless path has the permission bits want.
func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s mode = %o; want %o", path, got, want)
	}
}
