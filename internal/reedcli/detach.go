// detach.go implements the `detach` reed verb.
// It detaches every client attached to the reed session of a told worktree.
// It resolves its own location from the told directory, so the root pre-run skips it.

package reedcli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// detachCmd builds the `detach` subcommand.
// It detaches every client of the reed session of the worktree holding the directory the caller names.
func (c *reedCLI) detachCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "detach <worktree-dir>",
		Short:       "detach every terminal attached to a worktree's reed session",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `detach detaches every client attached to the reed session of the
worktree holding the told directory: the operator's own terminals, and a
client switched in from another session too. A switched-in client loses its
whole attach. It ends no process, session, strand or server and types
nothing into a pane. With no client attached, or no session, it does
nothing. A terminal window whose attach exits on the detach closes. A
multiplexer lacking detach-client reports the failure.

Example:
  lym reed detach /path/to/hub/my-task`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			dir := args[0]
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("detach: %s is not an existing directory", dir)))
				return nil
			}
			dir, err := filepath.Abs(dir)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("detach: make the directory absolute: %v", err)))
				return nil
			}
			location, err := lymcwd.ResolveWorktree(dir)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("detach: resolve the worktree of %s: %v", dir, err)))
				return nil
			}
			if err := c.wireLocation(location); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("detach: %v", err)))
				return nil
			}
			detached, err := c.eng.DetachClients()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("detach: %v", err)))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"dir": dir, "detached": detached}))
			return nil
		},
	}
}
