// loopwait_test.go drives step's --until-stop waiter and tables the pure rules.
// No test that runs a waiter is parallel: the waiters and loops log through the process-global logger.

package shedverbs

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUntilStop_SecondWaiterAdoptsTheLiveLoop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("a waiter that sleeps through its loop's delivery prints that loop's envelope", func(t *testing.T) {
		tests := []struct {
			name string
			// scripts are the children the loops run:
			// the later loop's alone where the first loop is played by hand,
			// else the first loop's then the later one's.
			scripts []childScript
			// arrange makes the world in which the first waiter's loop L1 has finished,
			// its envelope has gone stale and a later waiter has run a second loop to its end,
			// before the first waiter looks again.
			arrange func(w *waitWorld, secondWaiter *Spec)
		}{
			{
				name:    "it had read the pid file",
				scripts: []childScript{halting(shedengine.StateDone, "", 1)},
				arrange: func(w *waitWorld, secondWaiter *Spec) {
					live := w.startLiveLoop("live-1")
					w.onSleep = func(call int) {
						if call != 1 {
							return
						}
						w.setStatus("B", shedengine.StateBlocked, 1)
						live.finish(envelopeAt(w.readStatus()))
						w.setStatus("A", shedengine.StateRunning, 0)
						runSecondWaiter(t, secondWaiter)
					}
				},
			},
			{
				name:    "it never had",
				scripts: []childScript{halting(shedengine.StateBlocked, "", 1), halting(shedengine.StateDone, "", 1)},
				arrange: func(w *waitWorld, secondWaiter *Spec) {
					var once sync.Once
					w.spec.Loop.Spawn = func(argv []string) (<-chan struct{}, error) {
						done := make(chan struct{})
						once.Do(func() {
							w.mu.Lock()
							w.spawned = append(w.spawned, loopIDOf(argv))
							w.mu.Unlock()
							w.runDetached(argv)
							w.setStatus("A", shedengine.StateRunning, 0)
							runSecondWaiter(t, secondWaiter)
						})
						close(done)
						return done, nil
					}
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				w := newWaitWorld(t, tt.scripts...)
				second := *w.spec
				second.Loop.Sleep = func(ctx context.Context, _ time.Duration) error {
					time.Sleep(time.Millisecond)
					return ctx.Err()
				}
				tt.arrange(w, &second)

				env, code := w.wait()

				if code != 0 || loopOf(t, env)["state"] != "blocked" {
					t.Errorf("exit/loop = %d/%v; want the first loop's blocked envelope from its delivered record, not the later loop's", code, env["loop"])
				}
				if st := w.readStatus(); st.State != shedengine.StateDone {
					t.Errorf("status state = %s (%q); want the later loop's done, with no loop-exited write from the first waiter", st.State, st.Error)
				}
			})
		}
	})
}

func TestWaiterFlow(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		// onSleep, when set, plays a live loop the waiter adopts, at each of the waiter's waits.
		onSleep func(w *waitWorld, live *liveLoop, call int)
		// dead leaves the pid file of a loop that died.
		dead       bool
		wantSpawns int
		wantSleeps []time.Duration
		// wantLooks is how often the waiter looked at the live loop before a wait.
		wantLooks int
	}{
		{name: "spawns a loop and returns its stop", wantSpawns: 1},
		{
			name:       "waits double while nothing changes",
			onSleep:    func(w *waitWorld, live *liveLoop, call int) { finishAt(w, live, call, 3) },
			wantSleeps: []time.Duration{time.Second, 2 * time.Second, 4 * time.Second},
			wantLooks:  3,
		},
		{
			// Every first wait after a look is cut short at once, and the wait after it is the rest of the second.
			name: "file events bring one look a second",
			onSleep: func(w *waitWorld, live *liveLoop, call int) {
				if call == 1 || call == 3 {
					w.fileEvent()
				}
				finishAt(w, live, call, 5)
			},
			wantSleeps: []time.Duration{time.Second, time.Second, 2 * time.Second, time.Second, 4 * time.Second},
			wantLooks:  3,
		},
		{
			name: "wait returns to the floor on a change",
			onSleep: func(w *waitWorld, live *liveLoop, call int) {
				if call == 2 {
					w.writePID(LoopPIDRecord{LoopID: live.id, Loop: proc.TreeRecord{PID: 1}, Child: proc.TreeRecord{PID: 2}})
				}
				finishAt(w, live, call, 3)
			},
			wantSleeps: []time.Duration{time.Second, 2 * time.Second, time.Second},
			wantLooks:  3,
		},
		// The stop looks for the dead loop's exit mark before it gives up on it.
		{name: "a dead loop stops as loop-exited", dead: true, wantSleeps: slices.Repeat([]time.Duration{100 * time.Millisecond}, 10)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var w *waitWorld
			if tt.dead {
				w = deadLoopWorld(t)
			} else {
				w = newWaitWorld(t, halting(shedengine.StateBlocked, "", 1))
			}
			// The spawned loop runs to its end before the waiter looks, so the waiter's waits do not depend on timing.
			w.spec.Loop.Spawn = func(argv []string) (<-chan struct{}, error) {
				done, err := w.spawnDetached(argv)
				<-done
				return done, err
			}
			var beatsSeen int
			if tt.onSleep != nil {
				w.spec.Loop.BeatPath = filepath.Join(w.stepsDir, "driver.beat")
				// The clock stands still, so the rest of a second is always the whole of it.
				w.spec.Loop.Now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
				live := w.startLiveLoop("live-1")
				w.onSleep = func(call int) {
					// A look writes the beat, so a wait that finds one is the first since that look.
					if err := os.Remove(w.spec.Loop.BeatPath); err == nil {
						beatsSeen++
					}
					tt.onSleep(w, live, call)
				}
			}

			env, code := w.wait()

			spawned := w.spawnedIDs()
			if len(spawned) != tt.wantSpawns {
				t.Errorf("spawned loops = %v; want %d", spawned, tt.wantSpawns)
			}
			if got := w.recordedSleeps(); !slices.Equal(got, tt.wantSleeps) {
				t.Errorf("waits = %v; want %v", got, tt.wantSleeps)
			}
			if tt.dead {
				assertLoopExited(t, w, env, code)
				if fileExists(w.spec.Loop.PIDPath) || !fileExists(w.spec.Loop.Delivered("dead-1")) || len(spawned) != 0 {
					t.Errorf("want the pid file retired, the stop delivered under dead-1 and no spawn")
				}
				return
			}
			if code != 0 || loopOf(t, env)["state"] != "blocked" {
				t.Errorf("exit/loop = %d/%v; want the loop's blocked envelope", code, env["loop"])
			}
			if beatsSeen != tt.wantLooks {
				t.Errorf("waits that found a new beat = %d; want %d", beatsSeen, tt.wantLooks)
			}
			loopID := "live-1"
			if len(spawned) == 1 {
				loopID = spawned[0]
			}
			if !fileExists(w.spec.Loop.Delivered(loopID)) || fileExists(w.spec.Loop.EnvelopePath) || fileExists(w.spec.Loop.PIDPath) {
				t.Errorf("after delivery the envelope of %s should sit in the delivered record with no pid file left", loopID)
			}
			w.assertNotFailed()
		})
	}
}

