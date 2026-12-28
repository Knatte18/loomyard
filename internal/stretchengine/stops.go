// stops.go lists the stops that held a run in a stretch and tallies them by class.
// It also lists the starts a dobby held or refused.

package stretchengine

import (
	"cmp"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/reportengine"
)

// Stop is one stop that held a run in the stretch.
// At is nil for a stop its run's records give no time, whose hold is unknown.
type Stop struct {
	Slug     string     `json:"slug"`
	Class    string     `json:"class"`
	Producer string     `json:"producer"`
	State    string     `json:"state"`
	At       *time.Time `json:"at"`
	// HeldSeconds is how long the stop held the run inside the stretch, and HoldSeconds how long in all.
	HeldSeconds int64  `json:"held_seconds"`
	HoldSeconds int64  `json:"hold_seconds"`
	Settler     string `json:"settler"`
}

// StopClass is the tally of the stops of one class.
// Untimed counts those with no time, which add nothing to the seconds.
type StopClass struct {
	Class          string         `json:"class"`
	Stops          int            `json:"stops"`
	Untimed        int            `json:"untimed"`
	HeldSeconds    int64          `json:"held_seconds"`
	LongestSeconds int64          `json:"longest_seconds"`
	Settlers       map[string]int `json:"settlers"`
}

// stopsIn returns the stops of runs that held a run in span, the longest held first.
// A stop with no time counts when its run overlaps span.
func stopsIn(runs []reportengine.TimingRun, span reportengine.Interval) []Stop {
	stops := []Stop{}
	for _, run := range runs {
		for _, stop := range run.Stops {
			if stop.Kind == reportengine.StopKindBounce {
				continue
			}
			held := Stop{Slug: run.Slug, Class: stop.Class, Producer: stop.Producer, State: stop.State, At: stop.At, Settler: stop.Settler}
			if held.Class == "" {
				held.Class = stop.Kind
			}
			if stop.At == nil || stop.HoldSeconds == nil {
				if run.Start.Before(span.To) && !run.End.Before(span.From) {
					stops = append(stops, held)
				}
				continue
			}
			hold := reportengine.Interval{From: *stop.At, To: stop.At.Add(time.Duration(*stop.HoldSeconds) * time.Second)}
			held.HoldSeconds, held.HeldSeconds = *stop.HoldSeconds, wholeSeconds(overlap(hold, span))
			if held.HeldSeconds > 0 || contains(span, hold.From) {
				stops = append(stops, held)
			}
		}
	}
	slices.SortStableFunc(stops, func(a, b Stop) int { return cmp.Compare(b.HeldSeconds, a.HeldSeconds) })
	return stops
}

// stopClasses returns the tally of stops per class, the class that held longest first.
func stopClasses(stops []Stop) []StopClass {
	index := map[string]int{}
	classes := []StopClass{}
	for _, stop := range stops {
		at, known := index[stop.Class]
		if !known {
			at = len(classes)
			index[stop.Class] = at
			classes = append(classes, StopClass{Class: stop.Class, Settlers: map[string]int{}})
		}
		class := &classes[at]
		class.Stops++
		class.Settlers[stop.Settler]++
		if stop.At == nil {
			class.Untimed++
		}
		class.HeldSeconds += stop.HeldSeconds
		class.LongestSeconds = max(class.LongestSeconds, stop.HeldSeconds)
	}
	slices.SortStableFunc(classes, func(a, b StopClass) int {
		return cmp.Or(cmp.Compare(b.HeldSeconds, a.HeldSeconds), cmp.Compare(a.Class, b.Class))
	})
	return classes
}

// StartHold is one time a dobby held or refused starts, or could not catch up with origin.
// Slug is set when it concerned one task.
// Until is nil for a single refused or held start, and for an episode that had not ended.
// HeldSeconds is how long an episode stood inside the stretch, and zero for a single refused or held start.
// An episode with no end logged counts up to the last line its dobby logged.
type StartHold struct {
	Worktree    string              `json:"worktree"`
	Kind        dobbyengine.LogKind `json:"kind"`
	Slug        string              `json:"slug,omitempty"`
	At          time.Time           `json:"at"`
	Until       *time.Time          `json:"until"`
	HeldSeconds int64               `json:"held_seconds"`
	Detail      string              `json:"detail"`
}

