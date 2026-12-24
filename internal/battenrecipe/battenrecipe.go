// battenrecipe.go builds the batten Shed from the embedded batten recipe.
// It also projects that recipe's routing without building a Shed.

package battenrecipe

import (
	"fmt"

	"github.com/Knatte18/loomyard/contracts/recipes"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
)

// New parses recipes.BattenRecipe, builds it against env, and returns a *shedengine.Shed
// carrying the built []shedengine.ProducerDef plus paths' fields.
//
// New runs no reachability check, which is for authoring time only.
// A resumed run legitimately starts mid-graph, so reachability from the entry is the wrong question in production.
//
// New performs no nil-guard or absolute-path check of its own on any Env field.
//
// New checks no coherence between env and paths.
func New(env shedrecipe.Env, paths shedbuild.ShedPaths) (*shedengine.Shed, error) {
	shed, err := shedbuild.NewShed(recipes.BattenRecipe, env, paths)
	if err != nil {
		return nil, fmt.Errorf("battenrecipe: %w", err)
	}

	return shed, nil
}

// Routing projects the embedded batten recipe's routing without building any engine.
// Routing.MaxBounces is left 0.
func Routing() (shedengine.Routing, error) {
	routing, err := shedbuild.RoutingOf(recipes.BattenRecipe)
	if err != nil {
		return shedengine.Routing{}, fmt.Errorf("battenrecipe: %w", err)
	}

	return routing, nil
}
