// verifywindow.go keeps the window a judge session could edit in on its session mark.
// It records each guard check there.
// It tells by a changed file's modification time whether the session could have made the change.
// It words the guard's halt over the changes the session could have made.

package driftengine

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
)

// idleSpan is a span the judge session sat waiting on its ask to the run's parent, in which it edits nothing.
type idleSpan struct {
	from, to time.Time
}

// judgeAskSpans returns the spans the judge spawn spawnID sat waiting on its asks to the run's parent.
// An ask holds the judge from its making until its answer, until its deadline once timed out, or until now while open.
// An ask that never reached the parent held the judge for no time.
// A nil seat or an empty spawn id has none.
func judgeAskSpans(seat *JudgeParentSeat, spawnID string, now time.Time) ([]idleSpan, error) {
	if seat == nil || spawnID == "" {
		return nil, nil
	}
	record, _, err := burlerengine.ReadParentAsks(seat.Files)
	if err != nil {
		return nil, err
	}
	var spans []idleSpan
	for _, ask := range record.Asks {
		if ask.Seed != judgeAskSeed(spawnID) {
			continue
		}
		switch ask.State {
		case burlerengine.ParentAskDone:
			spans = append(spans, idleSpan{from: ask.AskedAt, to: ask.AnsweredAt})
		case burlerengine.ParentAskTimeout:
			spans = append(spans, idleSpan{from: ask.AskedAt, to: ask.Deadline})
		case burlerengine.ParentAskOpen, burlerengine.ParentAskPendingPost:
			spans = append(spans, idleSpan{from: ask.AskedAt, to: now})
		}
	}
	return spans, nil
}

// judgeChanges returns the changes the judge session the mark records could have made:
// texts holds each one's text, and described each text followed by when its file was modified against the window.
// seat locates the session's asks to the run's parent; nil reads none.
func judgeChanges(seat *JudgeParentSeat, changes []GuardChange, mark SessionMark, now time.Time) (texts, described []string, err error) {
	idle, err := judgeAskSpans(seat, mark.SpawnID, now)
	if err != nil {
		return nil, nil, err
	}
	for _, change := range changes {
		if when, judges := judgeChange(change.Path, mark, idle, now); judges {
			texts, described = append(texts, change.Text), append(described, change.Text+when)
		}
	}
	return texts, described, nil
}

// judgeChange reports whether the judge session could have made the change to the file at path.
// It also words when the file was last modified against the session's window, which the mark records.
// The window starts at the mark's opening, or at its latest guard check that found the session unchanged.
// It ends at the guard's first halt that found the session no longer running, or at the end of a judge with no rulings.
// It is open before either.
// A file modified outside the window is another process's.
// So is one modified inside an idle span, in which the session sat waiting on its ask to the parent.
// A change with no file to date, such as a moved HEAD or a deleted path, is the session's, worded with no time.
func judgeChange(path string, mark SessionMark, idle []idleSpan, now time.Time) (string, bool) {
	if path == "" {
		return "", true
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", true
	}
	modified := info.ModTime()
	ended := mark.EndedAt
	if mark.GuardHalt != nil && mark.GuardHalt.At != "" {
		ended = mark.GuardHalt.At
	}
	windowEnd := stamp(now)
	if ended != "" {
		windowEnd = ended
		// A stamp drops its fraction of a second, so a second's grace keeps a judge edit at the window's end inside it.
		if at, err := time.Parse(time.RFC3339, ended); err == nil && modified.After(at.Add(time.Second)) {
			return "", false
		}
	}
	windowStart := mark.OpenedAt
	if mark.CheckedAt != "" {
		windowStart = mark.CheckedAt
	}
	if started, err := time.Parse(time.RFC3339, windowStart); err == nil && modified.Before(started) {
		return "", false
	}
	for _, span := range idle {
		if modified.After(span.from) && modified.Before(span.to) {
			return "", false
		}
	}
	return fmt.Sprintf(" (modified at %s, inside the judge session's window from %s to %s, so by the judge session or a process working beside it)", stamp(modified), windowStart, windowEnd), true
}

