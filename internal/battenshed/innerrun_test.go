// innerrun_test.go covers the re-entrant disposition table of NewInnerRun, over a fake ReadStatus and a fake clock.
// The fake Sleep never blocks, so a still-running child yields once per pass, and no real time passes.

package battenshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestInnerRun_VerdictTable(t *testing.T) {
	tiergate.Require(t, 0)
	running := statusResult{status: shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Plan-Review"}, found: true}
	tests := []struct {
		name     string
		statuses []statusResult
		// changeAtCheck is the check at which the test rewrites the child's status file,
		// so the next entry of statuses is read; zero means never.
		changeAtCheck int
		wantDone      bool
		wantStuck     bool
		wantErr       bool
		wantReason    string
		// wantPath is the prefix of the returned Stuck's Path, which names what ended the wait.
		wantPath string
	}{
		{
			// A done child whose driver is gone must never itself be Stuck.
			// ProducerDef.OnStuck is one static value per producer,
			// so it routes every Stuck from this row back to the row itself, with no per-verdict distinction possible.
			// Every Stuck this row returns is a timed wait.
			name:     "AlreadyDone",
			statuses: []statusResult{{status: shedengine.Status{State: shedengine.StateDone}, found: true}},
			wantDone: true,
		},
		{
			name:      "RunningWaitsUntilPaused",
			statuses:  []statusResult{running},
			wantStuck: true,
			wantPath:  "pause requested at ",
		},
		{
			name:      "AbsentStatusSpawnsThenRunningWaitsUntilPaused",
			statuses:  []statusResult{{found: false}, running},
			wantStuck: true,
			wantPath:  "pause requested at ",
		},
		{
			name:          "BlockedWaitsUntilTheStateChanges",
			statuses:      []statusResult{{status: shedengine.Status{State: shedengine.StateBlocked, Error: "boom", CurrentProducer: "p1"}, found: true}, running},
			changeAtCheck: 1,
			wantStuck:     true,
			wantPath:      "child blocked → running at Plan-Review",
		},
		{
			name:          "PausedWaitsUntilTheStateChanges",
			statuses:      []statusResult{{status: shedengine.Status{State: shedengine.StatePaused, Error: "paused-err", CurrentProducer: "p2"}, found: true}, running},
			changeAtCheck: 1,
			wantStuck:     true,
			wantPath:      "child paused → running at Plan-Review",
		},
		{
			name:          "FailedWaitsUntilTheStateChanges",
			statuses:      []statusResult{{status: shedengine.Status{State: shedengine.StateFailed, Error: "failed-err", CurrentProducer: "p3"}, found: true}, running},
			changeAtCheck: 1,
			wantStuck:     true,
			wantPath:      "child failed → running at Plan-Review",
		},
		{
			name:     "AbsentStatusStillAbsentAfterSpawnIsError",
			statuses: []statusResult{{found: false}, {found: false}},
			wantErr:  true,
		},
		{
			name:     "ReadErrorIsReturnedError",
			statuses: []statusResult{{err: errors.New("decode failed")}},
			wantErr:  true,
		},
		{
			name:          "DecodeErrorInTheWaitIsReturnedError",
			statuses:      []statusResult{running, {err: errors.New("decode failed")}},
			changeAtCheck: 1,
			wantErr:       true,
			wantReason:    "decode failed",
		},
		{
			name:     "UnrecognizedStateIsReturnedError",
			statuses: []statusResult{{status: shedengine.Status{State: "bogus"}, found: true}},
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scratchDir := t.TempDir()
			clock := &fakeClock{}
			_, _, deps := newInnerRunDeps(t, nil, nil, tt.statuses, clock)
			if tt.changeAtCheck > 0 {
				clock.onSleep = func(call int) {
					if call == tt.changeAtCheck {
						clock.bumpStatus()
					}
				}
			}

			producer := clock.passes(func() shedengine.ShedProducer {
				return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
			}, time.Second)
			outcome, ptr, err := producer.Call(context.Background())

			if tt.wantErr {
				if err == nil {
					t.Fatalf("Call() error = nil; want non-nil")
				}
				if tt.wantReason != "" && !strings.Contains(err.Error(), tt.wantReason) {
					t.Errorf("Call() error = %q; want substring %q", err.Error(), tt.wantReason)
				}
				return
			}
			if err != nil {
				t.Fatalf("Call() error = %v; want nil", err)
			}
			if tt.wantDone && outcome != shedengine.Done {
				t.Errorf("Call() outcome = %v; want Done", outcome)
			}
			if tt.wantStuck && outcome != shedengine.Stuck {
				t.Errorf("Call() outcome = %v; want Stuck", outcome)
			}
			if tt.wantStuck {
				data, readErr := os.ReadFile(filepath.Join(scratchDir, "innerrun"+stuckFileSuffix))
				if readErr != nil {
					t.Fatalf("read stuck file: %v", readErr)
				}
				if ptr.Reason == "" || ptr.Reason+"\n" != string(data) {
					t.Errorf("returned Reason = %q; want the reason file's line %q", ptr.Reason, strings.TrimSuffix(string(data), "\n"))
				}
				if !ptr.BudgetExempt || ptr.Path != ptr.Reason || !strings.HasPrefix(ptr.Path, tt.wantPath) {
					t.Errorf("returned pointer = %+v; want a budget-exempt Stuck whose Path mirrors its Reason and starts %q", ptr, tt.wantPath)
				}
			}
		})
	}
}

