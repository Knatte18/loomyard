// dobbyrunwatch.go fills the run watch's seams of a dobby over a hub:
// a run's watch level, its post to the orch, and whether the run's arbiter holds its child's halted stop.

package beamcli

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// runWatchDeps fills the run watch's seams of the dobby of beam, whose worktree is worktree, over the hub of prime.
// settings reads a run's setting chain, and autonomy stamps each line with its run's autonomy level.
func runWatchDeps(prime, worktree *lymcwd.Location, beam string, settings *tickBoard, autonomy *runAutonomyStamps) dobbyengine.RunWatchDeps {
	return dobbyengine.RunWatchDeps{
		Level: func(slug string) (string, error) {
			chain, err := settings.taskSettingChain(slug)
			if err != nil {
				return "", err
			}
			return dobbyengine.LookupRunWatch(chain)
		},
		// The post carries its run's tag and no topic,
		// so no notice replaces an unread one, and the run's teardown drops it unread.
		Post: func(_ context.Context, slug, line string) (bool, error) {
			stamped := autonomy.stamp(slug, line)
			return orchcli.NotifyRunFrom(worktree, beam, dobbyProgram, creelengine.PostTags{Run: slug}, stamped)
		},
		ArbiterHolds: arbiterHoldsChildStop(prime),
	}
}

// arbiterHoldsChildStop returns a reader of whether the arbiter holds the halted stop of the run slug's child at now.
// It judges the stop by the rule batten's notice of the stop waits for the arbiter by, over the task worktree's facts.
// The stop's episode, and when the arbiter was seen off in it, are those the run's batten recorded for the child's state.
// A verdict the child recorded after that episode began means the record is of an earlier stop,
// and the episode then begins at the verdict.
// With no such record the episode begins when the child's status file was written.
// The driver's park marker ends the hold.
// A child with no status file, or one neither blocked nor awaiting, is not held.
func arbiterHoldsChildStop(prime *lymcwd.Location) func(slug string, now time.Time) (bool, error) {
	return func(slug string, now time.Time) (bool, error) {
		pair, err := pairLocation(prime, slug)
		if err != nil {
			return false, err
		}
		statusPath := shedrun.StatusFile(pair, shedrun.SelfRunID)
		status, found, err := state.ReadJSON[shedengine.Status](statusPath, shedrun.StatusLock(pair, shedrun.SelfRunID))
		if err != nil || !found || (status.State != shedengine.StateBlocked && status.State != shedengine.StateAwaiting) {
			return false, err
		}
		episodeState, since, offSeen, err := battenshed.StopEpisode(shedrun.ScratchDir(prime, slug), battenrecipe.NameRunShed)
		if err != nil {
			return false, err
		}
		if episodeState != status.State {
			offSeen = time.Time{}
			if since, _, err = modTimeIfPresent(statusPath); err != nil {
				return false, err
			}
		} else if verdictAt := lastVerdictAt(status.History); verdictAt.After(since) {
			// The child halted again before batten saw it run.
			since = verdictAt
		}
		parkAt, parked, err := modTimeIfPresent(shedrun.ParkMarker(pair, shedrun.SelfRunID))
		if err != nil {
			return false, err
		}
		reading, err := arbiterstop.HoldReading(pair, status)
		if err != nil {
			return false, err
		}
		holding, _ := battenshed.StopHold(reading, since, now, parkAt, parked, offSeen)
		return holding, nil
	}
}

// lastVerdictAt returns when the latest call of history's newest entry was recorded, zero for an empty history.
func lastVerdictAt(history []shedengine.HistoryEntry) time.Time {
	if len(history) == 0 {
		return time.Time{}
	}
	newest := history[len(history)-1]
	// A time that does not parse reads as zero, which moves no episode.
	at, _ := time.Parse(time.RFC3339, cmp.Or(newest.LastAt, newest.At))
	return at
}

// modTimeIfPresent returns path's modification time and reports whether path exists.
func modTimeIfPresent(path string) (time.Time, bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return info.ModTime(), true, nil
}
