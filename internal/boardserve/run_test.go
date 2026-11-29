// run_test.go drives one board server's life in process: its lock, state, log, launcher, watch loop and exits.

package boardserve

import (
	"bytes"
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

// generousDeadline ends a wait for something that a working server does at once.
const generousDeadline = time.Minute

const testIdleBound = 30 * time.Minute

// fakeClock moves only when a test advances it, and its timers fire only when a test fires them.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
	// timers delivers each timer as it is armed.
	timers chan fakeTimer
	// read holds a signal once the clock has been read.
	read chan struct{}
}

type fakeTimer struct {
	wait time.Duration
	fire chan time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case c.read <- struct{}{}:
	default:
	}
	return c.now
}

func (c *fakeClock) After(wait time.Duration) <-chan time.Time {
	fire := make(chan time.Time, 1)
	c.timers <- fakeTimer{wait: wait, fire: fire}
	return fire
}

func (c *fakeClock) advance(by time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(by)
}

// run is one Run over a temporary board and state directory.
// Its watch fails unless a test replaces it, so only the test's timers wake the watch loop.
type run struct {
	board    fixture
	options  Options
	clock    *fakeClock
	replaced atomic.Bool
	// done is closed once Run returns, after err is set.
	done chan struct{}
	err  error
}

func newRun(t *testing.T) *run {
	t.Helper()
	board := newFixture(t, time.Minute)
	r := &run{
		board: board,
		clock: &fakeClock{
			now:    time.Date(2026, 10, 12, 9, 30, 0, 0, time.UTC),
			timers: make(chan fakeTimer, 64),
			read:   make(chan struct{}, 1),
		},
		done: make(chan struct{}),
	}
	r.options = Options{
		Paths: Paths(t.TempDir()), Board: board.board, BoardPath: board.dir,
		LockWait: 10 * time.Millisecond, IdleBound: testIdleBound, PollBound: time.Hour,
		Log:      io.Discard,
		Register: func() error { return nil },
		Replaced: r.replaced.Load,
		Watch: func(string, ...string) (*fswatch.Watcher, error) {
			return nil, errors.New("no watch")
		},
		Now: r.clock.Now, After: r.clock.After,
	}
	return r
}

// start runs the server and returns the watch loop's first timer, which it arms once the server serves.
func (r *run) start(t *testing.T) fakeTimer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		r.err = Run(ctx, r.options)
		close(r.done)
	}()
	t.Cleanup(func() {
		cancel()
		<-r.done
	})
	return r.nextTimer(t)
}

func (r *run) nextTimer(t *testing.T) fakeTimer {
	t.Helper()
	select {
	case timer := <-r.clock.timers:
		return timer
	case <-r.done:
		t.Fatalf("Run returned %v; want it serving", r.err)
	case <-time.After(generousDeadline):
		t.Fatal("the watch loop armed no timer")
	}
	return fakeTimer{}
}

// requireExit waits for Run to return nil and checks that it left the lock free.
func (r *run) requireExit(t *testing.T) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(generousDeadline):
		t.Fatal("Run did not return")
	}
	if r.err != nil {
		t.Errorf("Run = %v; want nil", r.err)
	}
	requireLive(t, r.options.Paths, false)
}

func (r *run) state(t *testing.T) State {
	t.Helper()
	current, found, err := ReadState(r.options.Paths)
	if err != nil || !found {
		t.Fatalf("ReadState = found %t, %v; want the server's state", found, err)
	}
	return current
}

func requireLive(t *testing.T, paths StatePaths, want bool) {
	t.Helper()
	live, err := Live(paths)
	if err != nil || live != want {
		t.Errorf("Live = %t, %v; want %t", live, err, want)
	}
}

// response is the answer of one request to a running server.
type response struct {
	status int
	body   []byte
	err    error
}

