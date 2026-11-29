// run_test.go drives Run in process on a loopback port over a temp board, with an injected clock, watch and binary check.

package boardserve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// deadline bounds every wait on a signal, far above what a loaded machine needs.
const deadline = time.Minute

// fakeClock is the clock of a run: its timer fires only when the test fires it.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
	// armed receives each timer the watch loop arms.
	armed chan chan time.Time
	// read receives one value for each reading of the time, as far as its buffer holds.
	read chan struct{}
	// asked is the duration of the timer armed last.
	asked time.Duration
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

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	timer := make(chan time.Time, 1)
	c.mu.Lock()
	c.asked = d
	c.mu.Unlock()
	c.armed <- timer
	return timer
}

func (c *fakeClock) lastAsked() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asked
}

// advance moves the clock forward by d, fires no timer and returns the new time.
func (c *fakeClock) advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

// runFixture is one Run over its own board and state directory.
type runFixture struct {
	fixture
	options    Options
	clock      *fakeClock
	log        *os.File
	registered atomic.Int32
	replaced   atomic.Bool
	done       chan error
	cancel     context.CancelFunc
}

// newRunFixture builds the options of a run whose watch fails, so its timer alone reads the board.
func newRunFixture(t *testing.T) *runFixture {
	t.Helper()
	f := &runFixture{fixture: newFixture(t, time.Minute), done: make(chan error, 1)}
	f.clock = &fakeClock{
		now:   time.Date(2026, 10, 12, 9, 30, 0, 0, time.UTC),
		armed: make(chan chan time.Time, 100),
		read:  make(chan struct{}, 100),
	}
	paths := Paths(t.TempDir())
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatalf("make the state directory: %v", err)
	}
	log, err := os.OpenFile(paths.Log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open the log: %v", err)
	}
	t.Cleanup(func() { _ = log.Close() })
	f.log = log
	f.options = Options{
		Paths: paths, Board: f.board, BoardPath: f.path,
		// A short wait can run out before the first try of a free lock on a loaded machine.
		LockWait: deadline, IdleBound: 30 * time.Minute, PollBound: time.Hour,
		Log:      log,
		Register: func() error { f.registered.Add(1); return nil },
		Replaced: f.replaced.Load,
		Watch: func(string, string) (<-chan fswatch.Event, func(), error) {
			return nil, nil, errors.New("no watch")
		},
		Now: f.clock.Now, After: f.clock.After,
	}
	return f
}

// start runs the server and returns the timer its watch loop first armed, by which it serves.
func (f *runFixture) start(t *testing.T) chan time.Time {
	t.Helper()
	f.launch(t)
	return f.await(t)
}

// launch calls Run in the background, which a cleanup ends.
func (f *runFixture) launch(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		f.done <- Run(ctx, f.options)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(deadline):
			t.Error("Run did not return after its context ended")
		}
	})
}

// await returns the next timer the watch loop arms, which it does only after it handled the last wake.
func (f *runFixture) await(t *testing.T) chan time.Time {
	t.Helper()
	select {
	case timer := <-f.clock.armed:
		return timer
	case err := <-f.done:
		t.Fatalf("Run returned early: %v", err)
	case <-time.After(deadline):
		t.Fatal("the watch loop armed no timer")
	}
	return nil
}

// fire moves the clock forward by d and fires timer.
func (f *runFixture) fire(timer chan time.Time, d time.Duration) {
	timer <- f.clock.advance(d)
}

func (f *runFixture) wait(t *testing.T) {
	t.Helper()
	select {
	case err := <-f.done:
		if err != nil {
			t.Fatalf("Run = %v; want nil", err)
		}
	case <-time.After(deadline):
		t.Fatal("Run did not return")
	}
}

func (f *runFixture) recorded(t *testing.T) State {
	t.Helper()
	server, found, err := ReadState(f.options.Paths)
	if err != nil || !found {
		t.Fatalf("ReadState = %v, %v; want a record", found, err)
	}
	return server
}

func (f *runFixture) live(t *testing.T) bool {
	t.Helper()
	live, err := Live(f.options.Paths)
	if err != nil {
		t.Fatalf("Live: %v", err)
	}
	return live
}

type reply struct {
	status int
	body   []byte
	err    error
}

// request sends one authorized request to the recorded server and delivers its reply.
// It returns once the server has begun to handle it.
func (f *runFixture) request(t *testing.T, server State, method, target, body string) <-chan reply {
	t.Helper()
	address := strings.TrimSuffix(PageAddress(server.Port), routePage)
	request, err := http.NewRequest(method, address+target, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+server.Token)
	request.Header.Set("Content-Type", "application/json")
	for len(f.clock.read) > 0 {
		<-f.clock.read
	}
	replies := make(chan reply, 1)
	go func() {
		client := http.Client{Timeout: deadline, Transport: &http.Transport{DisableKeepAlives: true}}
		response, err := client.Do(request)
		if err != nil {
			replies <- reply{err: err}
			return
		}
		defer response.Body.Close()
		content, err := io.ReadAll(response.Body)
		replies <- reply{status: response.StatusCode, body: content, err: err}
	}()
	// The server reads the clock as a request arrives, and the idle watch loop reads it only on a wake.
	select {
	case <-f.clock.read:
	case <-time.After(deadline):
		t.Fatal("the request did not arrive")
	}
	return replies
}

