// entries_parts.go holds the Constructors of the "PartsWrite" and "PartsPlanWrite" registry rows.
// It also builds the per-part gates of the PartsPlanWrite row's "part_gates" key.
// Both rows run a seat table that Env supplies, and commit once Done.

package shedrecipe

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// PartSeats holds the per-part hooks of a PartsPlanWrite table, each keyed by a part's name.
// Only the PartsPlanWrite entry can build them.
// Each writer seat takes one gate spec, one Accept hook and one findings path.
type PartSeats struct {
	// Gates returns the gate spec of the writer seat for the named part.
	Gates func(part string) (shuttleengine.GateSpec, error)
	// Accept returns the hook that accepts the writer seat's result for the named part.
	Accept func(part string) func(shuttleengine.Result) error
	// FindingsPath returns the file the named part's exhausted gate keeps its findings in.
	FindingsPath func(part string) string
}

// partsWriteEntry builds the producer of the "PartsWrite" registry row,
// which runs the seat table Env.PartsTable supplies and commits through Env.CommitParts once Done.
// The row carries exactly one Config key, "gates".
// Env.PartsTable is called once per Call, and the resolved gate is stamped onto each table it returns.
// Before a fresh spawn the producer rotates the parts directory.
// Env.PartsTable, Env.CommitParts and Env.Seats must be non-nil, and Env.AnchorPath absolute.
func partsWriteEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg, "gates"); err != nil {
		return nil, err
	}
	if err := requireSeam("PartsWrite", "PartsTable", env.PartsTable); err != nil {
		return nil, err
	}
	if err := requireSeam("PartsWrite", "CommitParts", env.CommitParts); err != nil {
		return nil, err
	}
	if err := requireSeam("PartsWrite", "Seats", env.Seats); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("PartsWrite", "AnchorPath", env.AnchorPath); err != nil {
		return nil, err
	}
	gate, err := resolveGateSpec("PartsWrite", cfg, env)
	if err != nil {
		return nil, err
	}
	rotate := loomshed.NewPartsDirRotator(env.AnchorPath, env.Now)
	tables := func() (seatengine.Table, error) {
		table, err := env.PartsTable()
		if err != nil {
			return seatengine.Table{}, err
		}
		table.Gate = gate
		return table, nil
	}
	inner := shedadapters.NewMultiLLMProducerSourced(row.Name, tables, env.Seats, env.Now, rotate).KeepGateFindings(env.gateFindingsPath(row.Name))
	return loomshed.NewPlanWrite(row.Name, inner, env.CommitParts), nil
}

