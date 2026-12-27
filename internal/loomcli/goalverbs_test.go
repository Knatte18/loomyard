// goalverbs_test.go covers when the goal verbs take the operator's approval of a goal interview's record.
// It also covers when a stored approval still stands.

package loomcli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// goalVerbFixture is a goal interview at its approval row, with its files in a temp directory.
type goalVerbFixture struct {
	deps     goalVerbDeps
	current  string
	turn     shuttleengine.Turn
	findings []discussionparser.Finding
	// approved is the record each approval wrote to the project.
	approved   []string
	approveErr error
}

// newGoalVerbFixture returns a fixture whose record is "the record" and whose newest turn is the session's first.
func newGoalVerbFixture(t *testing.T) *goalVerbFixture {
	t.Helper()
	dir := t.TempDir()
	f := &goalVerbFixture{current: loomshed.NameGoalApproval, turn: shuttleengine.Turn{Position: 10}}
	f.deps = goalVerbDeps{
		row: verbRow{
			name:     loomshed.NameGoalApproval,
			inRecipe: func() (string, bool, error) { return loomshed.NameGoalApproval, true, nil },
			current:  func() (string, error) { return f.current, nil },
		},
		findings:   func() ([]discussionparser.Finding, error) { return f.findings, nil },
		newestTurn: func() (shuttleengine.Turn, bool, error) { return f.turn, f.turn.Position > 0, nil },
		project:    func() (string, error) { return "the-project", nil },
		approve: func(project, record string) (string, error) {
			if f.approveErr == nil {
				f.approved = append(f.approved, project+": "+record)
			}
			return "", f.approveErr
		},
		recordPath:   filepath.Join(dir, "decision-record.md"),
		proposalPath: filepath.Join(dir, "goal-proposal.json"),
		approvalPath: filepath.Join(dir, "goal-approval.json"),
	}
	f.writeRecord(t, "the record")
	return f
}

// writeRecord writes record as the run's decision record.
func (f *goalVerbFixture) writeRecord(t *testing.T, record string) {
	t.Helper()
	if err := os.WriteFile(f.deps.recordPath, []byte(record), 0o644); err != nil {
		t.Fatalf("write the record: %v", err)
	}
}

func TestGoalApproveVerb_TakesOnlyWhatTheOperatorTypedOverTheProposedRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	typed := shuttleengine.Turn{Position: 20, OperatorText: " Approve goal\n"}

	tests := []struct {
		name string
		// unproposed leaves out the proposal that otherwise comes first, in the turn at position 10.
		unproposed bool
		// before changes the fixture between the proposal and the approval.
		before func(t *testing.T, f *goalVerbFixture)
		// wantRefusal is part of the refusal, empty for an approval that is taken.
		wantRefusal string
	}{
		{name: "TheOperatorTypedThePhrase", before: func(_ *testing.T, f *goalVerbFixture) { f.turn = typed }},
		{name: "NothingWasProposed", unproposed: true, before: func(_ *testing.T, f *goalVerbFixture) { f.turn = typed }, wantRefusal: "has put no record to the operator"},
		{name: "TheRecordChangedSince", before: func(t *testing.T, f *goalVerbFixture) {
			f.turn = typed
			f.writeRecord(t, "another record")
		}, wantRefusal: "has changed since"},
		{name: "SomeoneElseStartedTheTurn", before: func(_ *testing.T, f *goalVerbFixture) { f.turn = shuttleengine.Turn{Position: 20} }, wantRefusal: "typed by the operator"},
		{name: "TheOperatorTypedMore", before: func(_ *testing.T, f *goalVerbFixture) {
			f.turn = shuttleengine.Turn{Position: 20, OperatorText: "approve goal, but drop S1"}
		}, wantRefusal: "typed by the operator"},
		{name: "ThePhraseIsOlderThanTheProposal", before: func(_ *testing.T, f *goalVerbFixture) {
			f.turn = shuttleengine.Turn{Position: 10, OperatorText: "approve goal"}
		}, wantRefusal: "typed by the operator"},
		{name: "TheRunStandsAtAnotherRow", before: func(_ *testing.T, f *goalVerbFixture) {
			f.turn, f.current = typed, loomshed.NameDiscussionBouncer
		}, wantRefusal: "current row is Discussion-Bouncer"},
		{name: "TheBoardRefuses", before: func(_ *testing.T, f *goalVerbFixture) {
			f.turn, f.approveErr = typed, errors.New("the project is done")
		}, wantRefusal: "the project is done"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newGoalVerbFixture(t)
			var out bytes.Buffer
			if !tt.unproposed {
				if code := goalProposeVerb(&out, f.deps); code != 0 {
					t.Fatalf("goalProposeVerb() = %d, %s; want exit 0", code, out.String())
				}
			}
			tt.before(t, f)
			out.Reset()

			code := goalApproveVerb(&out, f.deps)
			_, noteErr := os.Stat(f.deps.approvalPath)
			if tt.wantRefusal == "" {
				if code != 0 || noteErr != nil || len(f.approved) != 1 || f.approved[0] != "the-project: the record" {
					t.Errorf("goalApproveVerb() = %d, %s with approvals %q, note %v; want the record approved once and noted", code, out.String(), f.approved, noteErr)
				}
				return
			}
			if code != 1 || !strings.Contains(out.String(), tt.wantRefusal) || !strings.Contains(out.String(), "way forward:") {
				t.Errorf("goalApproveVerb() = %d, %s; want a refusal holding %q and a way forward", code, out.String(), tt.wantRefusal)
			}
			if len(f.approved) != 0 || !os.IsNotExist(noteErr) {
				t.Errorf("approvals after the refusal = %q, note %v; want none", f.approved, noteErr)
			}
		})
	}
}

