// foreignwaits.go implements the waits on other hubs' board entries.
// The dobby rereads them and tells the orch once when one lands or is gone unseen done.
//
// The waits on other hubs' board entries:
//
//   - At its start step, before it reads the board's tasks, each dobby rereads through Deps.ForeignWaits
//     the other hubs' entries that the open entries it drives wait on.
//     Deps.ForeignWaits refreshes the board's record of those entries as it reads them.
//     A tick that did not list every run rereads none, once a reread since that listing told every line it owed.
//   - A wait owes the orch one line through Deps.Notice once its entry is seen done.
//     It owes one too once its entry is gone from its hub's board without having been seen done.
//     An open wait owes none, and neither does one whose hub's board never read.
//   - The state record remembers the state each wait told of, so each is told once;
//     a failed post goes again at the next tick, and the memory keeps only the waits still listed and not open.
//   - No line is posted while the state record cannot be written.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ForeignWait is one entry of another hub's board that open entries this dobby drives wait on, as the last read found it.
type ForeignWait struct {
	// Ref is the dependency as depends_on names it, `<hub shortname>:<slug>`.
	Ref string
	// Handle is the entry's handle at the last read that found it, empty while none has.
	Handle string
	// State is boardengine.ForeignOpen, ForeignDone or ForeignGone, empty while no read of its hub's board succeeded.
	State string
	// Waiters are the slugs of the open entries this dobby drives that wait on it.
	Waiters []string
}

// foreignWaitReads guards the read of the waits on other hubs' entries.
var foreignWaitReads logger.Episode

// foreignWaitMemory guards the read and write of the memory of the states the orch was told of.
var foreignWaitMemory logger.Episode

// foreignWaitPosts guards each wait's line to the orch, by the wait's Ref.
var foreignWaitPosts logger.EpisodeSet

// foreignNotice is one line a wait on another hub's entry owes the orch, with the state the line tells of.
type foreignNotice struct {
	ref, line, state string
}

// owedForeignNotices returns the line each wait owes the orch, in waits order.
// told holds the state each wait last told the orch of, by Ref.
// A wait owes one line once its entry is seen done, and one once its entry is gone without having been seen done.
// A wait already told of its state owes none, and so does an open wait or one whose hub's board never read.
func owedForeignNotices(told map[string]string, waits []ForeignWait) []foreignNotice {
	var owed []foreignNotice
	for _, wait := range waits {
		if told[wait.Ref] == wait.State {
			continue
		}
		name := wait.Ref
		if hub, _, _ := boardengine.ParseForeignRef(wait.Ref); wait.Handle != "" {
			name = fmt.Sprintf("%s%s%s (%s)", hub, boardengine.ForeignRefSeparator, wait.Handle, wait.Ref)
		}
		waiters := strings.Join(wait.Waiters, ", ")
		switch wait.State {
		case boardengine.ForeignDone:
			line := fmt.Sprintf("%s %s landed on its hub's board, which ends the waits of %s on it", runNoticePrefix, name, waiters)
			owed = append(owed, foreignNotice{ref: wait.Ref, line: line, state: wait.State})
		case boardengine.ForeignGone:
			line := fmt.Sprintf("%s %s is gone from its hub's board without having been seen done, so it may have been removed unbuilt; the waits of %s on it stand until lym board set-deps drops them", runNoticePrefix, name, waiters)
			owed = append(owed, foreignNotice{ref: wait.Ref, line: line, state: wait.State})
		}
	}
	return owed
}

// foreignWaits rereads the waits on other hubs' entries, unless the tick may use the kept reading.
// It posts each line a wait owes and remembers each as it goes out, so each state is told once.
// The memory keeps only the waits still listed and not open, so a wait that opens again is told of its next state.
// A nil Deps.ForeignWaits reads none.
// A read that fails but still lists waits is acted on, and any other failure is only logged.
func (d *daemon) foreignWaits(ctx context.Context, now time.Time) {
	if d.deps.ForeignWaits == nil || (d.kept.usable && d.kept.foreignWaitsRead) {
		return
	}
	waits, err := d.deps.ForeignWaits()
	settled := err == nil
	if err != nil {
		foreignWaitReads.Fail("dobbyengine: the waits on other hubs' entries do not read cleanly; they are read again at the next tick", "worktree", d.geom.WorktreeName, "error", err)
		if len(waits) == 0 {
			return
		}
	} else {
		foreignWaitReads.Recover("dobbyengine: the waits on other hubs' entries read again", "worktree", d.geom.WorktreeName)
	}
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		foreignWaitMemory.Fail("dobbyengine: the memory of the waits on other hubs' entries is unreadable; no line is posted", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	told := map[string]string{}
	for _, wait := range waits {
		if state, held := record.ForeignWaits[wait.Ref]; held && wait.State != boardengine.ForeignOpen {
			told[wait.Ref] = state
		}
	}
	// Written before any post, so a state record that takes no write posts nothing it would then forget.
	if !d.rememberForeignWaits(told) {
		return
	}
	for _, notice := range owedForeignNotices(told, waits) {
		if err := d.deps.Notice(ctx, notice.line); err != nil {
			foreignWaitPosts.Fail(notice.ref, "dobbyengine: the line of a wait on another hub's entry did not go out; it is tried again at the next tick", "ref", notice.ref, "error", err)
			settled = false
			continue
		}
		foreignWaitPosts.Recover(notice.ref, "dobbyengine: the line of a wait on another hub's entry went out", "ref", notice.ref)
		d.logLine(now, "foreign wait "+notice.ref+": "+notice.line)
		told[notice.ref] = notice.state
		d.rememberForeignWaits(told)
	}
	d.kept.foreignWaitsRead = settled
}

// rememberForeignWaits records told as the states the orch was told of, and reports whether it was written.
// A failed write is logged once per episode.
func (d *daemon) rememberForeignWaits(told map[string]string) bool {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.ForeignWaits = maps.Clone(told)
		return nil
	})
	if err != nil {
		foreignWaitMemory.Fail("dobbyengine: the memory of the waits on other hubs' entries could not be recorded", "worktree", d.geom.WorktreeName, "error", err)
		return false
	}
	foreignWaitMemory.Recover("dobbyengine: the memory of the waits on other hubs' entries is recorded again", "worktree", d.geom.WorktreeName)
	return true
}