// changedSince returns why the checkouts no longer match snapshot, and empty when they match.
// mark is the open judge-session mark, and returned says the judge session has just returned.
// It names only the changes the judge session could have made, each with its file's modification time against its window.
// It names the directory that holds the snapshot's copies and the way to restore.
// It tells the parent or the operator to keep that directory, since the resume compares against it.
// A check after a recorded guard check names what still differs and what was restored since the last check.
// It also names what still differs but is now left out as another process's, by its file's modification time.
// A check that names changes ends the session's window when the session has returned.
// It also ends it when no judge chair is live and no end of the judge is recorded.
// The check is recorded on the mark through recordGuardHalt.
func (p *DriftVerify) changedSince(snapshot JudgeSnapshot, mark SessionMark, returned bool) (string, error) {
	d := p.deps
	now := p.now()
	changes, err := snapshot.Changes(d)
	if err != nil {
		return "", err
	}
	texts, described, err := judgeChanges(d.JudgeParent, changes, mark, now)
	if err != nil {
		return "", err
	}
	endsWindow := returned
	// A recorded end already bounds the window, and it is earlier than this check.
	if !returned && len(texts) > 0 && mark.EndedAt == "" {
		live, err := p.judgeChairLive()
		if err != nil {
			return "", err
		}
		endsWindow = !live
	}
	if err := p.recordGuardHalt(mark, texts, returned, endsWindow, now); err != nil {
		return "", err
	}
	if len(texts) == 0 {
		return "", nil
	}

	lead := "the judge session changed what it may not: " + strings.Join(described, "; ")
	if mark.GuardHalt != nil {
		var restored, leftOut []string
		for _, earlier := range mark.GuardHalt.Changes {
			switch {
			case slices.Contains(texts, earlier):
			case slices.ContainsFunc(changes, func(change GuardChange) bool { return change.Text == earlier }):
				leftOut = append(leftOut, earlier)
			default:
				restored = append(restored, earlier)
			}
		}
		restoredText := "none"
		if len(restored) > 0 {
			restoredText = strings.Join(restored, "; ")
		}
		lead = fmt.Sprintf("the resume re-checked the judge guard against the snapshot, and what the judge session changed still differs: %s; restored or accepted since the last check: %s", strings.Join(described, "; "), restoredText)
		if len(leftOut) > 0 {
			lead += "; left out as another process's since the last check: " + strings.Join(leftOut, "; ")
		}
	}
	deletes := "an added path"
	if snapshot.ScratchDir != "" {
		deletes += " and the current capture's scratch directory " + snapshot.ScratchDir
	}
	return fmt.Sprintf("%s; the snapshot taken before it ran, with a copy of each untracked file, is in %s; way forward: the parent or the operator takes a legitimate change into the snapshot with lym drift amend <slug> --accept <checkout>:<path>, the path as this message names it; or resets a moved branch to its snapshot HEAD, restores a changed tracked file from its HEAD and an untracked path from the snapshot's copy, deletes %s and keeps the snapshot directory, which the resume compares against; then runs lym loom resume", lead, d.JudgeSnapshotDir, deletes), nil
}

// ErrRecordsDiffer is what ReopenJudgeWindow returns over records that differ from their newest records commit.
// It sets nothing aside then, so the old snapshot stays in force until the records are restored.
var ErrRecordsDiffer = errors.New("drift: the records differ from their newest drift-records commit, so the judge's snapshot was not set aside")

// ReopenJudgeWindow sets aside the snapshot of an open judge session,
// so the next Drift-Verify or Drift-Recheck pass takes a fresh snapshot and opens a fresh window for the session.
// A goto onto either row calls it: the goto restarts the row's work on purpose,
// and the old snapshot would hold against the session every change the run made since.
// Records with no scope, no open judge session or a snapshot already set aside are left as they are.
// Over records that differ from their commit it sets nothing aside and returns ErrRecordsDiffer.
func ReopenJudgeWindow(d Deps) error {
	rec, err := ReadRecords(d)
	if err != nil {
		return err
	}
	switch {
	case !rec.ScopeFound || !rec.Scope.JudgeSession.Open || rec.Scope.SnapshotLost:
		return nil
	case rec.Mismatch:
		return ErrRecordsDiffer
	}
	return WriteRecords(d, func(scope *ScopeRecord, _ *JudgedRecord) error {
		scope.SnapshotLost = true
		return nil
	})
}

// recordGuardHalt records a guard check on the open judge-session mark, given the changes it named.
// A check that names changes records them, so the next check words what was restored.
// The first such check with endsWindow set records its time as the halt's, and a later one keeps that time.
// One that names none clears a recorded halt.
// A check of a session that has not returned that names none also records its time as the mark's CheckedAt.
// It clears the mark's EndedAt too, since the resumed run reopens the session.
// Over records that differ from their commit it writes nothing, since the guard names that edit itself.
func (p *DriftVerify) recordGuardHalt(mark SessionMark, changes []string, returned, endsWindow bool, now time.Time) error {
	var halt *GuardHalt
	checkedAt, endedAt := mark.CheckedAt, mark.EndedAt
	switch {
	case len(changes) == 0 && !returned:
		checkedAt, endedAt = stamp(now), ""
	case len(changes) == 0 && mark.GuardHalt == nil:
		return nil
	case len(changes) == 0:
	default:
		halt = &GuardHalt{Changes: changes}
		if mark.GuardHalt != nil {
			halt.At = mark.GuardHalt.At
		}
		if halt.At == "" && endsWindow {
			halt.At = stamp(now)
		}
	}
	records, err := ReadRecords(p.deps)
	if err != nil {
		return err
	}
	if records.Mismatch {
		return nil
	}
	return WriteRecords(p.deps, func(scope *ScopeRecord, _ *JudgedRecord) error {
		scope.JudgeSession.GuardHalt = halt
		scope.JudgeSession.CheckedAt = checkedAt
		scope.JudgeSession.EndedAt = endedAt
		return nil
	})
}