// send makes a request to the running server and returns once its handler has begun.
// The handler's reading of the clock shows that it has, since the watch loop is waiting.
func (r *run) send(t *testing.T, method, target, body string) <-chan response {
	t.Helper()
	current := r.state(t)
	request, err := http.NewRequest(method, strings.TrimSuffix(PageAddress(current.Port), routePage)+target, strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+current.Token)
	request.Header.Set("Content-Type", "application/json")
	request.Close = true
	select {
	case <-r.clock.read:
	default:
	}
	answered := make(chan response, 1)
	go func() {
		got, err := http.DefaultClient.Do(request)
		if err != nil {
			answered <- response{err: err}
			return
		}
		defer got.Body.Close()
		data, err := io.ReadAll(got.Body)
		answered <- response{status: got.StatusCode, body: data, err: err}
	}()
	select {
	case <-r.clock.read:
	case <-time.After(generousDeadline):
		t.Fatalf("%s %s never reached the server", method, target)
	}
	return answered
}

// poll starts a request that waits for the board to leave the revision it has now.
func (r *run) poll(t *testing.T) (before string, answered <-chan response) {
	t.Helper()
	before, err := boardengine.BoardRevision(r.board.dir)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}
	return before, r.send(t, http.MethodGet, routeBoard+"?after="+before, "")
}

func await(t *testing.T, answered <-chan response) reply {
	t.Helper()
	select {
	case got := <-answered:
		if got.err != nil || got.status != http.StatusOK {
			t.Fatalf("request = %d, %v, %s; want 200", got.status, got.err, got.body)
		}
		var decoded reply
		if err := json.Unmarshal(got.body, &decoded); err != nil {
			t.Fatalf("decode answer %q: %v", got.body, err)
		}
		return decoded
	case <-time.After(generousDeadline):
		t.Fatal("the request was not answered")
	}
	return reply{}
}

func (r *run) retitle(t *testing.T, title string) {
	t.Helper()
	if _, err := r.board.board.UpsertTaskReporting(map[string]any{"slug": "free", "title": title}); err != nil {
		t.Fatalf("UpsertTaskReporting: %v", err)
	}
}

// requireChange checks that a waiting request was answered with the board that holds title.
func requireChange(t *testing.T, before string, got reply, title string) {
	t.Helper()
	if got.Unchanged || got.Revision == before {
		t.Fatalf("answer = unchanged %t, revision %q; want a new revision", got.Unchanged, got.Revision)
	}
	if entry := entryOf(got.Board, "free"); entry == nil || entry.Title != title {
		t.Errorf("entry free = %+v; want the title %q", entry, title)
	}
}

// watchEvents makes the server's watch follow a directory of the test's own.
// It returns a function that raises one event there.
func (r *run) watchEvents(t *testing.T) (raise func(name string)) {
	t.Helper()
	dir := t.TempDir()
	r.options.Watch = func(watched string, names ...string) (*fswatch.Watcher, error) {
		if watched != r.board.dir || !slices.Equal(names, []string{"board.json"}) {
			t.Errorf("Watch(%q, %q); want board.json of the board directory", watched, names)
		}
		return fswatch.Watch(dir)
	}
	return func(name string) {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatalf("raise an event: %v", err)
		}
	}
}

