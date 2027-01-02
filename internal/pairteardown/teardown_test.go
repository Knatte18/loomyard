// teardown_test.go drives the teardown sequence through fakes, so it spawns nothing.
// It holds the stops no real hub provokes cheaply: a live process, a hung lock and a spent wait.

package pairteardown

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeSubstrates records the order of substrate calls and answers from scripted values.
type fakeSubstrates struct {
	calls  []string
	quiets []quietState

	// Each error fails the substrate it is named for.
	endErr, seizeErr, awaitErr, awaitOrPassErr, endOwnedErr, killCaptureErr, pausedErr, clearErr, snapshotErr, removeErr error

	// childLanded is what the landed read answers.
	childLanded bool
	// battenSeeded and battenState are what batten's run reads answer.
	battenSeeded bool
	battenState  string
	// claim is the board entry's status, and nil reads as no entry.
	claim *string

	// spared is the roles the last suspending end was told to spare.
	spared []string
	// parent is the slug's parent, empty for the prime;
	// cancelling is whether a cancel is under way.
	parent     string
	cancelling bool
	// owned lists the live owned processes, and ownedUnder answers those of the owners it names ahead of it.
	owned      []runproc.Record
	ownedUnder map[string][]runproc.Record

	driverLockHeld bool
	battenAlive    bool
	parked         bool
	paused         bool
	atQuestion     bool
	writeLockBusy  bool
	// awaitSeen is what the pre-end run-lock wait was last called with.
	awaitSeen awaitCall
}

// awaitCall is one call of the pre-end run-lock wait.
type awaitCall struct {
	paused, quietAtQuestion bool
}

// teardown returns a Teardown over fake substrates that answer from f and record calls in it.
// f must script quiets for a run that waits for quiet.
func (f *fakeSubstrates) teardown() *Teardown {
	call := func(name string) { f.calls = append(f.calls, name) }
	return &Teardown{
		prime:      &lymcwd.Location{HubPath: "/hub", AnchorRel: "."},
		interval:   time.Second,
		goos:       "linux",
		parentOf:   func(string) (string, error) { return f.parent, nil },
		cancelling: func(string) bool { return f.cancelling },
		gone:       func(string) (bool, error) { return false, nil },
		driverPID:  func(string) (int, bool) { return 0, false },
		endOwned: func(string) ([]runproc.Ended, error) {
			call("endOwned")
			return nil, f.endOwnedErr
		},
		suspendOwned: func(_ string, spare ...string) ([]runproc.Ended, error) {
			call("suspendOwned")
			f.spared = spare
			return nil, f.endOwnedErr
		},
		driverLockHeld: func(string) (bool, error) {
			call("driverLock")
			return f.driverLockHeld, nil
		},
		holdWriteLocks: func(slug string) (func() error, error) {
			call("holdWriteLocks")
			if f.writeLockBusy {
				return nil, writeLockBusyError(slug, "/hub/records/lock")
			}
			return func() error { call("release"); return nil }, nil
		},
		stopStrands: func(string) ([]string, error) { call("stopStrands"); return nil, nil },
		battenAlive: func(string) (bool, error) { return f.battenAlive, nil },
		parked:      func(string) (bool, error) { return f.parked, nil },
		paused:      func(string) (bool, bool, error) { return f.paused, false, f.pausedErr },
		atQuestion:  func(string) bool { return f.atQuestion },
		awaitOrPass: func(_ context.Context, _ string, paused, _, quietAtQuestion bool, _ string) error {
			call("awaitOrPass")
			f.awaitSeen = awaitCall{paused: paused, quietAtQuestion: quietAtQuestion}
			return f.awaitOrPassErr
		},
		ownedProcesses: func(owner string) ([]runproc.Record, error) {
			if records, ok := f.ownedUnder[owner]; ok {
				return records, nil
			}
			return f.owned, nil
		},
		quiet: func(string) (quietState, error) {
			call("quiet")
			st := f.quiets[0]
			if len(f.quiets) > 1 {
				f.quiets = f.quiets[1:]
			}
			return st, nil
		},
		refusal:          func(string, bool, bool) error { call("refusal"); return nil },
		submoduleRefusal: func(string) error { return nil },
		endSession: func(string, bool) (bool, string, error) {
			call("end")
			return f.endErr == nil, "", f.endErr
		},
		archive:      func(string) { call("archive") },
		clearSandbox: func(string) (bool, error) { call("clearSandbox"); return f.clearErr == nil, f.clearErr },
		closePR:      func(string) { call("closePR") },
		remove: func(Request) (fabriclayout.RemoveResult, error) {
			call("remove")
			return fabriclayout.RemoveResult{}, f.removeErr
		},
		dropRunMail: func(string) {},
		removeStray: func(string) (bool, error) { call("removeStray"); return true, nil },
		snapshot: func(*fabricengine.Mutations, string) (string, []string, error) {
			call("snapshot")
			if f.snapshotErr != nil {
				return "", nil, f.snapshotErr
			}
			return "set-aside/slug/abc", []string{"task/a.txt"}, nil
		},
		landed:    func(string) (bool, error) { call("landed"); return f.childLanded, nil },
		battenRun: func(string) (bool, string, error) { return f.battenSeeded, f.battenState, nil },
		readClaim: func(string) (*string, bool, error) { call("readClaim"); return f.claim, f.claim != nil, nil },
		writeClaim: func(_ string, status *string) error {
			call("write=" + *status)
			return nil
		},
		sleep:       func(context.Context, time.Duration) error { return nil },
		killCapture: func(string) (bool, error) { return false, f.killCaptureErr },
		killLoop:    func(string) (bool, error) { call("kill"); return true, nil },
		seizeLoop: func(_ context.Context, _ string, kill func() (bool, error)) (func(bool) error, error) {
			if _, err := kill(); err != nil {
				return nil, err
			}
			call("seize")
			if f.seizeErr != nil {
				return nil, f.seizeErr
			}
			return func(sessionEnded bool) error {
				call(fmt.Sprintf("release(ended=%t)", sessionEnded))
				return nil
			}, nil
		},
		awaitRunLock: func(context.Context, string) error { call("await"); return f.awaitErr },
	}
}

