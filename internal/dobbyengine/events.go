// events.go builds the hub events the dobby records for its own acts and readings.
// It hands them to the recorder the hub wiring supplies, which fills each draft's actor.

package dobbyengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/hubevents"
)

// EventRecorder appends drafts to the hub's event record.
// Dobby leaves each draft's Actor empty, and the recorder the hub wiring supplies names the dobby as actor.
// A recorder never fails its caller.
type EventRecorder func(drafts ...hubevents.Draft)

// recordEvent records one event of the given kind about the run slug, empty for an event about no run.
// A nil Deps.RecordEvents records nothing.
func (d *daemon) recordEvent(kind, slug, what string) {
	if d.deps.RecordEvents == nil {
		return
	}
	d.deps.RecordEvents(hubevents.Draft{Kind: kind, Entry: hubevents.Entry{Slug: slug}, What: what})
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
	d.recordEvent(hubevents.KindHalt, slug,
		fmt.Sprintf("read halt %s at %s: class %s, settle %s", halt.Key, child.CurrentProducer, halt.Class, settle))
}