func TestRecordGoalApproved(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// held states the goal, the checks, the budget and the level that the "approved" project holds.
	// The project's approval names no level, which reads as auto.
	const held = "## Goal\n\nShip it.\n\n## Checks\n\n- C1 must\n  - run: true\n  - expect: exit 0\n\n## Budget\n\n- hours: 1\n- runs: 1\n- evaluations: 1\n\n## Level\n\n- level: auto\n"
	otherBudget := strings.Replace(held, "hours: 1", "hours: 2", 1)
	otherLevel := strings.Replace(held, "level: auto", "level: full auto", 1)
	note := func(record, project string) *goalApprovalNote {
		return &goalApprovalNote{Hash: recordHash([]byte(record)), Project: project}
	}
	tests := []struct {
		name string
		// worktree is a task: "late" stands in a project with an approved goal, and "member" in one without.
		worktree string
		record   string
		note     *goalApprovalNote
		want     bool
	}{
		{"TheRecordAsApproved", "late", held, note(held, "approved"), true},
		{"TheRecordChangedSince", "late", held, note(otherBudget, "approved"), false},
		{"TheProjectHoldsAnotherBudget", "late", otherBudget, note(otherBudget, "approved"), false},
		{"TheProjectHoldsAnotherLevel", "late", otherLevel, note(otherLevel, "approved"), false},
		{"TheProjectHoldsNoApproval", "member", held, note(held, "inner"), false},
		{"NoApprovalWasNoted", "late", held, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub := t.TempDir()
			writeBeamBoard(t, hub)
			location := &lymcwd.Location{HubPath: hub, WorktreeName: tt.worktree, AnchorRel: "."}
			record := loomengine.DiscussionDecisionRecord(location)
			if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
				t.Fatalf("mkdir the discussion directory: %v", err)
			}
			if err := os.WriteFile(record, []byte(tt.record), 0o644); err != nil {
				t.Fatalf("write the record: %v", err)
			}
			if tt.note != nil {
				if err := writeGoalNote(loomengine.GoalApproval(location), tt.note); err != nil {
					t.Fatalf("writeGoalNote() = %v; want nil", err)
				}
			}

			if got, err := recordGoalApproved(location); err != nil || got != tt.want {
				t.Errorf("recordGoalApproved() = %v, %v; want %v, nil", got, err, tt.want)
			}
		})
	}
}