var busy = quietState{goDriver: true}

// errScripted is the error a row scripts into a substrate whose failure must come back.
var errScripted = errors.New("scripted failure")

func TestRemovePair_ClearStray(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		clearStray bool
		removeErr  error
	}{
		{"ADirectoryIsLeftAloneWithoutTheFlag", false, fabricengine.ErrStrayPathKept},
		{"ARefusedRemovalLeavesThePathAndTheClaimAlone", true, errScripted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := &fakeSubstrates{removeErr: tt.removeErr}

			_, err := f.teardown().RemovePair(Request{Slug: "slug", Landed: true, ClearStray: tt.clearStray})

			if !errors.Is(err, tt.removeErr) {
				t.Errorf("RemovePair error = %v; want it to wrap %v", err, tt.removeErr)
			}
			if got, want := strings.Join(f.calls, ","), "closePR,archive,clearSandbox,remove"; got != want {
				t.Errorf("RemovePair calls = %q; want %q", got, want)
			}
		})
	}
}

func TestTeardown_CallSequence(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	done, runClaim := boardengine.StatusDone, boardengine.RunStatus("running", "Run-Shed")
	quiet := []quietState{{quiet: true}}
	const (
		reads   = "readClaim,landed,"
		ended   = "refusal,endOwned,driverLock,kill,seize,await,end,release(ended=true)"
		removed = ",closePR,landed,archive,clearSandbox,remove,readClaim"
	)
	tests := []struct {
		name  string
		fakes fakeSubstrates
		// request is run with the slug filled in.
		request Request
		wantErr error
		// The calls of a stopped row end at the step that stopped it, so nothing after it ran.
		wantCalls string
		// wantAwait, when set, is what the pre-end run-lock wait must have been called with.
		wantAwait *awaitCall
	}{
		{
			name:      "ADriverBusyPastTheWaitIsRefused",
			fakes:     fakeSubstrates{quiets: []quietState{busy}},
			request:   Request{QuietWait: 3 * time.Second, RefuseWhenBusy: true},
			wantErr:   ErrDriverBusy,
			wantCalls: reads + "quiet,quiet,quiet,quiet",
		},
		{
			name:      "ADoneFinalizeWithALiveBattenIsStillWaitedFor",
			fakes:     fakeSubstrates{quiets: []quietState{busy}, childLanded: true, battenAlive: true},
			request:   Request{RefuseWhenBusy: true},
			wantErr:   ErrDriverBusy,
			wantCalls: reads + "quiet",
		},
		{
			name:      "AnAgentAtAQuestionIsWaitedForWhenTheRequestDoesNotReadItQuiet",
			fakes:     fakeSubstrates{quiets: []quietState{busy}, atQuestion: true},
			request:   Request{RefuseWhenBusy: true},
			wantErr:   ErrDriverBusy,
			wantCalls: reads + "quiet",
		},
		{
			name:      "AnAgentAtAQuestionSkipsTheWaitWhenTheRequestReadsItQuiet",
			fakes:     fakeSubstrates{atQuestion: true},
			request:   Request{QuietAtQuestion: true},
			wantCalls: reads + "awaitOrPass," + ended + removed,
			wantAwait: &awaitCall{quietAtQuestion: true},
		},
		{
			name:      "AnEndedVerdictSkipsTheWait",
			request:   Request{Verdict: fabriclayout.EntryEnded},
			wantCalls: "awaitOrPass," + ended + removed,
			wantAwait: &awaitCall{},
		},
		{
			name:      "AnOwnedElsewhereVerdictSkipsTheWaitAndLeavesThePullRequestOpen",
			request:   Request{Local: true, Verdict: fabriclayout.EntryOwnedElsewhere},
			wantCalls: "awaitOrPass," + ended + ",archive,clearSandbox,remove",
			wantAwait: &awaitCall{},
		},
		{
			name:      "APauseSkipsTheWait",
			fakes:     fakeSubstrates{paused: true},
			wantCalls: "awaitOrPass," + ended + removed,
			wantAwait: &awaitCall{paused: true},
		},
		{
			name:      "ADoneEntrySkipsTheWait",
			fakes:     fakeSubstrates{claim: &done},
			wantCalls: "readClaim,awaitOrPass," + ended + removed,
		},
		{
			name:      "ADoneFinalizeWithNoLiveBattenSkipsTheWait",
			fakes:     fakeSubstrates{childLanded: true},
			wantCalls: reads + "awaitOrPass," + ended + removed,
		},
		{
			name:    "AFailedSkipReadingEndsNothing",
			fakes:   fakeSubstrates{pausedErr: errScripted},
			wantErr: errScripted,
		},
		{
			name:      "ARunLockHeldInTheSkippedOrderEndsNothing",
			fakes:     fakeSubstrates{awaitOrPassErr: ErrDriverBusy},
			request:   Request{Verdict: fabriclayout.EntryEnded},
			wantErr:   ErrDriverBusy,
			wantCalls: "awaitOrPass",
		},
		{
			name:      "ASurvivingProcessIsRefused",
			fakes:     fakeSubstrates{quiets: quiet, endOwnedErr: &runproc.SurvivorsError{Survivors: []runproc.Ended{{PID: 4242, Role: runproc.RoleLoop}}}},
			request:   Request{RefuseWhenBusy: true},
			wantErr:   ErrDriverBusy,
			wantCalls: reads + "quiet,refusal,endOwned",
		},
		{
			name:      "AnUnreadableProcessRecordStopsEveryCaller",
			fakes:     fakeSubstrates{quiets: quiet, endOwnedErr: errScripted},
			wantErr:   errScripted,
			wantCalls: reads + "quiet,refusal,endOwned",
		},
		{
			name:      "ADriverLockStillHeldIsRefused",
			fakes:     fakeSubstrates{quiets: quiet, driverLockHeld: true},
			request:   Request{RefuseWhenBusy: true},
			wantErr:   ErrDriverBusy,
			wantCalls: reads + "quiet,refusal,endOwned,driverLock",
		},
		{
			name:      "AFailedCaptureEndNeverEndsTheSession",
			fakes:     fakeSubstrates{quiets: quiet, killCaptureErr: errScripted},
			wantErr:   errScripted,
			wantCalls: reads + "quiet,refusal,endOwned,driverLock",
		},
		{
			name:      "ALoopLockStillHeldNeverEndsTheSession",
			fakes:     fakeSubstrates{quiets: quiet, seizeErr: errScripted},
			wantErr:   errScripted,
			wantCalls: reads + "quiet,refusal,endOwned,driverLock,kill,seize",
		},
		{
			name:      "ARunLockStillHeldNeverEndsTheSessionAndPutsTheLoopRecordBack",
			fakes:     fakeSubstrates{quiets: quiet, awaitErr: errScripted},
			wantErr:   errScripted,
			wantCalls: reads + "quiet,refusal,endOwned,driverLock,kill,seize,await,release(ended=false)",
		},
		{
			name:      "AFailedSessionEndNeverRemovesThePair",
			fakes:     fakeSubstrates{quiets: quiet, endErr: errScripted},
			wantErr:   errScripted,
			wantCalls: reads + "quiet,refusal,endOwned,driverLock,kill,seize,await,end,release(ended=false)",
		},
		{
			name:      "AFailedSandboxClearKeepsTheWorktree",
			fakes:     fakeSubstrates{quiets: quiet, clearErr: errScripted},
			wantErr:   errScripted,
			wantCalls: reads + "quiet," + ended + ",closePR,landed,archive,clearSandbox",
		},
		{
			name:      "ARefusedSnapshotRemovesNothing",
			fakes:     fakeSubstrates{quiets: quiet, snapshotErr: fabricengine.ErrPairBusy},
			request:   Request{Snapshot: true},
			wantErr:   fabricengine.ErrPairBusy,
			wantCalls: reads + "quiet," + ended + ",snapshot",
		},
		{
			name:      "AFailedStepAfterTheSnapshotRemovesNothing",
			fakes:     fakeSubstrates{quiets: quiet},
			request:   Request{Snapshot: true, AfterSnapshot: func() error { return errScripted }},
			wantErr:   errScripted,
			wantCalls: reads + "quiet," + ended + ",snapshot",
		},
		{
			name:      "ALocalRemovalNeverTouchesTheClaim",
			fakes:     fakeSubstrates{quiets: quiet, claim: &runClaim},
			request:   Request{Local: true},
			wantCalls: reads + "quiet," + ended + ",closePR,archive,clearSandbox,remove",
		},
		{
			name:      "ALeftClaimIsNeverTouched",
			fakes:     fakeSubstrates{quiets: quiet, claim: &runClaim},
			request:   Request{LeaveClaim: true},
			wantCalls: reads + "quiet," + ended + ",closePR,archive,clearSandbox,remove",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.fakes
			tt.request.Slug = "slug"

			_, err := f.teardown().Run(context.Background(), tt.request)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Run error = %v; want %v", err, tt.wantErr)
			}
			if got := strings.Join(f.calls, ","); got != tt.wantCalls {
				t.Errorf("calls = %s; want %s", got, tt.wantCalls)
			}
			if tt.wantAwait != nil && f.awaitSeen != *tt.wantAwait {
				t.Errorf("run-lock wait called with %+v; want %+v", f.awaitSeen, *tt.wantAwait)
			}
		})
	}
}

