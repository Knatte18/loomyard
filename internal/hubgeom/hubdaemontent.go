// hubdaemontent.go refuses the start of a hub daemon from a process inside a tent.

package hubgeom

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/tenting"
)

// RefuseHubDaemonInTent refuses the start of the hub daemon named daemon from a process inside a tent.
// The daemon would live in the tent's PID namespace and behind its network, and end with the tent's session,
// so it answers nil only outside a tent.
// wayForward is the step that starts the daemon instead, which the refusal ends with.
func RefuseHubDaemonInTent(daemon, wayForward string) error {
	if !tenting.Inside() {
		return nil
	}
	return fmt.Errorf("hubgeom: this process runs inside a tent, so a %s it started would end with the tent's session "+
		"and sit behind the tent's network; way forward: %s", daemon, wayForward)
}
