// settled.go drops a review escalation or a run-watch halt line whose run left that stop before the relay forwards it.

package relayengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// settledStopWhy is the why of every drop of an item whose run left the stop it tells.
const settledStopWhy = "the run's state, read again before the forward, no longer stands at the stop the item tells"

// dropSettledStop drops item when it tells the orch of a stop its run has already left, and reports whether it did.
// A drop forwards nothing and records a hub event.
func (m *Relay) dropSettledStop(item Item) bool {
	if !m.settledStop(item) {
		return false
	}
	logger.Info("relayengine: an item tells a stop its run has left, so it is dropped", "kind", item.Kind, "slug", item.Slug)
	m.record(item.Slug, fmt.Sprintf("dropped the %s item of %s, whose run left the stop it tells", item.Kind, item.Slug), settledStopWhy)
	return true
}

// settledStop reports whether item tells of a stop its run has left, as the run's status reads now.
// A run post or run notice whose halt stamp names a review or budget escalation tells a round awaiting its decision:
// it has left that stop once the run no longer awaits or its status records a halt key other than the stamp's.
// A status that records no halt key is judged by its state alone.
// A run-watch line telling a halted run has left it once the run is no longer blocked, failed or awaiting.
// So has a run-watch line whose run still awaits at an escalated round that already holds a circling decision.
// A run post or run notice is not judged by that decision.
// A run with no status has left either.
// A question is never judged, since its asker waits for the answer,
// and a state that does not read judges nothing, so the item still goes out.
func (m *Relay) settledStop(item Item) bool {
	if m.deps.RunState == nil || item.Slug == "" {
		return false
	}
	var standing []shedengine.State
	// stampedHalt is the halt key an escalation names, empty for a run-watch line.
	stampedHalt := ""
	switch {
	case item.Kind == KindRunWatch && dobbyengine.RunWatchHalt(item.Line):
		standing = []shedengine.State{shedengine.StateBlocked, shedengine.StateFailed, shedengine.StateAwaiting}
	case item.Kind == KindRunPost || item.Kind == KindRunNotice:
		stamp, escalation := escalationStamp(item.Line)
		if !escalation {
			return false
		}
		standing = []shedengine.State{shedengine.StateAwaiting}
		stampedHalt = stamp.halt
	default:
		return false
	}
	status, found, err := m.deps.RunState(item.Slug)
	if err != nil {
		logger.Warn("relayengine: the run's state does not read, so the item goes out unjudged", "kind", item.Kind, "slug", item.Slug, "error", err)
		return false
	}
	if !found || !slices.Contains(standing, status.State) {
		return true
	}
	// The circling decision is on record, and the run's status shows the resume only once the row runs again.
	// A run post or run notice skips this test, so the hand-back of an arbiter that handed on still goes out.
	if item.Kind == KindRunWatch && status.State == shedengine.StateAwaiting && status.EscalationDecided {
		return true
	}
	return stampedHalt != "" && status.Halt != "" && status.Halt != stampedHalt
}

// escalationStamp returns the halt stamp line carries and reports whether its class is a review or budget escalation.
func escalationStamp(line string) (haltStamp, bool) {
	stamp, stamped := readHaltStamp(line)
	return stamp, stamped && (stamp.class == string(stopclass.ClassReviewEscalation) || stamp.class == string(stopclass.ClassBudgetEscalation))
}