func TestLoopTeardown_LockMarkAndRunLockWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	prior := shedverbs.LoopPIDRecord{
		LoopID: "loop-1",
		Loop:   proc.TreeRecord{PID: 100, StartTime: "1"},
		Child:  proc.TreeRecord{PID: 101, PGID: 101, StartTime: "2"},
	}
	mark := shedverbs.LoopPIDRecord{LoopID: shedverbs.TeardownLoopID}
	// setup returns the pid file and the loop lock of a new steps directory, the pid file holding record unless it is nil.
	setup := func(t *testing.T, record *shedverbs.LoopPIDRecord) (pidPath, lockPath string) {
		t.Helper()
		dir := t.TempDir()
		pidPath, lockPath = filepath.Join(dir, "loop.pid"), filepath.Join(dir, "loop.lock")
		if record != nil {
			if err := shedverbs.WriteLoopPIDRecord(pidPath, *record); err != nil {
				t.Fatalf("write the pid record: %v", err)
			}
		}
		return pidPath, lockPath
	}
	requireRecord := func(t *testing.T, pidPath string, want shedverbs.LoopPIDRecord, wantFound bool) {
		t.Helper()
		if got, found, err := shedverbs.ReadLoopPIDRecord(pidPath); err != nil || found != wantFound || got != want {
			t.Errorf("pid file = %+v, found %v, %v; want %+v, found %v", got, found, err, want, wantFound)
		}
	}
	requireLockFree := func(t *testing.T, lockPath string, want bool) {
		t.Helper()
		if held, err := lock.Held(lockPath); err != nil || held == want {
			t.Errorf("loop lock free = %v, %v; want %v", !held, err, want)
		}
	}
	noSleep := func(context.Context, time.Duration) error { return nil }
	noKill := func() (bool, error) { return false, nil }

	for _, tt := range []struct {
		name         string
		prior        *shedverbs.LoopPIDRecord
		sessionEnded bool
		want         shedverbs.LoopPIDRecord
		wantFound    bool
	}{
		{"TheMarkOutlivesTheSessionEnd", &prior, true, mark, true},
		{"AFailedSessionEndPutsThePriorRecordBack", &prior, false, prior, true},
		{"AFailedSessionEndWithNoPriorRecordRemovesTheMark", nil, false, shedverbs.LoopPIDRecord{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pidPath, lockPath := setup(t, tt.prior)
			release, err := holdLoopLock(context.Background(), noKill, pidPath, lockPath, 0, noSleep)
			if err != nil {
				t.Fatalf("holdLoopLock: %v", err)
			}
			requireLockFree(t, lockPath, false)
			requireRecord(t, pidPath, mark, true)

			if err := release(tt.sessionEnded); err != nil {
				t.Fatalf("release(%v): %v", tt.sessionEnded, err)
			}
			requireRecord(t, pidPath, tt.want, tt.wantFound)
			requireLockFree(t, lockPath, true)
		})
	}

	t.Run("ALoopRespawnedAfterTheFirstKillIsKilledAgain", func(t *testing.T) {
		pidPath, lockPath := setup(t, &prior)
		respawned := mustHoldLock(t, lockPath)
		kills := 0
		kill := func() (bool, error) {
			kills++
			if kills == 2 {
				return true, respawned.Release()
			}
			return true, nil
		}
		release, err := holdLoopLock(context.Background(), kill, pidPath, lockPath, 5, noSleep)
		if err != nil {
			t.Fatalf("holdLoopLock: %v", err)
		}
		if err := release(true); err != nil {
			t.Fatalf("release(true): %v", err)
		}
		if kills != 2 {
			t.Errorf("kills = %d; want 2", kills)
		}
	})

	t.Run("ALockHeldPastTheBoundFailsAndLeavesThePidFile", func(t *testing.T) {
		pidPath, lockPath := setup(t, &prior)
		holder := mustHoldLock(t, lockPath)
		t.Cleanup(func() { _ = holder.Release() })

		if _, err := holdLoopLock(context.Background(), noKill, pidPath, lockPath, 2, noSleep); err == nil {
			t.Error("holdLoopLock error = nil; want one for the held loop lock")
		}
		requireRecord(t, pidPath, prior, true)
		if err := awaitRunLockNamingHolder(context.Background(), lockPath, filepath.Dir(lockPath), "slug", 1, noSleep); !errors.Is(err, errRunLockHeld) {
			t.Errorf("awaitRunLockNamingHolder error = %v; want it to wrap %v", err, errRunLockHeld)
		}
	})

	t.Run("TheMarkKillsNothing", func(t *testing.T) {
		pidPath, lockPath := setup(t, &mark)
		if killed, err := killLoop(pidPath, lockPath, "job"); killed || err != nil {
			t.Errorf("killLoop over the mark = %v, %v; want false, nil", killed, err)
		}
	})
}

