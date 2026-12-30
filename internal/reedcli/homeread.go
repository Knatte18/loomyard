// homeread.go reads, on a timer, where the hub's terminal windows stand.
// A window moved by hand into a tile of another desktop is recorded as homed there.
// A window that its full home passed on goes back there once a tile is free.

package reedcli

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// windowHomeReadInterval is the least time between the starts of two reads of where the hub's windows stand.
const windowHomeReadInterval = 3 * time.Minute

// WindowHomeReader keeps the home of each terminal window of a hub on the desktop the operator moved it to.
// The next machine start or retile then puts the window back where the operator left it.
// A window counts once it stands in a tile of that desktop.
// The reader also takes a window that its full home passed on back to that home once a tile is free there.
// It reads on a timer alone, never runs two reads at once, and a slow read holds up no caller.
// Tick is not safe for concurrent use.
type WindowHomeReader struct {
	prime *lymcwd.Location
	// last is when the last read started, zero before the first.
	last time.Time
	// reading reports that a read runs;
	// only that read touches failures.
	reading  atomic.Bool
	failures logger.Episode
}

// NewWindowHomeReader returns the reader of the windows of the hub whose prime worktree is prime.
func NewWindowHomeReader(prime *lymcwd.Location) *WindowHomeReader {
	return &WindowHomeReader{prime: prime}
}

// Tick starts a read at now when none runs and the interval has passed since the last one started.
// The read follows the prime's desktop config and each worktree's placement mode,
// and it ends when ctx does.
// A read that fails is logged once per episode.
// A read cut short because ctx ended counts as no failure.
func (r *WindowHomeReader) Tick(ctx context.Context, now time.Time) {
	if r.reading.Load() || now.Sub(r.last) < windowHomeReadInterval {
		return
	}
	r.last = now
	r.reading.Store(true)
	go func() {
		defer r.reading.Store(false)
		r.read(ctx)
	}()
}

// read records the hub's windows that were moved into a tile of another desktop as homed there.
// It then takes the windows that await their home back to it.
func (r *WindowHomeReader) read(ctx context.Context) {
	queried, err := settleWindowHomes(ctx, r.prime)
	if err != nil {
		if ctx.Err() == nil {
			r.failures.Fail("reedcli: the hub's windows were not all read or taken home", "hub", r.prime.HubPath, "error", err)
		}
		return
	}
	// A read that asked KWin nothing says nothing of whether it answers again.
	if queried {
		r.failures.Recover("reedcli: where the hub's windows stand reads again", "hub", r.prime.HubPath)
	}
}

// settleWindowHomes records the windows of the hub of prime that were moved into a tile of another desktop
// as homed there, then takes the windows that await their home back to it.
// It logs each window it homed anew or moved.
// queried reports whether KWin was asked where the windows stand.
func settleWindowHomes(ctx context.Context, prime *lymcwd.Location) (queried bool, err error) {
	flow, retile, err := retileFlow(prime)
	if err != nil {
		return false, err
	}
	rehomed, queried, err := flow.RecordMovedHomes(ctx, kwinplace.HomeReadRequest{
		BoltDir: retile.BoltDir,
		Mode:    retile.Mode,
		Clients: func(worktree string) ([]int, error) { return sessionClientPIDs(prime.HubPath, worktree) },
	})
	if err != nil {
		return queried, err
	}
	for _, window := range rehomed {
		logger.Info("reedcli: a window moved by hand is homed on the desktop it stands on", "worktree", window.Worktree, "desktop", window.Desktop)
	}
	returned, err := flow.ReturnToFreedHomes(ctx, retile)
	for _, window := range returned {
		logger.Info("reedcli: a window went back to its home, which has a free tile again", "worktree", window.Worktree, "desktop", window.Desktop)
	}
	return queried, err
}
