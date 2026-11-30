// manifest.go implements the `manifest` shuttle verb.
// The verb prints each engine's launch manifest for a seat with the parity verdict.

package shuttlecli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/shuttleparity"
	"github.com/spf13/cobra"
)

// reportEngines builds the engines a manifest report prepares its launches on, over cfg and dirs.
// Their launches run no plugin hook and no sandbox probe.
func reportEngines(cfg shuttleengine.Config, dirs configengine.Dirs) (shuttleengine.EngineSet, error) {
	return shuttleengines.NewWithSeams(cfg, dirs, shuttleengines.LaunchSeams{
		RunHook:      shuttleparity.UnrunHooks,
		SandboxProbe: shuttleparity.ConfiguredSandbox,
	})
}

// currentWorktreeReport returns the function that reports a seat's launch manifests in the worktree at layout.
// It takes the seats' names from geom and the shuttle config from cfg.
// Its engines run no plugin hook and no sandbox probe.
func currentWorktreeReport(layout *lymcwd.Location, geom reedengine.Geometry, cfg shuttleengine.Config) func(string) (shuttleparity.ManifestReport, error) {
	return func(name string) (shuttleparity.ManifestReport, error) {
		dirs := fabricengine.ConfigDirs(layout)
		registry, err := modelspec.LoadRegistry(dirs)
		if err != nil {
			return shuttleparity.ManifestReport{}, fmt.Errorf("load the model registry: %w", err)
		}
		engines, err := reportEngines(cfg, dirs)
		if err != nil {
			return shuttleparity.ManifestReport{}, err
		}
		slug := geom.NameSlug
		if slug == "" {
			slug = layout.WorktreeName
		}
		return shuttleparity.Report(shuttleparity.SeatEnv{
			StencilsDir: fabricengine.StencilsDir(layout.HubPath),
			SpecsDir:    fabricengine.SpecsDir(layout.HubPath),
			Registry:    registry,
			Location:    layout,
			Dirs:        dirs,
			Shortname:   geom.NameShortname,
			Slug:        slug,
			ParentName:  geom.ParentName,
		}, name, engines, cfg)
	}
}

// manifestCmd builds the `manifest` subcommand.
// It prints each engine's launch manifest for a seat, and fails when the compared engine's lacks a compared item.
func (c *shuttleCLI) manifestCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "manifest <seat>",
		Short:       "print what each engine hands a session of a seat at launch",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Args:        cobra.ExactArgs(1),
		Long: `manifest prepares the named seat's launch on every engine in this worktree and
prints each engine's launch manifest with the parity verdict: the compared items
of the ` + shuttleparity.ReferenceEngine + ` manifest that the ` + shuttleparity.ComparedEngine + ` manifest lacks. It exits non-zero
only for a missing item or a failure to build the report. An engine that cannot
start the seat is named with its unmet requirements, which never fail the verb.
A name that is no seat is refused with the list of seats.

Bounds: it starts no session and runs no plugin hook or sandbox probe. It writes
nothing outside its temporary directory but the Codex home a Codex launch
readies (its links, trust record and config.toml), and keeps no manifest copy.
Plugin contexts are listed by plugin and hook unrun; only a run's record says
whether one was delivered. The developer-instructions size check leaves out
plugin contexts, so a seat it passes can still be refused at a real launch.

Example:
  lym shuttle manifest <seat>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			report, err := c.manifestReport(args[0])
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			unmet := []string{}
			for _, engine := range slices.Sorted(maps.Keys(report.Unmet)) {
				requirements := make([]string, len(report.Unmet[engine]))
				for i, requirement := range report.Unmet[engine] {
					requirements[i] = string(requirement)
				}
				unmet = append(unmet, fmt.Sprintf("engine %s cannot start this seat, unmet: %s", engine, strings.Join(requirements, ", ")))
			}
			missing := make([]string, len(report.Missing))
			for i, item := range report.Missing {
				missing[i] = fmt.Sprintf("%s %s", item.Channel, item.Key)
			}
			fields := map[string]any{
				"seat":      report.Seat,
				"manifests": report.Manifests,
				"missing":   missing,
				"unmet":     unmet,
			}

			if len(missing) > 0 {
				message := fmt.Sprintf("the %s manifest of seat %q lacks %s; way forward: %s, and run no Codex bench of this seat until the verb passes",
					shuttleparity.ComparedEngine, report.Seat, strings.Join(missing, ", "), shuttleparity.MissingItemWayForward)
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, message, fields))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			return nil
		},
	}
}
