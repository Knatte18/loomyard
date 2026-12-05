// stripnotebooks.go implements the `strip-notebooks` loom verb.
// The verb clears the outputs of the notebooks the current change touches.
// It calls `notebooklint.StripChanged`, whose notebooks are the ones the verify gate's notebook lint judges.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/notebooklint"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// stripNotebooksCmd builds the `strip-notebooks` subcommand.
// It rewrites only the notebooks the change touches, and commits nothing.
func (c *loomCLI) stripNotebooksCmd() *cobra.Command {
	var base string

	cmd := &cobra.Command{
		Use:         "strip-notebooks",
		Short:       "clear the outputs and execution counts of the Jupyter notebooks the current change touches",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `strip-notebooks runs notebooklint.StripChanged over the current worktree and
reports the result as one JSON envelope. It clears every code cell's outputs
and execution count in each .ipynb file the working tree changes, committed
or not and untracked files included: against HEAD without --base, and
against that commit with --base. A notebook the change does not touch is
never rewritten, whatever outputs it holds, and a notebook that held none
keeps its bytes. The envelope lists the notebooks it cleared under
"stripped"; commit them afterwards. A changed notebook that is not a
notebook's JSON, or is older than nbformat 4, fails the call before any
notebook is rewritten. A failed
write still lists the notebooks already cleared under "stripped". It takes no
arguments.

Example:
  lym loom strip-notebooks
  lym loom strip-notebooks --base 1a2b3c4`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			stripped, err := notebooklint.StripChanged(c.env.WorktreeRoot, base)
			if err != nil {
				if stripped == nil {
					stripped = []string{}
				}
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "loom: strip notebooks in "+c.env.WorktreeRoot+": "+err.Error(), map[string]any{
					"worktree": c.env.WorktreeRoot,
					"stripped": stripped,
				}))
				return nil
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"worktree": c.env.WorktreeRoot,
				"stripped": stripped,
			}))
			return nil
		},
	}

	cmd.Flags().StringVar(&base, "base", "", "clear the notebooks changed since this commit instead of since HEAD")

	return cmd
}
