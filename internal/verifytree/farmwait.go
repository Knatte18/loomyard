// farmwait.go declares FarmWait, the bounded wait of a verify whose command got no verdict from the farm.

package verifytree

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pacedwait"
)

// farmWaitLimit is the limit of a built wait: long enough for a farm machine's restart, update or short absence.
const farmWaitLimit = 4 * time.Hour

// The pause before a command runs again after a farm fault starts at farmPauseBase.
// It doubles to farmPauseCeiling while the farm gives no verdict.
const (
	farmPauseBase    = 2 * time.Minute
	farmPauseCeiling = 15 * time.Minute
)

// FarmWait is how a verify waits for a farm that gave its command no verdict.
type FarmWait struct {
	// Limit is the most time one verify pauses in all, the command's own runs not counted.
	Limit time.Duration
	// Sleep waits d or until ctx ends, and returns ctx's error in that case.
	Sleep func(ctx context.Context, d time.Duration) error
}

// NewFarmWait returns the wait a site tells when its run is to outlast a farm outage of a few hours.
func NewFarmWait() *FarmWait {
	return &FarmWait{Limit: farmWaitLimit, Sleep: pacedwait.Sleep}
}

// farmOutage is the time one verify has paused for the farm so far.
type farmOutage struct {
	wait   *FarmWait
	waited time.Duration
	pause  time.Duration
}

// nextPause returns the pause before the command runs again, and 0 when there is no wait or its limit is spent.
func (o *farmOutage) nextPause() time.Duration {
	if o.wait == nil {
		return 0
	}
	o.pause = min(max(2*o.pause, farmPauseBase), farmPauseCeiling)
	return min(o.pause, o.wait.Limit-o.waited)
}

// hold pauses for d under a marker that says the verify waits for the farm, and counts d as waited.
// log is the output of the run that got no verdict.
func (o *farmOutage) hold(ctx context.Context, p Paths, site Site, command, log string, d time.Duration) error {
	logger.Warn("verifytree: the farm gave the verify command no verdict; it runs again after a pause",
		"site", site.Label, "attempt", site.Attempt, "pause", d, "waited", o.waited, "limit", o.wait.Limit, "log", log)
	now := time.Now()
	marker := Marker{Site: site.Label, Attempt: site.Attempt, Command: command, Started: now, PID: os.Getpid(), State: MarkerStateFarm, WaitStarted: now}
	if err := writeMarker(p.Marker, marker); err != nil {
		return err
	}
	defer os.Remove(p.Marker)
	if err := o.wait.Sleep(ctx, d); err != nil {
		return fmt.Errorf("verifytree: verify cancelled: %w", err)
	}
	o.waited += d
	return nil
}
