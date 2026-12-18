// prepush_test.go covers the pre-push check's skip choice, how it settles a stop, and the notice of a pause.

package loomcore_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPushCheckSkips pins which runs keep the pre-push check off, and that each read waits on the ones before it:
// pushes or git off, the prime, a run a pause covers, and a run at Finalize that is not done.
func TestPushCheckSkips(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		pushesOff   bool
		prime       bool
		primeErr    error
		paused      bool
		row         string
		done        bool
		rowErr      error
		want        bool
		wantErr     bool
		wantRowRead bool
	}{
		{name: "PushesOff", pushesOff: true, want: true},
		{name: "Prime", prime: true, want: true},
		{name: "PrimeUnreadable", primeErr: errors.New("no hub"), wantErr: true},
		{name: "PauseCoversTheRun", paused: true, want: true},
		{name: "AtFinalize", row: "Finalize", want: true, wantRowRead: true},
		{name: "DoneAtFinalize", row: "Finalize", done: true, wantRowRead: true},
		{name: "AtAnotherRow", row: "Code-Review", wantRowRead: true},
		{name: "NoStatusFile", wantRowRead: true},
		{name: "StatusUnreadable", rowErr: errors.New("status locked"), wantErr: true, wantRowRead: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rowRead := false
			got, err := loomcore.PushCheckSkips(loomcore.PushSkipReads{
				PushesOff:   tt.pushesOff,
				IsPrime:     func() (bool, error) { return tt.prime, tt.primeErr },
				PauseCovers: func() bool { return tt.paused },
				CurrentRow: func() (string, bool, error) {
					rowRead = true
					return tt.row, tt.done, tt.rowErr
				},
				FinalizeRow: "Finalize",
			})
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("PushCheckSkips() = %t, %v; want %t, error %t", got, err, tt.want, tt.wantErr)
			}
			if rowRead != tt.wantRowRead {
				t.Errorf("the status was read = %t; want %t", rowRead, tt.wantRowRead)
			}
		})
	}
}

// TestPushStopActionOf pins how each stop is settled by the pusher's check and by every other check.
func TestPushStopActionOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	owned := loomcore.PushStop{Reason: "owned", Owned: true}
	rescue := loomcore.PushStop{Reason: "diverged", Rescue: []string{"code", "records"}}
	plain := loomcore.PushStop{Reason: "moved", Resumes: true}
	tests := []struct {
		name   string
		stop   loomcore.PushStop
		pusher bool
		want   loomcore.PushStopAction
	}{
		{"AnotherMachinesOwnershipHaltsACheck", owned, false, loomcore.PushStopHalts},
		{"AnotherMachinesOwnershipHaltsThePusher", owned, true, loomcore.PushStopHalts},
		{"AStopToRescueHaltsACheckWithoutAPause", rescue, false, loomcore.PushStopHalts},
		{"AStopToRescueLetsThePusherGoOn", rescue, true, loomcore.PushStopGoesOn},
		{"AnyOtherStopPausesTheRun", plain, false, loomcore.PushStopPauses},
		{"AnyOtherStopLetsThePusherGoOn", plain, true, loomcore.PushStopGoesOn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.PushStopActionOf(tt.stop, tt.pusher); got != tt.want {
				t.Errorf("PushStopActionOf(%+v, %v) = %v; want %v", tt.stop, tt.pusher, got, tt.want)
			}
		})
	}
}

// TestPushPauseNotices pins the notice of a stop that pauses the run, before a check's push and beside the pusher's.
// A pause that fails is named, and the pusher posts nothing over a run a pause already covered.
func TestPushPauseNotices(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stop := loomcore.PushStop{Reason: "origin moved feature (diverged): replay it", Resumes: true}
	if got, want := stop.PauseReason(), "the pre-push check stopped the run: origin moved feature (diverged): replay it"; got != want {
		t.Errorf("PauseReason() = %q; want %q", got, want)
	}
	reason := stop.WithResume("task")
	if want := "origin moved feature (diverged): replay it; then `lym tender resume task`"; reason != want {
		t.Errorf("WithResume(task) = %q; want %q", reason, want)
	}
	if got := (loomcore.PushStop{Reason: "ended"}).WithResume("task"); got != "ended" {
		t.Errorf("WithResume(task) of a stop that takes no resume = %q; want %q", got, "ended")
	}
	failed := errors.New("pause lock held")
	tests := []struct {
		name     string
		notice   func(slug, reason string, paused bool, pauseErr error) string
		paused   bool
		pauseErr error
		want     string
	}{
		{"ACheckPausesTheRun", loomcore.PrePushPauseNotice, true, nil, "task: paused before its push: " + reason},
		{"ACheckOverARunAlreadyPaused", loomcore.PrePushPauseNotice, false, nil, "task: stopped before its push, already paused: " + reason},
		{"ACheckWhosePauseFailed", loomcore.PrePushPauseNotice, false, failed, "task: paused before its push: " + reason + "; the pause failed (pause lock held), so the run's next push stops again"},
		{"ThePusherPausesTheRun", loomcore.PusherPauseNotice, true, nil, "task: paused, its push goes on: " + reason},
		{"ThePusherOverARunAlreadyPausedPostsNothing", loomcore.PusherPauseNotice, false, nil, ""},
		{"ThePusherWhosePauseFailed", loomcore.PusherPauseNotice, false, failed, "task: paused, its push goes on: " + reason + "; the pause failed (pause lock held)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.notice("task", reason, tt.paused, tt.pauseErr); got != tt.want {
				t.Errorf("notice(task, %q, %v, %v) = %q; want %q", reason, tt.paused, tt.pauseErr, got, tt.want)
			}
		})
	}
}