func TestInnerRun_ResolveStatusFailureIsReturnedError(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	clock := &fakeClock{}
	resolveErr := errors.New("resolve failed")
	_, _, deps := newInnerRunDeps(t, nil, resolveErr, nil, clock)

	producer := NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	_, _, err := producer.Call(context.Background())
	if err == nil {
		t.Fatal("Call() error = nil; want a returned error")
	}
	if !errors.Is(err, resolveErr) {
		t.Errorf("Call() error = %v; want it to wrap %v", err, resolveErr)
	}
}

func TestInnerRun_CancelledContext(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	clock := &fakeClock{}
	_, _, deps := newInnerRunDeps(t, nil, nil, []statusResult{{status: shedengine.Status{State: shedengine.StateDone}, found: true}}, clock)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	producer := NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	outcome, _, err := producer.Call(ctx)
	if err == nil {
		t.Fatal("Call() error = nil; want a non-nil error for a cancelled context")
	}
	if outcome == shedengine.Stuck {
		t.Error("Call() outcome = Stuck; want a cancelled context to never surface as Stuck")
	}
}

// TestInnerRun_CancelledDuringASeamErrorReportsTheCancellation asserts the three hard-error paths.
// They are the status-path resolve, the pre-spawn read and the post-spawn read.
// Each reports the cancelled context rather than the raw error when ctx is cancelled by the time the seam call returns.
func TestInnerRun_CancelledDuringASeamErrorReportsTheCancellation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	readErr := errors.New("decode failed")
	tests := []struct {
		name string
		deps func(cancel context.CancelFunc) InnerRunDeps
	}{
		{
			name: "ResolveStatus",
			deps: func(cancel context.CancelFunc) InnerRunDeps {
				return InnerRunDeps{
					Spawn: func(ctx context.Context) error { return nil },
					ResolveStatus: func() (string, string, error) {
						cancel()
						return "", "", errors.New("resolve failed")
					},
					ReadStatus: func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
						return shedengine.Status{}, false, nil
					},
				}
			},
		},
		{
			name: "FirstReadStatus",
			deps: func(cancel context.CancelFunc) InnerRunDeps {
				return InnerRunDeps{
					Spawn: func(ctx context.Context) error { return nil },
					ResolveStatus: func() (string, string, error) {
						return "/status/path", "/status/lock/path", nil
					},
					ReadStatus: func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
						cancel()
						return shedengine.Status{}, false, readErr
					},
				}
			},
		},
		{
			name: "SecondReadStatus",
			deps: func(cancel context.CancelFunc) InnerRunDeps {
				readCalls := 0
				return InnerRunDeps{
					Spawn: func(ctx context.Context) error { return nil },
					ResolveStatus: func() (string, string, error) {
						return "/status/path", "/status/lock/path", nil
					},
					ReadStatus: func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
						readCalls++
						if readCalls == 1 {
							// The pre-spawn read: no status file yet, so Call proceeds to Spawn.
							return shedengine.Status{}, false, nil
						}
						// The post-spawn read: this is the one whose own error path is under test.
						cancel()
						return shedengine.Status{}, false, readErr
					},
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			producer := NewInnerRun("innerrun", "myslug", tt.deps(cancel), time.Millisecond, t.TempDir(), testGrace)

			_, _, err := producer.Call(ctx)
			if err == nil {
				t.Fatal("Call() error = nil; want the cancelled-context diagnosis")
			}
			if !strings.Contains(err.Error(), "context cancelled during run") {
				t.Errorf("Call() error = %q; want it to carry the cancelled-context diagnosis, not the raw seam error", err.Error())
			}
		})
	}
}

