// stallrules.go decides which stalls a stop or a running row stands in from what was read of the run.
// It also holds the row-overrun bound, what a tick does about the overrun stall and when the timing medians are stale.

package dobbyengine

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

// stopStallFacts is what was read of a halted stop before its stalls are named.
type stopStallFacts struct {
	// reading is the stop's status and halt facts.
	reading ChildReading
	// attempt is the newest arbiter attempt at the stop, and orphaned whether it is left without its arbiter.
	attempt  ArbiterAttemptReading
	orphaned bool
	// unstamped reports whether the halt carries no settle stamp.
	unstamped bool
	// settling reports whether something works to settle the stop.
	settling bool
}

// stopStalls returns the arbiter and unsettled-halt stalls a halted stop stands in at now.
// The arbiter stall comes first.
// An orphaned arbiter attempt makes an arbiter stall and an unstamped halt an unsettled-halt stall.
// Neither opens while something works to settle the stop.
// Each stall begins at now.
func stopStalls(now time.Time, facts stopStallFacts) []StallState {
	if facts.settling {
		return nil
	}
	reading := facts.reading
	var stalls []StallState
	if facts.orphaned {
		key := fmt.Sprintf("arbiter-%s-%d", reading.CurrentProducer, facts.attempt.Number)
		stalls = append(stalls, StallState{Key: key, Kind: stallKindArbiter, Row: reading.CurrentProducer, Since: now})
	}
	if facts.unstamped {
		key := fmt.Sprintf("unsettled-%s-%d-%d", reading.CurrentProducer, reading.HistoryLen, reading.LastRepeats)
		stalls = append(stalls, StallState{Key: key, Kind: stallKindUnsettled, Row: reading.CurrentProducer, Since: now})
	}
	return stalls
}

// runStallFacts is what was read of a run's stop before its own stalls are named.
type runStallFacts struct {
	// reading is the stop's status and halt facts.
	reading ChildReading
	// haltKey is the key of the halt the stop stands at, empty for none.
	haltKey string
	// recorded are the stalls the state record holds for the run.
	recorded []StallState
	// lifted is when the last pause over the run was lifted, zero before any was.
	lifted time.Time
	// stopStalls are the arbiter and unsettled-halt stalls of a halted stop.
	stopStalls []StallState
	// driverAlive is read only for a running child with a respawn cap.
	driverAlive bool
}

// runStalls returns the stalls of its own the stop of a run stands in at now, in the order they are chased.
// Those are the stop's arbiter and unsettled-halt stalls, a halt stall for a halt handed to the orch,
// and a driver stall for a running child whose driver is dead past its respawn cap.
// A stall that the record holds goes on as recorded.
// A new one takes the place the stop stands at, and counts from the lift of a pause when it began before it.
func runStalls(now time.Time, facts runStallFacts) []StallState {
	child := facts.reading
	var stalls []StallState
	carry := func(stall StallState, same func(StallState) bool) {
		if i := slices.IndexFunc(facts.recorded, same); i >= 0 {
			stall = liftStall(facts.recorded[i], now)
		} else {
			stall.Place = stallPlace(child)
			if facts.lifted.After(stall.Since) {
				stall.LiftedAt = facts.lifted
			}
		}
		stalls = append(stalls, stall)
	}
	found := facts.stopStalls
	if facts.haltKey != "" && child.Halt.Settle == string(stopclass.VerdictOrch) {
		since := child.Modified
		if since.IsZero() {
			since = now
		}
		found = append(slices.Clip(found), StallState{Key: facts.haltKey, Kind: stallKindHalt, Row: child.CurrentProducer, Since: since})
	}
	for _, stall := range found {
		carry(stall, func(held StallState) bool { return held.Kind == stall.Kind && held.Key == stall.Key })
	}
	if child.State == childStateRunning && child.RespawnCap != 0 && !facts.driverAlive {
		driver := StallState{
			Key:  fmt.Sprintf("driver-%s-%d", child.CurrentProducer, now.Unix()),
			Kind: stallKindDriver, Row: child.CurrentProducer, Since: now, StatusModified: child.Modified,
		}
		carry(driver, func(held StallState) bool {
			return held.Kind == stallKindDriver && held.Row == child.CurrentProducer && held.StatusModified.Equal(child.Modified)
		})
	}
	return stalls
}

// overrunBoundOf returns how long a child may stand at a row before its row-overrun stall.
// median is that of the phase holding the row.
// found reports whether that median was found, and held whether a phase holds the row.
// It is overrunFactor times the median, never under overrunFloor.
// It is overrunFallback when no phase holds the row, or no median of enough landed runs was found.
func overrunBoundOf(median PhaseMedianReading, found, held bool) time.Duration {
	if !held || !found || median.Runs < overrunSampleMin {
		return overrunFallback
	}
	return max(overrunFactor*time.Duration(median.Seconds)*time.Second, overrunFloor)
}

// overrunVerdict is what a probe tick does about the row-overrun stall of the row a run stands at.
type overrunVerdict int

const (
	// overrunKeepRecorded keeps the recorded stalls, since the run's work could not be judged.
	overrunKeepRecorded overrunVerdict = iota
	// overrunKeepChased keeps the chased stall of the row while the run is at work.
	overrunKeepChased
	// overrunNone holds no stall of the row.
	overrunNone
	// overrunOpenPastBound opens the stall once the row has stood its bound.
	overrunOpenPastBound
)

// judgeOverrun returns the verdict on the row-overrun stall of a row the child has stood at for stood of awake time.
// unread reports that the run's work could not be judged.
// atWork reports that work is under way.
// chased reports that the stall of the row was already chased.
// A chased stall is kept through work, since dropping it would reopen it unchased once the work ends.
// One not yet chased is dropped, so its chase interval counts anew.
func judgeOverrun(stood time.Duration, unread, atWork, chased bool) overrunVerdict {
	switch {
	case unread:
		return overrunKeepRecorded
	case atWork && chased:
		return overrunKeepChased
	case atWork || stood < overrunFloor:
		return overrunNone
	}
	return overrunOpenPastBound
}

// mediansFresh reports whether timing medians computed at computedAt are still current at now.
// It also reports whether a computation last tried at triedAt may be tried again.
// A zero time is one that never happened.
func mediansFresh(computedAt, triedAt, now time.Time) (fresh, retry bool) {
	return now.Sub(computedAt) < timingMediansMaxAge, now.Sub(triedAt) >= timingMediansRetry
}
