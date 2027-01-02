// entries_darnwrite.go implements darnWriteEntry, the Constructor for the "DarnWrite" registry row.
// The row runs the told one-seat table of the darn writer under a gate and commits the writer's work.

package shedrecipe

import (
	"os"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// darnWriteEntry is the Constructor for the "DarnWrite" registry row.
// The "verify" gate of its "gates" key runs the hub key named for the row and reads as "<row> gate".
// The writer runs through Env.Seats, never Env.Shuttle.
//
// Env.DarnTable gives the writer's seat table for the values each built session is told.
// The row's "gates" key guards the writer.
// Each gate entry re-prompts with the darn line, which names Env.DecisionRecordPath,
// so a recorded decision wins over a finding it forbids fixing.
//
// A gate element may carry a "fixer" key.
// A pass of the "clean" entry records the writer commit, and a fresh writer first drops the one recorded before.
// A row with no "clean" entry records none.
// The drift entry ends the session once only unexpected values the writer was told of and left are left.
// A failed drift entry is left to the run's parent.
// The parent's amendment of the expectation is admitted only at the row's halt.
// Once the writer has handed the task back, no entry but "clean" judges its code, which the run sets aside.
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
	if err := configRejectUnknown(cfg, "gates"); err != nil {
		return nil, err
	}
	drift := driftengine.NewWriterDriftGate(driftDepsFrom(env))
	for i := range gate {
		gate[i].Reprompt = loomshed.DarnGateReprompt(env.DecisionRecordPath)
		if gate[i].Name == gateClean {
			gate[i].Gate = recordOnPass(gate[i].Gate, env.Darn.RecordWriterCommit)
		}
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
		{"Darn.ProfileSwitchMarkerPath", dw.ProfileSwitchMarkerPath},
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
		{"Darn.ForgetWriterCommit", dw.ForgetWriterCommit},
		{"Darn.RecordWriterCommit", dw.RecordWriterCommit},
		{"Darn.CheckRecord", dw.CheckRecord},
		{"Darn.CommittedRecord", dw.CommittedRecord},
		{"Darn.SwitchProfile", dw.SwitchProfile},
		{"Darn.EarlierSwitch", dw.EarlierSwitch},
	}
	for _, s := range seams {
		if err := requireSeam("DarnWrite", s.field, s.seam); err != nil {
			return nil, err
		}
	}
	if dw.SwitchProfileTo != "" {
		gate = passOnceHandedBack(gate, dw.ProfileSwitchMarkerPath)
	}
	tableFor := func(told loomshed.DarnTold) (seatengine.Table, error) {
		table, err := env.DarnTable(told)
		if err != nil {
			return seatengine.Table{}, err
		}
		table.Gate = gate
		table.RowName = row.Name
		return table, nil
	}
	session := func(told loomshed.DarnTold) shedengine.ShedProducer {
		drift.Forget()
		tables := func() (seatengine.Table, error) { return tableFor(told) }
		forget := func() (string, error) { return "", dw.ForgetWriterCommit() }
		return shedadapters.NewMultiLLMProducerSourced(row.Name, tables, env.Seats, env.Now, forget).KeepGateFindings(env.gateFindingsPath(row.Name)).ParentSettlesGates(gateDrift)
	}
	settle := func() (shedengine.OutputPointer, error) {
		table, err := tableFor(loomshed.DarnTold{})
		if err != nil {
			return shedengine.OutputPointer{}, err
		}
		return settleLiveSession(env.Seats, table)
	}
	return formatWhenDone(loomshed.NewDarnWrite(row.Name, session, dw, settle), row, env), nil
}

// settleLiveSession waits for the session of table that is still there and returns that session's gate figures.
// When there is none, it returns an empty pointer.
func settleLiveSession(seats shedadapters.SeatRunner, table seatengine.Table) (shedengine.OutputPointer, error) {
	live, err := seats.Probe(table)
	if err != nil || live.Chair == nil {
		return shedengine.OutputPointer{}, err
	}
	result, err := seats.Resume(table, live)
	if err != nil {
		return shedengine.OutputPointer{}, err
	}
	return shedadapters.GatePointer(result), nil
}

// passOnceHandedBack returns gate with every entry but "clean" passing at once while a file stands at marker.
// The clean entry still holds the session, since the branch of an unclean worktree is not moved back.
func passOnceHandedBack(gate shuttleengine.GateSpec, marker string) shuttleengine.GateSpec {
	passing := func(judge shuttleengine.Gate) shuttleengine.Gate {
		if judge == nil {
			return nil
		}
		return func() (shuttleengine.GateResult, error) {
			if _, err := os.Stat(marker); err == nil {
				return shuttleengine.GateResult{Passed: true}, nil
			}
			return judge()
		}
	}
	for i := range gate {
		if gate[i].Name != gateClean {
			gate[i].Gate, gate[i].Forked, gate[i].Final = passing(gate[i].Gate), passing(gate[i].Forked), passing(gate[i].Final)
		}
	}
	return gate
}

// recordOnPass returns gate with record run each time it passes.
// A failed record is logged and leaves the gate's result as it is.
func recordOnPass(gate shuttleengine.Gate, record func() error) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		result, err := gate()
		if err != nil || !result.Passed {
			return result, err
		}
		if err := record(); err != nil {
			logger.Warn("shedrecipe: the writer commit cannot be recorded; Describe reads the whole diff", "error", err)
		}
		return result, nil
	}
}
