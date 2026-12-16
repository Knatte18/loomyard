// events_test.go pins the hub events the dobby records for its acts and readings.
// It drives the daemon over the harnesses of the start, knock-off and intake tests, collecting the drafts it records.

package dobbyengine

import (
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRecordEvents_DobbyActs pins the kind and slug of the events each act of the dobby records.
// A halt is recorded once, whatever the later ticks and a restart read, and carries its settle stamp.
// A nil recorder records nothing and fails nothing.
func TestRecordEvents_DobbyActs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// drive runs the daemon's ticks with record set as its recorder.
		drive func(t *testing.T, record EventRecorder)
		// want holds each event as "kind slug", sorted.
		want []string
		// wantHalt is the exact What of the halt event, empty when no halt event is wanted.
		wantHalt string
	}{
		{
			name: "ARunStart",
			drive: func(t *testing.T, record EventRecorder) {
				h := newPassHarness(t)
				h.d.deps.RecordEvents = record
				h.fake.tasks = []TaskView{readyTask("a")}
				h.tick(true)
			},
			want: []string{hubevents.KindRunStart + " a"},
		},
		{
			name: "AnOperatorHaltIsReadOnceAndPosted",
			drive: func(t *testing.T, record EventRecorder) {
				h, f, _ := newKnockOffHarness(t)
				h.d.deps.RecordEvents = record
				haltAt(h, f, "Code-Review/k1", "operator")
				h.probeAfter(time.Minute)
				h.restartDobby()
				h.probeAfter(time.Minute)
			},
			want:     []string{hubevents.KindHalt + " task", hubevents.KindKnockOff + " task"},
			wantHalt: "read halt Code-Review/k1 at Code-Review: class unnamed, settle operator",
		},
		{
			name: "AChaseThatFindsNoOrchStrandIsNotRecorded",
			drive: func(t *testing.T, record EventRecorder) {
				h, f, s := newKnockOffHarness(t)
				h.d.deps.RecordEvents = record
				s.level, s.orchFails = AutonomyFull, []error{ErrNoOrchStrand, ErrNoOrchStrand, ErrNoOrchStrand}
				haltAt(h, f, "Code-Review/k1", "orch")
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			want:     []string{hubevents.KindHalt + " task", hubevents.KindKnockOff + " task"},
			wantHalt: "read halt Code-Review/k1 at Code-Review: class unnamed, settle orch",
		},
		{
			name: "AnIntakeStartItsConclusionAndATriageLine",
			drive: func(t *testing.T, record EventRecorder) {
				h := newIntakeHarness(t, 60)
				h.d.deps.RecordEvents = record
				h.level = AutonomyFull
				h.issues = []intakeagent.ListedIssue{{Number: 1}}
				h.notes = []NoteView{bugNoteAt("old-note", "B1", intakeStart.Add(-48*time.Hour))}
				h.tick(intakeStart, true)
				h.writeReport("#1 closed already fixed\ndone\n")
				h.notes = append(h.notes, bugNoteAt("new-bug", "B2", intakeStart.Add(30*time.Second)))
				h.tick(intakeStart.Add(time.Minute), false)
			},
			want: []string{hubevents.KindIntakeConclusion + " ", hubevents.KindIntakeStart + " ", hubevents.KindTriage + " "},
		},
		{
			name: "NoRecorderRecordsNothing",
			drive: func(t *testing.T, _ EventRecorder) {
				h := newPassHarness(t)
				h.fake.tasks = []TaskView{readyTask("a")}
				h.tick(true)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var drafts []hubevents.Draft
			tt.drive(t, func(recorded ...hubevents.Draft) error {
				drafts = append(drafts, recorded...)
				return nil
			})

			var got []string
			for _, draft := range drafts {
				got = append(got, draft.Kind+" "+draft.Entry.Slug)
				if draft.Actor != "" {
					t.Errorf("event %q has actor %q; want it empty for the hub wiring to fill", draft.Kind, draft.Actor)
				}
				if draft.Kind == hubevents.KindHalt && draft.What != tt.wantHalt {
					t.Errorf("halt event What = %q; want %q", draft.What, tt.wantHalt)
				}
				if draft.Kind == hubevents.KindHalt && (draft.Class != hubevents.ClassHandBack || draft.Delivery != hubevents.DeliveryWake) {
					t.Errorf("halt event class and delivery = %q, %q; want %q, %q", draft.Class, draft.Delivery, hubevents.ClassHandBack, hubevents.DeliveryWake)
				}
			}
			slices.Sort(got)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("recorded events mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