func TestRegisteredBattenAlive_ReadsADobbyDrivenRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dobby := []runproc.Record{{PID: 7, Role: runproc.RoleDobby}}
	tests := []struct {
		name  string
		fakes fakeSubstrates
		want  bool
	}{
		{"ARunningRunUnderItsParentsDobbyIsAlive", fakeSubstrates{battenState: "running", parent: "beam", ownedUnder: map[string][]runproc.Record{"beam": dobby}}, true},
		{"ARunningRunUnderTheHubsDobbyIsAlive", fakeSubstrates{battenState: "running", ownedUnder: map[string][]runproc.Record{runproc.HubOwner: dobby}}, true},
		{"ACancelUnderWayIsNotAlive", fakeSubstrates{battenState: "running", parent: "beam", cancelling: true, ownedUnder: map[string][]runproc.Record{"beam": dobby}}, false},
		{"ARegisteredBattenIsAlive", fakeSubstrates{ownedUnder: map[string][]runproc.Record{"slug": {{PID: 8, Role: runproc.RoleBatten}}}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.fakes
			if got, err := f.teardown().registeredBattenAlive("slug"); err != nil || got != tt.want {
				t.Errorf("registeredBattenAlive() = %t, %v; want %t", got, err, tt.want)
			}
		})
	}
}

