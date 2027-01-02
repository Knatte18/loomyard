// hubstopprogress.go shows that a hub stop runs and what it waits for, on every terminal attached to the hub.

package beamcli

import (
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// stopReasonRepeat is how many readings in a row with one reason pass between two showings of that reason.
const stopReasonRepeat = 6

// stopProgress shows how far a hub stop has come.
type stopProgress struct {
	show func(text string)
	// reason is the reason last read, and readings how many readings in a row gave it since it was last shown.
	reason   string
	readings int
}

// waitsFor takes one reading of what the stop still waits for.
// It shows a reason that is new, and one that stands again after every stopReasonRepeat readings,
// so the status bar stays readable in between.
func (p *stopProgress) waitsFor(reason string) {
	if reason == p.reason && p.readings < stopReasonRepeat {
		p.readings++
		return
	}
	p.reason, p.readings = reason, 1
	p.show("stopping the hub once everything is quiet; waiting: " + reason)
}

// showOnHubTerminals returns a function that logs a text and shows it on every terminal attached to the hub of prime.
// A text that cannot be shown is only logged, as when no terminal server runs.
func showOnHubTerminals(prime *lymcwd.Location) func(text string) {
	return func(text string) {
		logger.Info("beam: hub stop: "+text, "hub", prime.HubPath)
		reed, _, err := hubgeom.ReedEngine(prime)
		if err == nil {
			err = reed.ShowOnEveryClient("lym: " + text)
		}
		if err != nil {
			logger.Info("beam: the hub stop's progress is not shown on the hub's terminals", "error", err)
		}
	}
}
