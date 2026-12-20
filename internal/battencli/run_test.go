// run_test.go drives the run verb's four dispositions against a hand-populated receiver.
// The status file is hand-written under t.TempDir(), and wire is bypassed.
// Every Env seam here is a fake that performs no real I/O, no git spawn, and no process spawn.

package battencli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stopEnvelope renders the --until-stop envelope of a step that ended with the run in state at producer;
// it reports historyLength as the history length of the loop.
func stopEnvelope(t *testing.T, fields map[string]any, state, producer string, historyLength int) []byte {
	t.Helper()
	fields["state"] = state
	fields["loop"] = map[string]any{"current_producer": producer, "history_length": historyLength, "state": state}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("encode the stop envelope: %v", err)
	}
	return raw
}

// inProcessUntilStop returns a step seam that runs c's shed in-process until it stops.
// It replaces the detached --until-stop loop and renders the envelope the driver parses.
// A stop is ok with the run's state and the loop's position;
// a run held by another process is the kind-busy error envelope;
// any other failure is an error envelope with no kind, which the driver hands back without a tackler.
func inProcessUntilStop(t *testing.T, c *battenCLI) func(ctx context.Context, attempt string) ([]byte, error) {
	t.Helper()
	return func(ctx context.Context, _ string) ([]byte, error) {
		shed, err := battenrecipe.New(c.env, c.shedPaths)
		if err != nil {
			return nil, err
		}
		result, runErr := shed.Run(ctx)
		switch {
		case errors.Is(runErr, shedengine.ErrShedBusy):
			return stopEnvelope(t, map[string]any{"ok": false, "kind": shedverbs.KindBusy, "error": runErr.Error()}, "", "", 0), nil
		case runErr != nil:
			status, _, err := c.readRunStatus()
			if err != nil {
				return nil, err
			}
			return stopEnvelope(t, map[string]any{"ok": false, "error": runErr.Error()}, string(status.State), status.CurrentProducer, len(status.History)), nil
		}
		return stopEnvelope(t, map[string]any{"ok": true, "reason": result.Reason}, string(result.Outcome), result.HaltedProducer, len(result.History)), nil
	}
}

