// events.go builds the hub events the dobby records for its own acts and readings.
// It hands them to the recorder the hub wiring supplies, which fills each draft's actor.

package dobbyengine

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/hubevents"
)

// EventRecorder appends drafts to the hub's event record and returns the append's error.
// Dobby leaves each draft's Actor empty, and the recorder the hub wiring supplies names the dobby as actor.
// A recorder logs its own failure, so a caller that does not act on the error drops it.
type EventRecorder func(drafts ...hubevents.Draft) error

// errNoEventRecorder is the error of a run event recorded with no Deps.RecordEvents wired.
var errNoEventRecorder = errors.New("dobbyengine: no event recorder is wired")

// recordEvent records one event of the given kind about the run slug, empty for an event about no run.
// A nil Deps.RecordEvents records nothing, and a failed append is the recorder's to log.
func (d *daemon) recordEvent(kind, slug, what string) {
	if d.deps.RecordEvents == nil {
		return
	}
	_ = d.deps.RecordEvents(hubevents.Draft{Kind: kind, Entry: hubevents.Entry{Slug: slug}, What: what})
}

// recordRunEvent records one run event of kind about the run slug, with its class and delivery,
// and the dobby's worktree as the beam it serves.
// It returns the append's error, and errNoEventRecorder when no recorder is wired,
// so a caller that left a line to the record alone can send it at once instead.
func (d *daemon) recordRunEvent(kind, slug, what, class, delivery string) error {
	if d.deps.RecordEvents == nil {
		return errNoEventRecorder
	}
	return d.deps.RecordEvents(hubevents.Draft{
		Kind: kind, Entry: hubevents.Entry{Slug: slug}, What: what, Class: class, Beam: d.geom.WorktreeName, Delivery: delivery,
	})
}

// eventText returns line without its leading bracketed tag, the part that tells the orch a line from operator input.
func eventText(line string) string {
	if !strings.HasPrefix(line, "[") {
		return line
	}
	if _, text, found := strings.Cut(line, "] "); found {
		return text
	}
	return line
}

// noteHalt records the halt event of the run slug for the halt child reads, once per halt.
// The halt's key is remembered in the state record before the event is written,
// so a restart or a later tick that reads the same halt records nothing.
// A reading with no halt key, or a record that cannot be written, records nothing.
func (d *daemon) noteHalt(slug string, child ChildReading) {
	halt := child.Halt
	if d.deps.RecordEvents == nil || halt.Key == "" {
		return
	}
	fresh := false
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		run := s.Runs[slug]
		if run.HaltEvent == halt.Key {
			return nil
		}
		run.HaltEvent = halt.Key
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		s.Runs[slug] = run
		fresh = true
		return nil
	})
	if err != nil || !fresh {
		return
	}
	settle := halt.Settle
	if settle == "" {
		settle = "unstamped"
	}
	_ = d.recordRunEvent(hubevents.KindHalt, slug,
		fmt.Sprintf("read halt %s at %s: class %s, settle %s", halt.Key, child.CurrentProducer, halt.Class, settle),
		hubevents.ClassHandBack, hubevents.DeliveryWake)
}