// TestWaitOrCancel_ReturnsImmediatelyOnACancelledContext asserts the production sleep returns at once,
// so an operator's stop is not held for the whole poll interval.
// The test bounds the wait with a deadline, so it stays deterministic under -count=5.
func TestWaitOrCancel_ReturnsImmediatelyOnACancelledContext(t *testing.T) {
	tiergate.Require(t, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		waitOrCancel(ctx, time.Hour)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("waitOrCancel did not return on an already-cancelled context; it waited out its own interval")
	}
}

// TestWaitOrCancel_WaitsOutAShortIntervalWhenNotCancelled asserts the wait is a real wait,
// so a no-op wait cannot pass the cancellation test vacuously.
func TestWaitOrCancel_WaitsOutAShortIntervalWhenNotCancelled(t *testing.T) {
	tiergate.Require(t, 0)
	start := time.Now()
	waitOrCancel(context.Background(), 20*time.Millisecond)
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Errorf("waitOrCancel(background, 20ms) returned after %s; want at least its own interval", elapsed)
	}
}

// TestInnerRun_SpawnsUntilASpawnIsConfirmed pins which child states re-spawn until this process confirms a spawn.
// A marker from another pid or in the old layout is no confirmation.
// A child bootstrap seeds a running status before it starts its driver,
// so a running status alone does not prove the spawn completed.
// Such a child is spawned again, and the confirmation is recorded only once Spawn succeeds.
// A halted or done child is never spawned.
func TestInnerRun_SpawnsUntilASpawnIsConfirmed(t *testing.T) {
	tiergate.Require(t, 0)
	running := statusResult{status: shedengine.Status{State: shedengine.StateRunning}, found: true}
	tests := []struct {
		name   string
		status statusResult
		// marker is the confirmation marker's content before the Call;
		// nil writes none.
		marker        []byte
		spawnErr      error
		wantSpawns    int
		wantConfirmed bool
		// wantYield requires the Call to end with a Yield and no error.
		wantYield bool
	}{
		{name: "RunningUnconfirmedSpawns", status: running, wantSpawns: 1, wantConfirmed: true},
		{name: "RunningUnconfirmedLateDriverYieldsUnconfirmed", status: running, spawnErr: fmt.Errorf("%w: exit status 1", ErrChildDriverStarting), wantSpawns: 1, wantConfirmed: false, wantYield: true},
		{name: "RunningUnconfirmedParkedChildYieldsUnconfirmed", status: running, spawnErr: fmt.Errorf("%w: exit status 1", ErrChildParked), wantSpawns: 1, wantConfirmed: false, wantYield: true},
		{name: "RunningConfirmedByThisProcessDoesNotSpawn", status: running, marker: pidMarker(os.Getpid()), wantSpawns: 0, wantConfirmed: true},
		{name: "RunningConfirmedByAnEarlierPidSpawns", status: running, marker: pidMarker(os.Getpid() + 1), wantSpawns: 1, wantConfirmed: true},
		{name: "RunningConfirmedInTheOldLayoutSpawns", status: running, marker: []byte("spawned\n"), wantSpawns: 1, wantConfirmed: true},
		{name: "RunningUnconfirmedFailedSpawnRecordsNothing", status: running, spawnErr: errors.New("bootstrap exited 1"), wantSpawns: 1, wantConfirmed: false},
		{name: "AbsentStatusClearsAStaleConfirmationBeforeSpawning", status: statusResult{found: false}, marker: pidMarker(os.Getpid()), spawnErr: errors.New("bootstrap exited 1"), wantSpawns: 1, wantConfirmed: false},
		{name: "DoneUnconfirmedDoesNotSpawn", status: statusResult{status: shedengine.Status{State: shedengine.StateDone}, found: true}, wantSpawns: 0, wantConfirmed: false},
		{name: "BlockedUnconfirmedDoesNotSpawn", status: statusResult{status: shedengine.Status{State: shedengine.StateBlocked}, found: true}, wantSpawns: 0, wantConfirmed: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scratchDir := t.TempDir()
			marker := SpawnConfirmedFile(scratchDir, "innerrun")
			if tt.marker != nil {
				if err := os.WriteFile(marker, tt.marker, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, spawnCalls, deps := newInnerRunDeps(t, tt.spawnErr, nil, []statusResult{tt.status}, &fakeClock{})

			outcome, _, err := NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace).Call(context.Background())

			if tt.wantYield && (outcome != shedengine.Yield || err != nil) {
				t.Errorf("Call() = %q, %v; want a Yield and no error", outcome, err)
			}
			if *spawnCalls != tt.wantSpawns {
				t.Errorf("spawn calls = %d; want %d", *spawnCalls, tt.wantSpawns)
			}
			if got := spawnConfirmed(marker); got != tt.wantConfirmed {
				t.Errorf("spawn confirmed = %v; want %v", got, tt.wantConfirmed)
			}
		})
	}
}

