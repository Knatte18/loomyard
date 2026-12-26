// cancel_test.go covers the stops of the cancel phase over the fake substrates, and the records write lock hold.

package pairteardown

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestEndForCancel drives the cancel phase through the fake substrates.
// The calls of a stopped row end at the step that stopped it, so nothing after it ran.
func TestEndForCancel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		ended   = "holdWriteLocks,endOwned,release,driverLock,afterEnd"
		stopped = ended + ",stopStrands,closePR,kill,seize,await"
	)
	tests := []struct {
		name  string
		fakes fakeSubstrates
		keep  bool
		// hookBusy is the lock the request's AfterEnd hook reports busy at every call, and hookErr its error.
		hookBusy  string
		hookErr   error
		wantErr   error
		wantCalls string
	}{
		{name: "AKeptPairWithdrawsTheTeardownMark", keep: true, wantCalls: stopped + ",end,release(ended=false)"},
		{name: "ARemovedPairKeepsTheTeardownMark", wantCalls: stopped + ",end,release(ended=true)"},
		{
			name:    "ABusyRecordsWriteLockEndsNothing",
			fakes:   fakeSubstrates{writeLockBusy: true},
			wantErr: ErrDriverBusy, wantCalls: "holdWriteLocks",
		},
		{
			name:    "ASurvivingProcessIsRefused",
			fakes:   fakeSubstrates{endOwnedErr: &runproc.SurvivorsError{Survivors: []runproc.Ended{{PID: 4242, Role: runproc.RoleLoop}}}},
			wantErr: ErrDriverBusy, wantCalls: "holdWriteLocks,endOwned,release",
		},
		{
			name:    "AnUnreadableProcessRecordStopsThePhase",
			fakes:   fakeSubstrates{endOwnedErr: errScripted},
			wantErr: errScripted, wantCalls: "holdWriteLocks,endOwned,release",
		},
		{
			name:    "AHeldDriverLockIsRefused",
			fakes:   fakeSubstrates{driverLockHeld: true},
			wantErr: ErrDriverBusy, wantCalls: "holdWriteLocks,endOwned,release,driverLock",
		},
		{
			name:     "AHookStillBusyAfterTheSecondEndIsRefused",
			hookBusy: "/hub/run.lock",
			wantErr:  ErrDriverBusy, wantCalls: ended + "," + ended,
		},
		{name: "AFailedHookStopsThePhase", hookErr: errScripted, wantErr: errScripted, wantCalls: ended},
		{
			name:    "AFailedCaptureEndNeverEndsTheSession",
			fakes:   fakeSubstrates{killCaptureErr: errScripted},
			wantErr: errScripted, wantCalls: ended,
		},
		{
			name:    "ARunLockStillHeldNeverEndsTheSessionAndPutsTheLoopRecordBack",
			fakes:   fakeSubstrates{awaitErr: errScripted},
			wantErr: errScripted, wantCalls: stopped + ",release(ended=false)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.fakes
			request := CancelRequest{Slug: "slug", Keep: tt.keep, AfterEnd: func() (string, error) {
				f.calls = append(f.calls, "afterEnd")
				return tt.hookBusy, tt.hookErr
			}}

			_, err := f.teardown().EndForCancel(context.Background(), request)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("EndForCancel error = %v; want %v", err, tt.wantErr)
			}
			if got := strings.Join(f.calls, ","); got != tt.wantCalls {
				t.Errorf("calls = %s; want %s", got, tt.wantCalls)
			}
		})
	}
}

func TestHoldRecordsWriteLocks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// Every lock this test finds held stays held, so a longer wait would only delay the answer.
	const contendedWait = 20 * time.Millisecond
	prime := locationkit.Location(t.TempDir(), "prime", ".")
	primeRecords, pairRecords := fabricengine.RecordsWorktree(prime), fabricengine.RecordsWorktreePath(prime, "slug")
	for _, dir := range []string{primeRecords, pairRecords} {
		// An empty .git directory is the geometry the lock directory's exclude seeding needs.
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	td := &Teardown{prime: prime, writeLockWait: contendedWait}
	hold := func(worktree string) (release func() error, ok bool) {
		t.Helper()
		release, ok, err := fabricengine.HoldRecordsWriteLock(worktree, contendedWait)
		if err != nil {
			t.Fatalf("HoldRecordsWriteLock(%s): %v", worktree, err)
		}
		return release, ok
	}
	requireHeld := func(worktree string, want bool) {
		t.Helper()
		release, free := hold(worktree)
		if free {
			if err := release(); err != nil {
				t.Fatal(err)
			}
		}
		if free == want {
			t.Errorf("records write lock of %s held = %v; want %v", worktree, !free, want)
		}
	}

	release, err := td.holdRecordsWriteLocks("slug")
	if err != nil {
		t.Fatalf("holdRecordsWriteLocks: %v", err)
	}
	requireHeld(primeRecords, true)
	requireHeld(pairRecords, true)
	if err := release(); err != nil {
		t.Fatal(err)
	}
	requireHeld(primeRecords, false)

	releaseOther, ok := hold(pairRecords)
	if !ok {
		t.Fatal("the pair's records write lock is still held after the release")
	}
	t.Cleanup(func() { _ = releaseOther() })
	if _, err := td.holdRecordsWriteLocks("slug"); !errors.Is(err, ErrDriverBusy) {
		t.Errorf("holdRecordsWriteLocks with the pair's lock held elsewhere = %v; want %v", err, ErrDriverBusy)
	}
	requireHeld(primeRecords, false)
}
