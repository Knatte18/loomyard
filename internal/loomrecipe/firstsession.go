// firstsession.go finds the first agent session a fresh run of a recipe launches, before the run starts.

package loomrecipe

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// FirstSession is the first agent session a fresh run launches.
type FirstSession struct {
	// Row is the name of the recipe row the session runs for, which the session records as its kind.
	Row string
	// ModelKey names the setting that holds the session's model-spec.
	ModelKey shuttleengine.ModelKey
}

// FirstSessionOf returns the first agent session a fresh run of the named recipe launches.
// It follows the rows from the recipe's first row as a run routes them:
// a row whose gate does not hold is passed to its skip target, and a row that launches no session to its on_done.
// A row's entry gate reads its settings through setting.
// discussed reports whether the run's board entry holds its stored decision record.
// With one, the walk passes over a block that only an undiscussed entry enters.
// dependent reports whether the run's board entry has a dependency that has not landed.
// found is false when the walk ends with no session.
// It is false too when the walk meets a row whose first session's model it cannot tell from one setting.
// For a dependent run the plan-ahead check row is such a row, since it may or may not launch a session of its own.
// The recipe names are the shedrun.Recipe* constants, and an empty name reads as the tapestry recipe.
func FirstSessionOf(recipe string, discussed, dependent bool, setting func(module, key string) (any, error)) (session FirstSession, found bool, err error) {
	parsed, err := parseEmbeddedRecipe(recipe)
	if err != nil {
		return FirstSession{}, false, err
	}
	if len(parsed.Producers) == 0 {
		return FirstSession{}, false, nil
	}
	env := shedrecipe.Env{
		Setting:             setting,
		SettingKnown:        configreg.CheckSettingKey,
		SeedDiscussedRecord: func() (bool, error) { return discussed, nil },
	}
	rows := make(map[string]shedbuild.Row, len(parsed.Producers))
	for _, row := range parsed.Producers {
		rows[row.Name] = row
	}
	name := parsed.Producers[0].Name
	// Each row is met at most once on a walk that ends, so a longer walk has met a routing loop.
	for range parsed.Producers {
		row, known := rows[name]
		if !known {
			return FirstSession{}, false, nil
		}
		holds, err := rowGateHolds(row, env)
		if err != nil {
			return FirstSession{}, false, fmt.Errorf("loomrecipe: the first session of the %s recipe: %w", recipe, err)
		}
		switch {
		case !holds:
			name = row.SkipTo
			if name == "" {
				name = row.OnDone
			}
			continue
		case row.Engine == shedrecipe.EngineBlock:
			name = row.OnDone
			continue
		case dependent && row.Engine == shedrecipe.EngineAheadCheck:
			return FirstSession{}, false, nil
		}
		if key, ok := shedrecipe.SessionModelKey(row.Engine); ok {
			return FirstSession{Row: row.Name, ModelKey: key}, true, nil
		}
		if !shedrecipe.StartsWithoutSession(row.Engine) {
			return FirstSession{}, false, nil
		}
		name = row.OnDone
	}
	return FirstSession{}, false, nil
}

// rowGateHolds reports whether the run enters row: its block gate for a block row, otherwise its entry gate.
// A row with no gate holds.
func rowGateHolds(row shedbuild.Row, env shedrecipe.Env) (bool, error) {
	var gate shedengine.EntryGate
	if row.Engine == shedrecipe.EngineBlock {
		check, err := shedrecipe.LookupBlockGate(row.BlockGate)
		if err != nil {
			return false, err
		}
		if gate, err = check(env); err != nil {
			return false, err
		}
	} else {
		var err error
		if gate, err = shedbuild.RowEntryGate(row, env); err != nil {
			return false, err
		}
	}
	if gate == nil {
		return true, nil
	}
	holds, _, err := gate()
	return holds, err
}