func TestDecideExitEvidence(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const prefix = "reconciled: "
	unmarked := exitFacts{reconciledPrefix: prefix, started: true, bootRead: true, recordedBootID: "boot-1", currentBootID: "boot-1", bootKnown: true}
	recorded, reconciledOnly, noStart, booted, unreadable, unrecordedBoot := unmarked, unmarked, unmarked, unmarked, unmarked, unmarked
	recorded.marks = []string{"exited", prefix + "a"}
	reconciledOnly.marks = []string{prefix + "a"}
	reconciledOnly.bootRead = false
	noStart.started = false
	booted.currentBootID = "boot-2"
	unreadable.bootKnown = false
	unrecordedBoot.recordedBootID = ""
	tests := []struct {
		name           string
		facts          exitFacts
		want           exitEvidenceKind
		wantReconciled []string
	}{
		{"an exit mark is recorded", recorded, exitRecorded, []string{prefix + "a"}},
		{"reconciliation marks alone record no exit", reconciledOnly, exitReadBootID, []string{prefix + "a"}},
		{"no start mark", noStart, exitNoStartMark, nil},
		{"booted since", booted, exitBootedSince, nil},
		{"not booted since", unmarked, exitNotBootedSince, nil},
		{"the boot id is unreadable", unreadable, exitBootUnknown, nil},
		{"the recorded boot id is empty", unrecordedBoot, exitBootUnknown, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			kind, reconciled := decideExitEvidence(tt.facts)
			if kind != tt.want || !slices.Equal(reconciled, tt.wantReconciled) {
				t.Errorf("decideExitEvidence = %d, %v; want %d, %v", kind, reconciled, tt.want, tt.wantReconciled)
			}
		})
	}
}

func TestJudgeSnapshot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	mine := LoopPIDRecord{LoopID: "mine"}
	other := LoopPIDRecord{LoopID: "other"}
	teardown := LoopPIDRecord{LoopID: TeardownLoopID}
	envelope := loopEnvelopeFile{LoopID: "mine", Envelope: []byte(`{}`)}
	running := make(chan struct{})
	tests := []struct {
		name     string
		follow   loopFollow
		snap     loopSnapshot
		want     loopWaitResult
		wantDone bool
		// wantID is the followed loop after the look.
		wantID string
	}{
		{"the followed loop's envelope", loopFollow{id: "mine"}, loopSnapshot{envelope: envelope, hasEnvelope: true},
			loopWaitResult{end: waitDelivered, file: envelope}, true, "mine"},
		{"the delivered record retires the wait", loopFollow{id: "mine"}, loopSnapshot{delivered: envelope, hasDelivered: true},
			loopWaitResult{end: waitDelivered, file: envelope, retired: true}, true, "mine"},
		{"the teardown mark ends every wait", loopFollow{id: "mine", spawned: running}, loopSnapshot{lockFree: true, record: teardown, hasRecord: true},
			loopWaitResult{end: waitDead, record: teardown}, true, "mine"},
		{"an unfollowed free lock redecides", loopFollow{}, loopSnapshot{lockFree: true},
			loopWaitResult{end: waitRedecide}, true, ""},
		{"a held lock adopts a replacing loop after the spawn exited", loopFollow{id: "mine"}, loopSnapshot{record: other, hasRecord: true, spawnExited: true},
			loopWaitResult{}, false, "other"},
		{"the waiter's own spawn is still starting", loopFollow{id: "mine", spawned: running}, loopSnapshot{lockFree: true},
			loopWaitResult{}, false, "mine"},
		{"a free lock beside the followed loop's record", loopFollow{id: "mine"}, loopSnapshot{lockFree: true, record: mine, hasRecord: true},
			loopWaitResult{end: waitDead, record: mine}, true, "mine"},
		{"a free lock adopts another loop's record", loopFollow{id: "mine"}, loopSnapshot{lockFree: true, record: other, hasRecord: true},
			loopWaitResult{end: waitDead, record: other}, true, "other"},
		{"a free lock adopts another loop's envelope", loopFollow{id: "other"}, loopSnapshot{lockFree: true, envelope: envelope, hasEnvelope: true},
			loopWaitResult{end: waitDelivered, file: envelope}, true, "mine"},
		{"the loop exited early", loopFollow{id: "mine"}, loopSnapshot{lockFree: true, spawnExited: true},
			loopWaitResult{end: waitExitedEarly}, true, "mine"},
		{"a live loop is still running", loopFollow{id: "mine"}, loopSnapshot{record: mine, hasRecord: true},
			loopWaitResult{}, false, "mine"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			follow := tt.follow
			got, done := judgeSnapshot(&follow, tt.snap)
			if !reflect.DeepEqual(got, tt.want) || done != tt.wantDone || follow.id != tt.wantID {
				t.Errorf("judgeSnapshot = %+v, %v, following %q; want %+v, %v, following %q", got, done, follow.id, tt.want, tt.wantDone, tt.wantID)
			}
		})
	}
}

