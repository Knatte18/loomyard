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
)

// spawnRefusalWindow is how long after this process saw a spawn refused for EAGAIN
// an agent's death still counts as the host's resource shortage.
const spawnRefusalWindow = 2 * time.Minute

// Class returns the transient class of err, or the empty class when err is nil or not transient.
// A start that ended on its provider's setup screen is no transient:
// only the operator clears that screen.
// An error that reaches Class already marked is the marker's to keep clear of a setup-screen start.
// For every other error a mark already on err wins, so a class set closer to the failure is never overridden.
// Otherwise these are transient, and an err that is several of them takes the class of the earliest named:
// a never-ready agent start, a lost strand, a refused board claim push, a board push a held lock deferred,
// an agent's death or run end in an API-error stall,
// a spawn the host refused for EAGAIN or an agent death within two minutes of one seen in this process,
// a git transport failure and a transient GitHub API failure.
func Class(err error) shedengine.TransientClass {
	return classAt(err, time.Now(), proc.LastSpawnAgain)
}

// classAt returns the transient class of err as judged at now.
// lastRefusal gives the time of the last spawn refused for EAGAIN, and false when there was none.
func classAt(err error, now time.Time, lastRefusal func() (time.Time, bool)) shedengine.TransientClass {
	if err == nil {
		return ""
	}
	if errors.Is(err, shuttleengine.ErrSetupScreen) {
		return ""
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
	case proc.IsSpawnAgain(err), errors.Is(err, shuttleengine.ErrAgentDied) && spawnRefusedRecently(now, lastRefusal):
		return shedengine.TransientHostResources
	case gitexec.IsTransportFailure(err):
		return shedengine.TransientGitTransport
	case githubclient.IsTransient(err):
		return shedengine.TransientGitHubAPI
	}
	return ""
}

// spawnRefusedRecently reports whether the refusal lastRefusal gives lies within the refusal window before now.
func spawnRefusedRecently(now time.Time, lastRefusal func() (time.Time, bool)) bool {
	last, noted := lastRefusal()
	return noted && now.Sub(last) <= spawnRefusalWindow
}

// Mark returns err marked with its transient class: err unchanged when nothing matches,
// and never double-wrapped when err already carries a mark of that class.
func Mark(err error) error {
	return markAs(err, Class(err))
}

// markAs returns err marked with class, or err unchanged when class is the one it already carries.
// An unmarked err carries the empty class.
func markAs(err error, class shedengine.TransientClass) error {
	if class == shedengine.TransientOf(err) {
		return err
	}
	return shedengine.MarkTransient(class, err)
}
