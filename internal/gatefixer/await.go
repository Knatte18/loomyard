// await.go implements the bounded wait on a fixer strand.
// The wait ends done once the reply file exists.
// It ends dead when the turn ends without one, when the strand is gone, or when the timeout passes.

package gatefixer

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// pollTick is how often Await re-reads the fixer's state.
const pollTick = time.Second

// pollFailureLimit is how many polls in a row may fail to read the fixer's state before Await returns the failure.
// A read that fails for a moment then never ends a healthy fixer.
const pollFailureLimit = 5

// Result is one bounded wait's outcome.
type Result struct {
	// Status is StatusRunning when the wait elapsed first, else StatusDone or StatusDead.
	Status string
	// DeadReason is set only when Status is StatusDead.
	DeadReason string
	// Reply is the reply file's content, set only when Status is StatusDone.
	Reply string
	// ElapsedS is the seconds since the spawn.
	ElapsedS int
	// EndedAt is when the wait found the fixer ended, zero when Status is StatusRunning.
	EndedAt time.Time
	// Warnings are cleanup failures that change no status.
	Warnings []string
}

// Await blocks for about wait for rec's fixer to reach a terminal classification, polling once a second on deps.Clock.
// The fixer is done once rec.ReplyPath exists.
// A fixer whose newest turn the usage limit ended is held while a Starter with the UsageLimitHolder capability holds it.
// It is dead in three cases, checked in this order.
// Its newest turn ended without a reply (DeadReasonAsking).
// Its strand is gone.
// The reason is then DeadReasonInterrupted when lym recorded its shuttle run as interrupted.
// A machine stop leaves a run recorded that way.
// Any other gone strand is DeadReasonDied.
// The timeout has passed since the spawn (DeadReasonTimeout).
// The time the fixer's run waited at usage limits counts toward none of it.
// Neither does the time it waited on gate calls of its own, as a Starter with the WaitReader capability tells it.
// The strand is read before the timeout.
// A fixer a stop ended is therefore never reported as slow, however long the stop lasted.
// A wait that elapses first returns StatusRunning.
// A poll that fails to read the fixer's state is read again on the next tick, past the wait if need be.
// Await returns the failure once pollFailureLimit polls in a row failed.
// Every terminal result stops the strand; only done also reads the reply and removes the run directory.
// A failed stop, reply read or removal is a warning.
// Await never marks rec terminal: the caller does, through its store.
func Await(deps Deps, rec *Record, timeout, wait time.Duration) (*Result, error) {
	spawnedAt, err := time.Parse(time.RFC3339, rec.SpawnedAt)
	if err != nil {
		return nil, fmt.Errorf("gatefixer: parse the fixer's recorded spawnedAt %q: %w", rec.SpawnedAt, err)
	}
	engine, err := deps.Engines.Lookup(rec.Engine)
	if err != nil {
		return nil, fmt.Errorf("gatefixer: resolve the engine %q the fixer ran under: %w", rec.Engine, err)
	}
	clock := deps.Clock

	classify := func() (status, deadReason string, terminal bool, err error) {
		if _, err := os.Stat(rec.ReplyPath); err == nil {
			return StatusDone, "", true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", "", false, fmt.Errorf("gatefixer: stat fixer reply %s: %w", rec.ReplyPath, err)
		}
		held, err := holdAtUsageLimit(deps, rec, engine)
		if err != nil {
			return "", "", false, err
		}
		if !held {
			turnEnded, err := TurnEndedAfter(rec.EventsPath, rec.EventsOffset, engine, TurnEndRead{Now: clock.Now()})
			if err != nil {
				return "", "", false, err
			}
			if turnEnded {
				return StatusDead, DeadReasonAsking, true, nil
			}
		}
		live, err := StrandLive(deps.Reed, rec.StrandGUID)
		if err != nil {
			return "", "", false, err
		}
		if !live {
			return StatusDead, goneStrandReason(deps, rec.StrandGUID), true, nil
		}
		now := clock.Now()
		if elapsed := now.Sub(spawnedAt); elapsed > timeout && elapsed > timeout+runWaited(deps, rec.StrandGUID, spawnedAt, now) {
			return StatusDead, DeadReasonTimeout, true, nil
		}
		return StatusRunning, "", false, nil
	}

	deadline := clock.Now().Add(wait)
	var status, deadReason string
	// A failing poll ignores the deadline: a wait that returned running mid-failure would restart the count,
	// so a read that never recovers would never end the fixer.
	failures := 0
	for {
		var terminal bool
		status, deadReason, terminal, err = classify()
		if err != nil {
			failures++
			if failures >= pollFailureLimit {
				return nil, err
			}
			logger.Warn("gatefixer: a poll of the fixer's state failed; it is read again on the next tick", "strand", rec.StrandGUID, "failures", failures, "error", err)
			clock.Sleep(pollTick)
			continue
		}
		failures = 0
		if terminal || clock.Now().After(deadline) {
			break
		}
		clock.Sleep(pollTick)
	}

	now := clock.Now()
	result := &Result{Status: status, DeadReason: deadReason, ElapsedS: int(now.Sub(spawnedAt).Seconds())}
	if status == StatusRunning {
		return result, nil
	}
	result.EndedAt = now

	if err := shuttleengine.IgnoreStrandNotListed(deps.Stopper.StopStrand(rec.StrandGUID)); err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("stop strand %s: %v", rec.StrandGUID, err))
	}
	if status == StatusDone {
		reply, err := os.ReadFile(rec.ReplyPath)
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("read reply %s: %v", rec.ReplyPath, err))
		}
		result.Reply = string(reply)
		if rec.ShuttleRunDir != "" {
			if err := os.RemoveAll(rec.ShuttleRunDir); err != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("remove run dir %s: %v", rec.ShuttleRunDir, err))
			}
		}
	}
	return result, nil
}

