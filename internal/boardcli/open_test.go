// open_test.go tests runOpen, the decision `lym board open` makes, and the wiring of the two viewer verbs.
// runOpen runs over fake seams and real lock and state files in a temp directory.
// No row spawns a process or starts an opener, so the tests run in tier0.

package boardcli

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestViewerVerbWiring checks what the viewer verbs derive from the caller's strand name.
func TestViewerVerbWiring(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OnlyAStrandNameCapsTheWaitForTheOpener", func(t *testing.T) {
		t.Parallel()
		location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "prime", AnchorRel: "."}
		if got := openerCap(location, ""); got != 0 {
			t.Errorf("openerCap with no strand name = %s; want none", got)
		}
		// A name that does not parse takes the keep-warm fallback cap, whatever the config holds.
		if got := openerCap(location, "unparsed"); got != shuttleengine.DefaultAwaitCap {
			t.Errorf("openerCap with a strand name = %s; want the keep-warm cap %s", got, shuttleengine.DefaultAwaitCap)
		}
	})

	t.Run("OrchAndOperatorAreNotRefused", func(t *testing.T) {
		t.Parallel()
		for _, strand := range []string{"", "ly:some-task:orch"} {
			if err := refuseRunAgent("open", strand); err != nil {
				t.Errorf("refuseRunAgent(%q) = %v; want nil", strand, err)
			}
		}
	})

	t.Run("ServerStartedUnderAStrandNameCreatesATask", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		config := boardengine.Config{
			Path:         dir,
			Readme:       "Home.md",
			DesignPrefix: "proposal-",
			Types:        []boardengine.Label{{Name: "bug"}},
			SkipGit:      true,
			StrandName:   "ly:some-task:webster",
		}
		server, err := boardserve.NewServer(boardserve.ServerConfig{
			Board:     boardengine.New(serverBoardConfig(config)),
			BoardPath: dir,
			Token:     "token",
			Port:      4321,
			PollBound: time.Second,
			Now:       time.Now,
		})
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		request := httptest.NewRequest(http.MethodPost, "/api/write",
			strings.NewReader(`{"op":"create","slug":"gamma","fields":{"title":"Gamma","labels":["bug"]}}`))
		request.Host = "127.0.0.1:4321"
		request.Header.Set("Authorization", "Bearer token")
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Errorf("create through the write API = %d; want 200: %s", recorder.Code, recorder.Body.String())
		}
	})
}

// openFixture is a state directory with fake seams around runOpen.
// spawns records the prime anchors Spawn was asked to start a server in.
// openers records the launchers StartOpener was handed.
type openFixture struct {
	paths   boardserve.StatePaths
	spawns  []string
	openers []string
	deps    openDeps
}

// newOpenFixture returns a fixture whose prime is /prime/anchor.
// Its Spawn starts nothing and its probe never answers.
func newOpenFixture(t *testing.T) *openFixture {
	t.Helper()
	paths := boardserve.Paths(t.TempDir())
	if err := os.MkdirAll(paths.Dir, 0o755); err != nil {
		t.Fatalf("create the state directory: %v", err)
	}
	f := &openFixture{paths: paths}
	f.deps = openDeps{
		Paths: paths,
		Prime: func() (string, error) { return "/prime/anchor", nil },
		Spawn: func(primeAnchor, logPath string) error {
			f.spawns = append(f.spawns, primeAnchor)
			return nil
		},
		Probe:   func(port int, token string) bool { return false },
		Running: func(pid int) bool { return true },
		StartOpener: func(launcher string) (<-chan error, error) {
			f.openers = append(f.openers, launcher)
			return finishedOpener(nil), nil
		},
		StartBound: 50 * time.Millisecond,
		Poll:       time.Millisecond,
	}
	return f
}

// finishedOpener returns an opener channel that already holds its exit status.
func finishedOpener(err error) <-chan error {
	exited := make(chan error, 1)
	exited <- err
	return exited
}

// writeServerState records a server's state file the way the server writes it.
func writeServerState(t *testing.T, paths boardserve.StatePaths, s boardserve.State) {
	t.Helper()
	if err := state.WriteJSON(paths.State, paths.StateLock, s); err != nil {
		t.Fatalf("write the state file: %v", err)
	}
}

