// events.go records a goto by hand and `lym batten cancel` in the hub's event record.
// It also holds the name and help text of the cancel's --why flag.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

const (
	// whyFlag names the flag that carries the reason of a settling call.
	whyFlag = "why"
	// whyFlagHelp is the help text of whyFlag.
	whyFlagHelp = "the reason for this call, recorded in the hub's event record"
)

// recordSettle records that the calling session settled the stop of the run slug in the hub of location.
// An arbiter's call is recorded as the arbiter's own lym-settle.
// A failure is only logged.
func recordSettle(location *lymcwd.Location, slug, what, why string) {
	if location == nil || location.HubPath == "" {
		return
	}
	boardengine.RecordEvents(fabriclayout.BoardDir(location.HubPath), loomengine.SettleEventDraft(slug, what, why))
}

// recordGoto records a goto by hand of the addressed run onto target.
func (c *battenCLI) recordGoto(target, why string) {
	recordSettle(c.location, c.slug, "goto "+target, why)
}