// TestInnerRun_AdoptsARunningChildWithADriver pins the running arm over an unconfirmed spawn:
// a live or retiring driver strand, a held child run lock, or a held child driver lock, means a driver is at work,
// so the child is adopted (the confirmation recorded for this process, nothing spawned);
// no strand or a dead one with both locks free spawns;
// a seam error is a hard error that spawns nothing.
func TestInnerRun_AdoptsARunningChildWithADriver(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	running := statusResult{status: shedengine.Status{State: shedengine.StateRunning}, found: true}
	seamErr := errors.New("reed state unreadable")
	tests := []struct {
		name           string
		strand         ChildDriverStrand
		strandErr      error
		lockHeld       bool
		lockErr        error
		driverLockHeld bool
		wantSpawns     int
		wantAdopt      bool
		wantErr        error
	}{
		{name: "LiveStrandIsAdopted", strand: ChildDriverLive, wantAdopt: true},
		{name: "RetiringStrandIsAdopted", strand: ChildDriverRetiring, wantAdopt: true},
		{name: "HeldRunLockIsAdopted", strand: ChildDriverNone, lockHeld: true, wantAdopt: true},
		{name: "HeldDriverLockIsAdopted", strand: ChildDriverNone, driverLockHeld: true, wantAdopt: true},
		{name: "NoStrandWithAFreeLockSpawns", strand: ChildDriverNone, wantSpawns: 1},
		{name: "DeadStrandWithAFreeLockSpawns", strand: ChildDriverDead, wantSpawns: 1},
		{name: "StrandReadErrorIsAHardError", strandErr: seamErr, wantErr: seamErr},
		{name: "LockReadErrorIsAHardError", lockErr: seamErr, wantErr: seamErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scratchDir := t.TempDir()
			marker := SpawnConfirmedFile(scratchDir, "innerrun")
			if err := os.WriteFile(marker, pidMarker(os.Getpid()+1), 0o644); err != nil {
				t.Fatal(err)
			}
			_, spawnCalls, deps := newInnerRunDeps(t, nil, nil, []statusResult{running}, &fakeClock{})
			deps.DriverStrand = func(context.Context) (ChildDriverStrand, error) { return tt.strand, tt.strandErr }
			deps.ChildRunLockHeld = func() (bool, error) { return tt.lockHeld, tt.lockErr }
			deps.ChildDriverLockHeld = func() (bool, error) { return tt.driverLockHeld, nil }

			_, _, err := NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace).Call(context.Background())

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Call() error = %v; want %v", err, tt.wantErr)
			}
			if *spawnCalls != tt.wantSpawns {
				t.Errorf("spawn calls = %d; want %d", *spawnCalls, tt.wantSpawns)
			}
			if got := spawnConfirmed(marker); got != (tt.wantAdopt || tt.wantSpawns > 0) {
				t.Errorf("spawn confirmed = %v after the Call; want %v", got, tt.wantAdopt || tt.wantSpawns > 0)
			}
		})
	}
}
