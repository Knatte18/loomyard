// pause.go is the orch watcher's reading of the hub pause record.
// It holds the cycle machine while a hub entry is live and interrupts a busy orch at the entry's grace end.
// It posts the orch's resume line as creel mail once the entry is resumed.
// The guarded interrupt is the watcher's only keystroke here; a slug entry never covers the orch.

package orchengine

import (
	"errors"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var (
	// errPauseEntryGone means the entry was resumed before the watcher could record the orch in it.
	errPauseEntryGone = errors.New("orch: the hub pause entry is no longer live")
	// errPauseAlreadyOwned means a live entry already owns the orch's session.
	errPauseAlreadyOwned = errors.New("orch: a live pause entry already owns the orch session")
)

// PauseWatch is where the watcher reads the pause record.
type PauseWatch struct {
	// RecordPath is the pause record file.
	RecordPath string
	// Alive reports whether the process with the given pid and start time is running.
	Alive func(pid int, startTime string) bool
}

// WatchPause tells the watcher where the pause record is; a watcher never told one reads no record.
func (w *Watcher) WatchPause(p PauseWatch) {
	w.pause = &p
}

// SetOrchName tells the watcher the agent name of the orch it watches.
// The pause checks match an orch caller or a network operation marker against this name.
// A watcher never told one reads the prime's orch: any orch name with an empty slug.
func (w *Watcher) SetOrchName(name string) {
	w.ownOrchName = name
}

// isOwnOrch reports whether strand names the orch this watcher watches.
func (w *Watcher) isOwnOrch(strand string) bool {
	name, err := agentname.Parse(strand)
	if err != nil || name.Role != agentname.RoleOrch {
		return false
	}
	if w.ownOrchName == "" {
		return name.Slug == ""
	}
	return strand == w.ownOrchName
}

// pauseTick reads the pause record and acts on it for this tick.
// held is true while a live hub entry stands, and the caller then runs nothing else this tick.
// Under a live hub entry, a busy orch gets the first guarded key at the entry's grace end.
// A second and last key follows only on a tick at least the provider's settle time after the first.
// It is sent only if that tick still reads the orch busy.
// With no live entry, the resume line of an orch the last entry interrupted is posted once.
// An unreadable record holds nothing and logs one Warn per change of error.
func (w *Watcher) pauseTick(st State, now time.Time) (held bool, err error) {
	if w.firstTick.IsZero() {
		w.firstTick = now
	}
	if w.pause == nil {
		return false, nil
	}
	record, err := pauserecord.Read(w.pause.RecordPath)
	if err != nil {
		if err.Error() != w.pauseReadError {
			logger.Warn("orch: the pause record cannot be read, so the watcher reads the orch uncovered", "error", err)
		}
		w.pauseReadError = err.Error()
		return false, nil
	}
	w.pauseReadError = ""

	entry, live := record.Covering("")
	if !live {
		return false, w.queueResumeLine(record, st, now)
	}
	return true, w.handleHubEntry(entry, record, st, now)
}

// handleHubEntry acts on a live hub entry until it is handled, which it remembers in memory by the entry's PausedAt.
// After the first key, a later tick waits out the provider's settle.
// Then it re-probes the orch and sends the second and last key only to a busy one.
// The re-probe runs before the settled check, because the first key's record already makes the entry own the orch.
func (w *Watcher) handleHubEntry(entry pauserecord.Entry, record pauserecord.Record, st State, now time.Time) error {
	key := entry.PausedAt.UnixNano()
	if w.pauseHandled[key] {
		return nil
	}
	if firstKey, waiting := w.pauseFirstEsc[key]; waiting {
		settle, err := w.session.InterruptSettle(st.Strand)
		if err != nil {
			logger.Warn("orch: interrupt settle unreadable, waiting none", "strandGUID", st.Strand, "err", err)
			settle = 0
		}
		if now.Sub(firstKey) < settle {
			return nil
		}
		delete(w.pauseFirstEsc, key)
		idle, err := w.pauseProbeIdle(st)
		if err != nil {
			return err
		}
		w.markPauseHandled(key)
		if !idle {
			w.pauseInterrupt(st)
		}
		return nil
	}
	if w.settledWithoutInterrupt(entry, st) {
		w.markPauseHandled(key)
		return nil
	}

	idle, err := w.pauseProbeIdle(st)
	if err != nil {
		return err
	}
	if now.Before(entry.GraceEnd) {
		if idle && !w.orchNetworkOperationInFlight() {
			w.markPauseHandled(key)
		}
		return nil
	}
	if idle {
		w.markPauseHandled(key)
		return nil
	}
	if err := w.recordOrchInEntry(entry, st, now); err != nil {
		w.markPauseHandled(key)
		if errors.Is(err, errPauseEntryGone) || errors.Is(err, errPauseAlreadyOwned) {
			return nil
		}
		return err
	}
	if !w.pauseInterrupt(st) {
		w.markPauseHandled(key)
		return nil
	}
	if w.pauseFirstEsc == nil {
		w.pauseFirstEsc = map[int64]time.Time{}
	}
	w.pauseFirstEsc[key] = now
	return nil
}

// pauseInterrupt sends the orch one guarded interrupt and reports whether the key went.
// A pane the guard finds with no running turn reads as an idle orch and is logged at Info.
// An open rewind picker is closed by the guard and logged at Warn.
func (w *Watcher) pauseInterrupt(st State) (sent bool) {
	err := w.session.Interrupt(st.Strand)
	switch {
	case err == nil:
		return true
	case errors.Is(err, shuttleengine.ErrNoRunningTurn):
		logger.Info("orch: the pause found no running turn on the orch pane, so the orch reads idle", "strandGUID", st.Strand)
	case errors.Is(err, shuttleengine.ErrRewindPickerOpen):
		logger.Warn("orch: the pause found the rewind picker open on the orch pane and closed it", "strandGUID", st.Strand, "error", err)
	default:
		logger.Warn("orch: the pause could not interrupt the orch", "strandGUID", st.Strand, "error", err)
	}
	return false
}

// settledWithoutInterrupt reports whether entry needs neither an interrupt nor a record of the orch.
// That holds when the orch ran the pause, or when the entry already owns the orch.
// It also holds when the orch started under the entry, or when the watcher was not running at the grace end.
func (w *Watcher) settledWithoutInterrupt(entry pauserecord.Entry, st State) bool {
	if w.isOwnOrch(entry.Caller) {
		return true
	}
	for _, session := range entry.Sessions {
		if session.GUID == st.Strand {
			return true
		}
	}
	if !entry.PausedAt.After(st.LaunchedAt) {
		return true
	}
	return entry.GraceEnd.Before(w.firstTick)
}

// markPauseHandled remembers that the hub entry with the given PausedAt key needs nothing more from this watcher.
func (w *Watcher) markPauseHandled(key int64) {
	if w.pauseHandled == nil {
		w.pauseHandled = map[int64]bool{}
	}
	w.pauseHandled[key] = true
}

// pauseProbeIdle probes whether the orch session is idle, without recording a hold in the state.
func (w *Watcher) pauseProbeIdle(st State) (bool, error) {
	probe, err := w.session.SessionIdle(st.Strand)
	if err != nil {
		return false, err
	}
	return probe.Idle, nil
}

// orchNetworkOperationInFlight reports whether a network operation marker names the orch's strand.
// A marker list that cannot be read counts as none, warning once per episode, and logs Info when it reads again.
func (w *Watcher) orchNetworkOperationInFlight() bool {
	ops, err := pauserecord.ListNetOps(w.pause.RecordPath, w.pause.Alive)
	if err != nil {
		w.netOpsFailures.Fail("orch: the pause's network operation markers cannot be read", "error", err)
		return false
	}
	w.netOpsFailures.Recover("orch: the pause's network operation markers are readable again")
	for _, op := range ops {
		if w.isOwnOrch(op.Strand) {
			return true
		}
	}
	return false
}

// recordOrchInEntry adds the orch's session to the live hub entry with entry's PausedAt, under the record lock.
// It fails with errPauseEntryGone when no such entry is live.
// It fails with errPauseAlreadyOwned when a live entry already owns the session.
func (w *Watcher) recordOrchInEntry(entry pauserecord.Entry, st State, now time.Time) error {
	_, err := pauserecord.Update(w.pause.RecordPath, now, func(record *pauserecord.Record) error {
		if _, owned := record.Owner(st.Strand); owned {
			return errPauseAlreadyOwned
		}
		for i := range record.Live {
			live := &record.Live[i]
			if live.Scope == pauserecord.ScopeHub && live.PausedAt.Equal(entry.PausedAt) {
				live.Sessions = append(live.Sessions, pauserecord.Session{GUID: st.Strand, Orch: true})
				return nil
			}
		}
		return errPauseEntryGone
	})
	return err
}

// queueResumeLine posts the resume line as creel mail to the orch strand.
// It picks the newest resumed entry that owns the orch and has not yet noticed it.
// It then marks that entry noticed under the record lock.
// The line reaches the orch through its hooks, or the bell when idle, once no pause or hold mutes it.
// Mail has no TTL, so the line cannot expire while the orch stays busy.
// The line is posted before the mark, so a crash or a failed post between the two posts it again rather than never.
func (w *Watcher) queueResumeLine(record pauserecord.Record, st State, now time.Time) error {
	var resumed pauserecord.Entry
	found := false
	for _, entry := range record.Resumed {
		if !ownsUnnoticedOrch(entry, st.Strand) {
			continue
		}
		if !found || entry.ResumedAt.After(resumed.ResumedAt) {
			resumed, found = entry, true
		}
	}
	if !found {
		return nil
	}
	name, err := w.session.StrandName(st.Strand)
	if err != nil {
		return err
	}
	if _, err := w.creel.Post(name, pauserecord.ResumeLine); err != nil {
		return err
	}
	_, err = pauserecord.Update(w.pause.RecordPath, now, func(record *pauserecord.Record) error {
		for i := range record.Resumed {
			entry := &record.Resumed[i]
			if !entry.PausedAt.Equal(resumed.PausedAt) || entry.Scope != resumed.Scope {
				continue
			}
			for j := range entry.Sessions {
				if entry.Sessions[j].Orch && entry.Sessions[j].GUID == st.Strand {
					entry.Sessions[j].ResumeNoticed = true
				}
			}
		}
		return nil
	})
	return err
}

// unpausedSince returns the time from `from` to `now`, less the time a hub pause held the watcher's cycle machine.
// A watcher with no pause record, or one whose record cannot be read, discounts nothing.
func (w *Watcher) unpausedSince(from, now time.Time) time.Duration {
	if w.pause == nil {
		return now.Sub(from)
	}
	record, err := pauserecord.Read(w.pause.RecordPath)
	if err != nil {
		return now.Sub(from)
	}
	return pauserecord.AwakeSince(from, now, record.CoverageOf("", now).Intervals)
}

// ClearResumeNoticed clears the resume-noticed mark of each resumed entry's orch session on strand.
// The clear runs under the pause record's lock.
// It acts only when withdrawn holds the resume line itself.
// Such a withdraw removes the line before the orch reads it, so the line must be posted again later.
// A withdraw that removed no resume line changes nothing.
func ClearResumeNoticed(recordPath, strand string, withdrawn []CreelWithdrawn, now time.Time) error {
	removed := false
	for _, message := range withdrawn {
		if message.Subject == pauserecord.ResumeLine {
			removed = true
			break
		}
	}
	if !removed {
		return nil
	}
	_, err := pauserecord.Update(recordPath, now, func(record *pauserecord.Record) error {
		for i := range record.Resumed {
			for j := range record.Resumed[i].Sessions {
				session := &record.Resumed[i].Sessions[j]
				if session.Orch && session.GUID == strand {
					session.ResumeNoticed = false
				}
			}
		}
		return nil
	})
	return err
}

// ownsUnnoticedOrch reports whether entry owns the orch session guid with its resume line not yet queued.
func ownsUnnoticedOrch(entry pauserecord.Entry, guid string) bool {
	for _, session := range entry.Sessions {
		if session.Orch && session.GUID == guid && !session.ResumeNoticed {
			return true
		}
	}
	return false
}
