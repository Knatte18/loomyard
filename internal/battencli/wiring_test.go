// wiring_test.go pins that batten's pre-run, pre-step, window reopening and hub-slot read ask their pure rules.
// It also pins that each acts on the answers.

package battencli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requireRefusal fails the test unless err is a refusal carrying every text of wants.
func requireRefusal(t *testing.T, call string, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s = nil; want a refusal carrying %q", call, wants)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %q; want it to carry %q", call, err, want)
		}
	}
}

// recordWindow turns every batten switch on for c and returns the window commands c goes on to run.
func recordWindow(t *testing.T, c *battenCLI) *[]string {
	t.Helper()
	commands := &[]string{}
	c.env.Setting = func(module, key string) (any, error) { return true, nil }
	c.env.ExecutableSetting = func(module, key string) (any, error) { return "open-window {slug}", nil }
	c.env.Command = shedadapters.CommandDeps{
		Slug:    c.slug,
		Dir:     t.TempDir(),
		LogPath: func(row string) string { return row + ".log" },
		Run: func(_ context.Context, _, command, _ string, _ time.Duration) (shedadapters.CommandResult, error) {
			*commands = append(*commands, command)
			return shedadapters.CommandResult{}, nil
		},
		GOOS: "linux",
	}
	c.clientAttached = func() (bool, error) { return false, nil }
	return commands
}

// recordReconciles returns the count of origin reconciles c goes on to run, each finding nothing.
func recordReconciles(c *battenCLI) *int {
	reconciles := new(int)
	c.reconcile = func(string) (fabriclayout.OriginReport, error) {
		*reconciles++
		return fabriclayout.OriginReport{}, nil
	}
	return reconciles
}

// makePrime marks c's worktree as a repository root, which the pause and dobby geometries require.
func makePrime(t *testing.T, c *battenCLI) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(c.location.WorktreePath(), ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// pauseVerdict records a live pause of scope and makes c's verdict seam judge the run under the prime's pause record.
func pauseVerdict(t *testing.T, c *battenCLI, scope string) {
	t.Helper()
	makePrime(t, c)
	geometry, err := hubgeom.PauseGeometry(c.location)
	if err != nil {
		t.Fatalf("hubgeom.PauseGeometry: %v", err)
	}
	now := time.Now()
	if _, err := pauserecord.Update(geometry.RecordPath, now, func(record *pauserecord.Record) error {
		record.Live = append(record.Live, pauserecord.Entry{Scope: scope, PausedAt: now, Caller: "EXTERNAL"})
		return nil
	}); err != nil {
		t.Fatalf("pauserecord.Update: %v", err)
	}
	c.runVerdict = func() (runfsm.Verdict, error) {
		coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, c.slug, time.Now())
		if err != nil {
			return runfsm.Verdict{}, err
		}
		inputs := runfsm.Inputs{PauseCovers: coverage.Covered, PauseOfHub: coverage.Entry.Scope == pauserecord.ScopeHub}
		_, verdict := runfsm.Judge(runfsm.Records{}, inputs, runfsm.Aside{ShedPause: true})
		return verdict, nil
	}
}

// writeDobbyRuns writes runs as the runs the dobby of c's parent worktree drives.
func writeDobbyRuns(t *testing.T, c *battenCLI, runs map[string]dobbyengine.RunState) {
	t.Helper()
	makePrime(t, c)
	geometry, err := hubgeom.DobbyGeometry(c.location, c.location.WorktreeName)
	if err != nil {
		t.Fatalf("hubgeom.DobbyGeometry: %v", err)
	}
	if err := dobbyengine.UpdateState(geometry.StatePath, func(state *dobbyengine.State) error {
		state.Runs = runs
		return nil
	}); err != nil {
		t.Fatalf("dobbyengine.UpdateState: %v", err)
	}
}

// statusPast returns a running status at producer whose history holds rows as done.
func statusPast(producer string, rows ...string) shedengine.Status {
	history := []shedengine.HistoryEntry{}
	for _, row := range rows {
		history = append(history, shedengine.HistoryEntry{Producer: row, Outcome: shedengine.Done})
	}
	return shedengine.Status{CurrentProducer: producer, State: shedengine.StateRunning, History: history}
}