func receive(t *testing.T, replies <-chan reply) answer {
	t.Helper()
	got := <-replies
	if got.err != nil || got.status != http.StatusOK {
		t.Fatalf("reply = %d %q, %v; want 200", got.status, got.body, got.err)
	}
	var decoded answer
	if err := json.Unmarshal(got.body, &decoded); err != nil {
		t.Fatalf("decode %q: %v", got.body, err)
	}
	return decoded
}

func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("NoStateDirectoryReadsAsNoServer", func(t *testing.T) {
		t.Parallel()
		paths := Paths(t.TempDir())
		live, err := Live(paths)
		if live || err != nil {
			t.Errorf("Live = %v, %v; want false, nil", live, err)
		}
		if _, err := os.Stat(paths.Dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Live created the state directory: %v", err)
		}
	})

	t.Run("HeldLockWritesNothing", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		held, err := lock.AcquireWriteLock(f.options.Paths.Lock)
		if err != nil {
			t.Fatalf("take the lock: %v", err)
		}
		defer held.Release()
		var written bytes.Buffer
		f.options.Log = &written
		f.options.LockWait = 10 * time.Millisecond

		err = Run(context.Background(), f.options)

		if !errors.Is(err, ErrRunning) || written.Len() != 0 || f.registered.Load() != 0 {
			t.Errorf("Run = %v, logged %q; want ErrRunning and nothing logged or registered", err, written.String())
		}
		if _, found, _ := ReadState(f.options.Paths); found {
			t.Error("Run wrote a state")
		}
	})

	t.Run("ServesOverALeftover", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		paths := f.options.Paths
		if err := os.WriteFile(paths.State, []byte(`{"pid":1,"port":2,"token":"old","extra":true}`), 0o644); err != nil {
			t.Fatalf("seed the state: %v", err)
		}
		if got := f.recorded(t); got != (State{PID: 1, Port: 2, Token: "old"}) {
			t.Errorf("ReadState = %+v; want the leftover's pid, port and token", got)
		}
		if _, err := f.log.WriteString("an earlier server's log\n"); err != nil {
			t.Fatalf("seed the log: %v", err)
		}

		f.start(t)

		server := f.recorded(t)
		if server.PID != os.Getpid() || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(server.Token) {
			t.Errorf("state = %+v; want this process and a 32-hex token", server)
		}
		if err := Probe(server); err != nil {
			t.Errorf("Probe = %v", err)
		}
		if err := Probe(State{Port: server.Port, Token: "wrong"}); err == nil {
			t.Error("Probe with a wrong token = nil; want an error")
		}
		logged, err := os.ReadFile(paths.Log)
		if err != nil {
			t.Fatalf("read the log: %v", err)
		}
		if first, _, _ := strings.Cut(string(logged), "\n"); first != "lym board serve pid "+strconv.Itoa(os.Getpid()) {
			t.Errorf("first log line = %q", first)
		}
		if got := f.registered.Load(); got != 1 {
			t.Errorf("Register ran %d times; want 1", got)
		}
		if !f.live(t) {
			t.Error("Live = false while serving")
		}

		launcher, err := WriteLauncher(paths, server.Port, server.Token)
		if err != nil {
			t.Fatalf("WriteLauncher: %v", err)
		}
		page, err := os.ReadFile(launcher)
		if err != nil {
			t.Fatalf("read the launcher: %v", err)
		}
		address := "http://127.0.0.1:" + strconv.Itoa(server.Port) + "/#" + server.Token
		if launcher != filepath.Join(paths.Dir, "launcher.html") || !strings.Contains(string(page), `location.replace("`+address+`")`) ||
			strings.Count(string(page), server.Token) != 1 {
			t.Errorf("launcher %s = %s", launcher, page)
		}
		if runtime.GOOS != "windows" {
			for _, path := range []string{paths.State, launcher} {
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Errorf("mode of %s = %v, %v; want 0600", path, info.Mode(), err)
				}
			}
		}

		f.cancel()
		f.wait(t)
		if f.live(t) {
			t.Error("Live = true after Run returned")
		}
	})

	t.Run("WaitsForTheLock", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		held, err := lock.AcquireWriteLock(f.options.Paths.Lock)
		if err != nil {
			t.Fatalf("take the lock: %v", err)
		}
		release := sync.OnceFunc(func() { _ = held.Release() })
		defer release()

		f.launch(t)
		// Only an absence can be observed here, so the wait is a short one.
		select {
		case err := <-f.done:
			t.Fatalf("Run = %v while the lock was held; want it waiting", err)
		case <-time.After(50 * time.Millisecond):
		}
		release()
		f.await(t)
	})

	t.Run("TheTimerBacksOffWhileTheBoardIsUnchanged", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		timer := f.start(t)
		var got []time.Duration
		for range 5 {
			asked := f.clock.lastAsked()
			got = append(got, asked)
			f.fire(timer, asked)
			timer = f.await(t)
		}
		want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second}
		if !slices.Equal(got, want) {
			t.Errorf("timers of an unchanged board = %v; want %v", got, want)
		}

		if _, err := f.board.UpsertTask(map[string]any{"slug": "fresh", "labels": []string{"bug"}}); err != nil {
			t.Fatalf("write the board: %v", err)
		}
		f.fire(timer, 8*time.Second)
		f.await(t)
		if asked := f.clock.lastAsked(); asked != time.Second {
			t.Errorf("timer after a change = %v; want 1s", asked)
		}
	})

	t.Run("IdleExit", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		timer := f.start(t)
		f.fire(timer, 31*time.Minute)
		f.wait(t)
		if f.live(t) {
			t.Error("Live = true after the idle exit")
		}
	})

	t.Run("ARequestPostponesTheIdleExit", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		timer := f.start(t)
		f.fire(timer, 10*time.Minute)
		timer = f.await(t)
		receive(t, f.request(t, f.recorded(t), http.MethodGet, routeBoard, ""))
		f.fire(timer, 20*time.Minute)
		timer = f.await(t)
		f.fire(timer, 10*time.Minute)
		f.wait(t)
	})

	t.Run("ReplacedBinaryExit", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		timer := f.start(t)
		f.replaced.Store(true)
		f.fire(timer, time.Second)
		f.wait(t)
	})

	t.Run("AWriteInFlightCompletes", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		timer := f.start(t)
		lockPath, err := fabricengine.BoltLockPath(f.path, fabricengine.BoardWriteLockFile)
		if err != nil {
			t.Fatalf("BoltLockPath: %v", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("take the board lock: %v", err)
		}
		release := sync.OnceFunc(func() { _ = held.Release() })
		defer release()
		replies := f.request(t, f.recorded(t), http.MethodPost, routeWrite, `{"op":"create","slug":"late","fields":{"labels":["bug"]}}`)

		f.fire(timer, 31*time.Minute)

		expired := time.After(deadline)
		for f.live(t) {
			select {
			case <-expired:
				t.Fatal("the drain kept the server lock")
			case <-time.After(time.Millisecond):
			}
		}
		select {
		case err := <-f.done:
			t.Fatalf("Run returned %v with a write in flight", err)
		default:
		}
		release()
		receive(t, replies)
		if !strings.Contains(f.boardJSON(t), `"late"`) {
			t.Error("board.json does not hold the write")
		}
		f.wait(t)
	})

	t.Run("ExitAnswersAWaitingPoll", func(t *testing.T) {
		t.Parallel()
		f := newRunFixture(t)
		timer := f.start(t)
		server := f.recorded(t)
		current := receive(t, f.request(t, server, http.MethodGet, routeBoard, "")).Revision
		replies := f.request(t, server, http.MethodGet, routeBoard+"?after="+current, "")

		f.replaced.Store(true)
		f.fire(timer, time.Second)

		if got := receive(t, replies); !got.Unchanged {
			t.Errorf("poll at exit = %+v; want unchanged", got)
		}
		f.wait(t)
	})

	for _, tt := range []struct {
		name    string
		watched bool
		// early sends the event inside a second of the previous wake's start.
		early bool
	}{
		{"AnEventWakesAWaitingPoll", true, false},
		{"AnEventInsideASecondWaitsForTheFloor", true, true},
		{"TheTimerWakesAWaitingPollWhenTheWatchFails", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRunFixture(t)
			events := make(chan fswatch.Event)
			if tt.watched {
				f.options.Watch = func(dir, name string) (<-chan fswatch.Event, func(), error) {
					if dir != f.path || name != "board.json" {
						return nil, nil, errors.New("watched " + filepath.Join(dir, name))
					}
					return events, func() {}, nil
				}
			}
			timer := f.start(t)
			server := f.recorded(t)
			current := receive(t, f.request(t, server, http.MethodGet, routeBoard, "")).Revision
			replies := f.request(t, server, http.MethodGet, routeBoard+"?after="+current, "")
			if _, err := f.board.UpsertTask(map[string]any{"slug": "fresh", "labels": []string{"bug"}}); err != nil {
				t.Fatalf("write the board: %v", err)
			}

			if tt.watched {
				if !tt.early {
					f.clock.advance(time.Second)
				}
				select {
				case events <- fswatch.Event{Name: "board.json", Op: "write"}:
				case <-time.After(deadline):
					t.Fatal("the watch loop took no event")
				}
			} else {
				f.fire(timer, time.Second)
			}
			if tt.early {
				floor := f.await(t)
				if asked := f.clock.lastAsked(); asked != time.Second {
					t.Errorf("floor timer = %v; want 1s", asked)
				}
				select {
				case got := <-replies:
					t.Fatalf("poll answered %d %q before the floor timer fired", got.status, got.body)
				default:
				}
				f.fire(floor, time.Second)
			}

			if got := receive(t, replies); got.Unchanged || got.Revision == current {
				t.Errorf("poll = %+v; want a new revision", got)
			}
		})
	}
}