// TestRunCmd_ResumeDispositions covers resuming a run in each state.
// A run in StateRunning, StateBlocked, StateFailed or StatePaused resumes silently from its persisted current producer.
// An absent status file is a fresh start, not a refusal:
// the fakes succeed, the run completes, and the envelope's history_length matches the persisted history.
// A run whose pause_after names the first row stops paused, and the driver hands it back with no tackler;
// a run whose row fails again ends in an error envelope carrying the status error.
// A resume runs the origin reconcile once.
// An active or unreachable verdict resumes.
// An ended verdict refuses naming the landing and "lym cleanup --apply";
// a stopped verdict refuses with the branch's way forward verbatim, followed by the re-run;
// a reconcile error refuses with the error and the re-run.
// An absent status file never runs the reconcile.
// Over a fake catch-up, which runs before the reconcile:
// a run handed over exits owned elsewhere;
// a clean catch-up goes on to the reconcile.
// Over fake owner seams:
// an owned_elsewhere verdict refuses naming the owner and "lym adopt";
// a run-held entry with no owner resumes, and the resume writes no owner;
// an unreachable origin reads the local board and writes nothing;
// a hub with no prime owner has this machine claim it;
// a status still at Worktree-Create with no pair runs the start check and no reconcile.
// A resume at Worktree-Teardown whose pair is gone runs no reconcile.
// It resumes when the local board shows the run owned here or unowned.
// Otherwise it refuses naming the owner and the adopt, with no wait for origin.
// With its pair present it runs the reconcile.
func TestRunCmd_ResumeDispositions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	land := battenrecipe.NameLand
	activeReport := fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryActive}}}
	elsewhereReport := fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryOwnedElsewhere, Owner: "there", AdoptSubject: "some-beam"}}}
	unreachableReport := fabriclayout.OriginReport{Unreachable: true}
	owning := func(fake fakeOwners) func() *fakeOwners { return func() *fakeOwners { return &fake } }
	const stopWayForward = "`lym fabric pull` in /hub/example"
	stoppedReport := fabriclayout.OriginReport{
		Branches: []fabriclayout.BranchOutcome{{Branch: "some-slug", Repo: "code", Slug: slug, State: fabriclayout.BranchRewritten, WayForward: stopWayForward}},
		Entries:  []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: stopWayForward}},
	}
	tests := []struct {
		name         string
		state        shedengine.State
		producer     string
		pauseAfter   string
		lockErr      error
		report       fabriclayout.OriginReport
		reconcileErr error
		wantOutcome  string
		wantErrors   []string
		// wantExit is the exit code of a refused pass; 0 reads as 1, and a refusal of a run another machine owns reads 77.
		wantExit      int
		wantReconcile int
		// owner builds the fake owner seams; nil leaves the receiver with no owner check.
		owner func() *fakeOwners
		// wantSets lists the owner writes, as the fake records them.
		wantSets []string
		// wantPulls counts the board pulls the start check made.
		wantPulls int
		// yieldReason, when set, makes the step yield with the Run-Shed row's stuck-reason file holding it;
		// the run then stays running.
		yieldReason string
		// catchUp, when set, is the receiver's catch-up seam, and wantCatchUps counts its calls.
		catchUp      func() (dobbyengine.CatchUpReport, error)
		wantCatchUps int
		// pairPresent creates the task worktree before the call.
		pairPresent bool
		// wantAbsent, when set, is a text the refusal never carries.
		wantAbsent string
	}{
		{
			name: "teardown_with_the_pair_gone_owned_here_resumes_with_no_reconcile", state: shedengine.StateRunning,
			producer: battenrecipe.NameWorktreeTeardown, wantOutcome: "done",
			owner: owning(fakeOwners{machine: "here", owners: ownedBy("here", "here", true)}),
		},
		{
			name: "teardown_with_the_pair_gone_and_unowned_resumes_with_no_reconcile", state: shedengine.StateRunning,
			producer: battenrecipe.NameWorktreeTeardown, wantOutcome: "done",
			owner: owning(fakeOwners{machine: "here", owners: ownedBy("here", "", true)}),
		},
		{
			name: "teardown_with_the_pair_gone_owned_elsewhere_refuses_naming_the_adopt", state: shedengine.StateRunning,
			producer: battenrecipe.NameWorktreeTeardown, wantExit: dobbyengine.PassExitOwnedElsewhere,
			owner:      owning(fakeOwners{machine: "here", owners: ownedBy("here", "there", true)}),
			wantErrors: []string{"there", "`lym adopt some-beam`"},
			wantAbsent: "once origin answers",
		},
		{
			name: "teardown_with_the_pair_present_runs_the_reconcile", state: shedengine.StateRunning,
			producer: battenrecipe.NameWorktreeTeardown, wantOutcome: "done", wantReconcile: 1, pairPresent: true,
			owner: owning(fakeOwners{machine: "here", owners: ownedBy("here", "here", true)}),
		},
		{name: "running", state: shedengine.StateRunning, wantOutcome: "done", wantReconcile: 1},
		{name: "yield", state: shedengine.StateRunning, producer: battenrecipe.NameRunShed, wantOutcome: "yielded", wantReconcile: 1, yieldReason: "holding for the child's spawn"},
		{name: "blocked", state: shedengine.StateBlocked, wantOutcome: "done", wantReconcile: 1},
		{name: "failed", state: shedengine.StateFailed, wantOutcome: "done", wantReconcile: 1},
		{name: "paused", state: shedengine.StatePaused, wantOutcome: "done", wantReconcile: 1},
		{
			name: "cancelled", state: shedengine.StateCancelled,
			wantErrors: []string{"some-slug was cancelled", `lym batten cancel some-slug --remove`, "which removes its record and any pair"},
		},
		{name: "absent_status_file", wantOutcome: "done"},
		{name: "pause_after_the_first_row", state: shedengine.StateRunning, pauseAfter: battenrecipe.NameWorktreeCreate, wantOutcome: "paused", wantReconcile: 1},
		{name: "failed_again", state: shedengine.StateFailed, producer: battenrecipe.NameLand, lockErr: errors.New("prime lock unavailable"), wantErrors: []string{"prime lock unavailable"}, wantReconcile: 1},
		{
			name: "reconcile_active", state: shedengine.StateRunning, wantOutcome: "done", wantReconcile: 1,
			report: fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryActive}}},
		},
		{
			name: "reconcile_ended", state: shedengine.StateRunning, wantReconcile: 1,
			report:     fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryEnded, How: "done"}}},
			wantErrors: []string{"landed", "lym cleanup --apply", "from the prime"},
		},
		{
			name: "reconcile_stopped", state: shedengine.StateRunning, wantReconcile: 1,
			report:     stoppedReport,
			wantErrors: []string{"branch some-slug", "rewritten", stopWayForward + "; then re-run lym batten run " + slug},
		},
		{
			name: "reconcile_unreachable", state: shedengine.StateRunning, wantOutcome: "done", wantReconcile: 1,
			report: fabriclayout.OriginReport{Unreachable: true},
		},
		{
			name: "catch_up_that_handed_the_run_over_exits_owned_elsewhere", state: shedengine.StateRunning,
			catchUp: func() (dobbyengine.CatchUpReport, error) {
				return dobbyengine.CatchUpReport{HandedOver: []string{slug}}, nil
			},
			wantCatchUps: 1, wantExit: dobbyengine.PassExitOwnedElsewhere,
			wantErrors: []string{"handed", "`lym adopt " + slug + "`"},
		},
		{
			name: "clean_catch_up_goes_on_to_the_reconcile", state: shedengine.StateRunning, wantOutcome: "done", wantReconcile: 1,
			catchUp: func() (dobbyengine.CatchUpReport, error) {
				return dobbyengine.CatchUpReport{OwnedHere: []string{slug}}, nil
			},
			wantCatchUps: 1,
		},
		{
			name: "reconcile_error", state: shedengine.StateRunning, wantReconcile: 1,
			reconcileErr: errors.New("origin refused the credentials"),
			wantErrors:   []string{"origin refused the credentials", "fix the cause it names, then re-run lym batten run " + slug},
		},
		{
			name: "owner_elsewhere_verdict_refuses_naming_the_adopt", state: shedengine.StateRunning, producer: land, wantReconcile: 1,
			owner:      owning(fakeOwners{machine: "here", owners: ownedBy("here", "", false)}),
			report:     elsewhereReport,
			wantExit:   dobbyengine.PassExitOwnedElsewhere,
			wantErrors: []string{"there", "`lym adopt some-beam`"},
		},
		{
			name: "run_held_entry_with_no_owner_resumes_writing_no_owner", state: shedengine.StateRunning, producer: land, wantOutcome: "done", wantReconcile: 1,
			owner:  owning(fakeOwners{machine: "here", owners: ownedBy("here", "", true)}),
			report: activeReport,
		},
		{
			name: "unreachable_origin_with_the_local_board_owned_elsewhere_refuses", state: shedengine.StateRunning, producer: land, wantReconcile: 1,
			owner:      owning(fakeOwners{machine: "here", owners: ownedBy("here", "there", true)}),
			report:     unreachableReport,
			wantExit:   dobbyengine.PassExitOwnedElsewhere,
			wantErrors: []string{"the local board shows", "there", "once origin answers", "lym batten run " + slug, "`lym adopt some-beam`"},
		},
		{
			name: "unreachable_origin_with_an_unowned_run_held_entry_resumes_without_a_write", state: shedengine.StateRunning, producer: land, wantOutcome: "done", wantReconcile: 1,
			owner:  owning(fakeOwners{machine: "here", owners: ownedBy("here", "", true)}),
			report: unreachableReport,
		},
		{
			name: "hub_with_no_prime_owner_records_this_machine_as_the_prime_owner", state: shedengine.StateRunning, producer: land, wantOutcome: "done", wantReconcile: 1,
			owner:    owning(fakeOwners{machine: "here", owners: ownedBy("", "", false)}),
			report:   activeReport,
			wantSets: []string{"prime"},
		},
		{
			name: "unreachable_origin_with_no_prime_owner_resumes_without_a_write", state: shedengine.StateRunning, producer: land, wantOutcome: "done", wantReconcile: 1,
			owner:  owning(fakeOwners{machine: "here", owners: ownedBy("", "", false)}),
			report: unreachableReport,
		},
		{
			name: "failed_prime_claim_warns_and_still_reaches_the_owner_verdict", state: shedengine.StateRunning, producer: land, wantReconcile: 1,
			owner:      owning(fakeOwners{machine: "here", owners: ownedBy("", "", false), primeSetErr: errors.New("push refused")}),
			report:     elsewhereReport,
			wantSets:   []string{"prime"},
			wantExit:   dobbyengine.PassExitOwnedElsewhere,
			wantErrors: []string{"there", "`lym adopt some-beam`"},
		},
		{
			name: "worktree_create_without_a_pair_runs_the_start_check_and_no_reconcile", state: shedengine.StateRunning, wantOutcome: "done",
			owner:     owning(fakeOwners{machine: "here", owners: ownedBy("here", "here", false)}),
			wantPulls: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newFakeReceiver(t, nil)
			if tt.pairPresent {
				// A directory whose .git holds HEAD, objects and refs is a worktree root to lymcwd.ResolveWorktree.
				gitDir := filepath.Join(fabricengine.WorktreePath(c.location, c.slug), ".git")
				for _, sub := range []string{"objects", "refs"} {
					if err := os.MkdirAll(filepath.Join(gitDir, sub), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tt.owner != nil {
				fake := tt.owner()
				c.owner = fake.seams()
				defer func() {
					if got, want := strings.Join(fake.sets, ","), strings.Join(tt.wantSets, ","); got != want {
						t.Errorf("run(%s) owner writes = %q; want %q", tt.name, got, want)
					}
					if fake.pulls != tt.wantPulls {
						t.Errorf("run(%s) board pulls = %d; want %d", tt.name, fake.pulls, tt.wantPulls)
					}
				}()
			}
			reconciled := 0
			c.reconcile = func(got string) (fabriclayout.OriginReport, error) {
				reconciled++
				if got != slug {
					t.Errorf("reconcile(%q); want the run's slug %q", got, slug)
				}
				return tt.report, tt.reconcileErr
			}
			defer func() {
				if reconciled != tt.wantReconcile {
					t.Errorf("run(%s) ran the reconcile %d times; want %d", tt.name, reconciled, tt.wantReconcile)
				}
			}()
			catchUps := 0
			if tt.catchUp != nil {
				c.catchUp = func() (dobbyengine.CatchUpReport, error) {
					catchUps++
					return tt.catchUp()
				}
			}
			defer func() {
				if catchUps != tt.wantCatchUps {
					t.Errorf("run(%s) ran the catch-up %d times; want %d", tt.name, catchUps, tt.wantCatchUps)
				}
			}()
			if tt.lockErr != nil {
				c.env.PrimeLock.Acquire = func() (func() error, bool, error) { return nil, false, tt.lockErr }
			}
			if tt.yieldReason != "" {
				c.untilStop = func(context.Context, string) ([]byte, error) {
					return stopEnvelope(t, map[string]any{"ok": true, "outcome": string(shedengine.Yield)}, string(shedengine.StateRunning), battenrecipe.NameRunShed, 0), nil
				}
				reasonFile := battenshed.StuckReasonFile(c.env.ScratchDir, battenrecipe.NameRunShed)
				if err := os.MkdirAll(filepath.Dir(reasonFile), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(reasonFile, []byte(tt.yieldReason+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tt.state != "" {
				producer := tt.producer
				if producer == "" {
					producer = battenrecipe.NameWorktreeCreate
				}
				writeStatus(t, c, shedengine.Status{
					CurrentProducer: producer,
					State:           tt.state,
					PauseAfter:      tt.pauseAfter,
				})
			}

			var out bytes.Buffer
			exitCode := clihelp.Execute(runCommand(c), &out, []string{c.slug})

			if len(tt.wantErrors) > 0 {
				wantExit := tt.wantExit
				if wantExit == 0 {
					wantExit = 1
				}
				if exitCode != wantExit {
					t.Fatalf("run(%s) exit code = %d; want %d; output: %s", tt.name, exitCode, wantExit, out.String())
				}
				if !strings.Contains(out.String(), `"ok":false`) {
					t.Errorf("run(%s) output = %q; want an error envelope", tt.name, out.String())
				}
				for _, want := range tt.wantErrors {
					if !strings.Contains(out.String(), want) {
						t.Errorf("run(%s) output = %q; want it to carry %q", tt.name, out.String(), want)
					}
				}
				if tt.wantAbsent != "" && strings.Contains(out.String(), tt.wantAbsent) {
					t.Errorf("run(%s) output = %q; want it to never carry %q", tt.name, out.String(), tt.wantAbsent)
				}
				return
			}
			if exitCode != 0 {
				t.Fatalf("run(%s) exit code = %d; want 0; output: %s", tt.name, exitCode, out.String())
			}
			if !strings.Contains(out.String(), `"ok":true`) {
				t.Errorf("run(%s) output missing ok:true envelope; got: %q", tt.name, out.String())
			}

			// The envelope's history_length key matches the run's own persisted history length.
			var envelope map[string]any
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("decode envelope: %v; output: %s", err, out.String())
			}
			if envelope["outcome"] != tt.wantOutcome {
				t.Errorf("run(%s) envelope[\"outcome\"] = %v; want %q", tt.name, envelope["outcome"], tt.wantOutcome)
			}
			if tt.yieldReason != "" {
				if envelope["reason"] != tt.yieldReason || envelope["halted_producer"] != battenrecipe.NameRunShed || envelope["history_length"] != float64(0) {
					t.Errorf("run(%s) envelope = %v; want the reason %q, halted at Run-Shed with no history", tt.name, envelope, tt.yieldReason)
				}
				return
			}
			st, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
			if err != nil || !found {
				t.Fatalf("read persisted status: found=%v err=%v", found, err)
			}
			if len(st.History) == 0 {
				t.Fatal("persisted history is empty; want the run to have appended at least one entry")
			}
			gotLen, ok := envelope["history_length"].(float64)
			if !ok {
				t.Fatalf("envelope[\"history_length\"] = %v (%T); want a number", envelope["history_length"], envelope["history_length"])
			}
			if int(gotLen) != len(st.History) {
				t.Errorf("envelope[\"history_length\"] = %v; want %d (the run's own persisted history length)", gotLen, len(st.History))
			}
		})
	}
}

// TestRunCmd_HeldRunLockRefusesNamingTheLockPath takes a lock in the test itself before invoking the verb.
// It asserts the verb refuses on the envelope without waiting.
// A held run lock refuses with exit 1 naming the run lock path.
// It does so whether the step meets it or the driver's recheck finds it.
// A held driver lock refuses with the batten driver refusal and the live-driver exit code.
func TestRunCmd_HeldRunLockRefusesNamingTheLockPath(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		// heldLock returns the lock path the test holds.
		heldLock func(c *battenCLI) string
		// stepReportsBlocked replaces the in-process step with one that ends blocked,
		// so the driver's recheck is what finds the held run lock.
		stepReportsBlocked bool
		want               func(c *battenCLI) string
		wantExit           int
	}{
		{
			name:     "the step finds the run lock held",
			heldLock: func(c *battenCLI) string { return c.shedPaths.LockPath },
			want:     func(c *battenCLI) string { return c.shedPaths.LockPath },
			wantExit: 1,
		},
		{
			name:               "the recheck finds the run running elsewhere",
			heldLock:           func(c *battenCLI) string { return c.shedPaths.LockPath },
			stepReportsBlocked: true,
			want:               func(c *battenCLI) string { return c.shedPaths.LockPath },
			wantExit:           1,
		},
		{
			name:     "a batten driver holds the driver lock",
			heldLock: func(c *battenCLI) string { return battenDriveLock(c.location, c.slug).Path },
			want:     func(*battenCLI) string { return battenDriveRefusal },
			wantExit: dobbyengine.PassExitDriverLive,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newFakeReceiver(t, nil)
			writeStatus(t, c, shedengine.Status{
				CurrentProducer: battenrecipe.NameWorktreeCreate,
				State:           shedengine.StateBlocked,
			})
			if tt.stepReportsBlocked {
				c.untilStop = func(context.Context, string) ([]byte, error) {
					return stopEnvelope(t, map[string]any{"ok": true}, string(shedengine.StateBlocked), battenrecipe.NameWorktreeCreate, 0), nil
				}
			}

			lockPath := tt.heldLock(c)
			if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
				t.Fatalf("create the lock directory: %v", err)
			}
			held, err := lock.AcquireWriteLock(lockPath)
			if err != nil {
				t.Fatalf("acquire the lock in test: %v", err)
			}
			t.Cleanup(func() { _ = held.Release() })

			var out bytes.Buffer
			exitCode := clihelp.Execute(runCommand(c), &out, []string{c.slug})

			if exitCode != tt.wantExit {
				t.Fatalf("run() exit code = %d; want %d; output: %s", exitCode, tt.wantExit, out.String())
			}
			if want := tt.want(c); !strings.Contains(out.String(), want) {
				t.Errorf("run() output = %q; want it to carry %q", out.String(), want)
			}
		})
	}
}

