// entries_parts_test.go covers partsWriteEntry and partsPlanWriteEntry: the part gate refusals,
// and the Calls proving each commits through its own seam,
// keeps a failed gate's findings,
// and hands the table source the hooks it builds.

package shedrecipe

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/partsparser"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// partsMaxSetting returns a setting lookup that answers max for arras.parts.max and an error for any other setting.
func partsMaxSetting(max int) func(module, key string) (any, error) {
	return func(module, key string) (any, error) {
		if module == "arras" && key == "parts.max" {
			return max, nil
		}
		return nil, fmt.Errorf("unexpected setting %s.%s", module, key)
	}
}

// partsPlanGatesCfg returns a PartsPlanWrite row Config guarding the chair with the plan gate
// and each writer with the plan-part gate.
func partsPlanGatesCfg() Config {
	return Config{
		"gates":      []any{map[string]any{"name": "plan", "attempts": 2}},
		"part_gates": []any{map[string]any{"name": "plan-part", "attempts": 3}},
	}
}

func TestPartsWriteEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("DoneCommitsOnceAndStampsTheGate", func(t *testing.T) {
		t.Parallel()
		env := partsWriteTestEnv(t)
		env.Setting = partsMaxSetting(6)
		output := partsparser.File(env.AnchorPath)
		commits := 0
		env.CommitParts = func() error { commits++; return nil }
		fake := &shedfake.SeatRunner{Results: []seatengine.Result{leadDoneResult(output)}}
		env.Seats = fake

		producer, err := partsWriteEntry(RowIdentity{Name: "Row"}, gatesCfg("parts", 2), env)
		if err != nil {
			t.Fatalf("partsWriteEntry() error = %v; want nil", err)
		}
		pointer := shedfake.RequireOutcome(t, producer, shedengine.Done)

		if pointer.Path != output {
			t.Errorf("Call() OutputPointer.Path = %q; want the lead's output %q", pointer.Path, output)
		}
		if commits != 1 {
			t.Errorf("CommitParts invoked %d times; want 1", commits)
		}
		if len(fake.GotTables) != 1 {
			t.Fatalf("seat runner saw %d tables; want 1", len(fake.GotTables))
		}
		if gate := fake.GotTables[0].Gate; len(gate) != 1 || gate[0].Name != "parts" || gate[0].Attempts != 2 {
			t.Errorf("table gate = %+v; want one \"parts\" entry with 2 attempts", gate)
		}
	})

	t.Run("GateFailedStuckCommitsAndKeepsTheFindings", func(t *testing.T) {
		t.Parallel()
		env := partsWriteTestEnv(t)
		output := partsparser.File(env.AnchorPath)
		withGateFindingsFile(&env, t.TempDir())
		commits := 0
		env.CommitParts = func() error { commits++; return nil }
		env.Seats = &shedfake.SeatRunner{Results: []seatengine.Result{failedGateResult(output)}}

		producer, err := partsWriteEntry(RowIdentity{Name: "Row"}, Config{}, env)
		if err != nil {
			t.Fatalf("partsWriteEntry() error = %v; want nil", err)
		}
		pointer := shedfake.RequireOutcome(t, producer, shedengine.Stuck)

		requireNamesFindingsFile(t, env, "Row", pointer.Reason)
		kept, err := os.ReadFile(env.GateFindingsFile("Row"))
		if err != nil || !strings.Contains(string(kept), "the gate's findings") {
			t.Errorf("findings file = %q, %v; want it to hold the gate's findings", kept, err)
		}
		if commits != 1 {
			t.Errorf("CommitParts invoked %d times; want 1", commits)
		}
	})

	t.Run("FreshSpawnArchivesTheStalePartsBeforeTheRun", func(t *testing.T) {
		t.Parallel()
		env := partsWriteTestEnv(t)
		stale := partsparser.File(env.AnchorPath)
		if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
			t.Fatal(err)
		}
		staleAtRun := true
		env.Seats = &shedfake.SeatRunner{RunFn: func(seatengine.Table) (seatengine.Result, error) {
			_, err := os.Stat(stale)
			staleAtRun = err == nil
			return leadDoneResult(stale), nil
		}}

		producer, err := partsWriteEntry(RowIdentity{Name: "Row"}, Config{}, env)
		if err != nil {
			t.Fatalf("partsWriteEntry() error = %v; want nil", err)
		}
		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if staleAtRun {
			t.Errorf("the stale parts file was still in place when the seat ran; want it archived first")
		}
		archives, err := filepath.Glob(filepath.Join(partsparser.Dir(env.AnchorPath), partsparser.ArchivePrefix+"*"))
		if err != nil || len(archives) != 1 {
			t.Errorf("archive directories = %v, %v; want exactly one", archives, err)
		}
	})
}

func TestPartsPlanWriteEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("PartGatesRefusals", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			cfg  Config
			want string
		}{
			{"PartGateOfAnotherName", Config{"part_gates": []any{map[string]any{"name": "plan", "attempts": 1}}}, "plan-part"},
			{"EmptyPartGates", Config{"part_gates": []any{}}, "part_gates"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				env, _ := partsPlanWriteTestEnv(t)
				_, err := partsPlanWriteEntry(RowIdentity{Name: "Row"}, tt.cfg, env)
				assertErrContains(t, err, tt.want)
			})
		}
	})

	t.Run("DoneCommitsOnceAndHandsTheTableSourceItsHooks", func(t *testing.T) {
		t.Parallel()
		env, handed := partsPlanWriteTestEnv(t)
		withGateFindingsFile(&env, t.TempDir())
		join := partsparser.JoinRecord(env.AnchorPath)
		commits := 0
		env.CommitPartsPlan = func() error { commits++; return nil }
		fake := &shedfake.SeatRunner{Results: []seatengine.Result{leadDoneResult(join)}}
		env.Seats = fake

		producer, err := partsPlanWriteEntry(RowIdentity{Name: "Row"}, partsPlanGatesCfg(), env)
		if err != nil {
			t.Fatalf("partsPlanWriteEntry() error = %v; want nil", err)
		}
		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if commits != 1 {
			t.Errorf("CommitPartsPlan invoked %d times; want 1", commits)
		}
		if len(fake.GotTables) != 1 {
			t.Fatalf("seat runner saw %d tables; want 1", len(fake.GotTables))
		}
		if gate := fake.GotTables[0].Gate; len(gate) != 1 || gate[0].Name != "plan" || gate[0].Attempts != 2 {
			t.Errorf("chair gate = %+v; want one \"plan\" entry with 2 attempts", gate)
		}
		if len(*handed) != 1 {
			t.Fatalf("table source evaluated %d times; want 1", len(*handed))
		}
		seats := (*handed)[0]
		spec, err := seats.Gates("whole")
		if err != nil {
			t.Fatalf("Gates(whole) error = %v; want nil", err)
		}
		if len(spec) != 1 || spec[0].Name != "plan-part" || spec[0].Attempts != 3 || spec[0].Gate == nil {
			t.Errorf("Gates(whole) = %+v; want one \"plan-part\" entry with 3 attempts and a gate", spec)
		}
		if got, want := seats.FindingsPath("whole"), env.GateFindingsFile("Row-whole"); got != want {
			t.Errorf("FindingsPath(whole) = %q; want %q", got, want)
		}
		if seats.Accept("whole") == nil {
			t.Errorf("Accept(whole) = nil; want the part's Accept hook")
		}
	})

	t.Run("WriterStuckCommitsOnce", func(t *testing.T) {
		t.Parallel()
		env, _ := partsPlanWriteTestEnv(t)
		overview := partsparser.PartOverview(env.AnchorPath, "whole")
		commits := 0
		env.CommitPartsPlan = func() error { commits++; return nil }
		env.Seats = &shedfake.SeatRunner{Results: []seatengine.Result{{
			Chair:    shuttleengine.Result{Outcome: shuttleengine.OutcomeDone},
			Advisors: []seatengine.SeatResult{{Name: "whole", Writer: true, EndedStep: true, Outcome: shuttleengine.OutcomeTimeout, Outputs: []string{overview}}},
		}}}

		producer, err := partsPlanWriteEntry(RowIdentity{Name: "Row"}, Config{}, env)
		if err != nil {
			t.Fatalf("partsPlanWriteEntry() error = %v; want nil", err)
		}
		pointer, outcome := callProducer(t, producer)

		if outcome != shedengine.Stuck || pointer.Path != overview {
			t.Errorf("Call() = (%v, %q); want Stuck pointing at the writer's overview %q", outcome, pointer.Path, overview)
		}
		if commits != 1 {
			t.Errorf("CommitPartsPlan invoked %d times; want 1", commits)
		}
	})
}