func TestCancelUnderWay(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "slug"
	tests := []struct {
		name string
		// intent is the cancel intent of the run's record, and nil writes no record.
		intent *shedengine.CancelIntent
		want   bool
	}{
		{"NoRecordAndNoLockIsNotUnderWay", nil, false},
		{"UnfinishedIntentIsUnderWay", &shedengine.CancelIntent{StartedAt: "2026-11-15T09:00:00Z", Machine: "other-machine"}, true},
		{"FinishedIntentIsNotUnderWay", &shedengine.CancelIntent{
			StartedAt: "2026-11-15T09:00:00Z", Machine: "other-machine", Finish: &shedengine.CancelFinish{EndedAt: "2026-11-15T09:05:00Z"},
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := locationkit.Location(t.TempDir(), "prime", ".")
			if tt.intent != nil {
				status := shedengine.Status{State: shedengine.StateRunning, Cancel: tt.intent}
				if err := state.WriteJSON(shedrun.StatusFile(prime, slug), shedrun.StatusLock(prime, slug), status); err != nil {
					t.Fatalf("write the record: %v", err)
				}
			}
			if got := cancelUnderWay(prime, slug); got != tt.want {
				t.Errorf("cancelUnderWay() = %t; want %t", got, tt.want)
			}
		})
	}
}
