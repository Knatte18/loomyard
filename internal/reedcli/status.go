// status.go implements the `status` reed verb: the live/dead state of each strand this worktree tracks.
// It is read-only: it never kills dead panes, rewrites bindings, or re-applies the layout.
// It reports only the current session; stray servers across the hub are not listed.

package reedcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// statusCmd builds the `status` subcommand.
func (c *reedCLI) statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status",
		Short:       "show this worktree's tracked strands and their live/dead state",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to check whether this worktree's work is still running, and how to address it.

status reports every strand
tracked for this worktree's session: guid, name, pane id, whether its
pane is currently alive, its elsewhere placement (session:window, when its
pane sits in another session of reed's server, else empty), and whether it
is retiring (a "reed remove --detach" asked for its removal). It is read-only — it never kills dead panes,
rewrites bindings, or re-applies the layout; the next mutating verb does.

Example:
  lym reed status`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			result, err := c.strandEngine().Status()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			strands := make([]map[string]any, len(result.Strands))
			for i, s := range result.Strands {
				strands[i] = map[string]any{
					"guid":      s.GUID,
					"name":      s.Name,
					"paneId":    s.PaneID,
					"live":      s.Live,
					"elsewhere": s.Elsewhere,
					"retiring":  s.Retiring,
				}
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"session": result.Session,
				"socket":  result.Socket,
				"strands": strands,
			}))
			return nil
		},
	}
}