// TestRunCmd_AbandonedSessionKey asserts the abandonedSession key reaches the envelope on a Done teardown:
// present when the recorded value is non-empty, absent when it is empty.
func TestRunCmd_AbandonedSessionKey(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name             string
		abandonedSession string
		wantKey          bool
	}{
		{"NonEmptyRecordsKey", "some-abandoned-session", true},
		{"EmptyOmitsKey", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shutdown := func(ctx context.Context) (string, error) { return tt.abandonedSession, nil }
			c := newFakeReceiver(t, shutdown)
			writeStatus(t, c, shedengine.Status{
				CurrentProducer: battenrecipe.NameWorktreeTeardown,
				State:           shedengine.StateBlocked,
			})

			var out bytes.Buffer
			exitCode := clihelp.Execute(runCommand(c), &out, []string{c.slug})
			if exitCode != 0 {
				t.Fatalf("run() exit code = %d; want 0; output: %s", exitCode, out.String())
			}

			var envelope map[string]any
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("decode envelope: %v; output: %s", err, out.String())
			}
			_, hasKey := envelope["abandonedSession"]
			if hasKey != tt.wantKey {
				t.Errorf("envelope has abandonedSession key = %v; want %v; envelope: %v", hasKey, tt.wantKey, envelope)
			}
		})
	}
}