func TestUntilStop_EnvelopeCurrency(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		// status is the run's status file when the invocation starts;
		// the envelope describes a blocked run at B after one step.
		status       shedengine.State
		producer     string
		history      int
		wantDeliver  bool
		wantRetireTo string
		// inProcess runs the fresh loop in the waiter's own process instead of through the fake spawn.
		inProcess bool
		// panics makes the in-process loop panic in its exit hook, before it writes its envelope.
		panics bool
	}{
		{name: "a current envelope is delivered, then retired with its leftover pid file", status: shedengine.StateBlocked, producer: "B", history: 1, wantDeliver: true},
		{name: "an envelope the run has moved past is retired and a fresh loop spawned", status: shedengine.StateBlocked, producer: "B", history: 2},
		{name: "a halt envelope is stale once the file reads running again", status: shedengine.StateRunning, producer: "B", history: 1},
		{name: "a fresh loop run in the waiter's own process spawns nothing and runs no start hook", status: shedengine.StateBlocked, producer: "B", history: 2, inProcess: true},
		{name: "a panic of a loop run in the waiter's own process is reported as a gone loop, and the waiter lives", status: shedengine.StateBlocked, producer: "B", history: 2, inProcess: true, panics: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWaitWorld(t, halting(shedengine.StateDone, "", 3))
			wantSpawned := 1
			if tt.inProcess {
				w.spec.Loop.Spawn = nil
				w.spec.Loop.InProcess = true
				w.spec.Loop.OnStart = func() { t.Error("the loop run in the waiter's process ran its start hook") }
				wantSpawned = 0
			}
			if tt.panics {
				w.spec.Loop.OnExit = func(LoopStop, shedengine.Status) { panic("boom") }
			}
			stale := envelopeAt(shedengine.Status{CurrentProducer: "B", State: shedengine.StateBlocked, History: historyOf(1)})
			if err := writeLoopEnvelopeFile(w.spec.Loop.EnvelopePath, "old-1", stale); err != nil {
				t.Fatalf("write the envelope: %v", err)
			}
			w.writePID(LoopPIDRecord{LoopID: "old-1"})
			w.setStatus(tt.producer, tt.status, tt.history)

			env, code := w.wait()

			if tt.wantDeliver {
				if code != 0 || loopOf(t, env)["state"] != "blocked" || len(w.spawnedIDs()) != 0 {
					t.Errorf("exit/loop/spawned = %d/%v/%v; want the stored envelope delivered with no spawn", code, env["loop"], w.spawnedIDs())
				}
			} else if tt.panics {
				detail, _ := loopOf(t, env)["detail"].(string)
				wantMark := fmt.Sprintf("process %d panicked in the waiter's process: boom", os.Getpid())
				if code != 1 || env["kind"] != KindInterrupted || !strings.Contains(detail, wantMark) {
					t.Errorf("exit/kind/detail = %d/%v/%q; want an interrupted stop carrying %q", code, env["kind"], detail, wantMark)
				}
			} else if code != 0 || loopOf(t, env)["state"] != "done" || len(w.spawnedIDs()) != wantSpawned {
				t.Errorf("exit/loop/spawned = %d/%v/%v; want a fresh loop's done envelope from %d spawns", code, env["loop"], w.spawnedIDs(), wantSpawned)
			}
			if tt.inProcess {
				log, err := os.ReadFile(w.spec.Loop.LogPath)
				if err != nil || !strings.HasPrefix(string(log), loopLogMarkPrefix) || !strings.Contains(string(log), " "+loopStartingMark+"\n") {
					t.Errorf("loop log = %q, %v; want it opening with the in-process loop's starting mark", log, err)
				}
			}
			if retired, found := readLoopEnvelopeFile(w.spec.Loop.Delivered("old-1")); !found || !bytes.Equal(retired.Envelope, stale[:len(stale)-1]) {
				t.Errorf("delivered record of old-1 = %q, found %v; want the stored envelope", retired.Envelope, found)
			}
			// A spawned loop writes its envelope before it removes its pid file, so the waiter can return in between.
			w.exits.Wait()
			if fileExists(w.spec.Loop.PIDPath) {
				t.Errorf("the leftover pid file of the finished loop was not retired")
			}
		})
	}
}

