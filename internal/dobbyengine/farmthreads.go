// farmthreads.go tells the operator when the number of threads a farm lets gate runs use changes.
// The line goes to Slack while the operator is away and the orch's slack button is on, and to the orch otherwise.

package dobbyengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// farmLinePrefix is the literal the line about a farm's threads begins with.
const farmLinePrefix = "[dobby farm]"

// FarmThreads is what the newest gate record of one farm that names a thread count says.
type FarmThreads struct {
	// Farm is the farm machine's name.
	Farm string
	// Threads is how many threads the farm let that run use.
	Threads int
	// At is when the run started.
	At time.Time
}

// FarmThreadsState is the thread count of one farm the operator last heard of, or the first one read.
type FarmThreadsState struct {
	Threads int `json:"threads"`
	// At is the start of the newest run read with that count.
	At time.Time `json:"at"`
}

// farmThreads tells of each farm whose newest thread count differs from the count held.
// It reads the counts at most once per waitCheckInterval.
// A line that does not go out leaves the held count, so a later check tells of it.
func (d *daemon) farmThreads(ctx context.Context, now time.Time) {
	if d.deps.FarmThreads == nil || !waitCheckDue(now, d.lastFarmCheck) {
		return
	}
	d.lastFarmCheck = now
	readings, err := d.deps.FarmThreads()
	if err != nil {
		d.farmFailures.Fail("dobbyengine: the farms' thread counts do not read; no check this minute", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.farmFailures.Recover("dobbyengine: the farms' thread counts read again", "worktree", d.geom.WorktreeName)
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		logger.Warn("dobbyengine: the state record is unreadable; no farm thread check this minute", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	for _, reading := range readings {
		held, known := current.FarmThreads[reading.Farm]
		if known && !reading.At.After(held.At) {
			continue
		}
		if known && held.Threads != reading.Threads && !d.tellFarmThreads(ctx, now, reading, held.Threads) {
			continue
		}
		err := UpdateState(d.geom.StatePath, func(s *State) error {
			if s.FarmThreads == nil {
				s.FarmThreads = map[string]FarmThreadsState{}
			}
			s.FarmThreads[reading.Farm] = FarmThreadsState{Threads: reading.Threads, At: reading.At}
			return nil
		})
		if err != nil {
			logger.Warn("dobbyengine: a farm's thread count could not be recorded", "farm", reading.Farm, "error", err)
		}
	}
}

// tellFarmThreads sends the line about the farm of reading, whose count was before, and reports whether it went out.
func (d *daemon) tellFarmThreads(ctx context.Context, now time.Time, reading FarmThreads, before int) bool {
	text := fmt.Sprintf("farm %s now lets gate runs use %d threads; the runs before could use %d", reading.Farm, reading.Threads, before)
	line := farmLinePrefix + " " + text
	if d.operatorAwayOnSlack() {
		if err := d.deps.KnockOff.Slack(ctx, line); err != nil {
			logger.Warn("dobbyengine: a farm's thread count was not posted to Slack", "farm", reading.Farm, "error", err)
			return false
		}
	} else if !d.post(ctx, line) {
		return false
	}
	d.logLine(now, text)
	return true
}

// operatorAwayOnSlack reports whether the operator is away and the orch's slack button is on.
// A state that does not read counts as neither, so the line goes to the orch.
func (d *daemon) operatorAwayOnSlack() bool {
	if d.deps.WaitReminders.Away == nil || d.deps.KnockOff.Reach == nil || d.deps.KnockOff.Slack == nil {
		return false
	}
	away, err := d.deps.WaitReminders.Away()
	if err != nil {
		logger.Warn("dobbyengine: the away state is unreadable; the farm line goes to the orch", "error", err)
		return false
	}
	if !away {
		return false
	}
	reach, err := d.deps.KnockOff.Reach()
	if err != nil {
		logger.Warn("dobbyengine: the Slack reach is unreadable; the farm line goes to the orch", "error", err)
		return false
	}
	return reach.ButtonOn
}
