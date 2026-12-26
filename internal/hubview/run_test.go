// run_test.go tests the server's lifecycle in process on a loopback port, with an injected clock.

package hubview_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// testDeadline bounds every wait for something a test expects to happen;
// it is reached only when a test fails.
const testDeadline = 10 * time.Second

// fakeTimer is one After call of the server, fired by the test.
type fakeTimer struct {
	d    time.Duration
	fire chan time.Time
}

// fakeClock is the injected clock: it moves only when a test moves it, and hands each timer to the test.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers chan fakeTimer
}

// newFakeClock returns a fake clock set to the start of 2030, UTC.
func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), timers: make(chan fakeTimer, 16)}
}

// Now returns the time the test has moved the clock to.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// After returns a channel that receives only when the test fires the timer of duration d.
func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	timer := fakeTimer{d: d, fire: make(chan time.Time, 1)}
	c.timers <- timer
	return timer.fire
}

// next returns the timer the server waits on next, which it asks for only once its previous wake is done.
func (c *fakeClock) next(t *testing.T) fakeTimer {
	t.Helper()
	select {
	case timer := <-c.timers:
		return timer
	case <-time.After(testDeadline):
		t.Fatal("the server asked for no timer")
		return fakeTimer{}
	}
}

// wake moves the clock forward by d and fires timer.
func (c *fakeClock) wake(timer fakeTimer, d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	c.mu.Unlock()
	timer.fire <- now
}

// heldPorts opens loopback listeners whose ports stay bound until the test ends,
// so that no other process can take one between two servers.
// A port is free to the servers again once the listener on it is closed.
// It serves one server at a time.
type heldPorts struct {
	listeners map[string]*heldListener
}

// newHeldPorts returns a heldPorts with no port bound, which lets go of its ports after the servers t starts later end.
func newHeldPorts(t *testing.T) *heldPorts {
	t.Helper()
	ports := &heldPorts{listeners: map[string]*heldListener{}}
	t.Cleanup(func() {
		for _, listener := range ports.listeners {
			_ = listener.TCPListener.Close()
		}
	})
	return ports
}

// Listen opens a listener as net.Listen does, and takes a port it holds as free once its last listener is closed.
func (p *heldPorts) Listen(network, address string) (net.Listener, error) {
	if last, held := p.listeners[address]; held {
		if !last.closed.Load() {
			return nil, fmt.Errorf("listen on %s: a server still listens there", address)
		}
		if err := last.SetDeadline(time.Time{}); err != nil {
			return nil, err
		}
		next := &heldListener{TCPListener: last.TCPListener}
		p.listeners[address] = next
		return next, nil
	}
	bound, err := net.Listen(network, address)
	if err != nil {
		return nil, err
	}
	listener := &heldListener{TCPListener: bound.(*net.TCPListener)}
	p.listeners[bound.Addr().String()] = listener
	return listener, nil
}

// heldListener is a listener whose Close ends its Accept calls and leaves the port bound.
type heldListener struct {
	*net.TCPListener
	closed atomic.Bool
}

// Accept implements net.Listener.
func (l *heldListener) Accept() (net.Conn, error) {
	conn, err := l.TCPListener.Accept()
	if err != nil && l.closed.Load() {
		return nil, net.ErrClosed
	}
	return conn, err
}

// Close implements net.Listener.
func (l *heldListener) Close() error {
	l.closed.Store(true)
	return l.SetDeadline(time.Unix(1, 0))
}

// runOptions returns the options of a server over a temporary state directory that accepts every hub.
func runOptions(t *testing.T, clock *fakeClock) hubview.Options {
	t.Helper()
	return hubview.Options{
		Paths:         hubview.Paths(t.TempDir()),
		LockWait:      50 * time.Millisecond,
		IdleBound:     10 * time.Minute,
		ShutdownBound: testDeadline,
		CheckHub:      func(path string) (string, error) { return path, nil },
		ListHubs:      func([]string) []hubview.Hub { return nil },
		CheckBinary:   func(func(), func(error)) {},
		Replaced:      func() bool { return false },
		Setenv:        func(string, string) error { return nil },
		Log:           io.Discard,
		Now:           clock.Now,
		After:         clock.After,
	}
}

