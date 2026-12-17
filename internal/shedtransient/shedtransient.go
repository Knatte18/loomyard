// shedtransient.go maps a failure's own package-level classification onto shedengine's transient mark.

package shedtransient

import (
	"errors"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// spawnRefusalWindow is how long after this process saw a spawn refused for EAGAIN an agent's death still counts as the host's resource shortage.
const spawnRefusalWindow = 2 * time.Minute

// Class returns the transient class of err, or the empty class when err is nil or not transient.
// A start that ended on its provider's setup screen is matched first and is no transient:
// only the operator clears that screen.
// An error that reaches Class already marked is the marker's to keep clear of a setup-screen start.
// A fixer whose spawn failed is matched next.
// The seam such a fixer starts through marks the same error as a never-ready start.
// For every other error a mark already on err wins, so a class set closer to the failure is never overridden.
// Otherwise err is matched in this order:
//   - a never-ready agent start, a lost strand, a refused board claim push, a board push a held lock deferred,
//     or an agent's death or run end in an API-error stall;
//   - a spawn the host refused for EAGAIN, or an agent death within spawnRefusalWindow of one seen in this process;
//   - a git transport failure;
//   - a transient GitHub API failure.
func Class(err error) shedengine.TransientClass {
	if err == nil {
		return ""
	}
	if errors.Is(err, shuttleengine.ErrSetupScreen) {
		return ""
	}
	if errors.Is(err, websterengine.ErrFixerFork) {
		return shedengine.TransientFixerFork
	}
	if class := shedengine.TransientOf(err); class != "" {
		return class
	}
	switch {
	case errors.Is(err, shuttleengine.ErrNotStarted):
		return shedengine.TransientAgentStart
	case errors.Is(err, shuttleengine.ErrStrandGone):
		return shedengine.TransientStrandLost
	case errors.Is(err, boardengine.ErrClaimPushRefused):
		return shedengine.TransientBoardClaim
	case errors.Is(err, boardengine.ErrPushDeferred):
		return shedengine.TransientBoardPush
	case errors.Is(err, shuttleengine.ErrAgentDiedOnAPIError):
		return shedengine.TransientAgentAPIError
	case proc.IsSpawnAgain(err), errors.Is(err, shuttleengine.ErrAgentDied) && spawnRefusedRecently(time.Now()):
		return shedengine.TransientHostResources
	case gitexec.IsTransportFailure(err):
		return shedengine.TransientGitTransport
	case githubclient.IsTransient(err):
		return shedengine.TransientGitHubAPI
	}
	return ""
}

// spawnRefusedRecently reports whether this process noted a spawn refused for EAGAIN within spawnRefusalWindow before now.
func spawnRefusedRecently(now time.Time) bool {
	last, noted := proc.LastSpawnAgain()
	return noted && now.Sub(last) <= spawnRefusalWindow
}

// Mark returns err marked with Class(err): err unchanged when nothing matches,
// and never double-wrapped when err already carries a mark of that class.
func Mark(err error) error {
	class := Class(err)
	if class == shedengine.TransientOf(err) {
		return err
	}
	return shedengine.MarkTransient(class, err)
}