// TestRecentHistory asserts the status envelope keeps only the newest history and reports whether it truncated.
func TestRecentHistory(t *testing.T) {
	tiergate.Require(t, 0)
	entry := func(n int) shedengine.HistoryEntry {
		return shedengine.HistoryEntry{Producer: "Run-Shed", Outcome: shedengine.Stuck, Output: fmt.Sprint(n)}
	}
	build := func(count int) []shedengine.HistoryEntry {
		out := make([]shedengine.HistoryEntry, 0, count)
		for i := 0; i < count; i++ {
			out = append(out, entry(i))
		}
		return out
	}

	tests := []struct {
		name          string
		history       []shedengine.HistoryEntry
		wantLen       int
		wantTruncated bool
		wantLastOut   string
	}{
		{name: "nil_history_is_returned_untouched", history: nil, wantLen: 0},
		{name: "a_short_history_is_returned_whole", history: build(3), wantLen: 3, wantLastOut: "2"},
		{name: "exactly_at_the_cap_is_not_truncated", history: build(maxStatusHistoryEntries), wantLen: maxStatusHistoryEntries, wantLastOut: fmt.Sprint(maxStatusHistoryEntries - 1)},
		{
			name:          "a_full_watch_window_keeps_only_the_most_recent",
			history:       build(1440),
			wantLen:       maxStatusHistoryEntries,
			wantTruncated: true,
			wantLastOut:   "1439",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, truncated := recentHistory(tt.history)
			if len(got) != tt.wantLen {
				t.Errorf("recentHistory(%d entries) returned %d; want %d", len(tt.history), len(got), tt.wantLen)
			}
			if truncated != tt.wantTruncated {
				t.Errorf("recentHistory(%d entries) truncated = %v; want %v", len(tt.history), truncated, tt.wantTruncated)
			}
			if tt.wantLastOut != "" && got[len(got)-1].Output != tt.wantLastOut {
				t.Errorf("recentHistory(...) last entry output = %q; want the most recent entry %q", got[len(got)-1].Output, tt.wantLastOut)
			}
		})
	}
}

