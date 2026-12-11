// homeread.go reads, on a timer, where the hub's terminal windows stand, through internal/kwinplace.
// A window moved by hand into a tile of another desktop is recorded as homed there.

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
// It reads on a timer alone: Tick starts a read once the interval has passed since the last one started.
// Each read runs on a goroutine of its own and never two at once, so a slow KWin holds up no caller.
// Tick is not safe for concurrent use.
type WindowHomeReader struct {
	prime *lymcwd.Location
	// last is when the last read started, zero before the first.
	last time.Time
	// reading reports that a read runs; only that read touches failures.
	reading  atomic.Bool
	failures logger.Episode
}

// NewWindowHomeReader returns the reader of the windows of the hub whose prime worktree is prime.
func NewWindowHomeReader(prime *lymcwd.Location) *WindowHomeReader {
	return &WindowHomeReader{prime: prime}
}

// Tick starts a read at now when none runs and the interval has passed since the last one started.
// The read follows the prime's desktop config and each worktree's placement mode, as retile does,
// and it ends when ctx does.
// A read that fails is logged once per episode, and every window keeps its home.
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
func (r *WindowHomeReader) read(ctx context.Context) {
	rehomed, queried, err := recordMovedWindowHomes(ctx, r.prime)
	if err != nil {
		if ctx.Err() == nil {
			r.failures.Fail("reedcli: where the hub's windows stand was not read; every window keeps its home", "hub", r.prime.HubPath, "error", err)
		}
		return
	}
	// A read that asked KWin nothing says nothing of whether it answers again.
	if !queried {
		return
	}
	r.failures.Recover("reedcli: where the hub's windows stand reads again", "hub", r.prime.HubPath)
	for _, window := range rehomed {
		logger.Info("reedcli: a window moved by hand is homed on the desktop it stands on", "worktree", window.Worktree, "desktop", window.Desktop)
	}
}

// recordMovedWindowHomes records the windows of the hub of prime that were moved into a tile of another desktop.
// Each is recorded as homed there, and the ones homed anew are returned.
// queried reports whether KWin was asked where the windows stand.
func recordMovedWindowHomes(ctx context.Context, prime *lymcwd.Location) (rehomed []kwinplace.RehomedWindow, queried bool, err error) {
	flow, retile, err := retileFlow(prime)
	if err != nil {
		return nil, false, err
	}
	return flow.RecordMovedHomes(ctx, kwinplace.HomeReadRequest{
		BoltDir: retile.BoltDir,
		Mode:    retile.Mode,
		Clients: func(worktree string) ([]int, error) { return sessionClientPIDs(prime.HubPath, worktree) },
	})
}