// holdServerLock takes the server lock the way a running server holds it, until the test ends.
func holdServerLock(t *testing.T, paths boardserve.StatePaths) {
	t.Helper()
	held, err := lock.AcquireWriteLock(paths.Lock)
	if err != nil {
		t.Fatalf("hold the server lock: %v", err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// requireRefusal fails the test unless err refuses with a way forward and names the server log.
func requireRefusal(t *testing.T, err error, log string) {
	t.Helper()
	if err == nil {
		t.Fatalf("runOpen returned no error; want a refusal naming %s", log)
	}
	for _, want := range []string{log, "way forward"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("runOpen refused with %q; want it to contain %q", err, want)
		}
	}
}

// TestRunOpen drives runOpen through each case the verb decides on.
// The cases are a held lock, a free lock, the failures of each seam and the opener's wait.
func TestRunOpen(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const token = "token-of-the-live-server"
	live := boardserve.State{PID: 4242, Port: 4321, Token: token}

	t.Run("LiveServerAnswersAndNothingStarts", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		holdServerLock(t, f.paths)
		writeServerState(t, f.paths, live)
		f.deps.Probe = func(port int, got string) bool { return port == live.Port && got == token }

		result, err := runOpen(f.deps)
		if err != nil {
			t.Fatalf("runOpen: %v", err)
		}
		if result.Started || len(f.spawns) != 0 {
			t.Errorf("Started = %t with %d spawns; want no server started", result.Started, len(f.spawns))
		}
		if len(f.openers) != 1 {
			t.Fatalf("StartOpener calls = %d; want 1", len(f.openers))
		}
		if filepath.Dir(f.openers[0]) != f.paths.Dir {
			t.Errorf("launcher %s is not under the state directory %s", f.openers[0], f.paths.Dir)
		}
		if strings.Contains(f.openers[0], token) || strings.Contains(result.Address, token) {
			t.Errorf("the launcher path or the address holds the token")
		}
		if result.Address != boardserve.PageAddress(live.Port) {
			t.Errorf("Address = %q; want %q", result.Address, boardserve.PageAddress(live.Port))
		}
	})

	t.Run("NewServerWrittenMidWaitIsTheAnswer", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		// The answer takes a second probe, so the bound must not expire on a slow machine before it.
		f.deps.StartBound = time.Minute
		holdServerLock(t, f.paths)
		writeServerState(t, f.paths, boardserve.State{PID: 1, Port: 1111, Token: "old"})
		newServer := boardserve.State{PID: 2, Port: 2222, Token: "new"}
		probes := 0
		f.deps.Probe = func(port int, got string) bool {
			probes++
			if probes == 2 {
				writeServerState(t, f.paths, newServer)
			}
			return got == newServer.Token
		}

		result, err := runOpen(f.deps)
		if err != nil {
			t.Fatalf("runOpen: %v", err)
		}
		if result.Address != boardserve.PageAddress(newServer.Port) {
			t.Errorf("Address = %q; want the new server's %q", result.Address, boardserve.PageAddress(newServer.Port))
		}
		if result.Started || len(f.spawns) != 0 {
			t.Errorf("Started = %t with %d spawns; want no server started", result.Started, len(f.spawns))
		}
	})

	t.Run("LockHeldAndNoStateAnswersIsRefused", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		holdServerLock(t, f.paths)

		_, err := runOpen(f.deps)
		requireRefusal(t, err, f.paths.Log)
		if len(f.spawns) != 0 {
			t.Errorf("Spawn called %d times; want none while a server holds the lock", len(f.spawns))
		}
	})

	t.Run("LockHeldAndStatePidNotRunningIsRefused", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		holdServerLock(t, f.paths)
		writeServerState(t, f.paths, live)
		f.deps.Running = func(pid int) bool { return false }
		f.deps.Probe = func(port int, got string) bool { return true }

		_, err := runOpen(f.deps)
		requireRefusal(t, err, f.paths.Log)
		if len(f.spawns) != 0 {
			t.Errorf("Spawn called %d times; want none", len(f.spawns))
		}
	})

	t.Run("FreeLockWithPreviousStateStartsOneServerAndWaitsForIt", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		writeServerState(t, f.paths, boardserve.State{PID: 1, Port: 1111, Token: "old"})
		fresh := boardserve.State{PID: 3, Port: 2222, Token: "fresh"}
		f.deps.Spawn = func(primeAnchor, logPath string) error {
			f.spawns = append(f.spawns, primeAnchor)
			writeServerState(t, f.paths, fresh)
			return nil
		}
		f.deps.Probe = func(port int, got string) bool { return got == fresh.Token }

		result, err := runOpen(f.deps)
		if err != nil {
			t.Fatalf("runOpen: %v", err)
		}
		if !slices.Equal(f.spawns, []string{"/prime/anchor"}) {
			t.Errorf("Spawn anchors = %v; want one spawn in the prime's anchored directory", f.spawns)
		}
		if !result.Started {
			t.Errorf("Started = false; want true after a spawn")
		}
		if result.Address != boardserve.PageAddress(fresh.Port) {
			t.Errorf("Address = %q; want the new server's %q", result.Address, boardserve.PageAddress(fresh.Port))
		}
		if strings.Contains(result.Address, fresh.Token) {
			t.Errorf("the address holds the token")
		}
		if len(f.openers) != 1 {
			t.Errorf("StartOpener calls = %d; want 1", len(f.openers))
		}
	})

	t.Run("FreeLockAndServerNeverAnswersIsRefused", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)

		_, err := runOpen(f.deps)
		requireRefusal(t, err, f.paths.Log)
		if len(f.spawns) != 1 {
			t.Errorf("Spawn called %d times; want 1", len(f.spawns))
		}
		if len(f.openers) != 0 {
			t.Errorf("StartOpener called %d times; want none without an answering server", len(f.openers))
		}
	})

	t.Run("FreeLockAndPrimeFailsReturnsItsErrorAndStartsNothing", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.deps.Prime = func() (string, error) { return "", errors.New("no prime worktree") }

		_, err := runOpen(f.deps)
		if err == nil || !strings.Contains(err.Error(), "no prime worktree") {
			t.Fatalf("runOpen error = %v; want the prime's error", err)
		}
		if len(f.spawns) != 0 {
			t.Errorf("Spawn called %d times; want none", len(f.spawns))
		}
	})

	t.Run("FreeLockAndSpawnFailsNamesTheLogAndStartsNoOpener", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.deps.Spawn = func(primeAnchor, logPath string) error { return errors.New("exec refused") }

		_, err := runOpen(f.deps)
		requireRefusal(t, err, f.paths.Log)
		if len(f.openers) != 0 {
			t.Errorf("StartOpener called %d times; want none after a failed spawn", len(f.openers))
		}
	})

	t.Run("OpenerFailureNamesTheOpenerAndTheLauncher", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		holdServerLock(t, f.paths)
		writeServerState(t, f.paths, live)
		f.deps.Probe = func(port int, got string) bool { return got == token }
		f.deps.StartOpener = func(launcher string) (<-chan error, error) {
			f.openers = append(f.openers, launcher)
			return finishedOpener(errors.New("exit status 3")), nil
		}

		_, err := runOpen(f.deps)
		if err == nil {
			t.Fatalf("runOpen returned no error; want the opener's failure")
		}
		for _, want := range []string{openerName, f.openers[0], "way forward"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("runOpen error %q; want it to contain %q", err, want)
			}
		}
	})

	t.Run("OpenerThatCannotStartNamesTheOpener", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		holdServerLock(t, f.paths)
		writeServerState(t, f.paths, live)
		f.deps.Probe = func(port int, got string) bool { return got == token }
		f.deps.StartOpener = func(launcher string) (<-chan error, error) {
			return nil, errors.New("no such file")
		}

		_, err := runOpen(f.deps)
		if err == nil || !strings.Contains(err.Error(), openerName) {
			t.Errorf("runOpen error = %v; want it to name %s", err, openerName)
		}
	})

	t.Run("NonZeroOpenerCapSucceedsWhileTheOpenerRuns", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		holdServerLock(t, f.paths)
		writeServerState(t, f.paths, live)
		f.deps.Probe = func(port int, got string) bool { return got == token }
		f.deps.OpenerCap = 10 * time.Millisecond
		f.deps.StartOpener = func(launcher string) (<-chan error, error) { return make(chan error), nil }

		if _, err := runOpen(f.deps); err != nil {
			t.Fatalf("runOpen at the cap: %v; want success while the opener runs", err)
		}
	})

	t.Run("ZeroOpenerCapReturnsOnlyAfterTheOpenerExits", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		holdServerLock(t, f.paths)
		writeServerState(t, f.paths, live)
		f.deps.Probe = func(port int, got string) bool { return got == token }
		opened := make(chan struct{})
		release := make(chan error)
		f.deps.StartOpener = func(launcher string) (<-chan error, error) {
			close(opened)
			return release, nil
		}
		type outcome struct {
			err error
		}
		done := make(chan outcome, 1)
		go func() {
			_, err := runOpen(f.deps)
			done <- outcome{err: err}
		}()
		<-opened
		select {
		case got := <-done:
			t.Fatalf("runOpen returned (%v) before the opener exited", got.err)
		default:
		}
		release <- nil
		if got := <-done; got.err != nil {
			t.Fatalf("runOpen after the opener exited: %v", got.err)
		}
	})
}
