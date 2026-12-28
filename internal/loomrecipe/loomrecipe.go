// loomrecipe.go holds New, which builds the embedded loom recipe a name selects against a caller-supplied shedrecipe.Env,
// and Routing, which projects such a recipe's routing.

package loomrecipe

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
)

// New returns the Shed of the embedded loom recipe the name selects, its blocks expanded,
// built against env and carrying the path fields of paths.
// An empty name reads as the tapestry recipe.
// The env.Preflight and env.Cwd roots must be absolute for a preflight row.
//
// A review segment is a segment holding a Bouncer row.
// Every row of a review segment has env.Segments[segment].MaxBounces as its MaxBounces.
// The recipe declares no max_bounces on those rows; the budget comes from loom.yaml.
// In a segment whose budget is 0, the Bouncer settles approved at once.
//
// In a recipe whose verify_source is tree_scope, env.DarnVerifyAttempts, the `darn.verify_attempts`,
// applies to the verify gate of the build row and of the Code-Review segment's BurlerFix row.
func New(recipe string, env shedrecipe.Env, paths shedbuild.ShedPaths) (*shedengine.Shed, error) {
	// env and paths each hold the status paths, and Shed reads those of paths.
	// A divergent fill would let Shed persist its status to one file while a row reads another,
	// which surfaces as a broken resume rather than as any error.
	// Only here are both copies visible at once.
	if err := checkStatusPaths(env, paths); err != nil {
		return nil, err
	}

	parsed, err := parseEmbeddedRecipe(recipe)
	if err != nil {
		return nil, err
	}
	if parsed.Contract != loomContract {
		return nil, fmt.Errorf("loomrecipe: recipe %q does not declare contract: %s; way forward: drive the recipe with \"lym batten\"", recipe, loomContract)
	}

	gatedRows := verifyGatedRows(parsed)
	if len(gatedRows) > 0 {
		if err := checkVerifyAttempts(env.DarnVerifyAttempts); err != nil {
			return nil, err
		}
	}
	segments := reviewSegments(parsed)
	budgets, err := segmentBudgets(segments, env, loomSegmentTableWayForward)
	if err != nil {
		return nil, err
	}
	for _, row := range gatedRows {
		if err := applyVerifyAttempts(&parsed, row, env.DarnVerifyAttempts); err != nil {
			return nil, err
		}
	}
	stampZeroRounds(&parsed, segments, budgets)

	// Reachability is checked at authoring time only:
	// a resumed run legitimately starts mid-graph, so reachability from the entry is the wrong question at run time.
	shed, err := shedbuild.NewShedFrom(parsed, env, paths)
	if err != nil {
		return nil, fmt.Errorf("loomrecipe: %w", err)
	}

	applyReviewBudget(shed.Producers, segments, budgets)

	return shed, nil
}

// loomSegmentTableWayForward is the way forward of a loom review segment missing from the wiring.
const loomSegmentTableWayForward = "add the segment's row to the loom wiring's segment-to-perch table"

// checkStatusPaths refuses an env whose status and status-lock paths differ from paths' copies of them.
func checkStatusPaths(env shedrecipe.Env, paths shedbuild.ShedPaths) error {
	if env.StatusPath != paths.StatusPath {
		return fmt.Errorf("loomrecipe: env.StatusPath %q != paths.StatusPath %q", env.StatusPath, paths.StatusPath)
	}
	if env.StatusLockPath != paths.StatusLockPath {
		return fmt.Errorf("loomrecipe: env.StatusLockPath %q != paths.StatusLockPath %q", env.StatusLockPath, paths.StatusLockPath)
	}

	return nil
}

// Routing returns the routing of the embedded recipe the name selects, with its blocks expanded.
// It builds no engine, so progress can be computed without building a Shed.
// Routing.MaxBounces is left 0.
// An empty name reads as the tapestry recipe.
//
// Every row of a review segment carries the budget for its segment as its MaxBounces,
// so the routing never reports the engine default for a review row.
// The exception is a zero-round segment, whose rows carry MaxBounces 0,
// which progress reporting reads as shedengine's inherited budget.
func Routing(recipe string, budgets map[string]int) (shedengine.Routing, error) {
	parsed, err := parseEmbeddedRecipe(recipe)
	if err != nil {
		return shedengine.Routing{}, err
	}
	routing := shedbuild.RoutingFrom(parsed)

	segments := reviewSegments(parsed)
	if err := checkSegmentBudgets(segments, budgets, loomSegmentTableWayForward); err != nil {
		return shedengine.Routing{}, err
	}
	applyReviewBudget(routing.Producers, segments, budgets)

	return routing, nil
}

