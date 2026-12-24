// build.go declares this package's assembly entry point, Build, which turns a recipe into producer definitions.

package shedbuild

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
)

// Build returns the producer definitions of r's rows, in row order, with each producer built from env.
//
// Build takes the expanded recipe, which need not have been parsed.
// A row whose engine is shedrecipe.EngineBlock takes the entry gate of the block gate check its BlockGate names.
// Every definition carries its row's SkipTo, and its row's BlockPath as Block.
//
// A recipe declaring `contract: loom` is also checked against the loom contract.
//
// Build runs no reachability, cycle, blind-gate, dangling-target or segment analysis.
// A legitimately resumable graph starts mid-graph, so reachability from the entry is the wrong question at build time.
//
// Build is not filesystem-free: some registry constructors reach disk at construction time.
func Build(r Recipe, env shedrecipe.Env) ([]shedengine.ProducerDef, error) {
	if len(r.Producers) == 0 {
		return nil, fmt.Errorf("shedbuild: recipe has no producers")
	}
	if err := refuseUnexpandedBlockRow(r.Producers); err != nil {
		return nil, err
	}
	if r.Contract == loomContract {
		if err := checkLoomContract(r); err != nil {
			return nil, fmt.Errorf("shedbuild: %w", err)
		}
	}

	defs := make([]shedengine.ProducerDef, len(r.Producers))
	for i, row := range r.Producers {
		gate, err := rowEntryGate(row, env)
		if err != nil {
			return nil, fmt.Errorf("shedbuild: producer %d %q: %w", i, row.Name, err)
		}
		ctor, err := shedrecipe.Lookup(row.Engine)
		if err != nil {
			return nil, fmt.Errorf("shedbuild: producer %d %q: %w", i, row.Name, err)
		}
		producer, err := ctor(shedrecipe.RowIdentity{Name: row.Name, Segment: row.Segment}, shedrecipe.Config(row.Config), env)
		if err != nil {
			return nil, fmt.Errorf("shedbuild: producer %d %q: %w", i, row.Name, err)
		}
		defs[i] = shedengine.ProducerDef{
			Name:       row.Name,
			Producer:   producer,
			OnDone:     row.OnDone,
			OnStuck:    row.OnStuck,
			OnReroute:  row.OnReroute,
			Segment:    row.Segment,
			MaxBounces: row.MaxBounces,
			EntryGate:  gate,
			SkipTo:     row.SkipTo,
			Block:      row.BlockPath,
		}
	}
	return defs, nil
}

// rowEntryGate builds the entry gate of row.
// A block row takes the block gate check its BlockGate names; any other row takes its entry_gate checks.
// A row with no entry_gate checks has a nil gate.
func rowEntryGate(row Row, env shedrecipe.Env) (shedengine.EntryGate, error) {
	if row.Engine == shedrecipe.EngineBlock {
		check, err := shedrecipe.LookupBlockGate(row.BlockGate)
		if err != nil {
			return nil, err
		}
		return check(env)
	}
	checks, err := parseEntryGate(row)
	if err != nil {
		return nil, err
	}
	return entryGateOf(row, checks, env)
}

// refuseUnexpandedBlockRow returns the refusal for the first row that names a block but is not an EngineBlock row.
// It returns nil when no row does.
// Such a row was parsed and never expanded, so no producer can be built for it.
func refuseUnexpandedBlockRow(rows []Row) error {
	for i, row := range rows {
		if row.Block != "" && row.Engine != shedrecipe.EngineBlock {
			return fmt.Errorf("shedbuild: producer %d %q: block row is not expanded; way forward: expand the recipe with shedbuild.Expand before building it", i, row.Name)
		}
	}
	return nil
}
