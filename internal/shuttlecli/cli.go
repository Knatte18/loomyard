// cli.go builds the cobra command tree for the shuttle module.
// The parent "shuttle" command carries a PersistentPreRunE that resolves cwd -> layout -> shuttle
// config -> reed config -> the reed access seam exactly once per invocation.
// The seam gives the reed, the engines and the runner to a receiver every verb (run.go, open.go, state.go) closes over.
// No subcommand therefore re-resolves geometry, config, or engine construction itself.
// The verbs are run, open, agent, manifest and the read-only state, which lists the session state of each running run.
// agent, implemented in agent.go, starts the operator's agent session from the worktree's reed geometry.
// The read-only manifest, which prints what each engine gives one seat's session, is implemented in manifest.go.
// The read-only await, the capped wait on one or more files, is implemented in await.go.
// The read-only await-forks, the capped wait until the calling session's forks have finished, is implemented in awaitforks.go.
// await-forks resolves its geometry from anywhere under the anchored directory or in the records sibling.
// A session's harness can move its cwd there; every other verb takes the strict cwd gate.
// await is the verb that skips the resolution and needs no hub; it reads only the keep-warm config, and only inside a git worktree.
// The hidden hook-batching, which a session's after-tool-call hook runs, is implemented in hookbatching.go; it skips the resolution too and reads only its hook input and the state file it is told.
// The hidden hook-edit, which a session's after-edit hook runs, is implemented in hookedit.go.
// It skips the resolution too and writes only the edit records file it is told.
// The hidden hook-python-allowed, which a session's python guard hook runs, is implemented in hookpython.go.
// It skips the shared resolution and resolves only the shuttle config, so its exit code alone answers the hook.
// The hidden tenting-set, which a click on reed's tenting switch runs, is implemented in tentingset.go.
// It skips the shared resolution too and resolves only its hub's prime and that prime's shuttle config.

package shuttlecli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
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

// strandResolver resolves a strand name to the guid of the one strand it addresses, refusing an unknown or ambiguous name.
type strandResolver interface {
	ResolveStrandGUID(name string) (string, error)
}

// shuttleCLI is the receiver every shuttle verb hangs off of;
// runner, reed, cfg, anchorPath and engines are populated by PersistentPreRunE.
// The read-only verbs read through cfg, anchorPath and engines directly.
type shuttleCLI struct {
	runner *shuttleengine.Runner
	// reed resolves the calling strand's name to its guid for await-forks.
	reed       strandResolver
	cfg        shuttleengine.Config
	anchorPath string
	engines    shuttleengine.EngineSet
	// reedGeometry is the worktree's reed geometry, whose hub, worktree, entry and parent agent renders into its prompt.
	reedGeometry reedengine.Geometry
	// configDirs are the config layers both configs load from, set by PersistentPreRunE; open resolves its model registry through them.
	configDirs configengine.Dirs
	// manifestReport prepares the named seat on each engine for the current worktree and compares the manifests.
	// PersistentPreRunE sets it.
	manifestReport func(name string) (shuttleparity.ManifestReport, error)
}

// Command returns the cobra command tree for the shuttle module.
// The parent command carries a PersistentPreRunE that resolves geometry and engines, skipping
// resolution when the group command itself is invoked (no git repo required).
// The await verb skips it too and needs no hub, reading only the keep-warm config inside a git worktree.
// So do the hidden hook-batching and hook-edit verbs.
// So do hook-python-allowed, which resolves its own config, and hook-web, which resolves its own hub.
// So does tenting-set, which resolves its own hub's prime.
// The manifest verb takes the strict cwd gate like run and open.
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
		// RunE is set so that bare "lym shuttle" lists subcommands and "lym shuttle bogus" emits a JSON error envelope instead of falling through to cobra's plain-text help.
		RunE: clihelp.GroupRunE,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// Guard: when the shuttle group command itself is invoked (bare
			// listing or unknown-subcommand error path via GroupRunE), skip
			// cwd/layout/config/engine resolution so that neither path
			// requires a git repository to be present.
			if cmd.Name() == "shuttle" || cmd.Name() == awaitVerb || cmd.Name() == shuttleengine.BatchingHookVerb || cmd.Name() == shuttleengine.EditHookVerb || cmd.Name() == shuttleengine.PythonAllowedHookVerb || cmd.Name() == shuttleengine.WebHookVerb || cmd.Name() == reedengine.TentingSetVerb {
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
				// lymcwd.Resolve's error is already self-describing (it
				// IS the "not a git repository" sentinel); pass it through
				// bare rather than doubling that same text on top of it.
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}

			// Both configs are anchored at layout.AnchorPath(), matching reedcli's own
			// resolution: the worktree the operator is actually standing in,
			// never WorktreeRoot or any fabric sibling.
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
				Broker:        creelcli.BrokerDial(layout),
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

	parent.AddCommand(c.runCmd(), c.joinCmd(), c.openCmd(), c.agentCmd(), c.manifestCmd(), c.stateCmd(), c.awaitCmd(), c.awaitForksCmd(), hookBatchingCmd(), hookEditCmd(), hookPythonAllowedCmd(), hookWebCmd(), tentingSetCmd())

	return parent
}