// startRun runs the server in the background and ends it when the test does.
// It returns a function that waits for Run's result.
func startRun(t *testing.T, opts hubview.Options) (wait func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var result error
	go func() {
		defer close(done)
		result = hubview.Run(ctx, opts)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return func() error {
		t.Helper()
		select {
		case <-done:
			return result
		case <-time.After(testDeadline):
			t.Fatal("Run did not return")
			return nil
		}
	}
}

// readState reads the state record a server left.
func readState(t *testing.T, paths hubview.StatePaths) hubview.State {
	t.Helper()
	st, found, err := hubview.ReadState(paths)
	if err != nil || !found {
		t.Fatalf("ReadState = %v, %v; want a record", found, err)
	}
	return st
}

// ask sends the server st describes one request of its own page and returns the answer's status.
func ask(t *testing.T, st hubview.State, method, route string, form url.Values) int {
	t.Helper()
	status, _ := fetch(t, st, method, route, form)
	return status
}

// fetch sends the server st describes one request of its own page and returns the answer's status and body.
func fetch(t *testing.T, st hubview.State, method, route string, form url.Values) (int, string) {
	t.Helper()
	origin := "http://127.0.0.1:" + strconv.Itoa(st.ServingPort())
	request, err := http.NewRequest(method, origin+route, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	request.AddCookie(&http.Cookie{Name: hubview.CookieName(st.ServingPort()), Value: st.Token})
	request.Header.Set("Origin", origin)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: testDeadline}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, route, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("%s %s: read the body: %v", method, route, err)
	}
	return response.StatusCode, string(body)
}

// wantOwnerOnly fails the test unless path is readable and writable by its owner alone.
func wantOwnerOnly(t *testing.T, path string) {
	t.Helper()
	// Windows ignores the permission bits.
	if runtime.GOOS == "windows" {
		return
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("Stat(%s) = %v, %v; want mode 0600", path, info, err)
	}
}

