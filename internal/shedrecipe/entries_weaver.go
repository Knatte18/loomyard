// entries_weaver.go implements weaverEntry, which builds the Weaver row of the "Implementer" registry entry.

package shedrecipe

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// weaverConfigWayForward closes every refusal about weaver.yaml with the command that edits it.
const weaverConfigWayForward = "way forward: fix weaver.yaml with `lym config weaver`"

// weaverEntry builds the producer of the Weaver row
// over Env.ConfigDirs, Env.WeaverRun, Env.WeaverDeps and Env.RunState.
// The row's "gates" Config key sets the gate of those deps.
// A failure of the drift gate entry goes to the run's parent under a report asking for a drift amendment.
// It reads weaver.yaml under Env.ConfigDirs and resolves its ladder against Env.Models.
// The row's parent merge is the conflict-free one over Env.Landing,
// and there is none when Env.Landing names no parent branch.
//
// Env.ConfigDirs.Anchor must be absolute,
// and Env.WeaverRun and the Runner, Fixer, Reed, CommitRecords and RecordsHead seams of Env.WeaverDeps non-nil.
// The other nil-able fields of Env.WeaverDeps are not checked:
// Verify, Clock, Deliver and ParentBranch have nil defaults, and Batcher is overwritten on every Call.
// Geom is not validated here.
func weaverEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	gate, err := resolveGateSpec("Weaver", cfg, env)
	if err != nil {
		return nil, err
	}
	if err := configRejectUnknown(cfg, "gates"); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("Weaver", "ConfigDirs.Anchor", env.ConfigDirs.Anchor); err != nil {
		return nil, err
	}
	required := []struct {
		field string
		seam  any
	}{
		{"WeaverRun", env.WeaverRun},
		{"WeaverDeps.Runner", env.WeaverDeps.Runner},
		{"WeaverDeps.Fixer", env.WeaverDeps.Fixer},
		{"WeaverDeps.Reed", env.WeaverDeps.Reed},
		{"WeaverDeps.CommitRecords", env.WeaverDeps.CommitRecords},
		{"WeaverDeps.RecordsHead", env.WeaverDeps.RecordsHead},
	}
	for _, r := range required {
		if err := requireSeam("Weaver", r.field, r.seam); err != nil {
			return nil, err
		}
	}

	weaverCfg, err := weaverengine.LoadConfig(env.ConfigDirs, "weaver")
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: Weaver: %w; %s", err, weaverConfigWayForward)
	}
	ladder, err := weaverengine.ResolveLadder(weaverCfg, env.Models)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: Weaver: %w", err)
	}

	deps := env.WeaverDeps
	deps.Gate = gate
	deps.DriftGate = gateDrift
	deps.Config = weaverCfg
	deps.Ladder = ladder
	deps.MergeParent = parentMergeOf(env.Landing, row.Name, landingshed.MergeParentCleanIntoWork)
	return loomshed.NewWeaverProducer(row.Name, env.ConfigDirs, env.WeaverRun, deps, env.RunState), nil
}