// holdAtUsageLimit reports whether the starter holds rec's fixer at the usage limit that ended its newest turn.
// A starter without the UsageLimitHolder capability holds nothing.
// Neither does a fixer with no turn end newer than its last turn start.
// A hold that fails holds nothing and is logged, so the turn end is judged as it stands.
func holdAtUsageLimit(deps Deps, rec *Record, engine shuttleengine.Engine) (bool, error) {
	holder, ok := deps.Starter.(UsageLimitHolder)
	if !ok {
		return false, nil
	}
	turnEnd, found, err := newestTurnEnd(rec.EventsPath, rec.EventsOffset, engine)
	if err != nil || !found {
		return false, err
	}
	held, err := holder.HoldAtUsageLimit(rec.StrandGUID, turnEnd)
	if err != nil {
		logger.Warn("gatefixer: the hold of a fixer at a usage limit failed; its turn end is judged as it stands", "strand", rec.StrandGUID, "error", err)
		return false, nil
	}
	return held, nil
}

// runWaited returns how long the shuttle run of strand guid waited inside the window from to.
// A Starter without the WaitReader capability tells of usage-limit waits alone.
// A run record that cannot be found or read waited none.
func runWaited(deps Deps, guid string, from, to time.Time) time.Duration {
	run, _, err := shuttleengine.FindRun(deps.ShuttleCfg, deps.AnchorRoot, guid)
	if err != nil {
		return 0
	}
	if reader, ok := deps.Starter.(WaitReader); ok {
		return reader.WaitedWithin(run, from, to)
	}
	return run.UsageLimitWaitWithin(from, to)
}

// goneStrandReason is the dead reason of the fixer whose strand guid is gone.
// It is DeadReasonInterrupted when the fixer's shuttle run record marks the run interrupted.
// It is DeadReasonDied otherwise.
// A run record that cannot be found or read also leaves the fixer died.
func goneStrandReason(deps Deps, guid string) string {
	run, _, err := shuttleengine.FindRun(deps.ShuttleCfg, deps.AnchorRoot, guid)
	if err == nil && run.Interrupted {
		return DeadReasonInterrupted
	}
	return DeadReasonDied
}