func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("FreshServeRewritesThePreviousRecordAndServesAlone", func(t *testing.T) {
		t.Parallel()
		clock := newFakeClock()
		opts := runOptions(t, clock)
		var log bytes.Buffer
		opts.Log = &log
		opts.CheckHub = func(path string) (string, error) {
			if path == "/hubs/gone" {
				return "", errors.New("no prime resolves")
			}
			return path, nil
		}
		paths := opts.Paths
		if live, err := hubview.Live(paths); live || err != nil {
			t.Errorf("Live before any server = %v, %v; want false, nil", live, err)
		}
		if _, err := os.Stat(paths.Dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat(state directory) = %v; want it absent", err)
		}

		free, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("find a free port: %v", err)
		}
		devPort := free.Addr().(*net.TCPAddr).Port
		if err := free.Close(); err != nil {
			t.Fatalf("free the port: %v", err)
		}
		previous, err := json.Marshal(hubview.State{
			PID: 1, Token: "old", Port: devPort, DevDir: "/dev-dir", DevPorts: []int{devPort},
			Hubs:     []hubview.HandedHub{{Path: "/hubs/kept"}, {Path: "/hubs/gone"}, {Path: "/hubs/dev", Dev: true}},
			Outcomes: []hubview.ActionOutcome{{Hub: "aa", Key: "halts/alpha/0", Action: "cancel", Refusal: "an earlier server's"}},
		})
		if err != nil {
			t.Fatalf("encode the previous state: %v", err)
		}
		if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
			t.Fatalf("create the state directory: %v", err)
		}
		if err := os.WriteFile(paths.State, previous, 0o644); err != nil {
			t.Fatalf("write the previous state: %v", err)
		}

		startRun(t, opts)
		clock.next(t)
		st := readState(t, paths)
		if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(st.Token) || st.Port == 0 || st.Port == devPort {
			t.Errorf("state = %+v; want a new 32-hex-character token and a port other than the dev port %d", st, devPort)
		}
		want := hubview.State{
			PID: os.Getpid(), Token: st.Token, Port: st.Port, DevPorts: []int{devPort},
			Hubs: []hubview.HandedHub{{Path: "/hubs/kept"}},
		}
		if !reflect.DeepEqual(st, want) {
			t.Errorf("state = %+v; want %+v", st, want)
		}
		wantOwnerOnly(t, paths.State)
		if live, err := hubview.Live(paths); !live || err != nil {
			t.Errorf("Live while serving = %v, %v; want true, nil", live, err)
		}

		written, _ := os.ReadFile(paths.State)
		if err := hubview.Run(context.Background(), runOptionsOver(t, clock, paths)); !errors.Is(err, hubview.ErrRunning) {
			t.Errorf("second Run = %v; want ErrRunning", err)
		}
		if after, _ := os.ReadFile(paths.State); !bytes.Equal(after, written) {
			t.Errorf("second Run rewrote the state to %s", after)
		}

		status := ask(t, st, http.MethodPost, hubview.HubsRoute, url.Values{"path": {"/hubs/new"}})
		wantHubs := []hubview.HandedHub{{Path: "/hubs/kept"}, {Path: "/hubs/new"}}
		if got := readState(t, paths).Hubs; status != http.StatusNoContent || !slices.Equal(got, wantHubs) {
			t.Errorf("handing a hub = %d, hubs %+v; want 204, %+v", status, got, wantHubs)
		}
		wantOwnerOnly(t, paths.State)

		launcher, err := hubview.WriteLauncher(paths, st, "aa", "")
		if err != nil {
			t.Fatalf("WriteLauncher: %v", err)
		}
		wantOwnerOnly(t, launcher)
		page, _ := os.ReadFile(launcher)
		found := regexp.MustCompile(`location\.replace\((".*")\)`).FindSubmatch(page)
		var target string
		if found == nil || json.Unmarshal(found[1], &target) != nil {
			t.Fatalf("launcher = %q; want a script that replaces the location", page)
		}
		if wantTarget := fmt.Sprintf("http://127.0.0.1:%d/auth?token=%s&hub=aa", st.Port, st.Token); target != wantTarget {
			t.Errorf("launcher target = %q; want %q", target, wantTarget)
		}

		// The log is read only now, after the last request, while the loop still waits on its first timer.
		if wantLine := fmt.Sprintf("lym view serve pid %d\n", os.Getpid()); !strings.Contains(log.String(), wantLine) {
			t.Errorf("log = %q; want the line %q", log.String(), wantLine)
		}
	})

	t.Run("DevServeKeepsItsOwnPortAndTheDevMarks", func(t *testing.T) {
		t.Parallel()
		clock := newFakeClock()
		opts := runOptions(t, clock)
		opts.DevDir = t.TempDir()
		opts.Listen = newHeldPorts(t).Listen
		paths := opts.Paths

		free, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("find a free port: %v", err)
		}
		plainPort := free.Addr().(*net.TCPAddr).Port
		if err := free.Close(); err != nil {
			t.Fatalf("free the port: %v", err)
		}
		previous, err := json.Marshal(hubview.State{
			PID: 1, Token: "old", Port: plainPort,
			Hubs: []hubview.HandedHub{{Path: "/hubs/dev", Dev: true}, {Path: "/hubs/plain"}},
		})
		if err != nil {
			t.Fatalf("encode the previous state: %v", err)
		}
		if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
			t.Fatalf("create the state directory: %v", err)
		}
		if err := os.WriteFile(paths.State, previous, 0o600); err != nil {
			t.Fatalf("write the previous state: %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- hubview.Run(ctx, opts) }()
		clock.next(t)
		st := readState(t, paths)
		if st.Port != plainPort || st.DevPort == 0 || st.DevPort == plainPort || st.DevDir != opts.DevDir ||
			!slices.Equal(st.DevPorts, []int{st.DevPort}) {
			t.Errorf("state = %+v; want the port %d kept and a dev port of its own on %s", st, plainPort, opts.DevDir)
		}
		status := ask(t, st, http.MethodPost, hubview.HubsRoute, url.Values{"path": {"/hubs/new"}})
		wantHubs := []hubview.HandedHub{{Path: "/hubs/dev", Dev: true}, {Path: "/hubs/plain"}, {Path: "/hubs/new", Dev: true}}
		if got := readState(t, paths).Hubs; status != http.StatusNoContent || !slices.Equal(got, wantHubs) {
			t.Errorf("handing a hub = %d, hubs %+v; want 204, %+v", status, got, wantHubs)
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run = %v; want nil", err)
			}
		case <-time.After(testDeadline):
			t.Fatal("Run did not return")
		}

		again := runOptionsOver(t, clock, paths)
		again.DevDir, again.KeepIdentity, again.Listen = opts.DevDir, true, opts.Listen
		startRun(t, again)
		clock.next(t)
		got := readState(t, paths)
		if got.DevPort != st.DevPort || got.Port != plainPort || !slices.Equal(got.Hubs, wantHubs) {
			t.Errorf("state of the next dev server = %+v; want the dev port %d and hubs %+v", got, st.DevPort, wantHubs)
		}
	})

	t.Run("AReexecHandsOnThePortAndIdentityAndAFailedOneEndsTheServer", func(t *testing.T) {
		t.Parallel()
		clock := newFakeClock()
		opts := runOptions(t, clock)
		// Windows hands no socket on, so the test itself keeps the port bound between the two servers.
		if runtime.GOOS == "windows" {
			opts.Listen = newHeldPorts(t).Listen
		}
		paths := opts.Paths
		environment := map[string]string{}
		opts.Setenv = func(key, value string) error {
			environment[key] = value
			return nil
		}
		var st hubview.State
		var inherited net.Listener
		liveAtExec := true
		opts.Replaced = func() bool { return true }
		// It stands for an exec that succeeds: the next server takes over what this one left open.
		opts.CheckBinary = func(beforeExec func(), _ func(error)) {
			if inherited != nil {
				return
			}
			beforeExec()
			liveAtExec, _ = hubview.Live(paths)
			// Windows replaces no process, so it hands no socket on.
			if runtime.GOOS == "windows" {
				return
			}
			if taken, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(st.Port))); err == nil {
				_ = taken.Close()
				t.Errorf("the port %d was free at the exec; want it held", st.Port)
			}
			var err error
			if inherited, err = hubview.InheritListener(environment[hubview.ListenerEnv]); err != nil {
				t.Errorf("InheritListener: %v", err)
			}
		}

		wait := startRun(t, opts)
		timer := clock.next(t)
		st = readState(t, paths)
		clock.wake(timer, time.Second)
		if err := wait(); err != nil {
			t.Errorf("Run = %v; want nil", err)
		}
		if live, err := hubview.Live(paths); liveAtExec || live || err != nil {
			t.Errorf("Live at the exec and after Run = %v, %v, %v; want the lock free at both", liveAtExec, live, err)
		}
		if got := environment["LYM_VIEW_REEXEC"]; got != "1" {
			t.Errorf("LYM_VIEW_REEXEC = %q; want 1", got)
		}
		wantNames := []string{"LYM_VIEW_LISTENER", "LYM_VIEW_REEXEC"}
		if runtime.GOOS == "windows" {
			wantNames = []string{"LYM_VIEW_REEXEC"}
		}
		if got := slices.Sorted(maps.Keys(environment)); !slices.Equal(got, wantNames) {
			t.Errorf("variables set at the exec = %v; want %v", got, wantNames)
		}
		if got := readState(t, paths); got.Token != st.Token || got.Port != st.Port {
			t.Errorf("state after the exec = %+v; want the token and port of %+v", got, st)
		}

		kept := readState(t, paths)
		kept.Outcomes = []hubview.ActionOutcome{{Hub: "aa", Key: "halts/alpha/0", Action: "cancel", Refusal: "the run is landing"}}
		encoded, err := json.Marshal(kept)
		if err != nil {
			t.Fatalf("encode the state: %v", err)
		}
		if err := os.WriteFile(paths.State, encoded, 0o600); err != nil {
			t.Fatalf("write the state: %v", err)
		}

		// The first server may have left a timer on its clock.
		clock = newFakeClock()
		again := runOptionsOver(t, clock, paths)
		again.KeepIdentity, again.Inherited, again.Listen = true, inherited, opts.Listen
		errExec := errors.New("exec refused")
		again.Replaced = func() bool { return true }
		again.CheckBinary = func(beforeExec func(), failed func(error)) {
			beforeExec()
			failed(errExec)
		}
		again.ListHubs = func([]string) []hubview.Hub {
			return []hubview.Hub{{Shortname: "aa", Path: "/hubs/aa", ReadRuns: func() ([]hubview.HubRun, error) {
				return []hubview.HubRun{{Slug: "alpha", State: runfsm.Halted, Row: "Plan", Halt: &hubview.Halt{
					Class: stopclass.ClassOperatorStep, HaltsAtRow: 1,
				}}}, nil
			}}}
		}
		wait = startRun(t, again)
		timer = clock.next(t)
		got := readState(t, paths)
		if got.Token != st.Token || got.Port != st.Port {
			t.Errorf("state of the next server = %+v; want the token and port of %+v", got, st)
		}
		if !reflect.DeepEqual(got.Outcomes, kept.Outcomes) {
			t.Errorf("outcomes of the next server = %+v; want %+v", got.Outcomes, kept.Outcomes)
		}
		status, panel := fetch(t, got, http.MethodGet, "/h/aa/p/inbox?l=now&w=8&h=4", nil)
		if status != http.StatusOK || !strings.Contains(panel, `<span class="cause">the run is landing</span>`) {
			t.Errorf("inbox of the next server = %d, %s; want 200 with the kept refusal", status, panel)
		}

		clock.wake(timer, time.Second)
		if err := wait(); !errors.Is(err, errExec) {
			t.Errorf("Run after a failed exec = %v; want the exec's error", err)
		}
		if live, err := hubview.Live(paths); live || err != nil {
			t.Errorf("Live after a failed exec = %v, %v; want false, nil", live, err)
		}
	})

	t.Run("AStopWithNothingInFlightReturnsWithoutAClockWake", func(t *testing.T) {
		t.Parallel()
		clock := newFakeClock()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		opts := runOptions(t, clock)
		go func() { done <- hubview.Run(ctx, opts) }()
		clock.next(t)
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run = %v; want nil", err)
			}
		case <-time.After(testDeadline):
			t.Fatal("Run did not return")
		}
	})

	t.Run("BacksOffWhileUnaskedAndEndsAtTheIdleBound", func(t *testing.T) {
		t.Parallel()
		clock := newFakeClock()
		opts := runOptions(t, clock)
		wait := startRun(t, opts)
		timer := clock.next(t)
		st := readState(t, opts.Paths)

		durations := []time.Duration{timer.d}
		var elapsed time.Duration
		step := func(d time.Duration) {
			elapsed += d
			clock.wake(timer, d)
			timer = clock.next(t)
			durations = append(durations, timer.d)
		}
		for range 4 {
			step(timer.d)
		}
		if status := ask(t, st, http.MethodGet, "/static/view.css", nil); status != http.StatusOK {
			t.Fatalf("request = %d; want 200", status)
		}
		step(timer.d)
		want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second, time.Second}
		if !slices.Equal(durations, want) {
			t.Errorf("timer durations = %v; want %v", durations, want)
		}

		// The idle bound has passed since the server's start and not since the request, so the server goes on.
		step(opts.IdleBound + time.Second - elapsed)
		clock.wake(timer, time.Minute)
		if err := wait(); err != nil {
			t.Errorf("Run = %v; want nil", err)
		}
		if live, err := hubview.Live(opts.Paths); live || err != nil {
			t.Errorf("Live after the idle exit = %v, %v; want false, nil", live, err)
		}
	})
}

// runOptionsOver returns the options of a server that accepts every hub over the files of an earlier server.
func runOptionsOver(t *testing.T, clock *fakeClock, paths hubview.StatePaths) hubview.Options {
	t.Helper()
	opts := runOptions(t, clock)
	opts.Paths = paths
	return opts
}
