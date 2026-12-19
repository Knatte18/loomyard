// innerrun_haltquiet.go reads, for a reader outside the Run-Shed row, whether a halted child's pass has work yet.
// It also holds the revive of a halted child's dead driver strand and the revived marker that reading rests on.

package battenshed

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// The results a revived marker records.
const (
	// reviveResultOK is a revive that left the driver strand live.
	reviveResultOK = "ok"
	// reviveResultFailed is a revive that failed or left the driver strand not live.
	reviveResultFailed = "failed"
	// reviveResultNone is a halt whose child had no driver strand to revive.
	reviveResultNone = "none"
)

// readReviveResult reads the revived marker of producer under scratchDir: the result it records, and whether it exists.
// A marker that holds no pid and result pair reads with an empty result, and one that does not read reads as absent.
func readReviveResult(scratchDir, producer string) (result string, found bool) {
	raw, err := os.ReadFile(revivedFile(scratchDir, producer))
	if err != nil {
		return "", false
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		return "", true
	}
	return fields[1], true
}

// writeRevivedMarker records result as the episode's revive in the revived marker, beside this process's pid.
// A failed write only warns: the next probe then reads the revive as not spent.
func (p *innerRunProducer) writeRevivedMarker(result string) {
	markerPath := revivedFile(p.scratchDir, p.name)
	if err := os.MkdirAll(p.scratchDir, 0o755); err != nil {
		logger.Warn("battenshed: create scratch directory for revived marker failed", "producer", p.name, "slug", p.slug, "scratchDir", p.scratchDir, "error", err)
		return
	}
	if err := os.WriteFile(markerPath, []byte(strconv.Itoa(os.Getpid())+" "+result+"\n"), 0o644); err != nil {
		logger.Warn("battenshed: write revived marker failed", "producer", p.name, "slug", p.slug, "path", markerPath, "error", err)
	}
}

// HaltQuiet reports whether the record under scratchDir shows nothing for a pass of producer to do at now.
// child is the blocked or failed child's status as the reader read it,
// and childModified is the modification time of the status file it was read from.
// A scheduler that reads it true can hold the next pass until the child's status is written or the reading turns false.
// It reads true only when every one of these holds:
//   - a pass saw this halt: the record's episode is in child's state and the halt-warned marker holds child's history length;
//   - no other machine stands as the run's owner and no owner check is due;
//   - the episode's revive is spent: it was tried, or the child had no driver strand to revive;
//   - the episode's state-changed notice went or was dropped, and so did its driver-dead notice after a failed revive;
//   - the binary re-step of this halt is off, or its next check is due after now;
//   - no resume re-step of this halt is owed by now: the halt is no resume stop,
//     or the status file was not written since the re-step saw it,
//     and its spawn went, its attempts ran out or its next check is due after now.
//
// A missing record or marker reads as false, and a read that fails for another reason is returned.
func HaltQuiet(scratchDir, producer string, child shedengine.Status, childModified, now time.Time) (bool, error) {
	if child.State != shedengine.StateBlocked && child.State != shedengine.StateFailed {
		return false, nil
	}
	memory, found, err := state.ReadJSON[innerRunMemory](innerRunMemoryFile(scratchDir, producer), innerRunMemoryLockFile(scratchDir, producer))
	if err != nil || !found {
		return false, err
	}
	episode, restep := memory.Episode, memory.Restep
	if !episode.Known || episode.State != child.State || memory.OwnedBy != "" || memory.OwnerDue {
		return false, nil
	}
	if restep.Stop != restepStopKey(child) || !restep.Off && !restep.NextAt.After(now) {
		return false, nil
	}
	if resume := memory.ResumeRestep; resume.Stop == restep.Stop {
		due := resumeRestepOwed(resume.Spawned, resume.Attempts) && !resume.NextAt.After(now)
		if due || !resume.Written.Equal(childModified) {
			return false, nil
		}
	}
	warned, err := os.ReadFile(haltWarnedFile(scratchDir, producer))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(string(warned)) != strconv.Itoa(len(child.History)) {
		return false, nil
	}
	result, tried := readReviveResult(scratchDir, producer)
	if !tried {
		return false, nil
	}
	stamp := episode.Since.UnixNano()
	owed := []string{noticeKey(noticeStateChanged, child.State, stamp)}
	if result == reviveResultFailed {
		owed = append(owed, noticeKey(noticeDriverDead, child.State, stamp))
	}
	sent := readNoticeKeys(noticeEpisodeFile(scratchDir, producer))
	for _, key := range owed {
		if !slices.Contains(sent, key) && !episode.Deliveries[key].Dropped {
			return false, nil
		}
	}
	return true, nil
}

// driverRevival reports what a revive of the child's driver strand found.
type driverRevival struct {
	// startFallback is true when the halted reason should also name `lym loom start`:
	// the child has no driver strand in reed state, or a revive failed in this episode.
	startFallback bool
}

// reviveDeadDriver brings back the dead driver strand of a halted or awaiting child, at most once per episode.
// It does so by reviving the child's strands.
// A retiring strand is left to `lym loom start`.
// A live strand needs nothing.
// A child with no driver strand has nothing to revive, which it never tells from a Go-driven child by the seed.
// The attempt, or the finding of no strand, is recorded in the revived marker, which stands until the episode ends;
// a marker recording an attempt says the episode was tried, since each pass builds a new producer.
// It changes no run state and removes no park marker.
// Every failure is warned about and never fails the row; a repeating strand is read once per episode.
func (p *innerRunProducer) reviveDeadDriver(ctx context.Context) driverRevival {
	strand, err := p.deps.DriverStrand(ctx)
	if err != nil {
		p.seamFailed(failDriverStrandRead, err)
		return driverRevival{}
	}
	p.seamRecovered(failDriverStrandRead)
	switch strand {
	case ChildDriverNone:
		if _, found := readReviveResult(p.scratchDir, p.name); !found {
			p.writeRevivedMarker(reviveResultNone)
		}
		return driverRevival{startFallback: true}
	case ChildDriverDead:
	default:
		return driverRevival{}
	}

	if result, found := readReviveResult(p.scratchDir, p.name); found && result != reviveResultNone {
		// Already tried in this episode,
		// and the strand is dead still.
		return driverRevival{startFallback: true}
	}

	logger.Info("battenshed: reviving the halted child's dead driver strand", "producer", p.name, "slug", p.slug)
	reviveErr := p.deps.ReviveStrands(ctx)
	after, readErr := p.deps.DriverStrand(ctx)
	revived := reviveErr == nil && readErr == nil && after == ChildDriverLive
	result := reviveResultFailed
	if revived {
		result = reviveResultOK
	} else {
		logger.Warn("battenshed: the revive left the child's driver strand not live", "producer", p.name, "slug", p.slug, "revive_error", reviveErr, "read_error", readErr, "strand", after)
	}
	p.writeRevivedMarker(result)
	return driverRevival{startFallback: !revived}
}
