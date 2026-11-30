// run_test.go covers the board server's life: the start, the exits, the watch loop and the state directory.

package boardserve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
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

// waitDeadline bounds every wait of these tests, far above what a loaded machine takes.
const waitDeadline = time.Minute

const testIdleBound = 30 * time.Minute

// running is one board server under test, with the seams the test drives.
type running struct {
	opts   Options
	board  *boardengine.Board
	start  time.Time
	ticks  chan time.Time
	events chan fswatch.Event

	replaced   atomic.Bool
	registered atomic.Int32

	// watching is closed when the watch loop first arms its timer, by which time the server serves.
	watching     chan struct{}
	watchingOnce sync.Once

	mu  sync.Mutex
	now time.Time
	// arrival, when set, is closed by the next reading of the clock.
	arrival chan struct{}

	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func newRunning(t *testing.T) *running {
	t.Helper()
	b, boardDir := newTestBoard(t)
	if _, err := b.UpsertTask(map[string]any{"slug": "seed", "title": "Seed", "kind": "note", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed board: %v", err)
	}
	start := time.Date(2026, 10, 2, 8, 0, 0, 0, time.UTC)
	r := &running{
		board:    b,
		start:    start,
		now:      start,
		ticks:    make(chan time.Time),
		events:   make(chan fswatch.Event),
		watching: make(chan struct{}),
		done:     make(chan struct{}),
	}
	r.opts = Options{
		Paths:     Paths(t.TempDir()),
		Board:     b,
		BoardPath: boardDir,
		LockWait:  waitDeadline,
		IdleBound: testIdleBound,
		PollBound: time.Hour,
		Log:       io.Discard,
		Register: func() error {
			r.registered.Add(1)
			return nil
		},
		Replaced: r.replaced.Load,
		Watch: func(string, ...string) (<-chan fswatch.Event, func() error, error) {
			return r.events, func() error { return nil }, nil
		},
		Now: r.clock,
		After: func(time.Duration) <-chan time.Time {
			r.watchingOnce.Do(func() { close(r.watching) })
			return r.ticks
		},
	}
	return r
}

func (r *running) clock() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.arrival != nil {
		close(r.arrival)
		r.arrival = nil
	}
	return r.now
}

// setClock puts the clock sinceStart past the server's start.
func (r *running) setClock(sinceStart time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = r.start.Add(sinceStart)
}

// serve starts Run and returns the state the serving server recorded.
func (r *running) serve(t *testing.T) State {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() {
		r.err = Run(ctx, r.opts)
		close(r.done)
	}()
	t.Cleanup(func() {
		cancel()
		await(t, r.done, "Run to return")
	})
	select {
	case <-r.watching:
	case <-r.done:
		t.Fatalf("Run() returned %v before it served", r.err)
	case <-time.After(waitDeadline):
		t.Fatal("the server did not start")
	}
	recorded, found, err := ReadState(r.opts.Paths)
	if err != nil || !found {
		t.Fatalf("ReadState() = %t, %v; want a state", found, err)
	}
	return recorded
}

// tick fires the watch loop's timer; the send is taken only while the loop is waiting.
func (r *running) tick(t *testing.T) {
	t.Helper()
	select {
	case r.ticks <- time.Time{}:
	case <-time.After(waitDeadline):
		t.Fatal("the watch loop did not take a tick")
	}
}

// awaitExit waits for Run to return and checks that it returned nil.
func (r *running) awaitExit(t *testing.T) {
	t.Helper()
	await(t, r.done, "Run to return")
	if r.err != nil {
		t.Errorf("Run() = %v; want nil", r.err)
	}
}

func await[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(waitDeadline):
		t.Errorf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

// response is what a request to a serving server was answered with.
type response struct {
	status int
	body   []byte
	err    error
}

// send sends a request to the serving server and returns the channel its response arrives on.
// It returns once the request has reached the server.
func (r *running) send(t *testing.T, recorded State, target, body string) <-chan response {
	t.Helper()
	method, reader := http.MethodGet, io.Reader(nil)
	if body != "" {
		method, reader = http.MethodPost, strings.NewReader(body)
	}
	request, err := http.NewRequest(method, "http://"+hostAddress(recorded.Port)+target, reader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+recorded.Token)
	request.Header.Set("Content-Type", "application/json")

	arrived := make(chan struct{})
	r.mu.Lock()
	r.arrival = arrived
	r.mu.Unlock()
	done := make(chan response, 1)
	go func() {
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: waitDeadline}
		answered, err := client.Do(request)
		if err != nil {
			done <- response{err: err}
			return
		}
		defer answered.Body.Close()
		content, err := io.ReadAll(answered.Body)
		done <- response{status: answered.StatusCode, body: content, err: err}
	}()
	await(t, arrived, "the request to arrive")
	return done
}

// longPoll sends a long poll after the board's current revision.
func (r *running) longPoll(t *testing.T, recorded State) <-chan response {
	t.Helper()
	revision, err := boardengine.BoardRevision(r.opts.BoardPath)
	if err != nil {
		t.Fatalf("BoardRevision() error = %v; want nil", err)
	}
	return r.send(t, recorded, routeBoard+"?after="+revision, "")
}

func awaitAnswer(t *testing.T, done <-chan response) (int, reply) {
	t.Helper()
	got := await(t, done, "an answer")
	var decoded reply
	if got.err != nil {
		t.Fatalf("request: %v", got.err)
	}
	if err := json.Unmarshal(got.body, &decoded); err != nil {
		t.Fatalf("decode answer %q: %v", got.body, err)
	}
	return got.status, decoded
}

func assertLive(t *testing.T, paths StatePaths, want bool) {
	t.Helper()
	got, err := Live(paths)
	if err != nil || got != want {
		t.Errorf("Live() = %t, %v; want %t", got, err, want)
	}
}

func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("LiveWithoutStateDirectory", testLiveWithoutStateDirectory)
	t.Run("LockHeld", testLockHeld)
	t.Run("StartOverLeftovers", testStartOverLeftovers)
	t.Run("IdleExit", testIdleExit)
	t.Run("ReplacedExit", testReplacedExit)
	t.Run("WriteInFlight", testWriteInFlight)
	t.Run("LongPollAtExit", testLongPollAtExit)
	t.Run("BoardChange", testBoardChange)
}

