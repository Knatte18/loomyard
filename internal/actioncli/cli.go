// cli.go builds the `lym action` group and its hidden runner verb, and resolves the prime both verbs work on.

package actioncli

import (
	"context"
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// The group and the verb a runner is started with.
const (
	groupName  = "action"
	runnerVerb = "run"
)

// runnerWayForward ends a refusal of the runner verb.
const runnerWayForward = "; way forward: leave the run to the prime's dobby, which settles it, and release the action again once it has"

// Command returns the cobra command for `lym action`.
func Command() *cobra.Command {
	group := &cobra.Command{
		Use:   groupName,
		Short: "stop the running script of a board action",
		Long: `action stops the script of a running board action. The prime's dobby starts
those scripts in the prime, one at a time, once an action is released and what it
waits on is done. File, release and follow an action with the lym board verbs; the
scripts are those of action.scripts.`,
		RunE: clihelp.GroupRunE,
	}
	group.AddCommand(stopCommand(), runnerCommand())
	return group
}

// runnerCommand builds the hidden verb that is the detached runner of one run.
func runnerCommand() *cobra.Command {
	return &cobra.Command{
		Use:         runnerVerb + " <slug> <run-id>",
		Short:       "run one started action's script in the prime and record how it ended",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `run is the detached runner of one run of an action's script, started by the
prime's dobby, never by hand. It takes the land lock and then the parent lock of
the prime's branch, brings the prime level with origin, runs the script and
records the outcome beside the script's log. It writes no board: the dobby reads
the outcome and settles the action. A run already claimed is refused, and a run
the board no longer names ends without its script.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runRunner(cmd.Context(), cmd.OutOrStdout(), args[0], args[1]))
			return nil
		},
	}
}

// hubPrime returns the prime of the hub that holds the working directory of ctx.
func hubPrime(ctx context.Context) (*lymcwd.Location, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, err
	}
	here, err := lymcwd.ResolveWithin(cwd)
	if err != nil {
		return nil, err
	}
	return hubgeom.PrimeOfHub(here.HubPath)
}

// runRunner runs the run runID of the action slug in this process and returns the exit code.
func runRunner(ctx context.Context, out io.Writer, slug, runID string) int {
	prime, err := hubPrime(ctx)
	if err != nil {
		return output.Err(out, err.Error()+runnerWayForward)
	}
	processes, record := fabriclayout.RunProcDir(prime.HubPath), runproc.SelfRecord(runproc.RoleActionRunner)
	if err := runproc.Register(processes, runproc.HubOwner, record); err != nil {
		return output.Err(out, err.Error()+runnerWayForward)
	}
	defer func() {
		if err := runproc.Remove(processes, runproc.HubOwner, record); err != nil {
			logger.Warn("actioncli: the runner's process record was not removed", "action", slug, "error", err)
		}
	}()
	leaveStarterScope(slug)
	if err := hubRunner(prime, slug, runID).Execute(ctx); err != nil {
		return output.Err(out, err.Error()+runnerWayForward)
	}
	return output.Ok(out, map[string]any{"action": slug, "run": runID})
}