func TestUntilStop_DeadLoopStopsLoopExited(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("a dead loop a lym end signalled stops as deliberate, still failed, naming the ending process", func(t *testing.T) {
		w := deadLoopWorld(t)
		loopLog := loopLogMark("dead-1", loopStartingMark) +
			loopLogMark("dead-1", "received signal terminated from lym's end of the run's processes by process 77 (lym batten cancel run-1) and ends without an envelope") +
			loopLogMark("dead-1", "process 9 exited: signal: terminated")
		if err := os.WriteFile(w.spec.Loop.LogPath, []byte(loopLog), 0o644); err != nil {
			t.Fatalf("write the loop log: %v", err)
		}
		var cause string
		w.spec.Hooks.AfterInterrupt = func(_ context.Context, _, gotCause, _ string) { cause = gotCause }

		env, code := w.wait()

		const wantError = "shedverbs: step B interrupted (loop-ended-by-lym); way forward: lym ended the loop on purpose, so re-run lym loom step run-1 --until-stop only when the run is meant to go on"
		loop := loopOf(t, env)
		if code != 1 || env["kind"] != KindInterrupted || env["error"] != wantError || loop["stop"] != string(LoopStopInterrupted) || loop["deliberate_stop"] != true {
			t.Errorf("exit/kind/error/stop/deliberate_stop = %d/%v/%v/%v/%v; want the interrupted deliberate stop", code, env["kind"], env["error"], loop["stop"], loop["deliberate_stop"])
		}
		if st := w.readStatus(); st.State != shedengine.StateFailed || st.Error != wantError || ResumeStopFailure(st) {
			t.Errorf("status state/error = %s/%q, ResumeStopFailure = %v; want failed with the stop's text and no resume stop, so no driver restarts the loop", st.State, st.Error, ResumeStopFailure(st))
		}
		const wantSender = "by process 77 (lym batten cancel run-1)"
		if !strings.HasPrefix(cause, "loop-ended-by-lym: loop dead-1 ended without an envelope") || !strings.Contains(cause, wantSender) {
			t.Errorf("AfterInterrupt cause = %q; want the deliberate stop's cause naming %q", cause, wantSender)
		}
	})

	t.Run("a dead loop a lym end for the next driver signalled stops as a resume stop, still failed, with no deliberate_stop", func(t *testing.T) {
		w := deadLoopWorld(t)
		loopLog := loopLogMark("dead-1", loopStartingMark) +
			loopLogMark("dead-1", "received signal terminated from lym's end of the run's processes for its next driver to resume, by process 78 (lym beam stop) and ends without an envelope") +
			loopLogMark("dead-1", "process 9 exited: signal: terminated")
		if err := os.WriteFile(w.spec.Loop.LogPath, []byte(loopLog), 0o644); err != nil {
			t.Fatalf("write the loop log: %v", err)
		}

		env, code := w.wait()

		const wantError = "shedverbs: step B interrupted (loop-ended-by-lym-for-resume); way forward: lym ended the loop for the run's next driver, which re-steps it; re-run lym loom step run-1 --until-stop only when no driver does"
		loop := loopOf(t, env)
		if code != 1 || env["kind"] != KindInterrupted || env["error"] != wantError || loop["stop"] != string(LoopStopInterrupted) {
			t.Errorf("exit/kind/error/stop = %d/%v/%v/%v; want the interrupted resume stop", code, env["kind"], env["error"], loop["stop"])
		}
		if _, deliberate := loop["deliberate_stop"]; loop["resume_stop"] != true || deliberate {
			t.Errorf("loop resume_stop = %v, deliberate_stop present %v; want resume_stop true and no deliberate_stop", loop["resume_stop"], deliberate)
		}
		if st := w.readStatus(); st.State != shedengine.StateFailed || st.Error != wantError || !ResumeStopFailure(st) {
			t.Errorf("status state/error = %s/%q, ResumeStopFailure = %v; want failed with the stop's text, read as a resume stop", st.State, st.Error, ResumeStopFailure(st))
		}
	})

	t.Run("a resume stop whose envelope cannot be written carries no resume_stop, since it will be found again", func(t *testing.T) {
		w := deadLoopWorld(t)
		loopLog := loopLogMark("dead-1", loopStartingMark) +
			loopLogMark("dead-1", "received signal terminated from lym's end of the run's processes for its next driver to resume, by process 78 (lym beam stop) and ends without an envelope") +
			loopLogMark("dead-1", "process 9 exited: signal: terminated")
		if err := os.WriteFile(w.spec.Loop.LogPath, []byte(loopLog), 0o644); err != nil {
			t.Fatalf("write the loop log: %v", err)
		}
		// A directory at the envelope's path reads as an absent envelope, and no file can be renamed onto it.
		if err := os.MkdirAll(w.spec.Loop.EnvelopePath, 0o755); err != nil {
			t.Fatalf("block the envelope path with a directory: %v", err)
		}

		env, _ := w.wait()

		if _, resume := loopOf(t, env)["resume_stop"]; resume || env["kind"] != KindInterrupted {
			t.Errorf("kind = %v, resume_stop present %v; want an interrupted stop with no resume_stop", env["kind"], resume)
		}
		if !fileExists(w.spec.Loop.PIDPath) {
			t.Error("the pid file is gone; want it kept for the next invocation")
		}
	})

	t.Run("a dead loop's stop hands its in-flight step to OnStepOrphaned and keeps that step's interrupted record", func(t *testing.T) {
		w := newWaitWorld(t)
		w.setStatus("A", shedengine.StateRunning, 0)
		w.writePID(LoopPIDRecord{LoopID: "dead-1", Child: proc.TreeRecord{PID: 4242}, TraceID: "trace-dead", CurrentProducer: "A"})
		var orphaned []string
		w.spec.Loop.OnStepOrphaned = func(traceID string) string {
			orphaned = append(orphaned, traceID)
			return "a run stayed held"
		}

		w.wait()

		if !slices.Equal(orphaned, []string{"trace-dead"}) {
			t.Errorf("OnStepOrphaned trace ids = %v; want the dead loop's trace-dead", orphaned)
		}
		data, err := os.ReadFile(filepath.Join(w.stepsDir, "trace-dead"+envelopeSuffix))
		if err != nil {
			t.Fatalf("read the in-flight step's record: %v", err)
		}
		var record struct {
			Kind    string `json:"kind"`
			TraceID string `json:"trace_id"`
		}
		if err := json.Unmarshal(data, &record); err != nil || record.Kind != KindInterrupted || record.TraceID != "trace-dead" {
			t.Errorf("in-flight step record kind/trace_id = %q/%q (decode err %v); want %s/trace-dead", record.Kind, record.TraceID, err, KindInterrupted)
		}
	})

	t.Run("a dead loop's stop waits for the keeper's exit mark that lands after the loop released its lock", func(t *testing.T) {
		w := deadLoopWorld(t)
		if err := os.WriteFile(w.spec.Loop.LogPath, []byte(loopLogMark("dead-1", loopStartingMark)), 0o644); err != nil {
			t.Fatalf("write the loop log: %v", err)
		}
		w.onSleep = func(call int) {
			if call == 1 {
				appendLoopLogMark(w.spec.Loop.LogPath, loopLogMark("dead-1", "process 9 exited: exit status 1"))
			}
		}

		env, code := w.wait()

		assertLoopExited(t, w, env, code)
		detail, _ := loopOf(t, env)["detail"].(string)
		if want := "; loop exit: lym shed: loop dead-1 process 9 exited: exit status 1"; !strings.Contains(detail, want) {
			t.Errorf("loop.detail = %q; want it to carry %q", detail, want)
		}
	})

	t.Run("the interrupt hook gets a cause naming the in-flight step, how the loop ended and that step's trace file", func(t *testing.T) {
		tests := []struct {
			name    string
			traceID string
			// traceBodies are the contents of the child's trace files, which the test writes and lists for traceID.
			traceBodies []string
			// loopLog and stepStderr, when set, are the loop log and the recorded child's captured stderr.
			loopLog     string
			stepStderr  string
			statusMoved bool
			// movedOutcome is the outcome of the last history entry of a status file that statusMoved moves.
			// Empty leaves the history empty.
			movedOutcome shedengine.Outcome
			// movedState is the state of that status file, running when empty.
			movedState shedengine.State
			// noStartRow records no producer for the child, as for a child that started before the run's first write.
			noStartRow bool
			// noChild records the child as exited, as the loop does once its child ends.
			noChild bool
			// recordedBootID is the boot id the pid file records, and currentBootID the machine's boot id now.
			// Empty leaves either unknown.
			recordedBootID string
			currentBootID  string
			wantProducer   string
			// wantCause is what the cause carries after the loop log clause.
			wantCause string
			wantFile  func(w *waitWorld) string
			// wantTraceCopy is whether loop.trace_copy names a copy holding the trace files joined;
			// false wants it empty.
			wantTraceCopy bool
		}{
			{
				name:          "TraceKnown",
				traceID:       "trace-7",
				traceBodies:   []string{"first\n", "second\n"},
				wantProducer:  "A",
				wantCause:     "; step A was in flight under trace trace-7; loop exit: not recorded, since the loop log holds no start mark of loop dead-1",
				wantFile:      func(w *waitWorld) string { return w.traces["trace-7"][0] },
				wantTraceCopy: true,
			},
			{
				name:         "NoTraceID_LoopLog",
				wantProducer: "A",
				wantCause:    "; step A was in flight; loop exit: not recorded, since the loop log holds no start mark of loop dead-1",
				wantFile:     func(w *waitWorld) string { return w.spec.Loop.LogPath },
			},
			{
				name:          "StatusMovedByTheChild_StepFilesStillNamed",
				traceID:       "trace-9",
				traceBodies:   []string{"skipped gated rows\n"},
				stepStderr:    "in-flight step's stderr\n",
				statusMoved:   true,
				movedOutcome:  shedengine.OutcomeSkipped,
				wantProducer:  "B",
				wantCause:     "; step B was in flight under trace trace-9, in a step child that started at A and moved the status file to B; loop exit: not recorded, since the loop log holds no start mark of loop dead-1; step stderr: in-flight step's stderr",
				wantFile:      func(w *waitWorld) string { return w.traces["trace-9"][0] },
				wantTraceCopy: true,
			},
			{
				name:         "StatusMovedByTheChildsVerdict_NoStepInFlight",
				traceID:      "trace-15",
				statusMoved:  true,
				movedOutcome: shedengine.Done,
				wantProducer: "B",
				wantCause:    "; step child under trace trace-15 started at A, finished a row and moved the status file to B; loop exit: not recorded, since the loop log holds no start mark of loop dead-1",
				wantFile:     func(w *waitWorld) string { return w.spec.Loop.LogPath },
			},
			{
				name:         "StatusMovedByASkipThatPaused_NoStepInFlight",
				traceID:      "trace-16",
				statusMoved:  true,
				movedOutcome: shedengine.OutcomeSkipped,
				movedState:   shedengine.StatePaused,
				wantProducer: "B",
				wantCause:    "; step child under trace trace-16 started at A, finished a row and moved the status file to B; loop exit: not recorded, since the loop log holds no start mark of loop dead-1",
				wantFile:     func(w *waitWorld) string { return w.spec.Loop.LogPath },
			},
			{
				name:         "StatusMovedByTheRunsFirstWrite_ItsStepInFlight",
				traceID:      "trace-17",
				statusMoved:  true,
				noStartRow:   true,
				wantProducer: "B",
				wantCause:    "; step B was in flight under trace trace-17; loop exit: not recorded, since the loop log holds no start mark of loop dead-1",
				wantFile:     func(w *waitWorld) string { return w.spec.Loop.LogPath },
			},
			{
				name:         "ChildExited_NoInFlightClause_NoStepFiles_LoopLog",
				traceID:      "trace-11",
				traceBodies:  []string{"finished step\n"},
				stepStderr:   "finished step's stderr\n",
				statusMoved:  true,
				noChild:      true,
				wantProducer: "B",
				wantCause:    "; loop exit: not recorded, since the loop log holds no start mark of loop dead-1",
				wantFile:     func(w *waitWorld) string { return w.spec.Loop.LogPath },
			},
			{
				name:    "LoopExitMarksAndStderr_OnlyTheDeadLoopsLines",
				traceID: "trace-10",
				loopLog: "lym shed: loop old-1 starting\npanic: old crash\nlym shed: loop old-1 process 7 exited: exit status 2\n" +
					"lym shed: loop dead-1 starting\nlym shed: loop old-1 process 8 exited: exit status 1\n{\"ok\":true}\npanic: boom\n\ngoroutine 1 [running]:\nmain.main()\n\tmain.go:3\n" +
					"lym shed: loop dead-1 received signal terminated from a sender outside lym's ends of the run's processes, as the host, the operator or a stray kill, and ends without an envelope\nlym shed: loop dead-1 process 9 exited: signal: terminated\n",
				stepStderr:   "one\ntwo\nthree\nfour\n",
				wantProducer: "A",
				wantCause: "; step A was in flight under trace trace-10" +
					"; loop exit: lym shed: loop dead-1 received signal terminated from a sender outside lym's ends of the run's processes, as the host, the operator or a stray kill, and ends without an envelope | lym shed: loop dead-1 process 9 exited: signal: terminated" +
					"; loop log: panic: boom | goroutine 1 [running]: | main.main()" +
					"; step stderr: two | three | four",
				wantFile: func(w *waitWorld) string { return w.spec.Loop.LogPath },
			},
			{
				name:    "ChildOutputLeftOut_TheLoopsOwnLinesExcerpted",
				traceID: "trace-14",
				loopLog: "lym shed: loop dead-1 starting\n" +
					"lym shed: step trace-a output: {\"ok\":false,\"producer\":\"Code-Bouncer\"}\n" +
					"the loop's own line\n" +
					"lym shed: step trace-b output: {\"ok\":false,\"producer\":\"Code-Burler-Fix\"}\n" +
					"lym shed: loop dead-1 process 9 exited: exit status 1\n",
				wantProducer: "A",
				wantCause: "; step A was in flight under trace trace-14" +
					"; loop exit: lym shed: loop dead-1 process 9 exited: exit status 1" +
					"; loop log: the loop's own line",
				wantFile: func(w *waitWorld) string { return w.spec.Loop.LogPath },
			},
			{
				name:           "UnmarkedExit_DifferentBootId_NamesAStopOfTheMachine",
				loopLog:        "lym shed: loop dead-1 starting\n",
				recordedBootID: "boot-a",
				currentBootID:  "boot-b",
				wantProducer:   "A",
				wantCause: "; step A was in flight; loop exit: not recorded, since no process marked the loop's exit" +
					", and the machine has booted since the loop started, so a stop of the machine likely ended it",
				wantFile: func(w *waitWorld) string { return w.spec.Loop.LogPath },
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				w := newWaitWorld(t)
				if tt.statusMoved {
					moved := shedengine.Status{CurrentProducer: "B", State: cmp.Or(tt.movedState, shedengine.StateRunning), History: []shedengine.HistoryEntry{}}
					if tt.movedOutcome != "" {
						moved.History = append(moved.History, shedengine.HistoryEntry{Producer: "A", Outcome: tt.movedOutcome})
					}
					if err := state.WriteJSON(w.paths.StatusPath, w.paths.StatusLockPath, moved); err != nil {
						t.Fatalf("write status: %v", err)
					}
				} else {
					w.setStatus("A", shedengine.StateRunning, 0)
				}
				child := proc.TreeRecord{PID: 4242}
				if tt.noChild {
					child = proc.TreeRecord{}
				}
				startRow := "A"
				if tt.noStartRow {
					startRow = ""
				}
				w.writePID(LoopPIDRecord{LoopID: "dead-1", Child: child, TraceID: tt.traceID, CurrentProducer: startRow, BootID: tt.recordedBootID})
				w.spec.Loop.BootID = func() (string, bool) { return tt.currentBootID, tt.currentBootID != "" }
				var traceFiles []string
				traceDir := t.TempDir()
				for i, body := range tt.traceBodies {
					path := filepath.Join(traceDir, fmt.Sprintf("%s.%d.log", tt.traceID, i))
					if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
						t.Fatalf("write %s: %v", path, err)
					}
					traceFiles = append(traceFiles, path)
				}
				w.traces[tt.traceID] = traceFiles
				traceCopyPath, stderrPath := "", ""
				if tt.traceID != "" {
					traceCopyPath, stderrPath = w.spec.Loop.StopFiles(tt.traceID)
				}
				wantStderrPath, wantTraceCopy := stderrPath, ""
				if tt.noChild {
					wantStderrPath = ""
				}
				if tt.wantTraceCopy {
					wantTraceCopy = traceCopyPath
				}
				for path, text := range map[string]string{w.spec.Loop.LogPath: tt.loopLog, stderrPath: tt.stepStderr} {
					if text != "" {
						if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
							t.Fatalf("write %s: %v", path, err)
						}
					}
				}
				const orphanedNote = "stopped shuttle runs: a:1:plan"
				var orphaned []string
				w.spec.Loop.OnStepOrphaned = func(traceID string) string {
					orphaned = append(orphaned, traceID)
					return orphanedNote
				}
				var producer, cause, file string
				w.spec.Hooks.AfterInterrupt = func(_ context.Context, gotProducer, gotCause, gotFile string) {
					producer, cause, file = gotProducer, gotCause, gotFile
				}

				env, code := w.wait()

				// A stop writes only a running status failed,
				// so only the stop's kind is checked for a status file moved to another state.
				if tt.movedState != "" {
					if code != 1 || env["kind"] != KindInterrupted {
						t.Errorf("exit/kind = %d/%v; want the interrupted stop", code, env["kind"])
					}
				} else {
					assertLoopExited(t, w, env, code)
				}
				wantStatusMoved := tt.statusMoved && !tt.noChild
				if got := loopOf(t, env)["status_moved"]; got != wantStatusMoved {
					t.Errorf("loop status_moved = %v; want %v", got, wantStatusMoved)
				}
				wantCause := "loop-exited: loop dead-1 ended without an envelope; its output is in " + w.spec.Loop.LogPath + tt.wantCause
				// The hook runs only for a child in flight under a recorded trace id.
				wantOrphaned := ""
				if tt.traceID != "" && !tt.noChild {
					wantOrphaned = tt.traceID
					wantCause += "; " + orphanedNote
				}
				if got := strings.Join(orphaned, ","); got != wantOrphaned {
					t.Errorf("OnStepOrphaned trace ids = %q; want %q", got, wantOrphaned)
				}
				if producer != tt.wantProducer || cause != wantCause || file != tt.wantFile(w) {
					t.Errorf("AfterInterrupt(%q, %q, %q); want (%q, %q, %q)", producer, cause, file, tt.wantProducer, wantCause, tt.wantFile(w))
				}
				if got := loopOf(t, env)["stderr_path"]; got != wantStderrPath {
					t.Errorf("loop stderr_path = %v; want the recorded child's captured stderr %q", got, wantStderrPath)
				}
				if got := loopOf(t, env)["trace_copy"]; got != wantTraceCopy {
					t.Errorf("loop trace_copy = %v; want %q", got, wantTraceCopy)
				}
				if tt.wantTraceCopy {
					if copied, err := os.ReadFile(traceCopyPath); err != nil || string(copied) != strings.Join(tt.traceBodies, "") {
						t.Errorf("trace copy = %q, %v; want the trace files joined in order", copied, err)
					}
				}
			})
		}
	})

	t.Run("a held run lock makes the stop busy, keeps the pid file, and the next invocation retries", func(t *testing.T) {
		w := deadLoopWorld(t)
		held, locked, err := lock.TryAcquireWriteLock(w.paths.LockPath)
		if err != nil || !locked {
			t.Fatalf("hold the run lock = %v, locked %v; want held", err, locked)
		}

		env, code := w.wait()

		wantError := "shedverbs: the run lock is held, so the dead loop of run run-1 is not yet stopped; way forward: re-run lym loom step run-1 --until-stop once the holder ends"
		if code != 1 || env["error"] != wantError || loopOf(t, env)["stop"] != string(LoopStopBusy) {
			t.Errorf("exit/error/stop = %d/%v/%v; want the busy stop", code, env["error"], loopOf(t, env)["stop"])
		}
		if !fileExists(w.spec.Loop.PIDPath) || fileExists(w.spec.Loop.EnvelopePath) {
			t.Errorf("want the pid file kept and no loop envelope written")
		}
		if st := w.readStatus(); st.State != shedengine.StateRunning {
			t.Errorf("status state = %s; want running, untouched", st.State)
		}

		if err := held.Release(); err != nil {
			t.Fatalf("release the run lock: %v", err)
		}
		env, code = w.wait()
		assertLoopExited(t, w, env, code)
	})

	t.Run("a failed write of a dead loop's stop makes it a hard stop naming the write error", func(t *testing.T) {
		w := deadLoopWorld(t)
		if err := os.WriteFile(w.paths.StatusPath, []byte("{"), 0o644); err != nil {
			t.Fatalf("corrupt the status file: %v", err)
		}

		env, code := w.wait()

		text := fmt.Sprint(env["error"])
		wantPrefix := "shedverbs: could not record the failed stop of run run-1, so status file " + w.paths.StatusPath + " does not record it: shedengine: read status file "
		wantSuffix := "; unrecorded stop: shedverbs: step A interrupted (loop-exited); way forward: read loop.trace_copy and loop.stderr_path, apply the interrupted rule under loop.interrupt_policy, then re-run lym loom step run-1 --until-stop" +
			"; way forward: report the stop to the run's parent with the status file and the loop log " + w.spec.Loop.LogPath + " before any re-run of lym loom step run-1 --until-stop"
		if !strings.HasPrefix(text, wantPrefix) || !strings.HasSuffix(text, wantSuffix) {
			t.Errorf("error = %q; want it to open with %q and end with %q", text, wantPrefix, wantSuffix)
		}
		if code != 1 || env["kind"] != "" || loopOf(t, env)["stop"] != string(LoopStopInterrupted) {
			t.Errorf("exit/kind/stop = %d/%v/%v; want 1, no kind and the interrupted stop", code, env["kind"], loopOf(t, env)["stop"])
		}
		if data, err := os.ReadFile(w.paths.StatusPath); err != nil || string(data) != "{" {
			t.Errorf("status file = %q, %v; want it left as found", data, err)
		}
	})

	t.Run("the teardown's mark stops every invocation the same way and stays", func(t *testing.T) {
		for _, withEnvelope := range []bool{false, true} {
			w := newWaitWorld(t)
			w.writePID(LoopPIDRecord{LoopID: TeardownLoopID})
			if withEnvelope {
				if err := writeLoopEnvelopeFile(w.spec.Loop.EnvelopePath, "old-1", envelopeAt(w.readStatus())); err != nil {
					t.Fatalf("write the envelope: %v", err)
				}
			}

			var statusError string
			for invocation := 1; invocation <= 3; invocation++ {
				env, code := w.wait()

				assertLoopStop(t, w, env, code, "loop-ended-by-lym")
				if !strings.Contains(loopOf(t, env)["detail"].(string), "session end") {
					t.Errorf("invocation %d detail = %v; want the teardown named", invocation, loopOf(t, env)["detail"])
				}
				if invocation == 1 {
					statusError = w.readStatus().Error
				}
				if record, found, err := ReadLoopPIDRecord(w.spec.Loop.PIDPath); err != nil || !found || record.LoopID != TeardownLoopID {
					t.Errorf("invocation %d pid file = %+v, %v, %v; want the mark kept", invocation, record, found, err)
				}
				if got := w.readStatus().Error; got != statusError {
					t.Errorf("invocation %d status error = %q; want it written once", invocation, got)
				}
			}
			if len(w.spawnedIDs()) != 0 || fileExists(w.spec.Loop.Delivered(TeardownLoopID)) {
				t.Errorf("spawned %v loops, delivered record present %v; want none and no teardown envelope", w.spawnedIDs(), fileExists(w.spec.Loop.Delivered(TeardownLoopID)))
			}
			if _, found := readLoopEnvelopeFile(w.spec.Loop.EnvelopePath); found != withEnvelope {
				t.Errorf("envelope file present = %v; want %v, untouched", found, withEnvelope)
			}
		}
	})

	t.Run("an arming refusal over a dead loop's pid file writes failed once and keeps the record", func(t *testing.T) {
		w := deadLoopWorld(t)
		stop := ArmStop{
			RunID:          "run-1",
			StatusPath:     w.paths.StatusPath,
			RunLockPath:    w.paths.LockPath,
			StatusLockPath: w.paths.StatusLockPath,
			LoopLockPath:   w.spec.Loop.LockPath,
			PIDPath:        w.spec.Loop.PIDPath,
			EnvelopePath:   w.spec.Loop.EnvelopePath,
		}

		ReportLoopArmError(io.Discard, stop, errors.New("config broken"))
		armed := w.readStatus()
		pidKept := fileExists(w.spec.Loop.PIDPath)
		env, code := w.wait()

		if armed.State != shedengine.StateFailed || !strings.Contains(armed.Error, "config broken") || !pidKept {
			t.Fatalf("after the refusal status = %s/%q, pid file kept %v; want failed naming the cause with the pid file kept", armed.State, armed.Error, pidKept)
		}
		loop := loopOf(t, env)
		if code != 1 || env["kind"] != KindInterrupted || loop["stop"] != string(LoopStopInterrupted) {
			t.Errorf("next invocation exit/kind/stop = %d/%v/%v; want the loop-exited stop", code, env["kind"], loop["stop"])
		}
		if got := w.readStatus(); got.Error != armed.Error {
			t.Errorf("status error = %q; want the refusal's text, with no second write", got.Error)
		}
	})

	t.Run("an arming refusal over a held loop lock leaves the status running and stops busy", func(t *testing.T) {
		w := newWaitWorld(t)
		w.setStatus("A", shedengine.StateRunning, 0)
		w.startLiveLoop("live-1")
		stop := ArmStop{
			RunID:          "run-1",
			StatusPath:     w.paths.StatusPath,
			RunLockPath:    w.paths.LockPath,
			StatusLockPath: w.paths.StatusLockPath,
			LoopLockPath:   w.spec.Loop.LockPath,
			PIDPath:        w.spec.Loop.PIDPath,
			EnvelopePath:   w.spec.Loop.EnvelopePath,
		}

		var printed bytes.Buffer
		ReportLoopArmError(&printed, stop, errors.New("config broken"))

		var env map[string]any
		if err := json.Unmarshal(printed.Bytes(), &env); err != nil {
			t.Fatalf("decode the refusal %q: %v", printed.String(), err)
		}
		if got := loopOf(t, env)["stop"]; got != string(LoopStopBusy) {
			t.Errorf("loop stop = %v; want busy", got)
		}
		if st := w.readStatus(); st.State != shedengine.StateRunning {
			t.Errorf("status state = %s; want running, untouched", st.State)
		}
	})

	t.Run("a spawned loop whose own pre-run refuses has its bootstrap envelope printed by its waiter", func(t *testing.T) {
		w := newWaitWorld(t)
		w.spec.Loop.Spawn = func(argv []string) (<-chan struct{}, error) {
			stop := ArmStop{
				RunID:          "run-1",
				StatusPath:     w.paths.StatusPath,
				RunLockPath:    w.paths.LockPath,
				StatusLockPath: w.paths.StatusLockPath,
				LoopLockPath:   w.spec.Loop.LockPath,
				PIDPath:        w.spec.Loop.PIDPath,
				EnvelopePath:   w.spec.Loop.EnvelopePath,
				LoopID:         loopIDOf(argv),
			}
			var printed bytes.Buffer
			ReportLoopArmError(&printed, stop, errors.New("config broken"))
			if printed.Len() != 0 {
				t.Errorf("the loop's pre-run printed %q; want its envelope in the loop envelope file instead", printed.String())
			}
			done := make(chan struct{})
			close(done)
			return done, nil
		}

		env, code := w.wait()

		if code != 1 || env["kind"] != KindBootstrap || !strings.Contains(env["error"].(string), "config broken") || loopOf(t, env)["stop"] != string(LoopStopError) {
			t.Errorf("exit/kind/error/stop = %d/%v/%v/%v; want the bootstrap error stop", code, env["kind"], env["error"], loopOf(t, env)["stop"])
		}
		if st := w.readStatus(); st.State != shedengine.StateFailed {
			t.Errorf("status state = %s; want failed", st.State)
		}
	})

	t.Run("a spawned loop that exits before any pid file names it is reported with its log", func(t *testing.T) {
		w := newWaitWorld(t)
		var spawnedID atomic.Value
		w.spec.Loop.Spawn = func(argv []string) (<-chan struct{}, error) {
			spawnedID.Store(loopIDOf(argv))
			done := make(chan struct{})
			close(done)
			return done, nil
		}
		w.setStatus("B", shedengine.StateRunning, 1)
		var cause, file string
		w.spec.Hooks.AfterInterrupt = func(_ context.Context, _, gotCause, gotFile string) {
			cause, file = gotCause, gotFile
		}

		env, code := w.wait()

		assertLoopExited(t, w, env, code)
		if detail := loopOf(t, env)["detail"].(string); !strings.Contains(detail, w.spec.Loop.LogPath) {
			t.Errorf("detail = %q; want it naming the loop log %s", detail, w.spec.Loop.LogPath)
		}
		wantCause := "loop-exited: loop " + spawnedID.Load().(string) + " exited before it recorded itself; its output is in " + w.spec.Loop.LogPath + "; loop exit: not recorded, since the loop log holds no start mark of loop " + spawnedID.Load().(string)
		if cause != wantCause || file != w.spec.Loop.LogPath {
			t.Errorf("AfterInterrupt cause/file = %q/%q; want %q/%q", cause, file, wantCause, w.spec.Loop.LogPath)
		}
		if fileExists(w.spec.Loop.EnvelopePath) || fileExists(w.spec.Loop.PIDPath) {
			t.Errorf("want no loop envelope and no pid file written for a loop that never recorded itself")
		}
	})
}

