// attach.go holds what the attach-scope verb's two sides share: its actions and the wait for a scope to empty.

package areaengine

import (
	"fmt"
	"time"
)

// The actions an attach-scope request carries.
const (
	// AttachEnter moves the calling process into an attach scope of its own.
	AttachEnter = "enter"
	// AttachWait is answered once the attach client the request names has exited and its scope is ended.
	AttachWait = "wait"
)

// The bounds of a wait for a stopped scope to empty, which covers the user manager's own stop timeout.
const (
	emptyScopeAttempts     = 1000
	emptyScopeAttemptPause = 100 * time.Millisecond
)

// attachment is the supervisor's state of one attach client.
type attachment struct {
	// entering is set once the client's entry into its scope is under way or done.
	entering bool
	// entered is closed once the client is recorded as an attach client.
	entered chan struct{}
	// ended is closed once the exited client's scope is ended, or could not be.
	ended chan struct{}
	// failure says why the scope could not be ended, and is read only after ended closes.
	failure error
}

// AwaitEmptyScope waits until no process sits in the scope named unit.
// It fails once the user manager's stop timeout is well past and a process is still there.
func (p Proc) AwaitEmptyScope(unit string) error {
	for range emptyScopeAttempts {
		members, err := p.ScopeMembers(unit)
		if err != nil || len(members) == 0 {
			return err
		}
		time.Sleep(emptyScopeAttemptPause)
	}
	return fmt.Errorf("area: the scope %s still holds a process", unit)
}
