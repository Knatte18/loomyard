// open.go holds the operator verb `lym board open`, which opens the Board layout of the hub view.

package boardcli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/viewcli"
)

// boardLayoutSegment is the URL segment of the hub view's Board layout.
const boardLayoutSegment = "board"

// refuseRunAgent refuses `lym board open` for a run agent's strand name.
// The hub view and its server are the operator's tools.
// An orch's strand name and an empty one pass.
func refuseRunAgent(strandName string) error {
	if !boardengine.IsRunAgentSession(strandName) {
		return nil
	}
	return fmt.Errorf("the run session %s cannot run lym board open: the hub view and its server are the operator's tools, "+
		"and a server an agent started would carry its session into the operator's page: "+
		"way forward: ask your orch or the operator to run lym board open", strandName)
}

// refuseBoardVerb refuses `lym board open` for a run agent, then for a run that resolved no hub worktree.
// The PersistentPreRunE leaves location nil under --board-path.
func refuseBoardVerb(location *lymcwd.Location) error {
	if err := refuseRunAgent(strandNameFromEnv()); err != nil {
		return err
	}
	if location == nil {
		return fmt.Errorf("lym board open opens the hub of a worktree, which --board-path does not resolve: " +
			"way forward: run it from a worktree of the hub, without --board-path")
	}
	return nil
}

// openCommand builds `lym board open`.
// location is read when the verb runs, after the PersistentPreRunE resolved it.
func openCommand(location func() *lymcwd.Location) *cobra.Command {
	return &cobra.Command{
		Use:         "open",
		Short:       "open the Board layout of the hub view in the default browser, starting the hub view server when none runs",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Open the Board layout of the hub view in the default browser, starting the hub view server when none runs.
Run it from a worktree of a hub; the server is handed that hub, as "lym view open" hands it.
The browser opens a launcher page in the server's state directory, which carries the page's access token;
the printed address does not.

Output:
  {"ok":true,"address":"http://127.0.0.1:<port>/","launcher":"<path>","started":true}

"started" is false when a server already ran. Takes no argument, and is refused from a run's agent session.`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
			if err := refuseBoardVerb(location()); err != nil {
				return outputError(out, err.Error())
			}
			fields, err := viewcli.Open(ctx, boardLayoutSegment, "")
			if err != nil {
				return outputError(out, err.Error())
			}
			return output.Ok(out, fields)
		}),
	}
}
