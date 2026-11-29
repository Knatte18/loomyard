// open_test.go drives runOpen over real lock and state files with a fake server, opener and process table.

package boardcli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// previousPort is the port of a server that no longer answers, and answeringPort that of one that does.
	previousPort  = 1111
	answeringPort = 2222
	openToken     = "0123456789abcdef0123456789abcdef"
	// deadline bounds every wait that is expected to succeed, far above what a loaded machine needs.
	deadline = time.Minute
)

// openFixture is the world one runOpen sees.
type openFixture struct {
	t       *testing.T
	deps    openDeps
	spawned []string
	opened  []string
}

// newOpenFixture builds deps under which a server on answeringPort answers and the opener exits at once.
func newOpenFixture(t *testing.T) *openFixture {
	t.Helper()
	f := &openFixture{t: t}
	paths := boardserve.Paths(t.TempDir())
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatalf("make the state directory: %v", err)
	}
	f.deps = openDeps{
		Paths: paths,
		Prime: func() (string, error) { return "/hub/prime", nil },
		Spawn: func(primeAnchor, _ string) error {
			f.spawned = append(f.spawned, primeAnchor)
			return nil
		},
		Probe: func(server boardserve.State) error {
			if server.Port != answeringPort {
				return errors.New("connection refused")
			}
			return nil
		},
		Running: func(int) bool { return true },
		StartOpener: func(launcher string) (<-chan error, error) {
			f.opened = append(f.opened, launcher)
			exited := make(chan error, 1)
			exited <- nil
			return exited, nil
		},
		StartBound: deadline,
		Poll:       time.Millisecond,
	}
	return f
}

// hold takes the server lock, as a live server does.
func (f *openFixture) hold() {
	held, err := lock.AcquireWriteLock(f.deps.Paths.Lock)
	if err != nil {
		f.t.Fatalf("take the server lock: %v", err)
	}
	f.t.Cleanup(func() { _ = held.Release() })
}

// record writes the state of a server on port.
func (f *openFixture) record(port int) {
	err := state.WriteJSON(f.deps.Paths.State, f.deps.Paths.State+".lock", boardserve.State{PID: 7, Port: port, Token: openToken})
	if err != nil {
		f.t.Fatalf("write the state: %v", err)
	}
}

// replaceOnProbe records the answering server once the previous one has been probed.
func (f *openFixture) replaceOnProbe() {
	probe := f.deps.Probe
	f.deps.Probe = func(server boardserve.State) error {
		err := probe(server)
		if err != nil {
			f.record(answeringPort)
		}
		return err
	}
}

func TestOpenerCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name, strand string
		want         time.Duration
	}{
		{"TheOperatorIsNotCapped", "", 0},
		// A strand that does not parse takes the keep-warm fallback.
		{"AnAgentTakesTheKeepWarmCap", "unparsed", 250 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := openerCap(configengine.Dirs{}, tt.strand); got != tt.want {
				t.Errorf("openerCap(%q) = %v; want %v", tt.strand, got, tt.want)
			}
		})
	}
}