// partsPlanWriteEntry builds the producer of the "PartsPlanWrite" registry row,
// which runs the seat table Env.PartsPlanTable supplies and commits through Env.CommitPartsPlan once Done.
// The row carries the Config keys "gates" and "part_gates".
// Env.PartsPlanTable receives the per-part hooks,
// and the "gates" gate is stamped onto the chair of each table it returns.
// Before a fresh spawn the producer rotates the earlier parts plan aside.
// Env.PartsPlanTable, Env.CommitPartsPlan, Env.Seats, Env.PlanIndex and Env.Rework.ArchiveRunRecord must be non-nil,
// and Env.AnchorPath, Env.WorktreeRoot and Env.StencilsDir absolute.
func partsPlanWriteEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg, "gates", "part_gates"); err != nil {
		return nil, err
	}
	if err := requireSeam("PartsPlanWrite", "PartsPlanTable", env.PartsPlanTable); err != nil {
		return nil, err
	}
	if err := requireSeam("PartsPlanWrite", "CommitPartsPlan", env.CommitPartsPlan); err != nil {
		return nil, err
	}
	if err := requireSeam("PartsPlanWrite", "Seats", env.Seats); err != nil {
		return nil, err
	}
	if err := requireSeam("PartsPlanWrite", "PlanIndex", env.PlanIndex); err != nil {
		return nil, err
	}
	if err := requireSeam("PartsPlanWrite", "Rework.ArchiveRunRecord", env.Rework.ArchiveRunRecord); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("PartsPlanWrite", "AnchorPath", env.AnchorPath); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("PartsPlanWrite", "WorktreeRoot", env.WorktreeRoot); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("PartsPlanWrite", "StencilsDir", env.StencilsDir); err != nil {
		return nil, err
	}
	gate, err := resolveGateSpec("PartsPlanWrite", cfg, env)
	if err != nil {
		return nil, err
	}
	gates, err := resolvePartGates("PartsPlanWrite", cfg, env)
	if err != nil {
		return nil, err
	}
	rotate := loomshed.NewPartsPlanRotator(env.AnchorPath, env.StencilsDir, env.Rework.ArchiveRunRecord, env.Now)
	planContext := planContextOf(env)
	seats := PartSeats{
		Gates: gates,
		Accept: func(part string) func(shuttleengine.Result) error {
			return loomshed.NewPartAccept(env.AnchorPath, env.WorktreeRoot, part, env.PlanIndex, planContext)
		},
		FindingsPath: func(part string) string { return env.gateFindingsPath(row.Name + "-" + part) },
	}
	tables := func() (seatengine.Table, error) {
		table, err := env.PartsPlanTable(seats)
		if err != nil {
			return seatengine.Table{}, err
		}
		table.Gate = gate
		return table, nil
	}
	inner := shedadapters.NewMultiLLMProducerSourced(row.Name, tables, env.Seats, env.Now, rotate).KeepGateFindings(env.gateFindingsPath(row.Name))
	return loomshed.NewPlanWrite(row.Name, inner, env.CommitPartsPlan), nil
}

// gatePartPlan is the one gate name a row's "part_gates" list may hold, the gate that checks a part's plan.
const gatePartPlan = "plan-part"

// resolvePartGates reads the row's "part_gates" Config key and returns the closure that builds a part's gate spec.
// An absent key returns a closure that gates no part.
// A present list holds the one gate gatePartPlan.
// It requires the absolute env.AnchorPath and env.WorktreeRoot and a non-nil env.PlanIndex.
func resolvePartGates(entry string, cfg Config, env Env) (func(part string) (shuttleengine.GateSpec, error), error) {
	elems, present, err := configMapList(cfg, "part_gates")
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: %s: %w", entry, err)
	}
	if !present {
		return func(string) (shuttleengine.GateSpec, error) { return nil, nil }, nil
	}
	if len(elems) == 0 {
		return nil, fmt.Errorf("shedrecipe: %s: config key %q must not be an empty list; way forward: list a %q gate or remove the key", entry, "part_gates", gatePartPlan)
	}
	var attempts int
	for i, elem := range elems {
		name, elemAttempts, err := parseGateElement(elem)
		if err == nil && name != gatePartPlan {
			err = fmt.Errorf("config key %q must be %q, got %q; way forward: name the gate %q", "name", gatePartPlan, name, gatePartPlan)
		}
		if err == nil && i > 0 {
			err = fmt.Errorf("repeats gate name %q", name)
		}
		if err != nil {
			return nil, gateElementError(entry, "part_gates", i, err)
		}
		attempts = elemAttempts
	}
	if err := requireAbsRoot(entry, "AnchorPath", env.AnchorPath); err != nil {
		return nil, err
	}
	if err := requireAbsRoot(entry, "WorktreeRoot", env.WorktreeRoot); err != nil {
		return nil, err
	}
	if err := requireSeam(entry, "PlanIndex", env.PlanIndex); err != nil {
		return nil, err
	}
	planContext := planContextOf(env)
	return func(part string) (shuttleengine.GateSpec, error) {
		gate := loomshed.NewPartPlanGate(env.AnchorPath, env.WorktreeRoot, env.RunScratchDir, part, env.PlanIndex, planContext)
		return shuttleengine.GateSpec{{Name: gatePartPlan, Gate: gate, Attempts: attempts}}, nil
	}, nil
}
