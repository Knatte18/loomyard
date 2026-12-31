// pane.go is the pane check of the state-changing verbs.
// It decides which strand's pane the process sits in and whether that strand may run the verb.

package slackcli

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/creelengine"
)

// ancestryPlatform is the GOOS on which a process is placed in a pane by its process ancestry;
// elsewhere by its environment.
const ancestryPlatform = "linux"

// paneCaller is what the pane check knows of the process that runs a verb.
type paneCaller struct {
	// PID is the process's id.
	PID int
	// Strands is the hub's strand listing, and StrandsErr the error reading it returned.
	Strands    []creelengine.Strand
	StrandsErr error
	// ParentPID reads a process's parent.
	ParentPID func(pid int) (int, bool)
	// GOOS names the platform the process runs on.
	GOOS string
	// StrandName is the process's $LYM_STRAND_NAME, which places it in a strand's pane off Linux.
	StrandName string
	// TentOf is the name of the agent whose tent had the process run outside it, empty for none.
	TentOf string
}

// paneRefusal refuses a caller that runs in a live strand's pane, unless allowOrch holds and that strand is an orch.
// It also refuses a caller in no known pane while a live strand's pane process or the hub's strand listing is unknown.
// Such a caller cannot be told apart from a strand's process.
// wayForward is the closing clause of the first refusal's message; the second refusal words its own.
// A process outside every pane while every live pane process is known passes.
func paneRefusal(caller paneCaller, allowOrch bool, wayForward string) error {
	strand, unreadable := callerPane(caller)
	switch {
	case strand != "" && allowOrch && creelengine.IsOrchStrand(strand):
		return nil
	case strand != "":
		return fmt.Errorf("slack: this runs in the pane of the strand %s, which may not run it; way forward: %s", strand, wayForward)
	case unreadable != "":
		return fmt.Errorf("slack: this runs in no known strand pane and %s, so it cannot be told from a strand's process; way forward: wait until it is known or that strand ends, then run the verb again", unreadable)
	}
	return nil
}

// callerPane returns the strand whose pane the caller sits in, empty when it sits in none.
// It also returns what keeps a caller in no known pane from being told apart from a strand's process.
// On Linux the strand comes from the process ancestry,
// and a command run outside a tent counts as in the pane of the tent's agent.
// Elsewhere it is the strand $LYM_STRAND_NAME names among the hub's.
// The unreadable result is always empty there.
func callerPane(caller paneCaller) (strand, unreadable string) {
	if caller.GOOS == ancestryPlatform {
		pane, unreadable := creelengine.CallerStrand(caller.PID, caller.Strands, caller.StrandsErr, caller.ParentPID, caller.TentOf)
		if pane == nil {
			return "", unreadable
		}
		return pane.Name, ""
	}
	named := func(strand creelengine.Strand) bool { return strand.Name == caller.StrandName }
	if caller.StrandName != "" && slices.ContainsFunc(caller.Strands, named) {
		return caller.StrandName, ""
	}
	return "", ""
}
