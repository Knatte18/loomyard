// entries_planwrite.go holds planWriteEntry, the Constructor for the "PlanWrite" registry row.

package shedrecipe

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// planWriteEntry builds the producer of the "PlanWrite" registry row,
// which runs the seat table Env.PlanTable supplies and commits through Env.CommitPlan once Done.
// Env.Shuttle is never read: the lead runs through Env.Seats.
// Before a fresh spawn the producer rotates the plan directory.
//
// Env.PlanTable is called once per Call, so the lead's stencil is read at call time.
// The table is a closure rather than recipe Config, because building it needs a *lymcwd.Location,
// which the Shed Recipe Registry Invariant bars this package from importing directly.
// The resolved gate is stamped onto each table Env.PlanTable returns.
// The "gates" key therefore guards the lead whatever table it builds.
//
// The row carries exactly one Config key, "gates", per the Config Strictness Invariant.
// The key names the validator, so a reader of the recipe sees which validator guards each row without opening Go.
//
// For a run whose lead carries fork authorization, the lens-review check takes the place of the "plan" check.
// The table sets that authorization exactly when arras.plan.lenses is set.
//
// A gate element may carry a "fixer" key.
// The fixer is forked exactly when arras.plan.lenses is set,
// and a failing forked evaluation that only lacks the lens review is left to the writer.
//
// Env.PlanTable, Env.CommitPlan, Env.Seats and Env.Rework.ArchiveRunRecord must be non-nil,
// and Env.AnchorPath and Env.StencilsDir absolute.
func planWriteEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	cfg, fixer, err := splitGateFixer("PlanWrite", cfg, env)
	if err != nil {
		return nil, err
	}
	gate, err := planWriteGateSpec(cfg, env)
	if err != nil {
		return nil, err
	}
	if err := configRejectUnknown(cfg, "gates"); err != nil {
		return nil, err
	}
	if fixer != nil {
		fixer.Forked, err = planLensesSet(env)
		if err != nil {
			return nil, err
		}
		fixer.SkipForked = loomshed.LensReviewOnly
	}
	gate, err = applyGateFixer(row.Name, gate, fixer, env)
	if err != nil {
		return nil, err
	}
	if err := requireSeam("PlanWrite", "PlanTable", env.PlanTable); err != nil {
		return nil, err
	}
	if err := requireSeam("PlanWrite", "CommitPlan", env.CommitPlan); err != nil {
		return nil, err
	}
	if err := requireSeam("PlanWrite", "Seats", env.Seats); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("PlanWrite", "AnchorPath", env.AnchorPath); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("PlanWrite", "StencilsDir", env.StencilsDir); err != nil {
		return nil, err
	}
	if err := requireSeam("PlanWrite", "Rework.ArchiveRunRecord", env.Rework.ArchiveRunRecord); err != nil {
		return nil, err
	}
	// The rotation is the producer's fresh-spawn preparation, never a step ahead of it.
	// It must not touch _lym/plan until the producer's own seat probe has proved no live plan agent is writing there.
	rotate := loomshed.NewPlanDirRotator(env.AnchorPath, env.StencilsDir, env.Rework.ArchiveRunRecord, env.Now)
	tables := func() (seatengine.Table, error) {
		table, err := env.PlanTable()
		if err != nil {
			return seatengine.Table{}, err
		}
		table.Gate = gate
		return table, nil
	}
	inner := shedadapters.NewMultiLLMProducerSourced(row.Name, tables, env.Seats, env.Now, rotate).KeepGateFindings(env.gateFindingsPath(row.Name))
	return loomshed.NewPlanWrite(row.Name, inner, env.CommitPlan), nil
}

// planLensesSet reports whether the arras.plan.lenses setting is non-empty.
// A non-empty setting gives the Plan-Write lead fork authorization.
func planLensesSet(env Env) (bool, error) {
	value, err := env.Setting("arras", "plan.lenses")
	if err != nil {
		return false, fmt.Errorf("shedrecipe: PlanWrite: setting arras.plan.lenses: %w", err)
	}
	lenses, ok := value.(string)
	if !ok {
		return false, fmt.Errorf("shedrecipe: PlanWrite: setting arras.plan.lenses holds %v, want a string; way forward: set arras.plan.lenses to a fan name or \"\" in arras.yaml, or in the run profile or the task's run_settings that writes the pair's local arras layer", value)
	}
	return lenses != "", nil
}

// planWriteGateSpec resolves the PlanWrite row's "gates" key and sets Forked on each entry named "plan".
// Forked is the lens-review closure: the plan gate's own checks plus one presence check.
// It runs only for a run whose lead carries fork authorization, which arras.plan.lenses sets.
func planWriteGateSpec(cfg Config, env Env) (shuttleengine.GateSpec, error) {
	spec, err := resolveGateSpec("PlanWrite", cfg, env)
	if err != nil {
		return nil, err
	}
	for i := range spec {
		if spec[i].Name == "plan" {
			spec[i].Forked = loomshed.NewLensReviewPlanGate(env.AnchorPath, env.WorktreeRoot, env.RunScratchDir, env.PlanIndex, planContextOf(env))
		}
	}
	return spec, nil
}