func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("NoStateDirectory", func(t *testing.T) {
		t.Parallel()
		paths := Paths(t.TempDir())
		requireLive(t, paths, false)
		if _, err := os.Stat(paths.Dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Stat(%s) = %v; want it absent", paths.Dir, err)
		}
	})

	t.Run("LockHeld", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		var logged bytes.Buffer
		r.options.Log = &logged
		r.options.Register = func() error {
			t.Error("Register called by a server that holds no lock")
			return nil
		}
		if err := os.MkdirAll(r.options.Paths.Dir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		held, err := lock.AcquireWriteLock(r.options.Paths.Lock)
		if err != nil {
			t.Fatalf("AcquireWriteLock: %v", err)
		}
		t.Cleanup(func() { _ = held.Release() })

		if err := Run(context.Background(), r.options); !errors.Is(err, ErrRunning) {
			t.Errorf("Run = %v; want ErrRunning", err)
		}
		if _, found, err := ReadState(r.options.Paths); found || err != nil {
			t.Errorf("ReadState = found %t, %v; want no state", found, err)
		}
		if logged.Len() != 0 {
			t.Errorf("log = %q; want nothing", logged.String())
		}
	})

	t.Run("Serves", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		paths := r.options.Paths
		if err := os.MkdirAll(paths.Dir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(paths.State, []byte(`{"pid":7,"port":8,"token":"old","extra":true}`), 0o600); err != nil {
			t.Fatalf("write the leftover state: %v", err)
		}
		if got, found, err := ReadState(paths); err != nil || !found || got != (State{PID: 7, Port: 8, Token: "old"}) {
			t.Errorf("ReadState of the leftover = %+v, %t, %v; want pid 7, port 8, token old", got, found, err)
		}
		if err := os.WriteFile(paths.Log, []byte("a previous server's log\n"), 0o644); err != nil {
			t.Fatalf("write the leftover log: %v", err)
		}
		logFile, err := os.OpenFile(paths.Log, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatalf("open the log: %v", err)
		}
		t.Cleanup(func() { _ = logFile.Close() })
		r.options.Log = logFile
		var registered atomic.Int32
		r.options.Register = func() error {
			registered.Add(1)
			if _, found, err := ReadState(paths); found || err != nil {
				t.Errorf("ReadState at registration = found %t, %v; want the leftover removed", found, err)
			}
			return nil
		}

		r.start(t)
		requireLive(t, paths, true)
		current := r.state(t)
		if current.PID != os.Getpid() || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(current.Token) {
			t.Errorf("state = %+v; want this process and a token of 32 hex characters", current)
		}
		if err := Probe(current.Port, current.Token); err != nil {
			t.Errorf("Probe = %v; want nil", err)
		}
		if err := Probe(current.Port, "wrong"); err == nil {
			t.Error("Probe with a wrong token = nil; want an error")
		}
		logged, err := os.ReadFile(paths.Log)
		if err != nil {
			t.Fatalf("read the log: %v", err)
		}
		if first, _, _ := strings.Cut(string(logged), "\n"); first != fmt.Sprintf("lym board serve pid %d", os.Getpid()) {
			t.Errorf("log's first line = %q; want the server's pid", first)
		}
		if got := registered.Load(); got != 1 {
			t.Errorf("Register calls = %d; want 1", got)
		}

		launcher, err := WriteLauncher(paths, current.Port, current.Token)
		if err != nil || launcher != paths.Launcher {
			t.Fatalf("WriteLauncher = %q, %v; want %q", launcher, err, paths.Launcher)
		}
		page, err := os.ReadFile(launcher)
		if err != nil {
			t.Fatalf("read the launcher: %v", err)
		}
		address := fmt.Sprintf(`location.replace("http://127.0.0.1:%d/#%s")`, current.Port, current.Token)
		if !strings.Contains(string(page), address) || strings.Count(string(page), current.Token) != 1 {
			t.Errorf("launcher = %s; want %s and the token nowhere else", page, address)
		}
		// Windows shows no permission bits; its access list has a test of its own.
		if runtime.GOOS != "windows" {
			for _, path := range []string{paths.State, launcher} {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatalf("Stat(%s): %v", path, err)
				}
				if got := info.Mode().Perm(); got != 0o600 {
					t.Errorf("mode of %s = %o; want 600", path, got)
				}
			}
		}
	})

	t.Run("IdleExit", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		timer := r.start(t)
		r.clock.advance(testIdleBound)
		timer.fire <- time.Time{}
		r.requireExit(t)
	})

	t.Run("ARequestPostponesTheIdleExit", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		timer := r.start(t)
		r.clock.advance(testIdleBound - 10*time.Minute)
		await(t, r.send(t, http.MethodGet, routeBoard, ""))
		r.clock.advance(10 * time.Minute)
		timer.fire <- time.Time{}
		timer = r.nextTimer(t)
		r.clock.advance(testIdleBound - 10*time.Minute)
		timer.fire <- time.Time{}
		r.requireExit(t)
	})

	t.Run("ARequestOutsideTheAPILeavesTheIdleClock", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		timer := r.start(t)
		r.clock.advance(testIdleBound - 10*time.Minute)
		page, err := http.Get(PageAddress(r.state(t).Port))
		if err != nil {
			t.Fatalf("GET the page: %v", err)
		}
		_ = page.Body.Close()
		if page.StatusCode != http.StatusOK {
			t.Fatalf("GET the page = %s; want 200", page.Status)
		}
		r.clock.advance(10 * time.Minute)
		timer.fire <- time.Time{}
		r.requireExit(t)
	})

	t.Run("ReplacedBinaryExit", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		timer := r.start(t)
		r.replaced.Store(true)
		timer.fire <- time.Time{}
		r.requireExit(t)
	})

	t.Run("ExitDrains", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		lockPath, err := fabricengine.BoltLockPath(r.board.dir, fabricengine.BoardWriteLockFile)
		if err != nil {
			t.Fatalf("BoltLockPath: %v", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("take the board's write lock: %v", err)
		}
		release := sync.OnceFunc(func() { _ = held.Release() })
		timer := r.start(t)
		// Registered after the server's cleanup, so a failed test frees the write before it waits on the server.
		t.Cleanup(release)

		_, waiting := r.poll(t)
		body, err := json.Marshal(writeRequest{Op: opEdit, Slug: "free", Revision: r.board.revision(t, "free"), Fields: map[string]any{"title": "In flight"}})
		if err != nil {
			t.Fatalf("encode the write: %v", err)
		}
		written := r.send(t, http.MethodPost, routeWrite, string(body))
		r.clock.advance(testIdleBound)
		timer.fire <- time.Time{}

		if got := await(t, waiting); !got.Unchanged {
			t.Errorf("waiting request = %+v; want unchanged", got)
		}
		requireLive(t, r.options.Paths, false)
		select {
		case <-r.done:
			t.Fatal("Run returned with a write in flight")
		default:
		}
		release()
		if got := await(t, written); !got.OK {
			t.Errorf("write = %q; want success", got.Error)
		}
		if stored := r.board.boardJSON(t); !strings.Contains(stored, "In flight") {
			t.Errorf("board.json = %s; want the write", stored)
		}
		r.requireExit(t)
	})

	t.Run("EventWakesAWaitingRequest", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		raise := r.watchEvents(t)
		r.start(t)
		before, waiting := r.poll(t)
		r.retitle(t, "By event")
		raise("changed")
		requireChange(t, before, await(t, waiting), "By event")
	})

	t.Run("TimerAloneWithNoWatch", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		timer := r.start(t)
		before, waiting := r.poll(t)
		r.retitle(t, "By timer")
		timer.fire <- time.Time{}
		requireChange(t, before, await(t, waiting), "By timer")
	})

	t.Run("WakePace", func(t *testing.T) {
		t.Parallel()
		r := newRun(t)
		raise := r.watchEvents(t)
		timer := r.start(t)
		var waits []time.Duration
		next := func() {
			timer.fire <- time.Time{}
			timer = r.nextTimer(t)
			waits = append(waits, timer.wait)
		}
		waits = append(waits, timer.wait)
		for range 4 {
			next()
		}
		r.retitle(t, "Changed")
		next()
		want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second, time.Second}
		if !slices.Equal(waits, want) {
			t.Errorf("timers = %v; want %v", waits, want)
		}

		// An event soon after a wake waits for a second to have passed since that wake began.
		r.clock.advance(400 * time.Millisecond)
		raise("early")
		if got := r.nextTimer(t).wait; got != 600*time.Millisecond {
			t.Errorf("wait for an early event = %v; want 600ms", got)
		}
	})
}
