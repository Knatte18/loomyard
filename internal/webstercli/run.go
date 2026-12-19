// run.go implements the `run` webster verb: it maps websterengine.Run's outcome onto the run-level
// backstop fabric commit and the CLI envelope.
// ErrRunBusy skips the fabric sync entirely.
// The losing call touched nothing.
// Syncing would commit the winner's in-flight partial state under a misleading label.
// Every other exit runs the backstop fabric commit before its envelope, success or error.
// That includes ErrFingerprintMismatch and the distinct MasterDied and MasterTimeout errors.
// Completed batches' artifacts must not strand uncommitted.
package webstercli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/spf13/cobra"
)

// runDeps assembles the websterengine.RunDeps from the CLI's wiring.
func (c *websterCLI) runDeps() websterengine.RunDeps {
	return websterengine.RunDeps{
		Starter:      c.masterStarter,
		Stopper:      c.runner,
		Engines:      c.engines,
		ShuttleCfg:   c.shuttleCfg,
		Roles:        c.roles,
		Config:       c.cfg,
		Batcher:      c.batcher,
		Geom:         c.geom,
		RefMatcher:   c.refMatcher,
		ReadOnly:     fabricengine.IsReadOnlyCommand,
		FrictionDir:  c.frictionDir,
		ParentBranch: c.parentBranch,

		LanguageSkills:   c.languageSkills,
		InstructionFiles: c.instructionFiles,
	}
}

// RunAndSync runs webster's run of the hub worktree at location, as `lym webster run` does in a fresh process.
// It then commits the run's records through fabric once the run ends.
// It wires the engine stack for location's anchor with no flag set and runs it.
// It syncs under the label `run <outcome>`, or `run ERROR` when the run failed.
// A run refused as busy touched nothing, so it skips the sync and returns the refusal.
// It answers the run's result and an error: the run's own error or the sync's, each carrying a way forward.
// When both fail, the run's error names the sync failure additionally.
// A wiring error is returned as is.
func RunAndSync(location *lymcwd.Location) (websterengine.RunResult, error) {
	c := &websterCLI{}
	if err := c.wire(location, preflight.ModeHub, location.AnchorPath(), "", "", ""); err != nil {
		return websterengine.RunResult{}, err
	}
	result, _, err := c.runAndSync(websterengine.RunOptions{})
	return result, err
}

// runAndSync runs webster's run with options over the wired receiver, then commits the run's records through fabric.
// It answers the run's result, whether the fabric commit took, and the failure of the run or of the sync.
// A run refused as busy touched nothing, so it skips the sync and returns the refusal.
func (c *websterCLI) runAndSync(options websterengine.RunOptions) (websterengine.RunResult, bool, error) {
	result, runErr := websterengine.Run(c.runDeps(), options)
	if errors.Is(runErr, websterengine.ErrRunBusy) {
		return result, false, runErr
	}
	outcomeLabel := "ERROR"
	if runErr == nil {
		outcomeLabel = result.Outcome
	}
	committed, syncErr := fabricSync(c.openFabric, c.anchorRel, c.syncOptions, fmt.Sprintf("run %s", outcomeLabel))
	if runErr != nil {
		if syncErr != nil {
			return result, committed, fmt.Errorf("%w (additionally, the fabric sync failed: %v; %s)", runErr, syncErr, fabricSyncWayForward)
		}
		return result, committed, runErr
	}
	if syncErr != nil {
		return result, committed, fmt.Errorf("webster: run finished (%s) but the fabric sync failed: %w; %s", result.Outcome, syncErr, fabricSyncWayForward)
	}
	return result, committed, nil
}

func (c *websterCLI) runCmd() *cobra.Command {
	var fresh bool

	cmd := &cobra.Command{
		Use:         "run",
		Short:       "spawn or resume Master and block until the plan reaches a terminal outcome",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `run takes the webster run-level lock, runs the automatic plan-validation
gate (including the zero-batch pre-flight refusal), checks the on-disk
plan's fingerprint against state.json's recorded one (refusing on a mismatch
with a message naming its way forward: the reset-to-start route, or rebaseline
for an edit it accepts; --fresh archives the stale
state and reports and starts over on that mismatch, or while audit findings
are pending: it discards them, with a warning each, once their suspect paths
match the run's start commit, and refuses while any differs, while HEAD is
not the run's start commit, or while a pending plan path differs from the
plan the run recorded (restore it with "lym webster restore-plan"); with an
unchanged plan and nothing pending --fresh is a no-op and the run RESUMES
from state.json, so a fully-completed plan re-reports done without
re-driving anything -- force a from-scratch re-run of an unchanged plan by
editing the plan or archiving _lym/webster/state.json aside by hand), refuses
a run whose batch is at a dead end (a dead recovery with no retry, or its
recoveries spent), naming the batch-start reset, archives any stale
outcome.yaml/summary.md,
spawns a fresh Master session via shuttle (fork-authorized, never resumed),
and blocks until Master writes its own outcome.yaml and summary.md
(done/stuck) or the shuttle spawn itself ends died/timed-out. Every
exit except a "run is already in progress" refusal (another
"lym webster run" already owns the run -- this call touched nothing) runs
a backstop fabric commit before printing its envelope, so a run that ends in
error still leaves its completed batches' artifacts committed.

Example:
  lym webster run
  lym webster run --fresh`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}

			// Master types its verbs flagless in both modes and resolves the default plan directory.
			// A run over a --plan-dir override would boot a session whose in-pane verbs refuse against a plan they cannot see.
			// Refuse here, before any substrate boots; the recourse is the default location.
			// Every other verb keeps honoring the override.
			if c.planDirOverridden {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("webster: run cannot spawn Master over a --plan-dir override: Master's own in-pane verbs are flagless and resolve the default plan directory; place the plan at %s and re-run without --plan-dir", c.planDirDefault)))
				return nil
			}

			if tenting.Inside() && c.runner != nil && c.runner.Brokered() {
				return c.runTented(cmd, fresh)
			}

			// Standalone mode boots its own reed session here, idempotently.
			// Nothing else can boot it: `lym reed up` is hub-only.
			// AddStrand self-heals a cold worktree on its own, so this boot is not the only guard against a dead-end spawn.
			// The boot stays an explicit early step, so a failure surfaces here with its own envelope-reportable error.
			// It runs at a controlled point, not wherever AddStrand is first called.
			// Nil in hub mode, where the session is managed by the operator or loom.
			if c.reedUp != nil {
				if err := c.reedUp(); err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("webster: bring up the standalone reed session: %v; way forward: transient, re-run `lym webster run`", err)))
					return nil
				}
			}

			result, committed, err := c.runAndSync(websterengine.RunOptions{Fresh: fresh})
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"outcome":         result.Outcome,
				"stuck_reason":    result.StuckReason,
				"batches_done":    result.BatchesDone,
				"summary_title":   result.SummaryTitle,
				"fabricCommitted": committed,
				"warnings":        result.Warnings,
			}))
			return nil
		},
	}

	cmd.Flags().BoolVar(&fresh, "fresh", false, "archive the stale state.json and reports dir and start a fresh run on a plan-fingerprint mismatch; also discards pending audit findings once their suspect paths match the run's start commit, and refuses while any differs, while HEAD is not the run's start commit, or while a pending plan path differs from the plan the run recorded")

	return cmd
}
