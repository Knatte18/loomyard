// waitreminder_test.go pins the wait and hold reminders over fake child reading, away state, interval and post seams.
// It covers which waits, holds and stops are reminded, when and where, and what restarts or ends them.

package dobbyengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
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

	// heldUntil puts the run under a hold that names lift, with the operator present.
	heldUntil := func(lift pauserecord.HoldLift) func(*passHarness, *noticeFake, *reminderFake) {
		return func(h *passHarness, f *noticeFake, r *reminderFake) {
			r.away = false
			f.pause = pauserecord.Coverage{
				Covered: true, Entry: pauserecord.Entry{Scope: "task", PausedAt: h.clock.now()}, HoldReason: "waits", HoldLift: lift,
			}
		}
	}
	// checkAfter moves the clock by each gap in turn, with one check after each.
	checkAfter := func(h *passHarness, gaps ...time.Duration) {
		for _, gap := range gaps {
			h.advance(gap)
			h.tick(false)
		}
	}

	tests := []struct {
		name string
		// setup runs before the first check, and act after it.
		setup func(h *passHarness, f *noticeFake, r *reminderFake)
		act   func(h *passHarness, f *noticeFake, r *reminderFake)
		want  []string
		// orchLine is a part of the line the orch is to get wantOrch times, empty when the case is about Slack alone.
		orchLine string
		wantOrch int
	}{
		{
			name:  "AHoldOnAStepIsRaisedToTheOrchEveryFourHoursAlsoAcrossARestart",
			setup: heldUntil(pauserecord.HoldLift{Step: "sign the contract"}),
			act: func(h *passHarness, _ *noticeFake, _ *reminderFake) {
				checkAfter(h, 3*time.Hour, time.Hour)
				h.restartDobby()
				checkAfter(h, 3*time.Hour, time.Hour)
			},
			orchLine: "sign the contract", wantOrch: 2,
		},
		{
			name: "AHoldOnATimeIsRaisedOnceTheTimeHasCome",
			setup: func(h *passHarness, f *noticeFake, r *reminderFake) {
				heldUntil(pauserecord.HoldLift{At: h.clock.now().Add(9 * time.Hour)})(h, f, r)
			},
			act:      func(h *passHarness, _ *noticeFake, _ *reminderFake) { checkAfter(h, 8*time.Hour, time.Hour) },
			orchLine: "has come", wantOrch: 1,
		},
		{
			name:  "AHoldThatNamesNothingIsRaisedOnceADay",
			setup: heldUntil(pauserecord.HoldLift{}),
			act: func(h *passHarness, _ *noticeFake, _ *reminderFake) {
				checkAfter(h, 23*time.Hour, time.Hour, 23*time.Hour)
			},
			orchLine: "names nothing that lifts it", wantOrch: 1,
		},
		{
			name: "AHoldOnAnEntryIsLiftedOnceTheEntryHasLanded",
			setup: func(h *passHarness, f *noticeFake, r *reminderFake) {
				heldUntil(pauserecord.HoldLift{Landed: "other"})(h, f, r)
				h.fake.tasks = []TaskView{{Slug: "other"}}
			},
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				h.minutes(2)
				if len(r.lifts) != 0 {
					h.t.Errorf("lifts before the landing = %q; want none", r.lifts)
				}
				status := "done"
				h.fake.tasks = []TaskView{{Slug: "other", Status: &status}}
				h.minutes(3)
				if !slices.Equal(r.lifts, []string{"task on other"}) {
					h.t.Errorf("lifts = %q; want the one of task on other", r.lifts)
				}
			},
			orchLine: "other has landed", wantOrch: 1,
		},
		{
			name: "AHoldOnAnEntryGoneFromTheBoardIsRaisedAtOnceAndKept",
			setup: func(h *passHarness, f *noticeFake, r *reminderFake) {
				heldUntil(pauserecord.HoldLift{Landed: "other"})(h, f, r)
				h.fake.tasks = []TaskView{{Slug: "other"}}
			},
			act: func(h *passHarness, _ *noticeFake, r *reminderFake) {
				checkAfter(h, 5*time.Hour)
				h.fake.tasks = nil
				h.minutes(3)
				if len(r.lifts) != 0 {
					h.t.Errorf("lifts = %q; want none", r.lifts)
				}
			},
			orchLine: "no longer on the board", wantOrch: 1,
		},
		{
			name:  "AStopThatWaitsForTheOperatorsAnswerIsRaisedToTheOrchEveryFourHours",
			setup: func(_ *passHarness, _ *noticeFake, r *reminderFake) { r.away = false },
			act: func(h *passHarness, _ *noticeFake, _ *reminderFake) {
				err := UpdateState(h.d.geom.StatePath, func(s *State) error {
					run := s.Runs["task"]
					run.KnockOff.Posts = []KnockOffPost{{Key: "k1", At: h.clock.now()}}
					s.Runs["task"] = run
					return nil
				})
				if err != nil {
					h.t.Fatal(err)
				}
				checkAfter(h, 3*time.Hour, time.Hour, time.Hour)
			},
			orchLine: "at the halt k1", wantOrch: 1,
		},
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
			if tt.orchLine == "" {
				return
			}
			told := 0
			for _, line := range h.runNotices() {
				if strings.Contains(line, tt.orchLine) {
					told++
				}
			}
			if told != tt.wantOrch {
				t.Errorf("notices = %q; want %d holding %q", h.runNotices(), tt.wantOrch, tt.orchLine)
			}
		})
	}
}
