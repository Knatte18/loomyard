// timinghalts.go reads a run's halts from its own transition commits.
// It adds those batten recorded no change for to the run's state changes.

package reportengine

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/statuscommit"
)

// childHalt is a stretch in which a run stood in one halted state at one producer.
// previous is the time of the transition before it, zero when the walk holds none.
// resumed is the time of the transition that ended it, zero while the run still stands there.
type childHalt struct {
	state    shedengine.State
	producer string
	previous time.Time
	from     time.Time
	resumed  time.Time
}

// covers reports whether change is a record of this halt:
// it names the halt's state and producer and is stamped between the transitions around it.
func (h childHalt) covers(change battenshed.StateChange) bool {
	return change.To == h.state && change.Producer == h.producer &&
		!change.At.Before(h.previous) && (h.resumed.IsZero() || !change.At.After(h.resumed))
}

// isHalted reports whether state is one a run stands still in until someone moves it on.
func isHalted(state shedengine.State) bool {
	return state == shedengine.StateAwaiting || state == shedengine.StateBlocked || state == shedengine.StateFailed
}

// readChildHalts returns the run's halts, oldest first, from the transition commits on the first-parent line of tip.
// The walk reaches back to the run's start stamp, and a run without one gives no halts.
// Consecutive transitions into one halted state at one producer are one halt.
func (row RunRow) readChildHalts(records Reader, tip gitrepo.TagRef) ([]childHalt, error) {
	started, err := time.Parse(time.RFC3339, row.startedAt)
	if err != nil {
		return nil, nil
	}
	commits, err := records.Log(tip.Commit, gitrepo.LogQuery{FirstParent: true, Since: started.UTC()})
	if err != nil {
		return nil, fmt.Errorf("reportengine: walk the transitions at %s: %w", tip.Name, err)
	}
	slices.Reverse(commits)

	var halts []childHalt
	var previous time.Time
	for _, commit := range commits {
		if run, _ := fabriccore.TrailerValue(commit.Message, fabriclayout.TransitionTrailerKey); run != row.Slug {
			continue
		}
		producer, stateName, ok := statuscommit.ParseMessage(commit.Message)
		if !ok {
			continue
		}
		state, at := shedengine.State(stateName), commit.Committed.UTC().Truncate(time.Second)
		if n := len(halts); n > 0 && halts[n-1].resumed.IsZero() {
			if halts[n-1].state == state && halts[n-1].producer == producer {
				continue
			}
			halts[n-1].resumed = at
		}
		if isHalted(state) {
			halts = append(halts, childHalt{state: state, producer: producer, previous: previous, from: at})
		}
		previous = at
	}
	return halts, nil
}

// addMissedHalts adds a change to the run's state changes, in time order, for each of halts that no change records.
// It sets missedResumes for each change it adds, and matches the run's stops to its halt notes again.
// For each other halt that started before the first change recording it, it sets that change's haltStarts.
func (row *RunRow) addMissedHalts(halts []childHalt) {
	claimed := make([]bool, len(row.changes))
	var missed []battenshed.StateChange
	for _, halt := range halts {
		recorded := false
		for i, change := range row.changes {
			if claimed[i] || !halt.covers(change) {
				continue
			}
			if !recorded && halt.from.Before(change.At) {
				if row.haltStarts == nil {
					row.haltStarts = map[battenshed.StateChange]time.Time{}
				}
				row.haltStarts[change] = halt.from
			}
			claimed[i], recorded = true, true
		}
		if recorded {
			continue
		}
		change := battenshed.StateChange{From: shedengine.StateRunning, To: halt.state, Producer: halt.producer, At: halt.from}
		if row.missedResumes == nil {
			row.missedResumes = map[battenshed.StateChange]time.Time{}
		}
		row.missedResumes[change] = halt.resumed
		missed = append(missed, change)
	}
	if len(missed) == 0 {
		return
	}

	row.changes = append(slices.Clone(row.changes), missed...)
	slices.SortStableFunc(row.changes, func(a, b battenshed.StateChange) int { return a.At.Compare(b.At) })
	if row.Stops != nil {
		row.matchStops()
	}
}