// segmentBudgets maps each review segment of segments to its MaxBounces in env.Segments.
// wayForward tells how to add a segment that env.Segments lacks.
func segmentBudgets(segments map[string]string, env shedrecipe.Env, wayForward string) (map[string]int, error) {
	budgets := make(map[string]int, len(segments))
	for segment := range segments {
		settings, ok := env.Segments[segment]
		if !ok {
			return nil, fmt.Errorf("loomrecipe: review segment %q has no Env.Segments entry; way forward: %s", segment, wayForward)
		}
		if settings.MaxBounces < 0 {
			return nil, negativeBudgetError(segment, settings.MaxBounces, settings.MaxBouncesKey, settings.ConfigFile)
		}
		budgets[segment] = settings.MaxBounces
	}

	return budgets, nil
}

// checkSegmentBudgets refuses a review segment of segments that budgets lacks, naming the segment and wayForward.
// It also refuses a negative entry, naming the segment.
func checkSegmentBudgets(segments map[string]string, budgets map[string]int, wayForward string) error {
	for segment := range segments {
		budget, ok := budgets[segment]
		if !ok {
			return fmt.Errorf("loomrecipe: review segment %q has no budget entry; way forward: %s", segment, wayForward)
		}
		if budget >= 0 {
			continue
		}

		return fmt.Errorf("loomrecipe: bounce budget of review segment %q = %d; want 0 or more; way forward: set the perch's %s or %s in loom.yaml, %s in motif.yaml for the discussion perch, or %s in arras.yaml for the plan perch",
			segment, budget,
			loomengine.PerchBudgetKeyName("<perch>"),
			loomengine.RunBudgetKeyName(),
			loomengine.PerchBudgetKeyName(loomengine.PerchDiscussion),
			loomengine.PerchBudgetKeyName(loomengine.PerchPlan))
	}

	return nil
}

// negativeBudgetError returns the error that refuses a negative budget of segment,
// naming the config key and file it resolved from.
func negativeBudgetError(segment string, budget int, key, file string) error {
	return fmt.Errorf("loomrecipe: bounce budget of review segment %q = %d from %s in %s; want 0 or more; way forward: set %s in %s", segment, budget, key, file, key, file)
}

// reviewSegments maps each segment of the expanded recipe that holds a Bouncer row to that Bouncer row's name.
func reviewSegments(recipe shedbuild.Recipe) map[string]string {
	segments := map[string]string{}
	for _, row := range recipe.Producers {
		if row.Engine == bouncerEngine && row.Segment != "" {
			segments[row.Segment] = row.Name
		}
	}

	return segments
}

// applyReviewBudget sets MaxBounces on every producer of a review segment, to that segment's budget.
// budgets must already be checked to hold every key of segments.
func applyReviewBudget(producers []shedengine.ProducerDef, segments map[string]string, budgets map[string]int) {
	for i := range producers {
		if _, ok := segments[producers[i].Segment]; !ok {
			continue
		}
		producers[i].MaxBounces = budgets[producers[i].Segment]
	}
}

// stampZeroRounds sets zero_rounds on the Bouncer row of every review segment whose budget is 0.
// A stamped Bouncer settles approved at once.
func stampZeroRounds(recipe *shedbuild.Recipe, segments map[string]string, budgets map[string]int) {
	for segment, bouncer := range segments {
		if budgets[segment] != 0 {
			continue
		}
		for i := range recipe.Producers {
			if recipe.Producers[i].Name != bouncer {
				continue
			}
			if recipe.Producers[i].Config == nil {
				recipe.Producers[i].Config = map[string]any{}
			}
			recipe.Producers[i].Config["zero_rounds"] = true
		}
	}
}
