// creelkeep.go implements the keep of the hub's creel daemon.
// Each tick of every dobby runs it first, since an agent inside a tent cannot start the daemon itself.

package dobbyengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// creelRetryBase is the shortest time between two starts of a creel daemon that does not come up.
	creelRetryBase = 5 * time.Second
	// creelMaxStarts caps the starts in a row, failed ones included, that no answering daemon followed.
	creelMaxStarts = 5
)

// creelKeep is what a dobby remembers of its keep of the creel daemon.
// The zero value is a daemon last seen answering.
type creelKeep struct {
	// down is open while the keep fails, and capped while it has stopped starting.
	// They are separate so that reaching the cap warns although down already has.
	down, capped logger.Episode
	// starts counts the starts since a look last found the daemon answering.
	starts int
	// next is the earliest time of the next start, and delay the wait that led to it.
	next  time.Time
	delay time.Duration
}

// keepCreel looks whether the hub's creel daemon answers, and has it started when none does.
// After a start, or a failed one, the next start waits, up to a minute.
// After creelMaxStarts starts in a row it starts none until a look finds the daemon answering.
func (d *daemon) keepCreel(now time.Time) {
	if d.deps.CreelAnswers == nil {
		return
	}
	keep, worktree := &d.creel, d.geom.WorktreeName
	answers, err := d.deps.CreelAnswers()
	if err != nil {
		keep.down.Fail("dobbyengine: the look for the creel daemon failed", "worktree", worktree, "error", err)
		return
	}
	if answers {
		keep.next, keep.delay, keep.starts = time.Time{}, 0, 0
		keep.down.Recover("dobbyengine: the creel daemon answers again", "worktree", worktree)
		keep.capped.Recover("dobbyengine: the creel daemon is started again when it is lost", "worktree", worktree)
		return
	}
	if now.Before(keep.next) {
		return
	}
	if keep.starts > 0 {
		keep.down.Fail("dobbyengine: no creel daemon answers after a start", "worktree", worktree, "starts", keep.starts)
	}
	if keep.starts >= creelMaxStarts {
		keep.capped.Fail("dobbyengine: the creel daemon did not come up, so no further start is made; way forward: read the hub's daemon log, then run `lym creel inbox` in a worktree of the hub outside a tent",
			"worktree", worktree, "starts", keep.starts)
		return
	}
	keep.starts++
	keep.delay = min(max(keep.delay*2, creelRetryBase), idleCeiling)
	keep.next = now.Add(keep.delay)
	if err := d.deps.StartCreel(); err != nil {
		keep.down.Fail("dobbyengine: the start of the creel daemon failed", "worktree", worktree, "error", err)
	}
}
