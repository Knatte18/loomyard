// open_test.go drives the open flow over fake seams and real lock files, and the report of the server's exit.

package boardcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	fakePrimeAnchor = "/hub/prime"
	deadPID         = 999
)

// The states of the server the fake probe tells apart: staleState does not answer unless a case makes it the live one.
var (
	staleState = boardserve.State{PID: 100, Port: 3000, Token: "stale-token"}
	freshState = boardserve.State{PID: 200, Port: 4000, Token: "fresh-token"}
)

// openRig is the fake world one runOpen call runs in.
type openRig struct {
	t    *testing.T
	deps openDeps
	// liveToken is the token the fake probe answers.
	liveToken string
	spawns    [][2]string
	launchers []string
}

func newOpenRig(t *testing.T) *openRig {
	t.Helper()
	rig := &openRig{t: t, liveToken: freshState.Token}
	paths := boardserve.Paths(t.TempDir())
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rig.deps = openDeps{
		Paths: paths,
		Prime: func() (string, error) { return fakePrimeAnchor, nil },
		Spawn: func(primeAnchor, logPath string) error {
			rig.spawns = append(rig.spawns, [2]string{primeAnchor, logPath})
			return nil
		},
		Probe: func(_ context.Context, _ int, token string) error {
			if token == rig.liveToken {
				return nil
			}
			return errors.New("no answer")
		},
		Running: func(pid int) bool { return pid != deadPID },
		StartOpener: func(launcher string) (<-chan error, error) {
			rig.launchers = append(rig.launchers, launcher)
			exited := make(chan error, 1)
			exited <- nil
			return exited, nil
		},
		StartBound: time.Minute,
		Poll:       time.Millisecond,
	}
	return rig
}

func (r *openRig) holdLock() {
	r.t.Helper()
	held, err := lock.AcquireWriteLock(r.deps.Paths.Lock)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = held.Release() })
}

func (r *openRig) writeState(recorded boardserve.State) {
	r.t.Helper()
	data, err := json.Marshal(recorded)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := fsx.AtomicWriteBytes(r.deps.Paths.State, data); err != nil {
		r.t.Fatal(err)
	}
}

// replaceStateWhenProbed records freshState once the stale state has been tried, as a starting server does.
func (r *openRig) replaceStateWhenProbed() {
	answer := r.deps.Probe
	r.deps.Probe = func(ctx context.Context, port int, token string) error {
		if token == staleState.Token {
			r.writeState(freshState)
		}
		return answer(ctx, port, token)
	}
}

// refusedBound makes a server that never answers refused soon.
func (r *openRig) refusedBound() { r.deps.StartBound = 20 * time.Millisecond }

