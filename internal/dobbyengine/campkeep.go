// campkeep.go implements the keep of the hub's tent camp, so that a dead camp comes back with nobody doing anything.

package dobbyengine

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// campCheckEvery is the time between two looks at the camp.
	campCheckEvery = time.Minute
	// campRetryCeiling caps that time while the keep fails, also over a policy that lets no tent start.
	campRetryCeiling = 10 * time.Minute
)

// campKeep is what a dobby remembers of its keep of the camp.
// The zero value is a keep that has not failed.
type campKeep struct {
	// down is open while the keep fails.
	down logger.Episode
	// look receives the outcome of the look in flight, and is nil when there is none.
	look chan error
	// next is the earliest time of the next look, and delay the wait that leads to it.
	next  time.Time
	delay time.Duration
}

// keepCamp has the hub's camp looked at, and started or renewed when it has to be, without waiting for either.
// One look runs at a time, and the wait after a failed one grows.
func (d *daemon) keepCamp(ctx context.Context, now time.Time) {
	if d.deps.KeepCamp == nil {
		return
	}
	keep, worktree := &d.camp, d.geom.WorktreeName
	if keep.look != nil {
		select {
		case err := <-keep.look:
			keep.look = nil
			if err != nil {
				keep.delay = min(max(keep.delay*2, campCheckEvery), campRetryCeiling)
				keep.down.Fail("dobbyengine: the hub's tents cannot start", "worktree", worktree, "error", err)
			} else {
				keep.delay = campCheckEvery
				keep.down.Recover("dobbyengine: the keep of the hub's tent camp works again", "worktree", worktree)
			}
			keep.next = now.Add(keep.delay)
		default:
			return
		}
	}
	if now.Before(keep.next) {
		return
	}
	look := make(chan error, 1)
	keep.look = look
	keepUp := d.deps.KeepCamp
	go func() { look <- keepUp(ctx) }()
}
