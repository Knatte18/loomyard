// distill.go implements the `distill` orch verb:
// an operator's request that the watcher get a handoff and compact the session, whatever orch.cycle_mode says.

package orchcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/spf13/cobra"
)

// distillCmd returns the cobra command for the `distill` verb.
func (c *orchCLI) distillCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "distill",
		Short:       "ask the watcher to compact the orchestrator session now",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to free up the orch's context before it runs full, keeping the same conversation.

The watcher acts at the session's next idle moment, whatever ` + orchKeyName("cycle_mode") + ` says:
after a handoff it compacts the session in place.
With no watcher running the request is withdrawn, and watcher_live says so.
While a hub pause holds the watcher the request waits for the
resume, and the envelope adds held_by_pause true with a note. A request the
watcher has not started within the handoff timeout is abandoned; once it
starts, the session gets the full handoff timeout from when it reads the
handoff request. A handoff refused for its size starts that timeout anew
once the session reads the refusal.
Neither timeout counts time a hub pause held the request.
"lym orch withdraw" removes a
pending request, and "lym orch status" shows it as cycle_request.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.requestCmd(cmd, orchengine.CycleCompact)
		},
	}
}
