// manifest.go implements the `manifest` shuttle verb.
// It prints what each engine would give one seat's session.
// It fails when the Codex manifest lacks an item of Claude's.

package shuttlecli

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/shuttleparity"
	"github.com/spf13/cobra"
)

// manifestStandInSlug is the task slug the seats' agent names are formed with: the verb runs under no task.
const manifestStandInSlug = "task"

// manifestMissingWayForward ends the refusal of a seat whose Codex manifest lacks an item of Claude's.
const manifestMissingWayForward = shuttleparity.MissingItemWayForward + ", and run no Codex bench of this seat until the verb passes"

// manifestCmd builds the `manifest` subcommand, which prints both engines' manifests for one seat of the seat catalog.
func (c *shuttleCLI) manifestCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "manifest <seat>",
		Short:       "print what each engine gives one seat's session, and fail when Codex lacks an item of Claude's",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to check that an agent is given the same instructions, skills and guards whichever engine runs it.

It prints each engine's manifest for the named seat of the seat catalog, one item
per skill, passage, instruction file, guard, hook and directive. A compared item
of Claude's that Codex lacks is named as <channel> <key>, and the exit is non-zero.
A seat an engine cannot start, such as a fork seat on Codex, is compared too;
that engine's unmet requirements are listed and never fail the verb.

It starts no session and runs no plugin hook or sandbox probe. Outside its
temporary directory it writes only the Codex home's links, trust record and
config.toml. Plugin contexts are listed as unrun: only a run's record says
whether one was delivered. The developer-instructions size check leaves them out,
so a seat it passes can still be refused at launch.

Example:
  lym shuttle manifest darn`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			result, err := c.manifestReport(args[0])
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			fields := manifestFields(result)
			if len(result.Missing) > 0 {
				missing := make([]string, len(result.Missing))
				for i, item := range result.Missing {
					missing[i] = fmt.Sprintf("%s %s", item.Channel, item.Key)
				}
				message := fmt.Sprintf("the %s manifest of seat %s lacks %s; %s", shuttleparity.ComparedEngine, result.Seat, strings.Join(missing, ", "), manifestMissingWayForward)
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, message, fields))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			return nil
		},
	}
}

// manifestFields returns the fields the verb prints for result.
// Each manifest is printed without its stored verdict: the verdict is the missing list alone,
// and the plugin contexts are listed unrun by engine.
func manifestFields(result shuttleparity.ManifestReport) map[string]any {
	manifests := make(map[string]shuttleengine.Manifest, len(result.Manifests))
	unrun := map[string][]string{}
	for engine, manifest := range result.Manifests {
		for _, item := range manifest.Omitted() {
			unrun[engine] = append(unrun[engine], fmt.Sprintf("%s %s", item.Channel, item.Key))
		}
		manifest.Verdict = nil
		manifests[engine] = manifest
	}
	missing := make([]string, len(result.Missing))
	for i, item := range result.Missing {
		missing[i] = fmt.Sprintf("%s %s", item.Channel, item.Key)
	}
	unmet := map[string][]string{}
	for engine, requirements := range result.Unmet {
		for _, requirement := range requirements {
			unmet[engine] = append(unmet[engine], string(requirement))
		}
	}
	return map[string]any{"seat": result.Seat, "manifests": manifests, "missing": missing, "unrun": unrun, "unmet": unmet}
}

// manifestEngines builds the engine set the verb prepares seats on, for the config layers of dirs.
// A Prepare on the set runs no plugin hook or sandbox probe:
// each plugin context is listed unrun, and the sandbox setting is the mode codex.yaml configures.
func manifestEngines(cfg shuttleengine.Config, dirs configengine.Dirs) (shuttleengine.EngineSet, error) {
	return shuttleengines.NewWithSeams(cfg, dirs, shuttleengines.LaunchSeams{RunHook: shuttleparity.UnrunHooks, SandboxProbe: shuttleparity.ConfiguredSandbox})
}

// manifestReportOf prepares the seat called name on both engines for the worktree layout resolves to,
// and returns the comparison of their manifests.
func manifestReportOf(layout *lymcwd.Location, cfg shuttleengine.Config, dirs configengine.Dirs, name string) (shuttleparity.ManifestReport, error) {
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return shuttleparity.ManifestReport{}, fmt.Errorf("load the model registry: %w", err)
	}
	shortname, found := fabricengine.ReadShortname(fabriclayout.BoltDir(layout.HubPath))
	if !found {
		return shuttleparity.ManifestReport{}, fmt.Errorf("the hub records no shortname; way forward: record one with `lym fabric shortname <shortname>`")
	}
	parentName, err := agentname.Format(shortname, "", agentname.RoleOrch)
	if err != nil {
		return shuttleparity.ManifestReport{}, err
	}
	engines, err := manifestEngines(cfg, dirs)
	if err != nil {
		return shuttleparity.ManifestReport{}, err
	}
	env := shuttleparity.SeatEnv{
		StencilsDir: fabriclayout.StencilsDir(layout.HubPath),
		SpecsDir:    fabriclayout.SpecsDir(layout.HubPath),
		Registry:    registry,
		Location:    layout,
		Dirs:        dirs,
		Shortname:   shortname,
		Slug:        manifestStandInSlug,
		ParentName:  parentName,
	}
	return shuttleparity.Report(env, name, engines, cfg)
}
