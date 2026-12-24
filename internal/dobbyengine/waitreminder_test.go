// waitreminder_test.go pins the wait reminders over fake child reading, away state, interval and post seams.
// It covers which waits are reminded, when, and what restarts them.

package dobbyengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWaitReminders(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	waited := func(minutes ...string) []string {
		var lines []string
		for _, count := range minutes {
			lines = append(lines, "task: waiting at PR-Review for "+count+" minutes")
		}
		return lines
	}

	// atMachine puts the child at the row the operator works at the machine.
	atMachine := func(_ *passHarness, f *noticeFake, _ *reminderFake) { f.child.CurrentProducer = "Sampler-Session" }
	requireNotes := func(h *passHarness, r *reminderFake, closed bool) {
		h.t.Helper()
		want := []string{"step-task-sampler-session-0"}
		var wantClosed []string
		if closed {
			wantClosed = want
		}
		if !slices.Equal(r.filed, want) || !slices.Equal(r.closed, wantClosed) {
			h.t.Errorf("row notes filed %q, closed %q; want %q, %q", r.filed, r.closed, want, wantClosed)
		}
	}

	tests := []struct {
		name string
		// setup runs before the first check, and act after it.
		setup func(h *passHarness, f *noticeFake, r *reminderFake)
		act   func(h *passHarness, f *noticeFake, r *reminderFake)
		want  []string
	}{
		{
			name: "NoneBeforeTheInterval",
			act:  func(h *passHarness, _ *noticeFake, _ *reminderFake) { h.minutes(29) },
		},
		{
			name: "OneLinePerIntervalWhileTheWaitLasts",
			act:  func(h *passHarness, _ *noticeFake, _ *reminderFake) { h.minutes(65) },
			want: waited("30", "60"),
		},
		{
			name:  "ARowOutsideTheListIsNotRemindedOf",
			setup: func(_ *passHarness, f *noticeFake, _ *reminderFake) { f.child.CurrentProducer = "Beam-Await" },
			act:   func(h *passHarness, _ *noticeFake, _ *reminderFake) { h.minutes(61) },
		},
		{
			name:  "APresentOperatorGetsNoneAndGoingAwayRemindsAtOnceOfAWaitPastTheInterval",
			setup: func(_ *passHarness, _ *noticeFake, r *reminderFake) { r.away = false },
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				h.minutes(45)
				r.away = true
				h.minutes(1)
			},
			want: waited("46"),
		},
		{
			name: "GoingAwayAgainRemindsAtOnceWhateverTheLastReminder",
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				h.minutes(35)
				r.away = false
				h.minutes(1)
				r.away = true
				h.minutes(1)
			},
			want: waited("30", "37"),
		},
		{
			name: "APauseTheDobbyReadRestartsTheWait",
			act: func(h *passHarness, f *noticeFake, _ *reminderFake) {
				h.minutes(20)
				f.pause.Covered = true
				h.minutes(5)
				f.pause.Covered = false
				h.minutes(31)
			},
			want: waited("30"),
		},
		{
			name: "APauseAndResumeNoCheckSawRestartsTheWaitAndItsReminders",
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				h.minutes(31)
				r.resumed = h.clock.now()
				h.minutes(30)
			},
			want: waited("30", "30"),
		},
		{
			name: "AResumeBeforeTheWaitBeganMovesNothing",
			setup: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				r.resumed = h.clock.now().Add(-time.Hour)
			},
			act:  func(h *passHarness, _ *noticeFake, _ *reminderFake) { h.minutes(30) },
			want: waited("30"),
		},
		{
			name: "ARunWithACancelMarkerIsSkippedAndRecordsNoWait",
			setup: func(h *passHarness, _ *noticeFake, _ *reminderFake) {
				h.fake.runs[0].CancelMarker = true
			},
			act: func(h *passHarness, _ *noticeFake, _ *reminderFake) {
				h.minutes(31)
				if got := h.state().OperatorWait; got != (OperatorWaitState{}) {
					h.t.Errorf("OperatorWait of a cancel-marked run = %+v; want none", got)
				}
			},
		},
		{
			name: "AStandingAnchorChangeStopsTheWaitCheck",
			setup: func(h *passHarness, _ *noticeFake, _ *reminderFake) {
				record := filepath.Join(h.t.TempDir(), "anchor-move.json")
				if err := os.WriteFile(record, []byte("{}"), 0o644); err != nil {
					h.t.Fatalf("WriteFile(%s) = %v; want nil", record, err)
				}
				h.d.geom.MoveRecords = []string{record}
			},
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				h.minutes(31)
				if r.awayReads != 0 {
					h.t.Errorf("wait checks under a standing anchor change = %d; want 0", r.awayReads)
				}
			},
		},
		{
			name:  "ARowWorkedAtTheMachineGetsOneUserNoteClosedOnceTheChildLeavesIt",
			setup: atMachine,
			act: func(h *passHarness, f *noticeFake, r *reminderFake) {
				h.minutes(31)
				h.restartDobby()
				h.minutes(2)
				requireNotes(h, r, false)
				f.child.CurrentProducer = "Finalize"
				h.minutes(2)
				requireNotes(h, r, true)
			},
		},
		{
			name:  "ARowNoteIsClosedOnceTheRunLeavesTheListing",
			setup: atMachine,
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				h.minutes(2)
				h.fake.runs = nil
				h.minutes(2)
				requireNotes(h, r, true)
			},
		},
		{
			name: "LeavingTheRowEndsTheWait",
			act: func(h *passHarness, f *noticeFake, _ *reminderFake) {
				h.minutes(20)
				f.child.CurrentProducer = "Finalize"
				h.minutes(1)
				f.child.CurrentProducer = "PR-Review"
				h.minutes(29)
			},
		},
		{
			name: "MovingToTheOtherRowStartsANewWait",
			act: func(h *passHarness, f *noticeFake, _ *reminderFake) {
				h.minutes(20)
				f.child.CurrentProducer = "Other-Review"
				h.minutes(31)
			},
			want: []string{"task: waiting at Other-Review for 30 minutes"},
		},
		{
			name: "AChildThatStopsRunningEndsTheWait",
			act: func(h *passHarness, f *noticeFake, _ *reminderFake) {
				h.minutes(20)
				f.child.State = "blocked"
				h.minutes(1)
				f.child.State = childStateRunning
				h.minutes(29)
			},
		},
		{
			name: "ARunBattenStoppedEndsTheWait",
			act: func(h *passHarness, _ *noticeFake, _ *reminderFake) {
				h.minutes(20)
				h.fake.runs[0].State = "blocked"
				h.minutes(1)
				h.fake.runs[0].State = runStateRunning
				h.minutes(29)
			},
		},
		{
			name: "APostThatFailsIsTriedAtTheNextCheck",
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				r.postErr = errors.New("creel refused")
				h.minutes(30)
				r.postErr = nil
				h.minutes(1)
			},
			want: waited("31"),
		},
		{
			name: "ARestartKeepsTheStartAndMayRemindOnceEarly",
			act: func(h *passHarness, _ *noticeFake, _ *reminderFake) {
				h.minutes(20)
				h.restartDobby()
				h.minutes(15)
				h.restartDobby()
				h.minutes(1)
			},
			want: waited("30", "36"),
		},
		{
			name: "AChildThatDoesNotReadKeepsItsWaitAndGetsNoReminder",
			act: func(h *passHarness, f *noticeFake, _ *reminderFake) {
				h.minutes(29)
				f.childErr = errors.New("unreadable")
				h.minutes(5)
				f.childErr = nil
				h.minutes(1)
			},
			want: waited("35"),
		},
		{
			name: "AResumeThatDoesNotReadKeepsTheWaitAndGetsNoReminder",
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				h.minutes(29)
				r.resumeErr = errors.New("unreadable")
				h.minutes(5)
				r.resumeErr = nil
				h.minutes(1)
			},
			want: waited("35"),
		},
		{
			name:  "AnAwayStateThatDoesNotReadGetsNone",
			setup: func(_ *passHarness, _ *noticeFake, r *reminderFake) { r.awayErr = errors.New("unreadable") },
			act:   func(h *passHarness, _ *noticeFake, _ *reminderFake) { h.minutes(31) },
		},
		{
			name:  "AnIntervalThatDoesNotReadGetsNone",
			setup: func(_ *passHarness, _ *noticeFake, r *reminderFake) { r.intervalErr = errors.New("unreadable") },
			act:   func(h *passHarness, _ *noticeFake, _ *reminderFake) { h.minutes(31) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, r := newReminderHarness(t)
			if tt.setup != nil {
				tt.setup(h, f, r)
			}
			h.tick(false)
			tt.act(h, f, r)
			if !slices.Equal(r.posts, tt.want) {
				t.Errorf("posts = %q; want %q", r.posts, tt.want)
			}
		})
	}
}
