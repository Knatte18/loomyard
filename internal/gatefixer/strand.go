// strand.go reads a fixer strand's state from outside:
// whether reed still tracks it as live, and whether its newest turn has ended.

package gatefixer

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// StrandLive reports whether guid names a strand reed currently tracks as live.
// A guid reed does not list reports (false, nil).
func StrandLive(reed shuttleengine.ReedOps, guid string) (bool, error) {
	status, err := reed.Status()
	if err != nil {
		return false, fmt.Errorf("gatefixer: reed status: %w", err)
	}
	for _, s := range status.Strands {
		if s.GUID == guid {
			return s.Live, nil
		}
	}
	return false, nil
}

// turnEndSettle is how long a strand's newest turn end must stand before it counts:
// a background shell that finishes just before a turn ends queues a completion notification,
// and that notification starts the strand's next turn an instant after the turn end.
const turnEndSettle = 5 * time.Second

// TurnEndRead carries the time a turn-end read is taken at, which decides whether a turn end has settled.
type TurnEndRead struct {
	Now time.Time
}

// turnEnd is the end of a strand's turn.
type turnEnd struct {
	event shuttleengine.Event
	// at is the hook-side time of the end, zero when it has none.
	at time.Time
	// waiting is set when the turn ended with a task still outstanding.
	waiting bool
}

// newestTurnEnd returns a strand's newest turn end of one of kinds, read from the events at byte offset on.
// A turn end of any other kind is passed over.
// found is false when a turn start is newer than every such end, when none was read, and for a missing events file.
// With an engine that reports no session signals, the newest event is the turn end when it is a stop.
func newestTurnEnd(eventsPath string, offset int64, engine shuttleengine.Engine, kinds ...shuttleengine.SessionSignalKind) (end turnEnd, found bool, err error) {
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return turnEnd{}, false, nil
		}
		return turnEnd{}, false, fmt.Errorf("gatefixer: read events file %s: %w", eventsPath, err)
	}
	data = data[min(offset, int64(len(data))):]
	if len(data) == 0 {
		return turnEnd{}, false, nil
	}
	parser, ok := engine.(shuttleengine.SessionSignalParser)
	if !ok {
		events, err := engine.ParseEvents(data)
		if err != nil {
			return turnEnd{}, false, fmt.Errorf("gatefixer: parse events %s: %w", eventsPath, err)
		}
		if len(events) == 0 || events[len(events)-1].Kind != shuttleengine.EventStop {
			return turnEnd{}, false, nil
		}
		return turnEnd{event: events[len(events)-1]}, true, nil
	}
	signals, _ := parser.ParseSessionSignals(data)
	for _, signal := range signals {
		switch {
		case signal.Kind == shuttleengine.SessionSignalTurnStart:
			end, found = turnEnd{}, false
		case slices.Contains(kinds, signal.Kind):
			event := shuttleengine.Event{Kind: shuttleengine.EventStop, Raw: signal.Raw}
			end, found = turnEnd{event: event, at: signal.At, waiting: len(signal.Outstanding) != 0}, true
		}
	}
	return end, found, nil
}

// TurnEndedAfter reports whether a strand's newest turn, read from the events at byte offset on, has ended.
// The offset skips the skill-load turns run before the prompt; an offset past the file's end reads no events.
// With an engine that reports session signals the newest turn start or turn end decides:
// a turn start, or no turn signal, is a strand still working;
// a turn end with nothing outstanding counts once it has stood for a short settle time at read.Now;
// a turn end left waiting on any task, a shell of either signal or a fork, never counts;
// that strand keeps running until its report exists or its own timeout.
// A turn end with no hook time counts at once.
// With an engine that reports no session signals, the newest event counts when it is a stop.
// A missing events file reports (false, nil).
func TurnEndedAfter(eventsPath string, offset int64, engine shuttleengine.Engine, read TurnEndRead) (bool, error) {
	end, found, err := newestTurnEnd(eventsPath, offset, engine, shuttleengine.SessionSignalTurnEnd)
	if err != nil || !found || end.waiting {
		return false, err
	}
	return end.at.IsZero() || read.Now.Sub(end.at) >= turnEndSettle, nil
}
