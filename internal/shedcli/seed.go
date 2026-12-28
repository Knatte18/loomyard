// seed.go implements "lym shed seed", which writes a run's first seed.json.
// It also validates the seed and parses the --param flags.

package shedcli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/spf13/cobra"
)

// parseSeedParams parses raw into a map, each entry a "key=value" pair.
// A nil raw yields a nil map, never an empty one.
func parseSeedParams(raw []string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	params := make(map[string]string, len(raw))
	for _, kv := range raw {
		idx := strings.IndexByte(kv, '=')
		if idx < 0 {
			return nil, fmt.Errorf("shedcli: malformed --param %q; want key=value", kv)
		}
		key := kv[:idx]
		if key == "" {
			return nil, fmt.Errorf("shedcli: malformed --param %q; key must not be empty", kv)
		}
		params[key] = kv[idx+1:]
	}
	return params, nil
}

// seedHereWayForward is the trailing way-forward clause of a "refuses to write here" error.
const seedHereWayForward = "way forward: run \"lym shed seed\" from the worktree the recipe drives, which the cause names"

// seedRules maps a recipe to its own answer to whether a seed for it may be written in a worktree.
// A recipe with no entry may be seeded in every worktree a run is driven from.
var seedRules = map[string]func(location *lymcwd.Location) error{
	shedrun.RecipeBatten: battencli.RefuseUnlessPrime,
}

// writeSeed writes runID's seed at location, naming recipeName and driver.
// A seed names only a recipe this lym knows.
func writeSeed(location *lymcwd.Location, runID, recipeName, driver string, params map[string]string) error {
	// This check runs first: a seed written into fabric's own checkouts lands in a repository no run is driven from.
	// The checkouts are the Board and a pair's other side.
	// The Board's commit stages everything in that checkout, so it would sweep the seed onto its branch.
	if err := fabricengine.RequireDrivableWorktree(location); err != nil {
		return fmt.Errorf("shedcli: seed refuses to write here: %w; %s", err, seedHereWayForward)
	}
	if err := shedrun.ValidateRunID(runID); err != nil {
		return err
	}
	if !slices.Contains(shedrun.RecipeNames(), recipeName) {
		return fmt.Errorf("shedcli: unknown recipe %q; available recipes: %v", recipeName, shedrun.RecipeNames())
	}
	// The recipe's own location rule runs after fabric's:
	// a seed written where the recipe's verbs refuse is one no verb can consume.
	if refuseSeedAt := seedRules[recipeName]; refuseSeedAt != nil {
		if err := refuseSeedAt(location); err != nil {
			return fmt.Errorf("shedcli: seed refuses to write here: %w; %s", err, seedHereWayForward)
		}
	}
	return shedrun.WriteSeed(location, runID, shedrun.Seed{
		Recipe: recipeName,
		Driver: driver,
		Params: params,
	})
}

// newSeedCommand builds "lym shed seed <run-id> --recipe <name> [--driver <name>] [--param k=v]".
// The command needs no existing seed, since it writes the first one.
func newSeedCommand() *cobra.Command {
	var recipeFlag string
	var driverFlag string
	var paramFlags []string

	cmd := &cobra.Command{
		Use:         "seed <run-id> --recipe <name>",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Short:       "write the first seed for a run, naming its recipe, driver, and parameters",
		Long: `seed writes run-id's seed.json, naming the recipe the run's verbs read: those
of "lym batten" for the batten recipe, and those of "lym loom" for every
other one. It starts nothing.

--recipe is required and must name a recipe this lym knows. --driver takes
only "go", its default. --param is repeatable and sets a seed parameter as
key=value.

seed is idempotent against a byte-identical existing seed and refuses a
disagreeing one. A recipe's own bootstrap verb writes the seed it expects
and refuses to start over a disagreeing one, so a pre-seed must match it:
loom's run-id is "self" and its only param is the pair's recorded parent
branch, "parent".

Example:
  lym shed seed some-slug --recipe batten
  lym shed seed self --recipe tapestry --param parent=main`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			runID := args[0]

			params, err := parseSeedParams(paramFlags)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				// lymcwd.Resolve's error is already self-describing (it IS the "not a git
				// repository" sentinel); pass it through bare rather than doubling that same
				// text on top of it.
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			if err := writeSeed(location, runID, recipeFlag, driverFlag, params); err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"run_id": runID,
				"recipe": recipeFlag,
				"driver": driverFlag,
			}))
			return nil
		},
	}

	cmd.Flags().StringVar(&recipeFlag, "recipe", "", "the recipe this run's seed names (required)")
	// A missing --recipe is reported as a JSON envelope, like every other cobra-level validation failure on this tree.
	_ = cmd.MarkFlagRequired("recipe")
	cmd.Flags().StringVar(&driverFlag, "driver", shedrun.DriverGo, `the driver that drives the run; only "go" is taken`)
	cmd.Flags().StringArrayVar(&paramFlags, "param", nil, "a seed parameter as key=value (repeatable)")

	return cmd
}
