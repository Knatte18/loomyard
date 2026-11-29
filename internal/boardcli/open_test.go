// open_test.go covers runOpen against fake seams over real lock and state files.

package boardcli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	oldToken = "old-token"
	newToken = "new-token"
	primeDir = "/hub/prime/anchor"
)

// openFixture is a server state directory with fake seams that record what runOpen asked of them.
// Its default seams answer a server holding newToken and an opener that exits cleanly.
type openFixture struct {
	t      *testing.T
	deps   openDeps
	spawns []string
	opened []string
}

func newOpenFixture(t *testing.T) *openFixture {
	t.Helper()
	paths := boardserve.Paths(t.TempDir())
	if err := os.MkdirAll(paths.Dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	f := &openFixture{t: t}
	f.deps = openDeps{
		Paths: paths,
		Prime: func() (string, error) { return primeDir, nil },
		Spawn: func(dir, logPath string) error {
			f.spawns = append(f.spawns, dir+" "+logPath)
			return nil
		},
		Probe: func(port int, token string) error {
			if token != newToken {
				return errors.New("wrong token")
			}
			return nil
		},
		Running: func(int) bool { return true },
		StartOpener: func(path string) (<-chan error, error) {
			f.opened = append(f.opened, path)
			exited := make(chan error, 1)
			exited <- nil
			return exited, nil
		},
		// Long enough that only a server that never answers reaches it.
		StartBound: time.Minute,
		Poll:       time.Millisecond,
	}
	return f
}

func (f *openFixture) holdLock() {
	f.t.Helper()
	held, err := lock.AcquireWriteLock(f.deps.Paths.Lock)
	if err != nil {
		f.t.Fatalf("AcquireWriteLock: %v", err)
	}
	f.t.Cleanup(func() { _ = held.Release() })
}

func (f *openFixture) writeState(port int, token string) {
	f.t.Helper()
	content := fmt.Sprintf(`{"pid":100,"port":%d,"token":%q}`, port, token)
	if err := os.WriteFile(f.deps.Paths.State, []byte(content), 0o600); err != nil {
		f.t.Fatalf("write the state: %v", err)
	}
}

// replaceStateOnFirstProbe writes the new server's state once the old one has been probed and refused.
func (f *openFixture) replaceStateOnFirstProbe() {
	probe := f.deps.Probe
	f.deps.Probe = func(port int, token string) error {
		if token == oldToken {
			f.writeState(4000, newToken)
		}
		return probe(port, token)
	}
}

// requireOpened checks a successful run against the server on port 4000.
func (f *openFixture) requireOpened(got openResult, err error, started bool) {
	f.t.Helper()
	if err != nil {
		f.t.Fatalf("runOpen = %v; want success", err)
	}
	want := openResult{Address: "http://127.0.0.1:4000/", Launcher: f.deps.Paths.Launcher, Started: started}
	if got != want {
		f.t.Errorf("runOpen = %+v; want %+v", got, want)
	}
	if len(f.opened) != 1 || f.opened[0] != f.deps.Paths.Launcher || strings.Contains(f.opened[0], newToken) {
		f.t.Errorf("opener arguments = %v; want only %s", f.opened, f.deps.Paths.Launcher)
	}
}

// requireRefused checks that runOpen failed naming every one of wants.
func (f *openFixture) requireRefused(err error, wants ...string) {
	f.t.Helper()
	if err == nil {
		f.t.Fatal("runOpen succeeded; want a refusal")
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			f.t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestProductionOpenDepsCapsTheOpenerForAStrandAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "x", AnchorRel: "."}

	if got := productionOpenDeps(location, "ly:orch").OpenerCap; got <= 0 {
		t.Errorf("OpenerCap with a strand name = %v; want a positive cap", got)
	}
	if got := productionOpenDeps(location, "").OpenerCap; got != 0 {
		t.Errorf("OpenerCap with no strand name = %v; want 0", got)
	}
}

func TestRunOpen(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ReusesALiveServer", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.holdLock()
		f.writeState(4000, newToken)

		got, err := runOpen(f.deps)

		f.requireOpened(got, err, false)
		if len(f.spawns) != 0 {
			t.Errorf("spawns = %v; want none", f.spawns)
		}
	})

	t.Run("WaitsForAStartingServersState", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.holdLock()
		f.writeState(3000, oldToken)
		f.replaceStateOnFirstProbe()

		got, err := runOpen(f.deps)

		f.requireOpened(got, err, false)
	})

	unanswered := []struct {
		name    string
		state   bool
		running bool
	}{
		{name: "RefusesALiveLockWithNoState", running: true},
		{name: "RefusesAStateOfAStoppedProcess", state: true},
	}
	for _, tt := range unanswered {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newOpenFixture(t)
			f.holdLock()
			if tt.state {
				f.writeState(4000, newToken)
			}
			f.deps.Running = func(int) bool { return tt.running }
			f.deps.StartBound = 20 * time.Millisecond

			_, err := runOpen(f.deps)

			f.requireRefused(err, "did not answer", f.deps.Paths.Log, "way forward:")
			if len(f.spawns) != 0 || len(f.opened) != 0 {
				t.Errorf("spawns = %v, opened = %v; want neither", f.spawns, f.opened)
			}
		})
	}

	t.Run("StartsAServerOverALeftoverState", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.writeState(3000, oldToken)
		f.replaceStateOnFirstProbe()
		spawn := f.deps.Spawn
		f.deps.Spawn = func(dir, logPath string) error {
			f.holdLock()
			return spawn(dir, logPath)
		}

		got, err := runOpen(f.deps)

		f.requireOpened(got, err, true)
		if want := primeDir + " " + f.deps.Paths.Log; len(f.spawns) != 1 || f.spawns[0] != want {
			t.Errorf("spawns = %v; want one, %q", f.spawns, want)
		}
	})

	t.Run("RefusesAStartedServerThatNeverAnswers", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.writeState(3000, oldToken)
		f.deps.StartBound = 20 * time.Millisecond

		_, err := runOpen(f.deps)

		f.requireRefused(err, "did not answer", f.deps.Paths.Log)
		if len(f.spawns) != 1 || len(f.opened) != 0 {
			t.Errorf("spawns = %v, opened = %v; want one spawn and no opener", f.spawns, f.opened)
		}
	})

	t.Run("ReturnsAnUnresolvedPrime", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		unresolved := errors.New("no prime")
		f.deps.Prime = func() (string, error) { return "", unresolved }

		_, err := runOpen(f.deps)

		if !errors.Is(err, unresolved) {
			t.Errorf("runOpen = %v; want %v", err, unresolved)
		}
		if len(f.spawns) != 0 {
			t.Errorf("spawns = %v; want none", f.spawns)
		}
	})

	t.Run("RefusesAFailedSpawn", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.deps.Spawn = func(string, string) error { return errors.New("no binary") }

		_, err := runOpen(f.deps)

		f.requireRefused(err, "no binary", f.deps.Paths.Log, "way forward:")
		if len(f.opened) != 0 {
			t.Errorf("opened = %v; want none", f.opened)
		}
	})

	failingOpeners := []struct {
		name  string
		start func(string) (<-chan error, error)
	}{
		{"RefusesAnOpenerThatDoesNotStart", func(string) (<-chan error, error) { return nil, errors.New("opener broke") }},
		{"RefusesAnOpenerThatExitsInError", func(string) (<-chan error, error) {
			exited := make(chan error, 1)
			exited <- errors.New("opener broke")
			return exited, nil
		}},
	}
	for _, tt := range failingOpeners {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newOpenFixture(t)
			f.holdLock()
			f.writeState(4000, newToken)
			f.deps.StartOpener = tt.start

			_, err := runOpen(f.deps)

			f.requireRefused(err, "the opener "+openerName+" failed", "opener broke", "open "+f.deps.Paths.Launcher+" in a browser by hand")
		})
	}

	t.Run("LeavesARunningOpenerAtTheCap", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.holdLock()
		f.writeState(4000, newToken)
		f.deps.StartOpener = func(path string) (<-chan error, error) {
			f.opened = append(f.opened, path)
			return make(chan error), nil
		}
		f.deps.OpenerCap = time.Millisecond

		got, err := runOpen(f.deps)

		f.requireOpened(got, err, false)
	})

	t.Run("WaitsForTheOpenerWithoutACap", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.holdLock()
		f.writeState(4000, newToken)
		// Unbuffered, so the send below completes only while runOpen still waits.
		exited := make(chan error)
		f.deps.StartOpener = func(path string) (<-chan error, error) {
			f.opened = append(f.opened, path)
			return exited, nil
		}
		done := make(chan struct{})
		var got openResult
		var err error
		go func() {
			defer close(done)
			got, err = runOpen(f.deps)
		}()

		select {
		case exited <- nil:
		case <-done:
			t.Fatalf("runOpen returned %+v, %v before the opener exited", got, err)
		}
		<-done

		f.requireOpened(got, err, false)
	})
}
