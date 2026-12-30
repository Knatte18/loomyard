// reset.go implements the `reset` weaver verb and its envelope.

package weavercli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// resetCmd builds the `reset` subcommand.
func (c *weaverCLI) resetCmd() *cobra.Command {
	var stopStrands bool
	cmd := &cobra.Command{
		Use:         "reset",
		Short:       "start the weaver run over from its start commit and the plan it started with",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to abandon a stopped Weaver run's work and run its plan again from the start.

It moves the task branch back to the
run's start commit, discarding the uncommitted changes the run left. The commits
above the start leave the branch but stay under a local tag on its old tip,
set-aside/<slug>/<short sha>. It restores the plan directory to its content when the run began,
renames the run record under a UTC-stamped name inside _lym/weaver/, clears the
run's scratch files but its locks, and commits the plan restore and the
archived record together.

It refuses, changing nothing, while the row's run lock is held (wait for the row
to stop, or pause it with "lym loom pause --after" the implementer row), while a
merge is in progress, and while a tracked path the run did not leave is
uncommitted (commit it, which the tag then keeps, or restore it with
"lym loom undo <path>" and then "git add -- <path>").

A strand of the run that is still live refuses the reset. --stop-strand stops
the strands the reset finds by the output files of this run's recorded attempts
and fixers, and nothing else. Once it has stopped one, every tracked path left
uncommitted counts as the run's own and is discarded with the reset. A reset
that failed or was killed is finished by running it again. Do that before
running the row, which refuses only while the old run's batches are still
recorded.

The envelope carries start_sha, kept_tag, plan_commit and archived, and finished
when the call only completed an earlier reset's commit. kept_tag is the tag on
the old tip, empty when this call dropped no commit; after a reset that failed or
was killed, the earlier tag is listed by "git tag --list 'set-aside/<slug>/*'".

Example:
  lym weaver reset
  lym weaver reset --stop-strand`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			deps, err := c.resetDepsFor(c.loc)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			clihelp.SetExit(ctx, c.runReset(out, deps, stopStrands))
			return nil
		},
	}
	cmd.Flags().BoolVar(&stopStrands, "stop-strand", false, "stop the live strands of this run's recorded attempts and fixers instead of refusing over them")
	return cmd
}

// resetVerb resets the run and prints one envelope.
// A reset that went through is ok with the fields of its result.
// A refusal or a failure is an error envelope carrying the error text.
func resetVerb(out io.Writer, deps weaverengine.ResetDeps, stopStrands bool) int {
	result, err := weaverengine.Reset(deps, stopStrands)
	if err != nil {
		return output.Err(out, err.Error())
	}
	archived := result.Archived
	if archived == nil {
		archived = []string{}
	}
	return output.Ok(out, map[string]any{
		"start_sha":   result.StartSHA,
		"kept_tag":    result.KeptTag,
		"plan_commit": result.PlanCommit,
		"archived":    archived,
		"finished":    result.Finished,
	})
}