func TestUntilStop_LoserWaitsOnWinner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("two loops spawned at once step once and the loser's waiter writes no failed", func(t *testing.T) {
		release := make(chan struct{})
		blocked := func(fx *loopFixture, traceID string, req ChildRequest) error {
			<-release
			return halting(shedengine.StateDone, "", 1)(fx, traceID, req)
		}
		w := newWaitWorld(t, blocked)
		w.spec.Loop.Spawn = func(argv []string) (<-chan struct{}, error) {
			rival := make(chan struct{})
			w.exits.Add(1)
			go func() {
				defer w.exits.Done()
				defer close(rival)
				w.runDetached(detachedArgs("rival-1"))
			}()
			for !fileExists(w.spec.Loop.PIDPath) {
				time.Sleep(time.Millisecond)
			}
			w.mu.Lock()
			w.spawned = append(w.spawned, loopIDOf(argv))
			w.mu.Unlock()
			loser := make(chan struct{})
			w.exits.Add(1)
			go func() {
				defer w.exits.Done()
				defer close(loser)
				w.runDetached(argv)
			}()
			return loser, nil
		}
		w.onSleep = func(call int) {
			if call == 2 {
				close(release)
			}
		}

		env, code := w.wait()

		if code != 0 || loopOf(t, env)["state"] != "done" {
			t.Errorf("exit/loop = %d/%v; want the lock holder's done envelope", code, env["loop"])
		}
		if len(w.requests) != 1 {
			t.Errorf("children started = %d; want only the lock holder to step", len(w.requests))
		}
		w.assertNotFailed()
	})

}