func testLiveWithoutStateDirectory(t *testing.T) {
	t.Parallel()
	paths := Paths(filepath.Join(t.TempDir(), "absent"))
	assertLive(t, paths, false)
	if _, err := os.Stat(paths.Dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat(state directory) = %v; want not exist", err)
	}
}

func testLockHeld(t *testing.T) {
	t.Parallel()
	r := newRunning(t)
	var logged bytes.Buffer
	r.opts.Log = &logged
	r.opts.LockWait = 10 * time.Millisecond
	if err := os.MkdirAll(r.opts.Paths.Dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	held, err := lock.AcquireWriteLock(r.opts.Paths.Lock)
	if err != nil {
		t.Fatalf("hold the lock: %v", err)
	}
	t.Cleanup(func() { held.Release() })

	if err := Run(context.Background(), r.opts); !errors.Is(err, ErrRunning) {
		t.Errorf("Run() = %v; want ErrRunning", err)
	}
	if _, found, err := ReadState(r.opts.Paths); found || err != nil {
		t.Errorf("ReadState() = %t, %v; want no state", found, err)
	}
	if logged.Len() != 0 || r.registered.Load() != 0 {
		t.Errorf("log = %q, registrations = %d; want none", &logged, r.registered.Load())
	}
}

func testStartOverLeftovers(t *testing.T) {
	t.Parallel()
	r := newRunning(t)
	paths := r.opts.Paths
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for path, content := range map[string]string{
		paths.State: `{"pid":1,"port":2,"token":"old","extra":true}`,
		paths.Log:   "a line of the server before\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write leftover: %v", err)
		}
	}
	if got, found, err := ReadState(paths); err != nil || !found || got != (State{PID: 1, Port: 2, Token: "old"}) {
		t.Errorf("ReadState(leftover) = %+v, %t, %v; want pid 1, port 2, token old", got, found, err)
	}
	logFile, err := os.OpenFile(paths.Log, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	t.Cleanup(func() { logFile.Close() })
	r.opts.Log = logFile

	recorded := r.serve(t)

	assertLive(t, paths, true)
	if recorded.PID != os.Getpid() {
		t.Errorf("state pid = %d; want %d", recorded.PID, os.Getpid())
	}
	if len(recorded.Token) != 32 || strings.Trim(recorded.Token, "0123456789abcdef") != "" {
		t.Errorf("token = %q; want 32 hex characters", recorded.Token)
	}
	if err := Probe(context.Background(), recorded.Port, recorded.Token); err != nil {
		t.Errorf("Probe() = %v; want nil", err)
	}
	if content, err := os.ReadFile(paths.State); err != nil || bytes.Contains(content, []byte("extra")) {
		t.Errorf("state file = %q, %v; want the leftover removed", content, err)
	}
	logged, err := os.ReadFile(paths.Log)
	wantFirst := "lym board serve pid " + strconv.Itoa(os.Getpid()) + "\n"
	if err != nil || !strings.HasPrefix(string(logged), wantFirst) {
		t.Errorf("log = %q, %v; want it to open with %q", logged, err, wantFirst)
	}
	if got := r.registered.Load(); got != 1 {
		t.Errorf("registrations = %d; want 1", got)
	}

	launcher, err := WriteLauncher(paths, recorded.Port, recorded.Token)
	if err != nil || launcher != paths.Launcher {
		t.Fatalf("WriteLauncher() = %q, %v; want %q", launcher, err, paths.Launcher)
	}
	page, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatalf("read launcher: %v", err)
	}
	address := "http://127.0.0.1:" + strconv.Itoa(recorded.Port) + "/#" + recorded.Token
	if !strings.Contains(string(page), `location.replace("`+address+`")`) || strings.Count(string(page), recorded.Token) != 1 {
		t.Errorf("launcher = %q; want it to replace its location with %q", page, address)
	}
	// Windows reports only the read-only attribute as a mode.
	if runtime.GOOS != "windows" {
		for _, path := range []string{paths.State, launcher} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("Stat(%s) = %v, %v; want mode 0600", path, info, err)
			}
		}
	}

	r.cancel()
	r.awaitExit(t)
	assertLive(t, paths, false)
}