// episode reports whether the hold stands until something ends it.
func (h StartHold) episode() bool {
	return h.Kind == dobbyengine.LogStartsHeld || h.Kind == dobbyengine.LogCatchUpFailed
}

// stood returns the time the hold stood.
// It is empty for a single refused or held start.
// An episode that had not ended stood up to open.
func (h StartHold) stood(open time.Time) reportengine.Interval {
	end := h.At
	switch {
	case h.Until != nil:
		end = *h.Until
	case h.episode():
		end = open
	}
	return reportengine.Interval{From: h.At, To: end}
}

// HoldTally is the tally of the holds of one kind.
// Seconds sums how long they stood inside the stretch.
type HoldTally struct {
	Kind    dobbyengine.LogKind `json:"kind"`
	Times   int                 `json:"times"`
	Seconds int64               `json:"seconds"`
}

// holdTallies returns the tally of holds per kind, in the order holds first names them.
func holdTallies(holds []StartHold) []HoldTally {
	tallies := []HoldTally{}
	for _, hold := range holds {
		at := slices.IndexFunc(tallies, func(tally HoldTally) bool { return tally.Kind == hold.Kind })
		if at < 0 {
			at = len(tallies)
			tallies = append(tallies, HoldTally{Kind: hold.Kind})
		}
		tallies[at].Times++
		tallies[at].Seconds += hold.HeldSeconds
	}
	return tallies
}

// startHolds returns the holds in the dobbies' logs that reach into span, the longest held first.
// A dobby that restarts ends its open episodes, since it logs a hold that still stands anew,
// and a new episode ends an open one of its kind.
func startHolds(dobbies []DobbyLog, span reportengine.Interval) []StartHold {
	holds := []StartHold{}
	for _, dobby := range dobbies {
		first := len(holds)
		var lastLine time.Time
		closeOpen := func(at time.Time, kinds ...dobbyengine.LogKind) {
			for i := first; i < len(holds); i++ {
				if holds[i].Until == nil && slices.Contains(kinds, holds[i].Kind) {
					holds[i].Until = &at
				}
			}
		}
		for _, entry := range dobby.Entries {
			lastLine = entry.At
			switch entry.Kind {
			case dobbyengine.LogStartRefused, dobbyengine.LogStartHeld, dobbyengine.LogStartsHeld, dobbyengine.LogCatchUpFailed:
				hold := StartHold{Worktree: dobby.Worktree, Kind: entry.Kind, Slug: entry.Slug, At: entry.At, Detail: entry.Detail}
				if hold.episode() {
					closeOpen(entry.At, hold.Kind)
				}
				holds = append(holds, hold)
			case dobbyengine.LogStartsResumed:
				closeOpen(entry.At, dobbyengine.LogStartsHeld)
			case dobbyengine.LogCatchUpSucceeded:
				closeOpen(entry.At, dobbyengine.LogCatchUpFailed)
			case dobbyengine.LogRestarted:
				closeOpen(entry.At, dobbyengine.LogStartsHeld, dobbyengine.LogCatchUpFailed)
			}
		}
		for i := first; i < len(holds); i++ {
			holds[i].HeldSeconds = wholeSeconds(overlap(holds[i].stood(lastLine), span))
		}
	}
	holds = slices.DeleteFunc(holds, func(hold StartHold) bool {
		return !contains(span, hold.At) && hold.HeldSeconds == 0
	})
	slices.SortStableFunc(holds, func(a, b StartHold) int {
		return cmp.Or(cmp.Compare(b.HeldSeconds, a.HeldSeconds), a.At.Compare(b.At))
	})
	return holds
}
