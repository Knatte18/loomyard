// held.go builds the `tender held` verb, which shows why a worktree is paused until nothing holds it.

package tendercli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/spf13/cobra"
)

// heldCmd returns the `tender held` verb, which any caller may run since it writes nothing.
func heldCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "held",
		Short: "show why this worktree is paused, until no pause covers it",
		Annotations: map[string]string{
			clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled,
		},
		Long: `held prints the pause or hold that covers this worktree, with its reason and the
command that lifts it, and waits until none does. It prints a new line when the
pause changes. In the prime it shows a hub-wide pause alone.

lym runs it in the "paused" window a paused run gets when the hub starts. It
starts no agent and changes nothing.

Example:
  lym tender held`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				return fail(err)
			}
			geometry, err := hubgeom.PauseGeometry(location)
			if err != nil {
				return fail(err)
			}
			waiter := pauserecord.Waiter{
				Notify:        func(line string) { fmt.Fprintln(cmd.ErrOrStderr(), line) },
				NotifyChanges: true,
			}
			if err := pauserecord.WaitUncovered(ctx, geometry.RecordPath, geometry.Slug, waiter); err != nil {
				return fail(err)
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{"held": false}))
			return nil
		},
	}
}
