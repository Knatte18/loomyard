// events.go records `lym batten goto` and `lym batten cancel` in the hub's event record.
// It also holds the --why flag those verbs take.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/spf13/cobra"
)

const (
	// whyFlag names the flag that carries the reason of a settling call.
	whyFlag = "why"
	// whyFlagHelp is the help text of whyFlag.
	whyFlagHelp = "the reason for this call, recorded in the hub's event record"
)

// recordSettle records that the calling session settled the stop of the run slug in the hub of location.
// An arbiter's call is recorded as the arbiter's own lym-settle.
// A failed append is logged by the record and never fails the verb.
func recordSettle(location *lymcwd.Location, slug, what, why string) {
	if location == nil || location.HubPath == "" {
		return
	}
	boardengine.RecordEvents(fabriclayout.BoardDir(location.HubPath), loomengine.SettleEventDraft(slug, what, why))
}

// addGotoWhy gives a goto verb the --why flag and has each move the verb writes record an event.
// Moves the run's driver makes in process pass through the same hook but never through the verb, so they record nothing.
func (c *battenCLI) addGotoWhy(cmd *cobra.Command) {
	var why string
	cmd.Flags().StringVar(&why, whyFlag, "", whyFlagHelp)
	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		prior := c.spec.GotoAdmitted
		c.spec.GotoAdmitted = func(target string) error {
			recordSettle(c.location, c.slug, "goto "+target, why)
			if prior == nil {
				return nil
			}
			return prior(target)
		}
		return run(cmd, args)
	}
}