func testIdleExit(t *testing.T) {
	t.Parallel()

	t.Run("NoRequest", func(t *testing.T) {
		t.Parallel()
		r := newRunning(t)
		r.serve(t)
		r.setClock(testIdleBound)
		r.tick(t)
		r.awaitExit(t)
		assertLive(t, r.opts.Paths, false)
	})

	t.Run("MeasuredFromTheLastRequest", func(t *testing.T) {
		t.Parallel()
		r := newRunning(t)
		recorded := r.serve(t)
		const requestedAt = testIdleBound - time.Minute
		r.setClock(requestedAt)
		if status, _ := awaitAnswer(t, r.send(t, recorded, routeBoard, "")); status != http.StatusOK {
			t.Fatalf("status = %d; want 200", status)
		}
		r.setClock(testIdleBound)
		// The second tick is taken only by a loop that went on after the first.
		r.tick(t)
		r.tick(t)
		r.setClock(requestedAt + testIdleBound)
		r.tick(t)
		r.awaitExit(t)
	})
}

func testReplacedExit(t *testing.T) {
	t.Parallel()
	r := newRunning(t)
	r.serve(t)
	r.replaced.Store(true)
	r.tick(t)
	r.awaitExit(t)
}

func testWriteInFlight(t *testing.T) {
	t.Parallel()
	r := newRunning(t)
	recorded := r.serve(t)
	boardLockPath, err := fabricengine.BoltLockPath(r.opts.BoardPath, fabricengine.BoardWriteLockFile)
	if err != nil {
		t.Fatalf("BoltLockPath: %v", err)
	}
	boardLock, err := lock.AcquireWriteLock(boardLockPath)
	if err != nil {
		t.Fatalf("hold the board lock: %v", err)
	}
	release := sync.OnceValue(boardLock.Release)
	t.Cleanup(func() { release() })

	write := r.send(t, recorded, routeWrite,
		`{"op":"create","slug":"late","fields":{"kind":"note","title":"Late","labels":["bug"]}}`)
	r.setClock(testIdleBound)
	r.tick(t)

	deadline := time.After(waitDeadline)
	for live := true; live; {
		if live, err = Live(r.opts.Paths); err != nil {
			t.Fatalf("Live() error = %v; want nil", err)
		}
		select {
		case <-deadline:
			t.Fatal("the draining server did not release its lock")
		case <-time.After(10 * time.Millisecond):
		}
	}
	select {
	case <-r.done:
		t.Fatal("Run() returned with a write in flight")
	default:
	}

	if err := release(); err != nil {
		t.Fatalf("release the board lock: %v", err)
	}
	r.awaitExit(t)
	if _, found, err := r.board.GetTask("late"); !found || err != nil {
		t.Errorf("GetTask(late) = %t, %v; want the write saved when Run returned", found, err)
	}
	if status, got := awaitAnswer(t, write); status != http.StatusOK || !got.OK {
		t.Errorf("write status = %d, error = %q; want 200", status, got.Error)
	}
}

func testLongPollAtExit(t *testing.T) {
	t.Parallel()
	r := newRunning(t)
	waiter := r.longPoll(t, r.serve(t))
	r.setClock(2 * testIdleBound)
	r.tick(t)
	if status, got := awaitAnswer(t, waiter); status != http.StatusOK || !got.Unchanged {
		t.Errorf("answer = %d, %+v; want 200 unchanged", status, got)
	}
	r.awaitExit(t)
}

func testBoardChange(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// watchFails leaves the timer as the only way to see the change.
		watchFails bool
	}{
		{"SeenByAFileEvent", false},
		{"SeenByTheTimer", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRunning(t)
			if tt.watchFails {
				r.opts.Watch = func(string, ...string) (<-chan fswatch.Event, func() error, error) {
					return nil, nil, errors.New("no watch")
				}
			}
			waiter := r.longPoll(t, r.serve(t))
			if _, err := r.board.UpsertTask(map[string]any{"slug": "seed", "title": "Changed"}); err != nil {
				t.Fatalf("change the board: %v", err)
			}
			if tt.watchFails {
				r.tick(t)
			} else {
				select {
				case r.events <- fswatch.Event{Name: boardengine.BoardFileRel(), Op: "create"}:
				case <-time.After(waitDeadline):
					t.Fatal("the watch loop did not take the event")
				}
			}
			want, err := boardengine.BoardRevision(r.opts.BoardPath)
			if err != nil {
				t.Fatalf("BoardRevision() error = %v; want nil", err)
			}
			status, got := awaitAnswer(t, waiter)
			if status != http.StatusOK || got.Unchanged || got.Revision != want {
				t.Errorf("answer = %d, %+v; want the board at %q", status, got, want)
			}
		})
	}
}
