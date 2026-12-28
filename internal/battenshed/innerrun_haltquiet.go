// innerrun_haltquiet.go reads from a run's records whether a child's driver runs and whether a halted child has work.

package battenshed

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
)

// DriverLive reports whether the beat at path was written within shedverbs.DriverBeatStale of now.
// The child's --until-stop waiter rewrites that beat at its start and at every wake.
// Such a beat therefore shows that the waiter ran in that window.
// Reading it costs no process and no multiplexer round trip.
// No beat, or one as old as that window or as far ahead of now, reads as not live.
// That says only that the beat cannot vouch for a driver.
func DriverLive(path string, now time.Time) (bool, error) {
	at, found, err := shedverbs.ReadDriverBeat(path)
	if err != nil || !found {
		return false, err
	}
	// A beat far ahead of now, left before the wall clock stepped back, must not stay live until the clock passes it.
	age := now.Sub(at)
	return age > -shedverbs.DriverBeatStale && age < shedverbs.DriverBeatStale, nil
}

// HaltQuiet reports whether the record under scratchDir shows nothing for a pass of producer to do at now.
// child is the blocked or failed child's status,
// and childModified is the modification time of the status file it was read from.
// While it reads true, the next pass can be held until the child's status is written or the reading turns false.
// It reads true only when every one of the following holds.
// A pass saw this halt: the record's episode is in child's state and the halt-warned marker holds child's history length.
// No other machine stands as the run's owner and no owner check is due.
// The episode's state-changed notice went or was dropped.
// The binary re-step of this halt is off, or its next check is due after now.
// No resume re-step of this halt is owed by now: the halt is no resume stop,
// or the status file was not written since the re-step saw it,
// and its spawn went, its attempts ran out or its next check is due after now.
// A missing record or marker reads as false.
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
	owed := noticeKey(noticeStateChanged, child.State, episode.Since.UnixNano())
	sent := readNoticeKeys(noticeEpisodeFile(scratchDir, producer))
	return slices.Contains(sent, owed) || episode.Deliveries[owed].Dropped, nil
}
