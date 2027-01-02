// profileswitch.go holds the Darn-Write producer's part in a run that switches its profile:
// it reads the writer's hand-back and tells the next writer of it.

package loomshed

import (
	"cmp"
	"fmt"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// profileSwitchReasonMissing stands in for the reason when the writer handed the task back and gave none.
const profileSwitchReasonMissing = "the writer gave no reason"

// ProfileSwitch is one switch of a run from a profile to another, made because its writer handed the task back.
type ProfileSwitch struct {
	// From is the profile the run started under.
	From string
	// To is the profile the run goes on under.
	To string
	// Reason is the writer's own reason: the places it would have to search for, or the designs to choose between.
	Reason string
}

// priorWork returns what the next writer is told of the switch.
func (s ProfileSwitch) priorWork() string {
	return strings.Join([]string{
		fmt.Sprintf("This run started under the profile %s, whose writer handed the task back, so the run now goes on under %s.", s.From, s.To),
		"That writer gave this reason: " + s.Reason,
		"Its commits are kept under a tag, and the task branch went back to the run's start commit: make the whole change yourself, the search and the design choice included.",
		fmt.Sprintf("State in the change description that the run switched from %s to %s, and why.", s.From, s.To),
	}, "\n")
}

// profileSwitchAsked reports whether the writer's hand-back of the task stands and is still to be acted on.
func (p *darnWrite) profileSwitchAsked() (bool, error) {
	if p.deps.SwitchProfileTo == "" {
		return false, nil
	}
	if err := agentdirs.Adopt(p.deps.ProfileSwitchMarkerPath); err != nil {
		return false, fmt.Errorf("loomshed: %s: %w", p.name, err)
	}
	asked, err := fileExists(p.deps.ProfileSwitchMarkerPath)
	if err != nil {
		return false, fmt.Errorf("loomshed: %s: read the profile switch marker: %w", p.name, err)
	}
	return asked, nil
}

// switchProfile switches the run to its other profile and returns the verdict that routes it to a new writer.
// pointer is the writer session's own output.
// For a session that ran in an earlier call it holds at most that session's gate figures.
// The marker stays until a later session returns, so a switch that failed is made again by the next call.
func (p *darnWrite) switchProfile(pointer shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	data, err := os.ReadFile(p.deps.ProfileSwitchMarkerPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the profile switch marker: %w", p.name, err)
	}
	reason := cmp.Or(strings.Join(strings.Fields(string(data)), " "), profileSwitchReasonMissing)
	if err := p.deps.SwitchProfile(reason); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: %w", p.name, err)
	}
	pointer.Reason = fmt.Sprintf("the writer handed the task back, and the run goes on under the profile %s: %s", p.deps.SwitchProfileTo, reason)
	pointer.Reroute = true
	pointer.StuckCause = ""
	return shedengine.Stuck, pointer, nil
}