// plantRowNotice writes a run marker the seeding of a fresh status clears, and returns its path.
func plantRowNotice(t *testing.T, c *battenCLI) string {
	t.Helper()
	path := filepath.Join(c.env.ScratchDir, battenrecipe.NameWorktreeTeardown+"-row-notice")
	if err := os.WriteFile(path, []byte("failure 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// holdCancelMarker holds the cancel lock of c's run until the test ends.
func holdCancelMarker(t *testing.T, c *battenCLI) {
	t.Helper()
	held, err := takeCancelMarker(c.location, c.slug, time.Second)
	if err != nil {
		t.Fatalf("takeCancelMarker: %v", err)
	}
	t.Cleanup(func() { _ = held.release() })
}

func TestBattenCLI_ActsOnEachMovedRule(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	const rerun = "lym batten run " + slug
	const cancelWayForward = "way forward: wait for it to end"
	const freshStartWayForward = `way forward: run "lym board set-status '{"slug":"some-slug","status":null}'" and "lym batten run some-slug" for a fresh start`
	ctx := context.Background()

	t.Run("APauseEntry", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			scope string
			// wantResume is the resume the refusal names, and empty for a scope that does not cover the run.
			wantResume string
		}{
			{scope: slug, wantResume: "`lym tender resume " + slug + "`"},
			{scope: pauserecord.ScopeHub, wantResume: "`lym tender resume`"},
			{scope: "other-slug"},
		}
		for _, tt := range tests {
			c := newFakeReceiver(t, nil)
			pauseVerdict(t, c, tt.scope)

			err := c.battenPreRun(ctx)

			if tt.wantResume == "" {
				if _, statErr := os.Stat(c.shedPaths.StatusPath); err != nil || statErr != nil {
					t.Errorf("battenPreRun() under a pause of %q = %v, status stat %v; want a seeded status", tt.scope, err, statErr)
				}
				continue
			}
			requireRefusal(t, "battenPreRun() under a pause of "+tt.scope, err, tt.wantResume)
			if got := passExitCode(err); got != dobbyengine.PassExitCovered {
				t.Errorf("passExitCode() under a pause of %q = %d; want %d", tt.scope, got, dobbyengine.PassExitCovered)
			}
			requireNoStatus(t, c)
		}
	})

	t.Run("TheActRulesAnswer", func(t *testing.T) {
		t.Parallel()
		judged := func(in runfsm.Inputs) func() (runfsm.Verdict, error) {
			verdict := runfsm.Act(in)
			return func() (runfsm.Verdict, error) { return verdict, nil }
		}
		_, parked := runfsm.Judge(
			runfsm.Records{BattenFound: true, BattenStarted: true, ParkedAt: "Ahead-Await"},
			runfsm.Inputs{},
			runfsm.Aside{ShedPause: true},
		)
		tests := []struct {
			name    string
			verdict func() (runfsm.Verdict, error)
			// done writes a done status file before the run.
			done bool
			// wantErrors is empty when the verdict lets the run seed its status.
			wantErrors []string
			wantExit   int
		}{
			{
				name:       "a hand-over",
				verdict:    judged(runfsm.Inputs{OwnedElsewhere: true, Owner: "there", AdoptSubject: "some-beam"}),
				wantErrors: []string{"machine there owns the run", "lym adopt some-beam"},
				wantExit:   dobbyengine.PassExitOwnedElsewhere,
			},
			{
				name:       "a landed run whose status file stands",
				verdict:    judged(runfsm.Inputs{State: runfsm.Landed}),
				done:       true,
				wantErrors: []string{"has already completed", "lym batten cleanup --apply", "different slug"},
				wantExit:   1,
			},
			{name: "a wait", verdict: judged(runfsm.Inputs{State: runfsm.Paused}), wantErrors: []string{"the run is paused", rerun}, wantExit: 1},
			{
				name:    "a parked run",
				verdict: func() (runfsm.Verdict, error) { return parked, nil },
				wantErrors: []string{
					"the run is parked at Ahead-Await until its dependencies land",
					"wait for the owner machine's dobby to resume it once its dependencies land",
					"then `lym loom resume`, or run `lym batten cancel some-slug` to cancel it",
				},
				wantExit: 1,
			},
			{
				name:       "a failed read",
				verdict:    func() (runfsm.Verdict, error) { return runfsm.Verdict{}, errors.New("board is gone") },
				wantErrors: []string{"board is gone", rerun},
				wantExit:   1,
			},
			{name: "an act verdict", verdict: judged(runfsm.Inputs{State: runfsm.Running})},
		}
		for _, tt := range tests {
			c := newFakeReceiver(t, nil)
			if tt.done {
				writeStatus(t, c, shedengine.Status{CurrentProducer: battenrecipe.NameWorktreeTeardown, State: shedengine.StateDone})
			}
			c.runVerdict = tt.verdict

			err := c.battenPreRun(ctx)

			if len(tt.wantErrors) == 0 {
				if _, statErr := os.Stat(c.shedPaths.StatusPath); err != nil || statErr != nil {
					t.Errorf("battenPreRun() over %s = %v, status stat %v; want a seeded status", tt.name, err, statErr)
				}
				continue
			}
			requireRefusal(t, "battenPreRun() over "+tt.name, err, tt.wantErrors...)
			if got := passExitCode(err); got != tt.wantExit {
				t.Errorf("passExitCode() over %s = %d; want %d", tt.name, got, tt.wantExit)
			}
			if !tt.done {
				requireNoStatus(t, c)
			}
		}
	})

	t.Run("ASeededRunSeedsItsStatusAndClearsTheRowNotice", func(t *testing.T) {
		t.Parallel()
		c := newPreDriveReceiver(t)
		writeBattenSeed(t, c)
		rowNotice := plantRowNotice(t, c)
		commands := recordWindow(t, c)
		reconciles := recordReconciles(c)

		if err := c.battenPreRun(ctx); err != nil {
			t.Fatalf("battenPreRun() = %v; want nil", err)
		}

		status, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
		if err != nil || !found || status.CurrentProducer != battenrecipe.NameWorktreeCreate || status.State != shedengine.StateRunning {
			t.Errorf("status after battenPreRun = (%+v, found %v, err %v); want a running Worktree-Create", status, found, err)
		}
		if _, err := os.Stat(rowNotice); !os.IsNotExist(err) {
			t.Errorf("stat of the row-notice marker = %v; want it cleared by the seeding", err)
		}
		if *reconciles != 0 || len(*commands) != 0 {
			t.Errorf("a fresh start ran the reconcile %d times and commands %q; want none", *reconciles, *commands)
		}
	})

	t.Run("AHeldCancelLockRefusesBothHooks", func(t *testing.T) {
		t.Parallel()
		c := newPreDriveReceiver(t)
		writeBattenSeed(t, c)
		holdCancelMarker(t, c)
		rowNotice := plantRowNotice(t, c)

		kind, stepErr := c.battenPreStep(ctx)
		runErr := c.battenPreRun(ctx)

		if kind != shedverbs.KindBusy {
			t.Errorf("battenPreStep() kind = %q; want %q", kind, shedverbs.KindBusy)
		}
		requireRefusal(t, "battenPreStep()", stepErr, cancelWayForward, "then run the verb again")
		requireRefusal(t, "battenPreRun()", runErr, cancelWayForward, "then run the verb again")
		requireNoStatus(t, c)
		if _, err := os.Stat(rowNotice); err != nil {
			t.Errorf("stat of the planted row-notice marker = %v; want it left in place", err)
		}
	})

	t.Run("AMissingSeedRefusesBothHooks", func(t *testing.T) {
		t.Parallel()
		c := newPreDriveReceiver(t)

		kind, stepErr := c.battenPreStep(ctx)
		runErr := c.battenPreRun(ctx)

		if kind != shedverbs.KindBusy {
			t.Errorf("battenPreStep() kind = %q; want %q", kind, shedverbs.KindBusy)
		}
		requireRefusal(t, "battenPreStep()", stepErr, freshStartWayForward)
		requireRefusal(t, "battenPreRun()", runErr, freshStartWayForward)
		requireNoStatus(t, c)
	})

	t.Run("TheBuiltShedRefusesAHeldCancelLock", func(t *testing.T) {
		t.Parallel()
		c := newPreDriveReceiver(t)
		writeBattenSeed(t, c)
		writeStatus(t, c, statusPast(battenrecipe.NameWorktreeCreate))
		before, err := os.ReadFile(c.shedPaths.StatusPath)
		if err != nil {
			t.Fatal(err)
		}
		holdCancelMarker(t, c)
		var producerCalled bool
		c.env.CreateWorktree = func(context.Context, battenshed.HoldPrimeLock) error {
			producerCalled = true
			return nil
		}

		shed, err := c.specFor("step").BuildShed()
		if err != nil {
			t.Fatalf("BuildShed: %v", err)
		}
		_, err = shed.Step(ctx)

		requireRefusal(t, "Step()", err, cancelWayForward)
		if producerCalled {
			t.Error("Step() called a producer; want none after the refusal")
		}
		after, err := os.ReadFile(c.shedPaths.StatusPath)
		if err != nil || string(after) != string(before) {
			t.Errorf("status after the refusal = %q (err %v); want it unchanged from %q", after, err, before)
		}
	})

	t.Run("AStepRefusesWhatItFinds", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			arrange func(c *battenCLI)
			// wantKind is checked when set.
			wantKind   string
			wantErrors []string
			// namesRunDir expects the refusal to name the run's durable directory too.
			namesRunDir bool
		}{
			{
				name: "a cancelled record",
				arrange: func(c *battenCLI) {
					writeStatus(t, c, shedengine.Status{CurrentProducer: battenrecipe.NameRunShed, State: shedengine.StateCancelled})
				},
				wantErrors: []string{"was cancelled", "lym batten cancel", "--remove", "which removes its record and any pair"},
			},
			{
				name: "a done status",
				arrange: func(c *battenCLI) {
					writeStatus(t, c, shedengine.Status{CurrentProducer: battenrecipe.NameWorktreeTeardown, State: shedengine.StateDone})
				},
				wantErrors:  []string{"lym batten cleanup --apply", "task branch", "locally and on the remote", "to run it again", "different slug"},
				namesRunDir: true,
			},
			{
				name: "a status that does not decode",
				arrange: func(c *battenCLI) {
					if err := os.WriteFile(c.shedPaths.StatusPath, []byte("not valid json{{{"), 0o644); err != nil {
						t.Fatal(err)
					}
				},
				wantKind:   shedverbs.KindUnseeded,
				wantErrors: []string{"decode status file"},
			},
			{
				name: "a run another machine owns",
				arrange: func(c *battenCLI) {
					writeStatus(t, c, statusPast(battenrecipe.NameLand))
					c.reconcile = func(string) (fabriclayout.OriginReport, error) {
						return fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryOwnedElsewhere, Owner: "there", AdoptSubject: "some-beam"}}}, nil
					}
				},
				wantErrors: []string{`"there"`, "`lym adopt some-beam`"},
			},
			{
				name: "a held run lock",
				arrange: func(c *battenCLI) {
					held, err := lock.AcquireWriteLock(c.shedPaths.LockPath)
					if err != nil {
						t.Fatalf("acquire the run lock: %v", err)
					}
					t.Cleanup(func() { _ = held.Release() })
				},
				wantKind:   shedverbs.KindBusy,
				wantErrors: []string{"already holds the run lock"},
			},
		}
		for _, tt := range tests {
			c := newFakeReceiver(t, nil)
			tt.arrange(c)

			kind, err := c.battenPreStep(ctx)

			requireRefusal(t, "battenPreStep() over "+tt.name, err, tt.wantErrors...)
			if tt.namesRunDir {
				requireRefusal(t, "battenPreStep() over "+tt.name, err, shedrun.RunDir(c.location, slug))
			}
			if got := shedengine.TransientOf(err); got != "" {
				t.Errorf("TransientOf(battenPreStep() over %s) = %q; want empty", tt.name, got)
			}
			if tt.wantKind != "" && kind != tt.wantKind {
				t.Errorf("battenPreStep() over %s: kind = %q; want %q", tt.name, kind, tt.wantKind)
			}
		}
	})

	t.Run("AContinuePass", func(t *testing.T) {
		t.Parallel()
		for _, driven := range []bool{true, false} {
			c := newFakeReceiver(t, nil)
			c.continuePass = true
			pauseVerdict(t, c, slug)
			if driven {
				writeDobbyRuns(t, c, map[string]dobbyengine.RunState{slug: {}})
			}
			writeStatus(t, c, statusPast(battenrecipe.NameRunShed, battenrecipe.NameOpenWindow))
			commands := recordWindow(t, c)
			reconciles := recordReconciles(c)
			var catchUps, pusherStarts, detachNotices int
			c.catchUp = func() (dobbyengine.CatchUpReport, error) {
				catchUps++
				return dobbyengine.CatchUpReport{}, nil
			}
			c.startPusher = func() { pusherStarts++ }
			c.codeDetached = func() (bool, error) { return true, nil }
			c.detachNotice = func(string) (bool, error) {
				detachNotices++
				return true, nil
			}

			err := c.battenPreRun(ctx)

			if driven {
				if err != nil || detachNotices != 1 {
					t.Errorf("battenPreRun() of a driven run = %v with %d detach notices; want nil and 1", err, detachNotices)
				}
			} else {
				requireRefusal(t, "battenPreRun() of an undriven run", err, "does not name it", rerun)
				if got := passExitCode(err); got != dobbyengine.PassExitContinueRefused {
					t.Errorf("passExitCode(%v) = %d; want %d", err, got, dobbyengine.PassExitContinueRefused)
				}
			}
			if *reconciles != 0 || len(*commands) != 0 || catchUps != 0 || pusherStarts != 0 {
				t.Errorf("a continue pass (driven %v) ran the reconcile %d times, the catch-up %d times, commands %q and the pusher start %d times; want none",
					driven, *reconciles, catchUps, *commands, pusherStarts)
			}
		}
	})

	t.Run("AResumeOfAParkedRun", func(t *testing.T) {
		t.Parallel()
		const wantRefusal = `battencli: --resume-parked is the dobby's own flag for a parked run it resumes, and "some-slug" is not such a run: ` +
			`its parent's dobby does not name it as a run it drives; ` +
			"way forward: run `lym batten run some-slug` from the prime without the flag, which goes on or names what the run waits for"
		for _, driven := range []bool{true, false} {
			c := newFakeReceiver(t, nil)
			c.resumeParked = true
			makePrime(t, c)
			if driven {
				writeDobbyRuns(t, c, map[string]dobbyengine.RunState{slug: {}})
			}
			writeStatus(t, c, statusPast(battenrecipe.NameRunShed, battenrecipe.NameOpenWindow))
			c.clientAttached = func() (bool, error) { return true, nil }
			catchUps := 0
			c.catchUp = func() (dobbyengine.CatchUpReport, error) {
				catchUps++
				return dobbyengine.CatchUpReport{}, nil
			}

			err := c.battenPreRun(ctx)

			if driven {
				if err != nil {
					t.Errorf("battenPreRun() of a driven parked run = %v; want nil", err)
				}
				continue
			}
			if err == nil || err.Error() != wantRefusal {
				t.Errorf("battenPreRun() of an undriven parked run = %v; want %q", err, wantRefusal)
			}
			if _, stepErr := c.battenPreStep(ctx); stepErr == nil || stepErr.Error() != wantRefusal {
				t.Errorf("battenPreStep() of an undriven parked run = %v; want %q", stepErr, wantRefusal)
			}
			if catchUps != 0 {
				t.Errorf("a refused --resume-parked pass ran the catch-up %d times; want none", catchUps)
			}
		}
	})

	t.Run("AResumesWindow", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			status   shedengine.Status
			noReopen bool
			// worktreeGone fails the client check and every setting read.
			worktreeGone   bool
			wantCommands   int
			wantReconciles int
		}{
			{name: "past Open-Window", status: statusPast(battenrecipe.NameRunShed, battenrecipe.NameOpenWindow), wantCommands: 1, wantReconciles: 1},
			{name: "under --no-reopen", status: statusPast(battenrecipe.NameRunShed, battenrecipe.NameOpenWindow), noReopen: true, wantReconciles: 1},
			{name: "at Land", status: statusPast(battenrecipe.NameLand, battenrecipe.NameOpenWindow), wantReconciles: 1},
			{name: "at a teardown whose task worktree is gone", status: statusPast(battenrecipe.NameWorktreeTeardown, battenrecipe.NameOpenWindow), worktreeGone: true},
		}
		for _, tt := range tests {
			c := newFakeReceiver(t, nil)
			writeStatus(t, c, tt.status)
			commands := recordWindow(t, c)
			reconciles := recordReconciles(c)
			c.noReopen = tt.noReopen
			var pusherStarts, commandsBeforePusher int
			c.startPusher = func() { pusherStarts, commandsBeforePusher = pusherStarts+1, len(*commands) }
			if tt.worktreeGone {
				gone := errors.New("task worktree gone")
				c.clientAttached = func() (bool, error) { return false, gone }
				c.env.Setting = func(string, string) (any, error) { return nil, gone }
			}

			if err := c.battenPreRun(ctx); err != nil {
				t.Errorf("battenPreRun() %s = %v; want nil", tt.name, err)
			}

			if len(*commands) != tt.wantCommands || *reconciles != tt.wantReconciles {
				t.Errorf("battenPreRun() %s ran commands %q and the reconcile %d times; want %d commands and %d reconciles",
					tt.name, *commands, *reconciles, tt.wantCommands, tt.wantReconciles)
			}
			if pusherStarts != 1 || commandsBeforePusher != 0 {
				t.Errorf("battenPreRun() %s started the pusher %d times after %d window commands; want once, before the reopening",
					tt.name, pusherStarts, commandsBeforePusher)
			}
		}
	})

	t.Run("AFailedCatchUp", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			err        error
			wantErrors []string
			wantExit   int
		}{
			{
				err:        dobbyengine.ErrOriginUnreachable,
				wantErrors: []string{"origin is unreachable, so the catch-up acted on no run", rerun + " again once origin answers"},
				wantExit:   dobbyengine.PassExitOriginWait,
			},
			{
				err:        &boardengine.RegistrationError{Reason: "the name is taken", WayForward: "rename this machine"},
				wantErrors: []string{"machine registration refused: the name is taken", "way forward: rename this machine"},
				wantExit:   dobbyengine.PassExitCatchUpRefused,
			},
			{
				err:        errors.New("push refused"),
				wantErrors: []string{"push refused", "fix the cause it names, then run " + rerun + " again"},
				wantExit:   dobbyengine.PassExitCatchUpRefused,
			},
		}
		for _, tt := range tests {
			c := newFakeReceiver(t, nil)
			writeStatus(t, c, statusPast(battenrecipe.NameRunShed))
			reconciles := recordReconciles(c)
			catchUps := 0
			c.catchUp = func() (dobbyengine.CatchUpReport, error) {
				catchUps++
				return dobbyengine.CatchUpReport{}, tt.err
			}

			err := c.battenPreRun(ctx)

			requireRefusal(t, "battenPreRun() after a catch-up answering "+tt.err.Error(), err, tt.wantErrors...)
			if got := passExitCode(err); got != tt.wantExit {
				t.Errorf("passExitCode(%v) = %d; want %d", err, got, tt.wantExit)
			}
			if catchUps != 1 || *reconciles != 0 {
				t.Errorf("a failed catch-up (%v) ran the catch-up %d times and the reconcile %d times; want 1 and none", tt.err, catchUps, *reconciles)
			}
		}
	})

	t.Run("TheHubSlotsReadCountsARunThatHoldsASlot", func(t *testing.T) {
		t.Parallel()
		prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
		const entries = `"entries":[` +
			`{"id":0,"slug":"holding","title":"H","kind":"task","status":"draft"},` +
			`{"id":1,"slug":"spent","title":"S","kind":"task","status":"draft"}]}`
		const ownedByRegisteredMachine = `"prime_owner":"other-machine","machines":{"0123456789abcdef0123456789abcdef":{"name":"other-machine"}},`
		parents := NewDobbyParents(prime)
		files := map[string]string{configengine.ConfigFile(fabriclayout.BoltDir(prime.HubPath), "beam"): dobbyengine.ConfigTemplate()}
		for run, status := range map[string]string{
			"holding": `{"state":"running","current_producer":"Run-Shed"}`,
			"spent":   `{"state":"done","current_producer":"Land"}`,
		} {
			files[shedrun.SeedFile(prime, run)] = `{"recipe":"batten","driver":"go"}`
			files[shedrun.StatusFile(prime, run)] = status
			parents.known[run] = ""
		}
		for path, content := range files {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		reads := []struct {
			// dobby is the slug of the dobby that asks, "" for the prime's, which is the runs' parent.
			dobby string
			// members are the board's owner keys.
			members   string
			otherRuns int
		}{
			{dobby: "a-beam", otherRuns: 1},
			{dobby: ""},
			{dobby: "a-beam", members: ownedByRegisteredMachine},
		}
		for _, read := range reads {
			writeBoardHub(t, prime, "", `{"version":1,`+read.members+entries)

			got, err := HubSlots(prime, dobbyengine.Geometry{BoardDir: fabriclayout.BoardDir(prime.HubPath), Slug: read.dobby}, parents)

			if want := (dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: read.otherRuns}); err != nil || got != want {
				t.Errorf("HubSlots() as dobby %q over owner keys %q = (%+v, %v); want (%+v, nil)", read.dobby, read.members, got, err, want)
			}
		}

		const draft = `{"id":0,"slug":"run","title":"R","kind":"task","status":"draft"}`
		for _, tt := range []struct {
			name, state string
			// entries is the content of the board's entries array.
			entries string
			// lockHeld holds the run's driver lock, and lockUnread makes it a directory.
			lockHeld, lockUnread bool
			// ownerUnread puts the run under a parent whose origin record does not decode.
			ownerUnread bool
			otherRuns   int
		}{
			{name: "a done run under a held driver lock", state: "done", entries: draft, lockHeld: true, otherRuns: 1},
			{name: "a done run whose driver lock does not read", state: "done", entries: draft, lockUnread: true},
			{name: "a done run under a held driver lock whose owner does not read", state: "done", entries: draft, lockHeld: true, ownerUnread: true, otherRuns: 1},
			{name: "a running run whose owner does not read", state: "running", entries: draft, ownerUnread: true, otherRuns: 1},
			{name: "a cancelled run under a held driver lock", state: "cancelled", entries: draft, lockHeld: true},
			{name: "a run whose entry is done", state: "running", entries: `{"id":0,"slug":"run","title":"R","kind":"task","status":"done"}`},
			{name: "a run whose entry is gone", state: "running", entries: ""},
			{name: "a beam run at Beam-Await", state: "running",
				entries: `{"id":0,"slug":"run","title":"R","kind":"project","beam":true,"status":"running · Beam-Await"}`},
			{name: "a run held at Finalize", state: "running",
				entries: `{"id":0,"slug":"run","title":"R","kind":"task","status":"landing · Finalize"},` +
					`{"id":1,"slug":"pawl","title":"P","kind":"action","holds":["run"]}`},
			{name: "a run that reviews a branch", state: "running",
				entries: `{"id":0,"slug":"run","title":"R","kind":"task","status":"draft","origin_branch":"hanf/login"}`},
		} {
			prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			writeBoardHub(t, prime, "", `{"version":1,"entries":[`+tt.entries+`]}`)
			parents := NewDobbyParents(prime)
			parents.known["run"] = ""
			filekit.Write(t, configengine.ConfigFile(fabriclayout.BoltDir(prime.HubPath), "beam"), dobbyengine.ConfigTemplate())
			filekit.Write(t, shedrun.SeedFile(prime, "run"), `{"recipe":"batten","driver":"go"}`)
			filekit.Write(t, shedrun.StatusFile(prime, "run"), `{"state":"`+tt.state+`","current_producer":"Run-Shed"}`)
			if tt.lockHeld {
				holdLock(t, shedrun.DriverLock(prime, "run"))
			}
			if tt.lockUnread {
				if err := os.MkdirAll(shedrun.DriverLock(prime, "run"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tt.ownerUnread {
				parents.known["run"] = "ghost"
				ghost, err := lymcwd.NamedWorktree(prime.HubPath, "ghost")
				if err != nil {
					t.Fatal(err)
				}
				filekit.Write(t, fabricengine.OriginRecordPathFor(ghost, "ghost"), "{not json")
			}

			got, err := HubSlots(prime, dobbyengine.Geometry{BoardDir: fabriclayout.BoardDir(prime.HubPath), Slug: "a-beam"}, parents)

			if want := (dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: tt.otherRuns}); err != nil || got != want {
				t.Errorf("HubSlots() over %s = (%+v, %v); want (%+v, nil)", tt.name, got, err, want)
			}
		}
	})
}