func TestRunOpen(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	succeeds := []struct {
		name        string
		arrange     func(f *openFixture)
		wantStarted bool
		wantSpawns  int
	}{
		{"ALiveServer", func(f *openFixture) { f.hold(); f.record(answeringPort) }, false, 0},
		{"ALiveServerRecordedMidWait", func(f *openFixture) { f.hold(); f.record(previousPort); f.replaceOnProbe() }, false, 0},
		{"NoServerOverAPreviousState", func(f *openFixture) {
			f.record(previousPort)
			f.replaceOnProbe()
			spawn := f.deps.Spawn
			f.deps.Spawn = func(primeAnchor, logPath string) error {
				f.hold()
				return spawn(primeAnchor, logPath)
			}
		}, true, 1},
		{"AServerThatExitsBeforeItAnswers", func(f *openFixture) {
			held, err := lock.AcquireWriteLock(f.deps.Paths.Lock)
			if err != nil {
				f.t.Fatalf("take the server lock: %v", err)
			}
			f.record(previousPort)
			probe := f.deps.Probe
			f.deps.Probe = func(server boardserve.State) error {
				if server.Port == previousPort {
					_ = held.Release()
				}
				return probe(server)
			}
			spawn := f.deps.Spawn
			f.deps.Spawn = func(primeAnchor, logPath string) error {
				f.hold()
				f.record(answeringPort)
				return spawn(primeAnchor, logPath)
			}
		}, true, 1},
		{"AnOpenerThatOutlivesTheCap", func(f *openFixture) {
			f.hold()
			f.record(answeringPort)
			f.deps.OpenerCap = time.Millisecond
			f.deps.StartOpener = func(launcher string) (<-chan error, error) {
				f.opened = append(f.opened, launcher)
				return make(chan error), nil
			}
		}, false, 0},
	}
	for _, tt := range succeeds {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newOpenFixture(t)
			tt.arrange(f)

			got, err := runOpen(f.deps)

			if err != nil {
				t.Fatalf("runOpen: %v", err)
			}
			launcher := filepath.Join(f.deps.Paths.Dir, "launcher.html")
			want := openResult{Address: "http://127.0.0.1:2222/", Launcher: launcher, Started: tt.wantStarted}
			if got != want {
				t.Errorf("runOpen = %+v; want %+v", got, want)
			}
			if len(f.spawned) != tt.wantSpawns || (tt.wantSpawns == 1 && f.spawned[0] != "/hub/prime") {
				t.Errorf("spawned in %v; want %d spawn in the prime", f.spawned, tt.wantSpawns)
			}
			if len(f.opened) != 1 || f.opened[0] != launcher || strings.Contains(f.opened[0]+got.Address, openToken) {
				t.Errorf("opened %v; want the launcher alone, with no token", f.opened)
			}
		})
	}

	primeErr := errors.New("no prime")
	refusals := []struct {
		name    string
		arrange func(f *openFixture)
		// want lists what the error holds, beside the server log when namesLog is set.
		want       []string
		namesLog   bool
		wantSpawns int
	}{
		{"ALiveServerWithNoState", func(f *openFixture) { f.hold() }, []string{"did not answer"}, true, 0},
		{"ARecordedProcessThatDoesNotRun", func(f *openFixture) {
			f.hold()
			f.record(answeringPort)
			f.deps.Running = func(int) bool { return false }
		}, []string{"did not answer"}, true, 0},
		{"AStartedServerThatNeverAnswers", func(f *openFixture) { f.record(previousPort) }, []string{"did not answer"}, true, 1},
		{"NoPrime", func(f *openFixture) {
			f.deps.Prime = func() (string, error) { return "", primeErr }
		}, []string{primeErr.Error()}, false, 0},
		{"ASpawnThatFails", func(f *openFixture) {
			f.deps.Spawn = func(string, string) error { return errors.New("no binary") }
		}, []string{"start the board server: no binary", "way forward"}, true, 0},
		{"AnOpenerThatDoesNotStart", func(f *openFixture) {
			f.hold()
			f.record(answeringPort)
			f.deps.StartOpener = func(string) (<-chan error, error) { return nil, errors.New("not found") }
		}, []string{"the opener " + openerName + " failed: not found", "launcher.html in a browser by hand"}, false, 0},
		{"AnOpenerThatExitsWithAnError", func(f *openFixture) {
			f.hold()
			f.record(answeringPort)
			f.deps.StartOpener = func(string) (<-chan error, error) {
				exited := make(chan error, 1)
				exited <- errors.New("exit status 3")
				return exited, nil
			}
		}, []string{"the opener " + openerName + " failed: exit status 3", "launcher.html in a browser by hand"}, false, 0},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newOpenFixture(t)
			f.deps.StartBound = 20 * time.Millisecond
			tt.arrange(f)

			_, err := runOpen(f.deps)

			if err == nil {
				t.Fatal("runOpen succeeded; want a refusal")
			}
			want := tt.want
			if tt.namesLog {
				want = append(want, f.deps.Paths.Log)
			}
			for _, part := range want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not hold %q", err, part)
				}
			}
			if len(f.spawned) != tt.wantSpawns || len(f.opened) != 0 {
				t.Errorf("spawned %v, opened %v; want %d spawns and nothing opened", f.spawned, f.opened, tt.wantSpawns)
			}
		})
	}

	t.Run("WithNoCapTheOpenerIsWaitedFor", func(t *testing.T) {
		t.Parallel()
		f := newOpenFixture(t)
		f.hold()
		f.record(answeringPort)
		// The send succeeds only once runOpen waits on the opener.
		exited := make(chan error)
		f.deps.StartOpener = func(string) (<-chan error, error) { return exited, nil }
		done := make(chan error, 1)
		go func() {
			_, err := runOpen(f.deps)
			done <- err
		}()

		select {
		case exited <- nil:
		case err := <-done:
			t.Fatalf("runOpen returned %v before the opener exited", err)
		case <-time.After(deadline):
			t.Fatal("runOpen did not wait on the opener")
		}
		if err := <-done; err != nil {
			t.Errorf("runOpen: %v", err)
		}
	})
}
