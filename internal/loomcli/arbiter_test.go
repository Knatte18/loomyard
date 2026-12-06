// arbiter_test.go covers the notes and rulings `lym loom arbiter` records for a resume.

package loomcli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestArbiterVerb_RecordsNotesAndRulings pins what the verb writes before it prints a resume.
// A resume over an accepted budget round at a closed scope files its note.
// A resume carrying a ruling records it in the decision record and files its follow-up note.
// A note or a record that cannot be written is an error carrying what doing it by hand needs.
func TestArbiterVerb_RecordsNotesAndRulings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// ruled makes the resume carry one ruling with a follow-up, at a decision escalation, in place of the budget round.
		ruled     bool
		recordErr error
		fileErr   error
		// wantRefusal lists what the error holds; none means the verb prints the resume.
		wantRefusal []string
		// wantFiled is how many notes the verb files before it stops.
		wantFiled int
	}{
		{name: "the note is filed and the resume printed", wantFiled: 1},
		{
			name: "a failed filing is an error holding the note", fileErr: errors.New("board locked"), wantFiled: 1,
			wantRefusal: []string{"board locked", "lym board upsert", "BLOCKING findings deferred at Code-Bouncer round 2", "needs a design change"},
		},
		{name: "a ruling is recorded and its follow-up filed", ruled: true, wantFiled: 1},
		{
			name: "a ruling the record refuses files no note", ruled: true, recordErr: errors.New("record boom"),
			wantRefusal: []string{"record boom", arbiterHandBackWayForward},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			status := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: loomshed.NameCodeBouncer}
			attemptDir := func(number int) string { return filepath.Join(root, "arbiter", "attempt-"+strconv.Itoa(number)) }
			// The stop's attempt already left its verdict, so the verb settles it with no spawn.
			attempt := loomengine.ArbiterAttempt{Number: 1, StopKey: sheddriver.StopKeyOf(status)}
			if err := loomengine.WriteArbiterAttempt(attemptDir(1), attempt); err != nil {
				t.Fatalf("WriteArbiterAttempt() = %v; want nil", err)
			}
			verdict := "verdict: resume\nreason: the accept is recorded\nverbs:\n  - lym loom circling accept task-a\n"
			facts := shedadapters.EscalationFacts{
				Round: 2, Cause: shedadapters.EscalationBudget, Decision: shedadapters.CirclingAccept,
				OpenBlocking: []string{"k1"},
				Deferred:     []shedadapters.DeferredFinding{{ID: "F1", Summary: "the gate skips a row", Reason: "needs a design change"}},
			}
			level := dobbyengine.AutonomyHalts
			if tt.ruled {
				verdict += "rulings:\n  - finding: D1\n    call: keep the guard\n    follow_up:\n      title: Set the hub key\n      body: the guard needs the key\n      labels: [config]\n"
				facts = shedadapters.EscalationFacts{Round: 2, Cause: shedadapters.EscalationDecision, Decision: shedadapters.CirclingAccept}
				level = dobbyengine.AutonomyFull
			}
			if err := os.WriteFile(loomengine.ArbiterVerdictPath(attemptDir(1)), []byte(verdict), 0o644); err != nil {
				t.Fatalf("WriteFile(verdict) = %v; want nil", err)
			}
			envelopePath := filepath.Join(root, "stop-envelope.json")
			if err := os.WriteFile(envelopePath, []byte("{}"), 0o644); err != nil {
				t.Fatalf("WriteFile(envelope) = %v; want nil", err)
			}
			var recorded []discussionparser.Ruling
			deps := shedarbiter.Deps{
				ReadStatus: func() (shedengine.Status, bool, error) { return status, true, nil },
				ArbiterDir: filepath.Join(root, "arbiter"),
				AttemptDir: attemptDir,
				MarkerPath: filepath.Join(root, "arbiter.json"),
				Stop: arbiterstop.Readers{
					Autonomy:        func() dobbyengine.AutonomyLevel { return level },
					EscalationFacts: func(string) (shedadapters.EscalationFacts, bool, error) { return facts, true, nil },
				},
				PendingCirclingDecision: func(string) (bool, error) { return true, nil },
				ScopeClosed:             func(string) (bool, error) { return true, nil },
				RecordRulings: func(rulings []discussionparser.Ruling) error {
					recorded = append(recorded, rulings...)
					return tt.recordErr
				},
				Prompt:             shedarbiter.PromptInput{Slug: "task-a"},
				Now:                time.Now,
				HandBackWayForward: arbiterHandBackWayForward,
			}
			var filed []sheddriver.ArbiterNote
			fileNote := func(note sheddriver.ArbiterNote) error {
				filed = append(filed, note)
				return tt.fileErr
			}
			var out bytes.Buffer

			code := arbiterVerb(&out, deps, shedarbiter.Input{RunID: "task-a", EnvelopePath: envelopePath}, fileNote)

			if len(filed) != tt.wantFiled {
				t.Fatalf("filed notes = %+v; want %d", filed, tt.wantFiled)
			}
			if tt.ruled {
				if len(recorded) != 1 || recorded[0].Finding != "D1" || recorded[0].Call != "keep the guard" || recorded[0].By != "arbiter" {
					t.Errorf("recorded rulings = %+v; want the one ruling of D1 by the arbiter", recorded)
				}
				if tt.recordErr == nil {
					if note := filed[0]; note.Title != "Set the hub key" || !note.InTaskProject || !slices.Equal(note.Labels, []string{"config"}) {
						t.Errorf("filed note = %+v; want the follow-up in the task's project with the module label config", note)
					}
				}
			} else if !strings.Contains(filed[0].Body, "needs a design change") {
				t.Fatalf("filed notes = %+v; want the one deferred-findings note", filed)
			}
			if len(tt.wantRefusal) == 0 {
				if data := envelope.RequireOK(t, out.String()).Raw; code != 0 || data["verdict"] != loomengine.ArbiterVerdictResume {
					t.Errorf("exit = %d, envelope = %v; want 0 and a resume", code, data)
				}
				return
			}
			if code != 1 {
				t.Fatalf("exit = %d; want 1", code)
			}
			message := envelope.RequireErr(t, out.String(), tt.wantRefusal[0]).Error
			for _, want := range tt.wantRefusal[1:] {
				if !strings.Contains(message, want) {
					t.Errorf("message = %q; want it to contain %q", message, want)
				}
			}
		})
	}
}
