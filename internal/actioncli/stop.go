// stop.go builds the stop verb, which ends the running script of an action on this machine.

package actioncli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/actionengine"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// stopCommand builds the verb that stops a running action.
func stopCommand() *cobra.Command {
	return &cobra.Command{
		Use:         "stop <slug>",
		Short:       "stop a running action: end its script, so it settles as failed",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `stop ends the script of a running action, with every process below it, and
frees the locks its run holds. The prime's dobby then settles the action as
failed, naming who stopped it. What the script had already done stays done.

It runs on the machine the action runs on, and refuses an action whose run has
already ended. The operator and an orch may stop an action; a run's agent is
refused.

Example:
  lym action stop ship-release`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			if clihelp.ShouldAbort(ctx) {
				return nil
			}
			prime, err := hubPrime(ctx)
			if err == nil {
				err = stopAction(prime, args[0], os.Getenv(agentname.StrandNameEnv))
			}
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"action": args[0],
				"note":   "the prime's dobby settles the action as failed on its next tick",
			}))
			return nil
		},
	}
}

// stopAction stops the running action slug of prime's hub for the session strand, empty for the operator.
func stopAction(prime *lymcwd.Location, slug, strand string) error {
	caller := strand
	switch {
	case strand == "":
		caller = hubevents.ActorOperator
	case !creelengine.IsOrchStrand(strand):
		return fmt.Errorf("the session %s cannot stop the action %q: only the operator and an orch stop an action; way forward: ask the orch to stop it", strand, slug)
	}
	reading, err := readBoard(prime)
	if err != nil {
		return err
	}
	return actionengine.Stop(reading, runsDir(prime), slug, caller, func(runID string, runner proc.TreeRecord) error {
		// Each of the two ends the runner on the systems where the other does nothing: the job on Windows alone.
		if _, err := proc.TerminateNamedJob(jobName(slug, runID)); err != nil {
			return err
		}
		_, err := runproc.EndRecord(fabriclayout.RunProcDir(prime.HubPath), runproc.HubOwner, runner.PID, os.Getpid())
		return err
	})
}
