// open_test.go covers runOpen over real lock and state files in a temporary state directory.
// The spawn, the probe, the liveness, the opener and the bounds are fakes.

package boardcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// openTestToken is the token the fake server answers with; no path or address may carry it.
const openTestToken = "open-test-token-0123456789abcdef"

// openFixture returns deps whose seams succeed by default, over a fresh state directory.
// Its Spawn fails the test, so a test that expects a spawn replaces it.
func openFixture(t *testing.T) openDeps {
	t.Helper()
	paths := boardserve.Paths(t.TempDir())
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return openDeps{
		Paths:   paths,
		Prime:   func() (string, error) { return t.TempDir(), nil },
		Spawn:   func(string, string) error { t.Error("Spawn ran; want none"); return nil },
		Probe:   func(int, string) error { return nil },
		Running: func(int) bool { return true },
		StartOpener: func(string) (<-chan error, error) {
			exited := make(chan error, 1)
			exited <- nil
			return exited, nil
		},
		StartBound: 300 * time.Millisecond,
		Poll:       5 * time.Millisecond,
	}
}

// holdLock takes the server's lock for the rest of the test, as a starting or serving server does.
func holdLock(t *testing.T, paths boardserve.StatePaths) {
	t.Helper()
	held, acquired, err := lock.TryAcquireWriteLock(paths.Lock)
	if err != nil || !acquired {
		t.Fatalf("take the server lock: acquired %v, err %v", acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// writeTestState writes the server state file of paths as the server would.
func writeTestState(paths boardserve.StatePaths, current boardserve.State) error {
	return state.WriteJSON(paths.State, lock.TrackedFileLockPath(paths.State, ".lock"), current)
}

// instantExit returns an opener channel that has already reported exit err.
func instantExit(err error) func(string) (<-chan error, error) {
	return func(string) (<-chan error, error) {
		exited := make(chan error, 1)
		exited <- err
		return exited, nil
	}
}

func TestRunOpen(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("LiveServerAnswersWithoutASpawn", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		holdLock(t, deps.Paths)
		if err := writeTestState(deps.Paths, boardserve.State{PID: 1, Port: 9, Token: openTestToken}); err != nil {
			t.Fatal(err)
		}
		var opened string
		deps.StartOpener = func(path string) (<-chan error, error) {
			opened = path
			return instantExit(nil)(path)
		}
		result, err := runOpen(deps)
		if err != nil {
			t.Fatalf("runOpen: %v", err)
		}
		if result.Started {
			t.Error("Started = true; want false")
		}
		if filepath.Dir(opened) != deps.Paths.Dir {
			t.Errorf("opener path %s is not in the state directory %s", opened, deps.Paths.Dir)
		}
		if strings.Contains(opened, openTestToken) {
			t.Errorf("opener argument %s holds the token", opened)
		}
		launcher, err := os.ReadFile(opened)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(launcher), openTestToken) {
			t.Error("launcher page does not carry the token in its fragment")
		}
		if want := "http://127.0.0.1:9/"; result.Address != want {
			t.Errorf("Address = %q; want %q", result.Address, want)
		}
		if strings.Contains(result.Address, openTestToken) {
			t.Errorf("Address %q holds the token", result.Address)
		}
	})

	t.Run("LockHeldByAStartingServerWaitsForItsNewState", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		holdLock(t, deps.Paths)
		if err := writeTestState(deps.Paths, boardserve.State{PID: 1, Port: 1, Token: "previous-token"}); err != nil {
			t.Fatal(err)
		}
		deps.Running = func(pid int) bool { return pid == 2 }
		written := make(chan error, 1)
		go func() {
			time.Sleep(50 * time.Millisecond)
			written <- writeTestState(deps.Paths, boardserve.State{PID: 2, Port: 7, Token: openTestToken})
		}()
		result, err := runOpen(deps)
		if err != nil {
			t.Fatalf("runOpen: %v", err)
		}
		if werr := <-written; werr != nil {
			t.Fatal(werr)
		}
		if want := "http://127.0.0.1:7/"; result.Address != want {
			t.Errorf("Address = %q; want the new server's %q", result.Address, want)
		}
	})

	refusals := []struct {
		name  string
		setup func(t *testing.T, deps *openDeps)
	}{
		{"NoStateAnswers", func(t *testing.T, deps *openDeps) {}},
		{"TheStatesPidIsNotRunning", func(t *testing.T, deps *openDeps) {
			if err := writeTestState(deps.Paths, boardserve.State{PID: 1, Port: 9, Token: openTestToken}); err != nil {
				t.Fatal(err)
			}
			deps.Running = func(int) bool { return false }
		}},
		{"TheProbeFails", func(t *testing.T, deps *openDeps) {
			if err := writeTestState(deps.Paths, boardserve.State{PID: 1, Port: 9, Token: openTestToken}); err != nil {
				t.Fatal(err)
			}
			deps.Probe = func(int, string) error { return errors.New("no answer") }
		}},
	}
	for _, tt := range refusals {
		t.Run("LockHeldAndNoServerRefuses/"+tt.name, func(t *testing.T) {
			t.Parallel()
			deps := openFixture(t)
			holdLock(t, deps.Paths)
			tt.setup(t, &deps)
			_, err := runOpen(deps)
			if err == nil || !strings.Contains(err.Error(), deps.Paths.Log) {
				t.Fatalf("runOpen error = %v; want a refusal naming the server log %s", err, deps.Paths.Log)
			}
		})
	}

	t.Run("LockFreeStartsAServerAndWaitsForIt", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		prime := t.TempDir()
		deps.Prime = func() (string, error) { return prime, nil }
		if err := writeTestState(deps.Paths, boardserve.State{PID: 1, Port: 5, Token: "leftover-token"}); err != nil {
			t.Fatal(err)
		}
		deps.Probe = func(int, string) error { return nil }
		deps.Running = func(int) bool { return true }
		spawns := 0
		var spawnDir, spawnLog string
		deps.Spawn = func(dir, logPath string) error {
			spawns++
			spawnDir, spawnLog = dir, logPath
			held, acquired, err := lock.TryAcquireWriteLock(deps.Paths.Lock)
			if err != nil || !acquired {
				return fmt.Errorf("take the lock for the fake server: acquired %v, err %v", acquired, err)
			}
			t.Cleanup(func() { _ = held.Release() })
			return writeTestState(deps.Paths, boardserve.State{PID: 6, Port: 6, Token: openTestToken})
		}
		result, err := runOpen(deps)
		if err != nil {
			t.Fatalf("runOpen: %v", err)
		}
		if spawns != 1 {
			t.Errorf("spawns = %d; want 1", spawns)
		}
		if spawnDir != prime {
			t.Errorf("spawn dir = %s; want the prime's anchored directory %s", spawnDir, prime)
		}
		if spawnLog != deps.Paths.Log {
			t.Errorf("spawn log = %s; want %s", spawnLog, deps.Paths.Log)
		}
		if !result.Started {
			t.Error("Started = false; want true")
		}
		if want := "http://127.0.0.1:6/"; result.Address != want {
			t.Errorf("Address = %q; want %q", result.Address, want)
		}
	})

	t.Run("LockFreeServerNeverAnswersRefusesNamingTheLog", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		deps.Spawn = func(string, string) error { return nil }
		_, err := runOpen(deps)
		if err == nil || !strings.Contains(err.Error(), deps.Paths.Log) {
			t.Fatalf("runOpen error = %v; want a refusal naming the server log %s", err, deps.Paths.Log)
		}
	})

	t.Run("PrimeFailureStartsNothing", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		primeErr := errors.New("no prime worktree")
		deps.Prime = func() (string, error) { return "", primeErr }
		_, err := runOpen(deps)
		if !errors.Is(err, primeErr) {
			t.Fatalf("runOpen error = %v; want the prime's error", err)
		}
	})

	t.Run("SpawnFailureNamesTheLogAndStartsNoOpener", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		deps.Spawn = func(string, string) error { return errors.New("exec failed") }
		deps.StartOpener = func(string) (<-chan error, error) {
			t.Error("StartOpener ran after a failed spawn")
			return nil, nil
		}
		_, err := runOpen(deps)
		if err == nil || !strings.Contains(err.Error(), deps.Paths.Log) || !strings.Contains(err.Error(), "way forward") {
			t.Fatalf("runOpen error = %v; want the spawn's error naming the server log and a way forward", err)
		}
	})

	t.Run("OpenerFailureNamesTheOpenerAndTheLauncher", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		holdLock(t, deps.Paths)
		if err := writeTestState(deps.Paths, boardserve.State{PID: 1, Port: 9, Token: openTestToken}); err != nil {
			t.Fatal(err)
		}
		var launcher string
		deps.StartOpener = func(path string) (<-chan error, error) {
			launcher = path
			return instantExit(errors.New("exit status 3"))(path)
		}
		_, err := runOpen(deps)
		if err == nil || !strings.Contains(err.Error(), openerName) || !strings.Contains(err.Error(), launcher) {
			t.Fatalf("runOpen error = %v; want it to name %s and the launcher %s", err, openerName, launcher)
		}
	})

	t.Run("ProductionCapsTheOpenerOnlyForAStrand", func(t *testing.T) {
		t.Parallel()
		location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "prime", AnchorRel: "."}
		if got := productionOpenDeps(location, "").OpenerCap; got != 0 {
			t.Errorf("OpenerCap with no strand = %s; want 0", got)
		}
		if got := productionOpenDeps(location, "ly:task-a:orch").OpenerCap; got <= 0 {
			t.Errorf("OpenerCap of a strand = %s; want a cap", got)
		}
	})

	t.Run("NonZeroOpenerCapReturnsSuccessAtTheCap", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		holdLock(t, deps.Paths)
		if err := writeTestState(deps.Paths, boardserve.State{PID: 1, Port: 9, Token: openTestToken}); err != nil {
			t.Fatal(err)
		}
		deps.OpenerCap = 30 * time.Millisecond
		deps.StartOpener = func(string) (<-chan error, error) { return make(chan error), nil }
		done := make(chan error, 1)
		go func() {
			_, err := runOpen(deps)
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("runOpen: %v; want success at the cap", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("runOpen did not return at the cap")
		}
	})

	t.Run("ZeroOpenerCapWaitsForTheOpenerToExit", func(t *testing.T) {
		t.Parallel()
		deps := openFixture(t)
		holdLock(t, deps.Paths)
		if err := writeTestState(deps.Paths, boardserve.State{PID: 1, Port: 9, Token: openTestToken}); err != nil {
			t.Fatal(err)
		}
		exit := make(chan error)
		deps.StartOpener = func(string) (<-chan error, error) { return exit, nil }
		done := make(chan error, 1)
		go func() {
			_, err := runOpen(deps)
			done <- err
		}()
		select {
		case <-done:
			t.Fatal("runOpen returned before the opener exited")
		case <-time.After(50 * time.Millisecond):
		}
		exit <- nil
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("runOpen: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("runOpen did not return after the opener exited")
		}
	})
}