// TestReadStuckReason asserts the status verb recovers the producer-supplied reason battenshed wrote.
// It reports nothing rather than guessing when no reason was written.
func TestReadStuckReason(t *testing.T) {
	tiergate.Require(t, 0)
	scratchDir := t.TempDir()
	const producer = "Worktree-Create"
	const reason = `branch "crashcreate" already exists; switch a pair onto it with "lym fabric checkout crashcreate"`

	if _, found := readStuckReason(scratchDir, producer); found {
		t.Fatalf("precondition: readStuckReason found a reason before any was written")
	}

	if err := os.WriteFile(battenshed.StuckReasonFile(scratchDir, producer), []byte(reason+"\n"), 0o644); err != nil {
		t.Fatalf("write stuck reason: %v", err)
	}

	got, found := readStuckReason(scratchDir, producer)
	if !found {
		t.Fatalf("readStuckReason(%q, %q) found = false; want the reason battenshed just wrote", scratchDir, producer)
	}
	if got != reason {
		t.Errorf("readStuckReason(...) = %q; want %q", got, reason)
	}

	if _, found := readStuckReason(scratchDir, "Some-Other-Row"); found {
		t.Error("readStuckReason reported a reason for a producer that wrote none")
	}
	if _, found := readStuckReason("", producer); found {
		t.Error("readStuckReason reported a reason for an empty scratch directory")
	}
}

