// passlimit.go bounds how long a pass or a leftover teardown may stay in flight,
// so one that hangs gives up its place and does not hold off the re-exec for good.

package dobbyengine

import (
	"context"
	"fmt"
	"runtime/pprof"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// passLimit is how long a pass or a leftover teardown may stay in flight before the dobby gives it up.
// Only time awake counts, and for a pass none from before the end of a pause over the run or of a network wait.
// It is far above the time a pass at work takes, since giving one up cuts off what it does.
const passLimit = 6 * time.Hour

// passOverdue reports whether the pass f of slug has been in flight past its limit.
// The count starts when it first sees the pass.
// It starts again while a pause covers slug or its run waits out a network failure.
// A pause record that does not read counts as a pause.
func (d *daemon) passOverdue(slug string, f flight) bool {
	awake := d.deps.Awake()
	if !f.counted || d.passWaits(slug) {
		f.counted, f.countedFrom = true, awake
		d.flights[slug] = f
		return false
	}
	return awake-f.countedFrom >= passLimit
}

// collectHeldExits reads the passes' exits on a tick at now that schedules nothing, giving up the overdue ones.
// standing names the anchor change that stands, empty for none.
// While one stands it reads nothing, since an exit may post a notice and a standing change sends none.
func (d *daemon) collectHeldExits(ctx context.Context, now time.Time, standing string) {
	if standing != "" {
		return
	}
	d.tickCtx = ctx
	d.collectExits(now)
}

// runWaits reports whether the run of slug waits out a network failure.
// It goes by the last listing while that is the last tick's, and reads the run afresh once it is older.
func (d *daemon) runWaits(slug string) bool {
	if !d.listingKept && d.deps.RunWaits != nil {
		return d.deps.RunWaits(slug)
	}
	return slices.ContainsFunc(d.listedRuns, func(run RunView) bool { return run.Slug == slug && run.Waiting })
}

// passWaits reports whether a pause covers slug, or its run waits out a network failure.
func (d *daemon) passWaits(slug string) bool {
	if d.runWaits(slug) {
		return true
	}
	if d.deps.PauseCovers == nil {
		return false
	}
	covered, err := d.deps.PauseCovers(slug)
	return covered || err != nil
}

// overdueExit returns the exit the dobby gives the pass of slug it gives up.
// It logs what every goroutine of the process stands at, which tells where the pass hangs.
func overdueExit(slug string) PassExit {
	logger.Error("dobbyengine: a pass did not end and is given up", "slug", slug, "limit", passLimit, "stack", goroutineStacks())
	return PassExit{Code: PassExitOverdue, Error: fmt.Sprintf("the pass had not ended after %d hours", int(passLimit.Hours()))}
}

// overdueTeardownResults returns the results the dobby gives a teardown of pairs it gives up: a failure for each.
// It logs what every goroutine of the process stands at, which tells where the teardown hangs.
func overdueTeardownResults(pairs []LeftoverPair) map[string]error {
	reason := fmt.Errorf("the teardown had not ended after %d hours", int(passLimit.Hours()))
	results := make(map[string]error, len(pairs))
	for _, pair := range pairs {
		results[pair.Slug] = reason
	}
	logger.Error("dobbyengine: a leftover teardown did not end and is given up", "pairs", pairs, "limit", passLimit, "stack", goroutineStacks())
	return results
}

// goroutineStacks returns the stack of every goroutine of the process, as far as they could be read.
func goroutineStacks() string {
	var stacks strings.Builder
	if err := pprof.Lookup("goroutine").WriteTo(&stacks, 1); err != nil {
		logger.Warn("dobbyengine: the goroutine stacks could not be read", "error", err)
	}
	return stacks.String()
}

// leavesPassBehind reports whether a pass that exited with code may still hold file locks and run goroutines.
func leavesPassBehind(code int) bool {
	return code == PassExitPanicked || code == PassExitOverdue
}
