// entries_darnwrite.go implements darnWriteEntry, the Constructor for the "DarnWrite" registry row.
// The row runs the told one-seat table of the darn writer under a gate and commits the writer's work.

package shedrecipe

import (
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// darnWriteEntry is the Constructor for the "DarnWrite" registry row.
// The "verify" gate of its "gates" key runs the "gate_key" key and reads as "<row> gate".
// The writer runs through Env.Seats, never Env.Shuttle.
//
// Env.DarnTable gives the writer's seat table for the values each built session is told.
// The row's "gates" key guards the writer.
// Each gate entry re-prompts with the darn line, which names Env.DecisionRecordPath,
// so a recorded decision wins over a finding it forbids fixing.
//
// A gate element may carry a "fixer" key.
// The drift entry ends the session once only unexpected values the writer was told of and left are left.
// A failed drift entry is left to the run's parent.
// The parent's amendment of the expectation is admitted only at the row's halt.
// The built row runs the format step once it reports Done.
func darnWriteEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	cfg, fixer, err := splitGateFixer("DarnWrite", cfg, env)
	if err != nil {
		return nil, err
	}
	gate, err := resolveRowGateSpec("DarnWrite", row.Name, cfg, env)
	if err != nil {
		return nil, err
	}
	if err := configRejectUnknown(cfg, "gates", "gate_key"); err != nil {
		return nil, err
	}
	drift := driftengine.NewWriterDriftGate(driftDepsFrom(env))
	for i := range gate {
		gate[i].Reprompt = loomshed.DarnGateReprompt(env.DecisionRecordPath)
		if gate[i].Name == gateDrift {
			// A final evaluation may run with the writer's turn unfinished.
			// An unchanged value is then not yet one the writer left.
			// The resolved gate holds no memory of told values, so it judges that evaluation.
			gate[i].Final = gate[i].Gate
			gate[i].Gate = drift.Check
			gate[i].MayHold = true
		}
	}
	gate, err = applyGateFixer(row.Name, gate, fixer, env)
	if err != nil {
		return nil, err
	}
	if err := requireSeam("DarnWrite", "DarnTable", env.DarnTable); err != nil {
		return nil, err
	}
	if err := requireSeam("DarnWrite", "Seats", env.Seats); err != nil {
		return nil, err
	}
	dw := env.Darn
	for _, path := range []struct{ field, value string }{
		{"Darn.RecordPath", dw.RecordPath},
		{"Darn.SupportLogPath", dw.SupportLogPath},
		{"Darn.StopMarkerPath", dw.StopMarkerPath},
		{"Darn.ConditionStopMarkerPath", dw.ConditionStopMarkerPath},
		{"Darn.ScratchDir", dw.ScratchDir},
	} {
		if err := requireAbsRoot("DarnWrite", path.field, path.value); err != nil {
			return nil, err
		}
	}
	seams := []struct {
		field string
		seam  any
	}{
		{"Darn.Commit", dw.Commit},
		{"Darn.LatestOutcome", dw.LatestOutcome},
		{"Darn.BranchCommits", dw.BranchCommits},
		{"Darn.CheckRecord", dw.CheckRecord},
		{"Darn.CommittedRecord", dw.CommittedRecord},
	}
	for _, s := range seams {
		if err := requireSeam("DarnWrite", s.field, s.seam); err != nil {
			return nil, err
		}
	}
	session := func(told loomshed.DarnTold) shedengine.ShedProducer {
		drift.Forget()
		tables := func() (seatengine.Table, error) {
			table, err := env.DarnTable(told)
			if err != nil {
				return seatengine.Table{}, err
			}
			table.Gate = gate
			return table, nil
		}
		return shedadapters.NewMultiLLMProducerSourced(row.Name, tables, env.Seats, env.Now, nil).KeepGateFindings(env.gateFindingsPath(row.Name)).ParentSettlesGates(gateDrift)
	}
	return formatWhenDone(loomshed.NewDarnWrite(row.Name, session, dw), row, env), nil
}