// TestHaltedOverDoneChild asserts the halted flag appears only over a found, done child.
// It appears for a failed, blocked or paused batten, and names the run that closes the pair.
func TestHaltedOverDoneChild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		batten     shedengine.State
		child      shedengine.State
		childFound bool
		wantFlag   bool
	}{
		{name: "failed batten over a done child", batten: shedengine.StateFailed, child: shedengine.StateDone, childFound: true, wantFlag: true},
		{name: "blocked batten over a done child", batten: shedengine.StateBlocked, child: shedengine.StateDone, childFound: true, wantFlag: true},
		{name: "paused batten over a done child", batten: shedengine.StatePaused, child: shedengine.StateDone, childFound: true, wantFlag: true},
		{name: "running batten over a done child", batten: shedengine.StateRunning, child: shedengine.StateDone, childFound: true},
		{name: "done batten over a done child", batten: shedengine.StateDone, child: shedengine.StateDone, childFound: true},
		{name: "failed batten over a blocked child", batten: shedengine.StateFailed, child: shedengine.StateBlocked, childFound: true},
		{name: "failed batten over an unread child", batten: shedengine.StateFailed, child: shedengine.StateDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, flagged := haltedOverDoneChild("some-slug", shedengine.Status{State: tt.batten}, shedengine.Status{State: tt.child}, tt.childFound)

			if flagged != tt.wantFlag {
				t.Fatalf("haltedOverDoneChild(...) flagged = %v; want %v", flagged, tt.wantFlag)
			}
			if !tt.wantFlag {
				return
			}
			for _, want := range []string{"batten is " + string(tt.batten), `"lym batten run some-slug"`, "lands the run through Land"} {
				if !strings.Contains(got, want) {
					t.Errorf("flag %q lacks %q", got, want)
				}
			}
		})
	}
}
