// entries_darnwrite_test.go covers darnWriteEntry: the happy path that runs one table through the seat runner.

package shedrecipe

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDarnWriteEntry_HappyPath(t *testing.T) {
	tiergate.Require(t, 0)
	cfg := Config{"gates": []any{
		map[string]any{"name": "verify", "attempts": 2},
		map[string]any{"name": "drift", "attempts": 3},
		map[string]any{"name": "description", "attempts": 2},
	}}
	env := darnTestEnv(t)
	env.Drift = driftTestEnv(t).Drift
	output := filepath.Join(t.TempDir(), "description.md")
	env.DarnTable = func(loomshed.DarnTold) (seatengine.Table, error) {
		return seatengine.Table{
			RolePrefix: "darn",
			Segment:    segmentcolor.Darn,
			Seats:      []seatengine.Seat{{Stencil: "darn-template-write", Outputs: []string{output}}},
		}, nil
	}
	fake := &shedfake.SeatRunner{Results: []seatengine.Result{leadDoneResult(output)}}
	env.Seats = fake
	forgotten := 0
	env.Darn.ForgetWriterCommit = func() error { forgotten++; return nil }
	producer, err := darnWriteEntry(RowIdentity{Name: "Row"}, cfg, env)
	if err != nil {
		t.Fatalf("darnWriteEntry() error = %v; want nil", err)
	}
	if producer == nil {
		t.Fatalf("darnWriteEntry() = nil producer; want non-nil")
	}

	// The run's outcome depends on the writer's committed state, not on the gates under test.
	_, _, _ = producer.Call(context.Background())

	if forgotten != 1 {
		t.Errorf("ForgetWriterCommit called %d times for a fresh writer; want 1", forgotten)
	}
	if len(fake.GotTables) != 1 {
		t.Fatalf("seat runner saw %d tables; want 1", len(fake.GotTables))
	}
	gate := fake.GotTables[0].Gate
	if len(gate) != 3 || gate[0].Name != "verify" || gate[1].Name != gateDrift || gate[2].Name != "description" || gate[0].Attempts != 2 || gate[1].Attempts != 3 || gate[2].Attempts != 2 {
		t.Fatalf("table gate = %+v; want the verify, drift and description entries with 2, 3 and 2 attempts", gate)
	}
	// The writer's drift gate judges its turn ends, and a final evaluation runs the one with no memory.
	if !gate[1].MayHold || gate[1].Final == nil || reflect.ValueOf(gate[1].Gate).Pointer() == reflect.ValueOf(gate[1].Final).Pointer() {
		t.Errorf("drift entry MayHold = %v, Final set = %v; want both, and a Gate other than Final", gate[1].MayHold, gate[1].Final != nil)
	}
	for _, entry := range gate {
		if entry.Reprompt == nil {
			t.Errorf("gate entry %q Reprompt = nil; want the darn line", entry.Name)
			continue
		}
		line := entry.Reprompt("/run/findings.md")
		if !strings.Contains(line, "/run/findings.md") || !strings.Contains(line, env.DecisionRecordPath) || !strings.Contains(line, "Added after Discussion") || strings.Contains(line, "\n") {
			t.Errorf("gate entry %q Reprompt() = %q; want one line naming the findings file, %s and the Added after Discussion entries", entry.Name, line, env.DecisionRecordPath)
		}
	}

	// A writer that handed the task back leaves code that lym sets aside, so no gate may hold it over that code.
	handedBack := env
	handedBack.Darn.SwitchProfileTo = "light"
	handedBack.Darn.ProfileSwitchMarkerPath = filepath.Join(t.TempDir(), "marker")
	// The first probe finds no session; the next call finds the writer that handed back still there.
	switchRunner := &shedfake.SeatRunner{
		Results:       []seatengine.Result{leadDoneResult(output)},
		LiveTables:    []seatengine.LiveTable{{}, {Chair: (*shuttleengine.Run)(nil)}},
		ResumeResults: []seatengine.Result{leadDoneResult(output)},
	}
	handedBack.Seats = switchRunner
	producer, err = darnWriteEntry(RowIdentity{Name: "Row"}, cfg, handedBack)
	if err != nil {
		t.Fatalf("darnWriteEntry() error = %v; want nil", err)
	}
	_, _, _ = producer.Call(context.Background())
	if err := os.WriteFile(handedBack.Darn.ProfileSwitchMarkerPath, []byte("two designs"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, entry := range switchRunner.GotTables[0].Gate {
		if result, err := entry.Gate(); err != nil || !result.Passed {
			t.Errorf("gate entry %q after a hand-back = %+v, %v; want a pass", entry.Name, result, err)
		}
	}
	_, settled, _ := producer.Call(context.Background())
	if switchRunner.ResumeCalls != 1 {
		t.Errorf("Resume called %d times for a writer session an earlier call left; want 1", switchRunner.ResumeCalls)
	}
	if settled.GateAttempts == nil || *settled.GateAttempts != 1 {
		t.Errorf("Call() pointer GateAttempts = %v after settling the earlier writer session; want that session's 1", settled.GateAttempts)
	}

	// An exhausted gate's reason names the row's findings file, so an entry that drops the chain fails here.
	withGateFindingsFile(&env, t.TempDir())
	env.Seats = &shedfake.SeatRunner{Results: []seatengine.Result{failedGateResult(output)}}
	producer, err = darnWriteEntry(RowIdentity{Name: "Row"}, cfg, env)
	if err != nil {
		t.Fatalf("darnWriteEntry() error = %v; want nil", err)
	}
	_, pointer, _ := producer.Call(context.Background())
	requireNamesFindingsFile(t, env, "Row", pointer.Reason)

	// An exhausted drift entry is the parent's to settle, so the row's Stuck names the gate-parent cause.
	driftFailed := failedGateResult(output)
	driftFailed.Chair.Gate.Entries = []shuttleengine.GateEntryOutcome{{Name: gateDrift, State: shuttleengine.GateEntryFailed}}
	env.Seats = &shedfake.SeatRunner{Results: []seatengine.Result{driftFailed}}
	producer, err = darnWriteEntry(RowIdentity{Name: "Row"}, cfg, env)
	if err != nil {
		t.Fatalf("darnWriteEntry() error = %v; want nil", err)
	}
	if _, pointer, _ = producer.Call(context.Background()); pointer.StuckCause != shedengine.StuckGateParent {
		t.Errorf("Call() pointer StuckCause = %q after an exhausted drift entry; want %q", pointer.StuckCause, shedengine.StuckGateParent)
	}

	// A fixer element hands the seam the finished spec, re-prompt lines included, and names verify.
	fixerCfg := Config{"gates": []any{
		map[string]any{"name": "verify", "attempts": 2, "fixer": "darn.gate_fixer"},
		map[string]any{"name": "description", "attempts": 2},
	}}
	env.Setting = fakeSetting(map[string]any{"darn.gate_fixer": "opus"})
	calls := recordGateFixer(&env)
	if _, err := darnWriteEntry(RowIdentity{Name: "Row"}, fixerCfg, env); err != nil {
		t.Fatalf("darnWriteEntry() error = %v; want nil", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("GateFixer called %d times; want 1", len(*calls))
	}
	req := (*calls)[0]
	if req.Row != "Row" || req.Entry != "verify" || req.Model.Alias != "opus" || len(req.Spec) != 2 {
		t.Fatalf("request = %+v; want row Row, entry verify, alias opus and both gate entries", req)
	}
	for _, entry := range req.Spec {
		if entry.Reprompt == nil {
			t.Errorf("request spec entry %q Reprompt = nil; want the darn line", entry.Name)
		}
	}
}
