// entries_discussionwrite_test.go covers discussionWriteEntry:
// the Calls proving the told table is evaluated once and carries the row's gate.

package shedrecipe

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// liveSeatLead is a non-nil seatengine.Handle the fake seat runner hands back as a live lead; the producer never calls it.
var liveSeatLead seatengine.Handle = (*shuttleengine.Run)(nil)

// withSeatTable fills env.DiscussionTable with a one-lead table writing output and returns the count of times the source was evaluated.
func withSeatTable(env *Env, output string) *int {
	evaluations := 0
	env.DiscussionTable = func() (seatengine.Table, error) {
		evaluations++
		return seatengine.Table{
			RolePrefix: "discussion",
			Segment:    segmentcolor.Discussion,
			Seats:      []seatengine.Seat{{Stencil: "loom-template-discussion-chair", Outputs: []string{output}}},
		}, nil
	}
	return &evaluations
}

// leadDoneResult is a done lead writing output whose result carries a passing GateOutcome, so the fake seat runner never evaluates the row's gate:
// the discussion gate would fail on newTestEnv's absent support log, which would make a case assert the fake rather than the entry.
func leadDoneResult(output string) seatengine.Result {
	return seatengine.Result{
		Chair:        shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: true, Attempts: 1}},
		ChairOutputs: []string{output},
	}
}

// failedGateResult is a done lead writing output whose result carries an exhausted, non-terminal GateOutcome with findings text, so a gated producer keeps the findings in its row's findings file.
func failedGateResult(output string) seatengine.Result {
	return seatengine.Result{
		Chair:        shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Attempts: 2, Findings: "the gate's findings", FindingsPath: "/gate/own-findings.md"}},
		ChairOutputs: []string{output},
	}
}

// withGateFindingsFile tells env a per-row findings file under dir.
func withGateFindingsFile(env *Env, dir string) {
	env.GateFindingsFile = func(row string) string { return filepath.Join(dir, "gate-findings", row+".md") }
}

// requireNamesFindingsFile fails t unless reason names the findings file env tells the row named row.
func requireNamesFindingsFile(t *testing.T, env Env, row, reason string) {
	t.Helper()
	if path := env.GateFindingsFile(row); !strings.Contains(reason, path) {
		t.Errorf("Stuck reason = %q; want it to name the row's findings file %q", reason, path)
	}
}

// TestDiscussionWriteEntry_CallDone drives the producer's Call once against a done lead and asserts the told table was evaluated once and reached the seat runner with the row's gate, the returned OutputPointer.Path is the lead's first output, and the commit closure fired exactly once.
func TestDiscussionWriteEntry_CallDone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	env := newTestEnv(t)
	output := filepath.Join(env.WorktreeRoot, "decision-record.md")
	evaluations := withSeatTable(&env, output)
	commits := 0
	env.CommitDiscussion = func() error {
		commits++
		return nil
	}
	fake := &shedfake.SeatRunner{Results: []seatengine.Result{leadDoneResult(output)}}
	env.Seats = fake

	producer, err := discussionWriteEntry(RowIdentity{Name: "Row"}, gatesCfg("discussion", 2), env)
	if err != nil {
		t.Fatalf("discussionWriteEntry() error = %v; want nil", err)
	}
	pointer := shedfake.RequireOutcome(t, producer, shedengine.Done)

	if *evaluations != 1 {
		t.Errorf("table source evaluated %d times; want 1", *evaluations)
	}
	if len(fake.GotTables) != 1 {
		t.Fatalf("seat runner saw %d tables; want 1", len(fake.GotTables))
	}
	gate := fake.GotTables[0].Gate
	if len(gate) != 1 || gate[0].Name != "discussion" || gate[0].Attempts != 2 {
		t.Errorf("table gate = %+v; want one \"discussion\" entry with 2 attempts", gate)
	}
	if pointer.Path != output {
		t.Errorf("Call() OutputPointer.Path = %q; want the lead's first output %q", pointer.Path, output)
	}
	if commits != 1 {
		t.Errorf("commit closure invoked %d times; want exactly 1", commits)
	}

	// An exhausted gate's reason names the row's findings file, so an entry that drops the chain fails here.
	withGateFindingsFile(&env, t.TempDir())
	env.Seats = &shedfake.SeatRunner{Results: []seatengine.Result{failedGateResult(output)}}
	producer, err = discussionWriteEntry(RowIdentity{Name: "Row"}, Config{}, env)
	if err != nil {
		t.Fatalf("discussionWriteEntry() error = %v; want nil", err)
	}
	stuck := shedfake.RequireOutcome(t, producer, shedengine.Stuck)
	requireNamesFindingsFile(t, env, "Row", stuck.Reason)
}

// TestDiscussionWriteEntry_GateConfig covers the fixer element of the "gates" Config key:
// the gate fixer seam is handed the discussion entry.
func TestDiscussionWriteEntry_GateConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	env := newTestEnv(t)
	env.Setting = fakeSetting(map[string]any{"motif.discussion.gate_fixer": "opus"})
	calls := recordGateFixer(&env)
	cfg := Config{"gates": []any{map[string]any{"name": "discussion", "attempts": 3, "fixer": "motif.discussion.gate_fixer"}}}
	if _, err := discussionWriteEntry(RowIdentity{Name: "Row"}, cfg, env); err != nil {
		t.Fatalf("discussionWriteEntry() error = %v; want nil", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("GateFixer called %d times; want 1", len(*calls))
	}
	if req := (*calls)[0]; req.Row != "Row" || req.Entry != "discussion" || len(req.Spec) != 1 {
		t.Errorf("request = %+v; want row Row, entry discussion and its one-entry spec", req)
	}
}
