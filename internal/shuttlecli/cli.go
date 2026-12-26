// cli.go builds the cobra command tree for the shuttle module.
// The parent "shuttle" command resolves geometry, config and engines once per invocation, for its verbs to share.

package shuttlecli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/shuttleparity"
	"github.com/spf13/cobra"
)

// strandResolver resolves a strand name to the guid of the one strand it addresses.
type strandResolver interface {
	ResolveStrandGUID(name string) (string, error)
}

// shuttleCLI is the receiver every shuttle verb hangs off of;
// runner, reed, cfg, anchorPath and engines are populated by PersistentPreRunE.
// The read-only verbs read through cfg, anchorPath and engines directly.
type shuttleCLI struct {
	runner *shuttleengine.Runner
	// reed resolves the calling strand's name to its guid.
	reed       strandResolver
	cfg        shuttleengine.Config
	anchorPath string
	engines    shuttleengine.EngineSet
	// reedGeometry is the worktree's reed geometry.
	reedGeometry reedengine.Geometry
	// configDirs are the config layers both configs load from, set by PersistentPreRunE.
	configDirs configengine.Dirs
	// manifestReport prepares the named seat on each engine for the current worktree and compares the manifests.
	// PersistentPreRunE sets it.
	manifestReport func(name string) (shuttleparity.ManifestReport, error)
}

// Command returns the cobra command tree for the shuttle module.
// Its verbs share one resolution of geometry and engines, with the exceptions below.
// The group command itself skips it and requires no git repository.
// The await verb skips it too and needs no hub, reading only the keep-warm config inside a git worktree.
// So do the hidden hook-batching, hook-edit, hook-ask-end and hook-fork-target verbs.
// So do hook-python-allowed, which resolves its own config, and hook-web, which resolves its own hub.
// The await-forks verb resolves from anywhere under the anchored directory or in the records sibling,
// because a session's harness can move its cwd there.
// The other verbs that share the resolution, such as manifest, run and open, take the strict cwd gate.
func Command() *cobra.Command {
	c := &shuttleCLI{}

	parent := &cobra.Command{
		Use:   "shuttle",
		Short: "run one LLM agent over the file contract via a swappable engine",
		Long: `shuttle drives one LLM agent through a single run: a prompt goes in, the
agent's output files (the file contract) and a classified outcome
(done/died/timeout) come out. The provider itself is swappable behind
an engine seam (Claude Code today) so the run loop and CLI never depend on
provider specifics.`,
		// RunE is set so that bare "lym shuttle" lists subcommands
		// and "lym shuttle bogus" emits a JSON error envelope instead of falling through to cobra's plain-text help.
		RunE: clihelp.GroupRunE,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// The bare listing and the unknown-subcommand error of the shuttle group command
			// must not require a git repository.
			if cmd.Name() == "shuttle" || cmd.Name() == awaitVerb || cmd.Name() == shuttleengine.BatchingHookVerb || cmd.Name() == shuttleengine.EditHookVerb || cmd.Name() == shuttleengine.AskEndHookVerb || cmd.Name() == shuttleengine.PythonAllowedHookVerb || cmd.Name() == shuttleengine.WebHookVerb || cmd.Name() == shuttleengine.ForkTargetHookVerb {
				return nil
			}

			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}

			resolve := lymcwd.Resolve
			if cmd.Name() == awaitForksVerb {
				resolve = lymcwd.ResolveWithin
			}
			layout, err := resolve(cwd)
			if err != nil {
				// Add no prefix: lymcwd.Resolve's error is itself the "not a git repository" sentinel,
				// and a prefix of that text would double it.
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}

			// Both configs must be anchored at layout.AnchorPath(), the worktree the operator is standing in,
			// never at WorktreeRoot or any fabric sibling.
			shuttleCfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(layout), "shuttle")
			if err != nil {
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}

			reedCfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(layout), "reed")
			if err != nil {
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}

			reedGeom, err := hubgeom.ReedGeometry(layout)
			if err != nil {
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}
			access, err := shuttleengines.Access(shuttleengines.AccessSpec{
				ReedConfig:    reedCfg,
				ReedGeometry:  reedGeom,
				ShuttleConfig: shuttleCfg,
				Dirs:          fabricengine.ConfigDirs(layout),
				Worktree:      hubgeom.EngineWorktree(layout),
			})
			if err != nil {
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}
			c.cfg, c.anchorPath, c.engines, c.reed, c.reedGeometry = shuttleCfg, reedGeom.AnchorPath, access.Engines, access.Reed, reedGeom
			c.runner = access.Runner
			pauseGeom, err := hubgeom.PauseGeometry(layout)
			if err != nil {
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}
			c.runner.SetPause(pauseGeom)
			c.configDirs = fabricengine.ConfigDirs(layout)
			c.manifestReport = func(name string) (shuttleparity.ManifestReport, error) {
				return manifestReportOf(layout, c.cfg, c.configDirs, name)
			}
			return nil
		},
	}

	parent.AddCommand(c.runCmd(), c.openCmd(), c.agentCmd(), c.manifestCmd(), c.stateCmd(), c.awaitCmd(), c.awaitForksCmd(), hookBatchingCmd(), hookEditCmd(), hookAskEndCmd(), hookPythonAllowedCmd(), hookWebCmd(), hookForkTargetCmd())

	return parent
}
