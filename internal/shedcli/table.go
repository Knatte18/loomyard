// table.go declares the named-recipe arming table: the recipes map literal and its entry type.
// Each recipe is declared once, in recipes, and reached only through the lookup accessor.
// There is no init() self-registration and no runtime Register function.

package shedcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/loomcli"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// entry is one recipe's arming contract.
type entry struct {
	// Arm returns the recipe's spec for the invoked verb and run-id.
	// It takes an already-resolved location, the same one the seed naming the recipe was read from,
	// so it must not call lymcwd.Resolve itself.
	Arm func(location *lymcwd.Location, verb string, runID string) (shedverbs.Spec, error)
	// Verbs names the generic verbs this recipe supports, which need not be all of them.
	// This table is the sole authority on which verb and recipe pairs exist.
	Verbs []string
	// BootstrapVerb is non-empty when a run seeded for this recipe may be driven by an LLM.
	// It is taken from the owning module's exported constant, never a literal, so it cannot drift from that module.
	// Whether "lym shed seed --driver llm" is allowed depends on this being non-empty, never on the recipe name.
	BootstrapVerb string
	// RefuseSeedAt is the recipe's own answer to "may a seed for me be written in this worktree".
	// It narrows the drivable worktrees, and nil allows any of them.
	// It is taken from the owning module's exported guard, never re-derived here,
	// so a seed is written only where that recipe's verbs would drive it.
	RefuseSeedAt func(location *lymcwd.Location) error
}

// recipes declares every named recipe, mapping each recipe name to the entry that arms it.
//
// The Verbs field gates dispatch: a recipe that excludes a verb must not reach the generic verb body.
// Without the gate, the body would emit kind: "", a value outside the closed set of kinds,
// and would skip the recipe's own pre-flight.
var recipes = map[string]entry{
	"tapestry": {
		Arm:           loomcli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: loomcli.BootstrapVerb,
	},
	"motif": {
		Arm:           loomcli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: loomcli.BootstrapVerb,
	},
	shedrun.RecipeArras: {
		Arm:           loomcli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: loomcli.BootstrapVerb,
	},
	"batten": {
		Arm:           battencli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: battencli.BootstrapVerb,
		RefuseSeedAt:  battencli.RefuseUnlessPrime,
	},
	"darn": {
		Arm:           loomcli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: loomcli.BootstrapVerb,
	},
	"pawl": {
		Arm:           loomcli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: loomcli.BootstrapVerb,
	},
	"sampler": {
		Arm:           loomcli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: loomcli.BootstrapVerb,
	},
	shedrun.RecipeRaddle: {
		Arm:           loomcli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: loomcli.BootstrapVerb,
	},
	shedrun.RecipeHardener: {
		Arm:           loomcli.ArmAt,
		Verbs:         []string{"run", "step", "status", "pause", "goto"},
		BootstrapVerb: loomcli.BootstrapVerb,
	},
}

// lookup returns the entry for the recipe name.
func lookup(name string) (entry, error) {
	e, ok := recipes[name]
	if !ok {
		return entry{}, fmt.Errorf("shedcli: unknown recipe %q; available recipes: %v", name, shedrun.RecipeNames())
	}
	return e, nil
}