func TestRunOpen(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	errPrime := errors.New("no prime here")
	errSpawn := errors.New("exec format error")
	errOpener := errors.New("exit status 3")

	tests := []struct {
		name  string
		setup func(r *openRig)
		// wantErr lists what the error holds; empty means success.
		// The placeholders {log} and {launcher} stand for the state directory's paths.
		wantErr     []string
		wantErrIs   error
		wantStarted bool
		wantSpawns  int
		wantOpened  int
	}{
		{
			name: "ALiveServerIsReused",
			setup: func(r *openRig) {
				r.holdLock()
				r.writeState(freshState)
			},
			wantOpened: 1,
		},
		{
			name: "AStateWrittenMidWaitIsTheOneOpened",
			setup: func(r *openRig) {
				r.holdLock()
				r.writeState(staleState)
				r.replaceStateWhenProbed()
			},
			wantOpened: 1,
		},
		{
			name: "AHeldLockWithNoStateIsRefused",
			setup: func(r *openRig) {
				r.holdLock()
				r.refusedBound()
			},
			wantErr: []string{"did not answer", "{log}", "way forward"},
		},
		{
			name: "AStateOfADeadProcessIsRefused",
			setup: func(r *openRig) {
				r.holdLock()
				r.writeState(boardserve.State{PID: deadPID, Port: freshState.Port, Token: freshState.Token})
				r.refusedBound()
			},
			wantErr: []string{"did not answer", "{log}"},
		},
		{
			name: "AFreeLockStartsAServerAndWaitsForItsState",
			setup: func(r *openRig) {
				r.writeState(staleState)
				r.replaceStateWhenProbed()
				record := r.deps.Spawn
				r.deps.Spawn = func(primeAnchor, logPath string) error {
					r.holdLock()
					return record(primeAnchor, logPath)
				}
			},
			wantStarted: true,
			wantSpawns:  1,
			wantOpened:  1,
		},
		{
			// The leftover state answers, as a draining server's can, but nobody takes the lock.
			name: "AStartedServerThatNeverTakesTheLockIsRefused",
			setup: func(r *openRig) {
				r.writeState(staleState)
				r.liveToken = staleState.Token
				r.refusedBound()
			},
			wantErr:    []string{"did not answer", "{log}"},
			wantSpawns: 1,
		},
		{
			name: "AnUnresolvedPrimeStartsNothing",
			setup: func(r *openRig) {
				r.deps.Prime = func() (string, error) { return "", errPrime }
			},
			wantErr:   []string{errPrime.Error()},
			wantErrIs: errPrime,
		},
		{
			name: "AFailedSpawnNamesTheLog",
			setup: func(r *openRig) {
				r.deps.Spawn = func(string, string) error { return errSpawn }
			},
			wantErr:   []string{"start the board server", "{log}", "way forward: check that lym runs"},
			wantErrIs: errSpawn,
		},
		{
			name: "AnOpenerThatCannotStartNamesTheLauncher",
			setup: func(r *openRig) {
				r.holdLock()
				r.writeState(freshState)
				r.deps.StartOpener = func(string) (<-chan error, error) { return nil, errOpener }
			},
			wantErr:   []string{"the opener " + openerName + " failed", "way forward: open {launcher}"},
			wantErrIs: errOpener,
		},
		{
			name: "AnOpenerThatExitsWithAnErrorNamesTheLauncher",
			setup: func(r *openRig) {
				r.holdLock()
				r.writeState(freshState)
				r.deps.StartOpener = func(string) (<-chan error, error) {
					exited := make(chan error, 1)
					exited <- errOpener
					return exited, nil
				}
			},
			wantErr:   []string{"the opener " + openerName + " failed", "way forward: open {launcher}"},
			wantErrIs: errOpener,
		},
		{
			name: "AnOpenerStillRunningAtTheCapIsASuccess",
			setup: func(r *openRig) {
				r.holdLock()
				r.writeState(freshState)
				r.deps.OpenerCap = 10 * time.Millisecond
				r.deps.StartOpener = func(launcher string) (<-chan error, error) {
					r.launchers = append(r.launchers, launcher)
					return make(chan error), nil
				}
			},
			wantOpened: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rig := newOpenRig(t)
			tt.setup(rig)
			paths := rig.deps.Paths

			result, err := runOpen(context.Background(), rig.deps)

			if len(rig.spawns) != tt.wantSpawns {
				t.Errorf("spawns = %v; want %d", rig.spawns, tt.wantSpawns)
			}
			for _, spawn := range rig.spawns {
				if want := [2]string{fakePrimeAnchor, paths.Log}; spawn != want {
					t.Errorf("spawn = %v; want %v", spawn, want)
				}
			}
			if len(rig.launchers) != tt.wantOpened {
				t.Errorf("opened = %v; want %d", rig.launchers, tt.wantOpened)
			}
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("runOpen() = %+v, nil; want an error", result)
				}
				for _, want := range tt.wantErr {
					want = strings.NewReplacer("{log}", paths.Log, "{launcher}", paths.Launcher).Replace(want)
					if !strings.Contains(err.Error(), want) {
						t.Errorf("runOpen() error = %q; want it to hold %q", err, want)
					}
				}
				if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
					t.Errorf("runOpen() error = %v; want it to wrap %v", err, tt.wantErrIs)
				}
				return
			}
			if err != nil {
				t.Fatalf("runOpen() error = %v; want none", err)
			}
			want := openResult{Address: boardserve.PageAddress(freshState.Port), Launcher: paths.Launcher, Started: tt.wantStarted}
			if result != want {
				t.Errorf("runOpen() = %+v; want %+v", result, want)
			}
			if strings.Contains(result.Address, freshState.Token) {
				t.Errorf("address %q holds the token", result.Address)
			}
			if rig.launchers[0] != paths.Launcher || strings.Contains(rig.launchers[0], freshState.Token) {
				t.Errorf("opener argument = %q; want %q, with no token", rig.launchers[0], paths.Launcher)
			}
			page, err := os.ReadFile(paths.Launcher)
			if err != nil || !strings.Contains(string(page), freshState.Token) {
				t.Errorf("launcher = %q, %v; want it to carry the answering server's token", page, err)
			}
		})
	}

	t.Run("WithNoCapTheCallLastsUntilTheOpenerExits", func(t *testing.T) {
		t.Parallel()
		rig := newOpenRig(t)
		rig.holdLock()
		rig.writeState(freshState)
		// Unbuffered, so the send below completes only when the call receives the exit.
		exited := make(chan error)
		rig.deps.StartOpener = func(string) (<-chan error, error) { return exited, nil }
		done := make(chan error, 1)
		go func() {
			_, err := runOpen(context.Background(), rig.deps)
			done <- err
		}()

		select {
		case exited <- nil:
		case err := <-done:
			t.Fatalf("runOpen() returned %v before the opener exited", err)
		}
		if err := <-done; err != nil {
			t.Errorf("runOpen() error = %v; want none", err)
		}
	})
}

func TestWriteServeExit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantOut  string
	}{
		{"AnotherServerRuns", fmt.Errorf("serve: %w", boardserve.ErrRunning), 0, `{"ok":true,"running":true}`},
		{"CleanExit", nil, 0, `{"ok":true}`},
		{"Failure", errors.New("listen refused"), 1, `{"error":"listen refused","ok":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			code := writeServeExit(&out, tt.err)
			if got := strings.TrimSpace(out.String()); code != tt.wantCode || got != tt.wantOut {
				t.Errorf("writeServeExit(%v) = %d, %s; want %d, %s", tt.err, code, got, tt.wantCode, tt.wantOut)
			}
		})
	}
}
