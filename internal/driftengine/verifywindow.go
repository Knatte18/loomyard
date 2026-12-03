// verifywindow.go keeps the window a judge session could edit in on its session mark.
// It records each guard check there and words when a changed file was modified against that window.

package driftengine

import (
	"fmt"
	"os"
	"time"
)

// changeTime words when the file at path was last modified, against the judge session's window, the mark records.
// The window starts at the mark's opening, or at its latest guard check that found the session unchanged.
// It ends at the guard's first halt that found the session no longer running.
// It ends at the end of a judge that returned no rulings, or at now before either.
// A file modified after that halt or end was changed by another process, since the judge session had stopped.
// It returns empty for a change with no file, such as a moved HEAD or a deleted path.
func changeTime(path string, mark SessionMark, now time.Time) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	modified := info.ModTime()
	windowEnd := stamp(now)
	if mark.GuardHalt != nil && mark.GuardHalt.At != "" {
		windowEnd = mark.GuardHalt.At
		// The halt's stamp drops its fraction of a second, so a second's grace keeps a judge edit inside the window.
		if halted, err := time.Parse(time.RFC3339, mark.GuardHalt.At); err == nil && modified.After(halted.Add(time.Second)) {
			return fmt.Sprintf(" (modified at %s, after the guard halted the stopped judge session at %s, so by another process)", stamp(modified), mark.GuardHalt.At)
		}
	} else if mark.EndedAt != "" {
		windowEnd = mark.EndedAt
		if ended, err := time.Parse(time.RFC3339, mark.EndedAt); err == nil && modified.After(ended.Add(time.Second)) {
			return fmt.Sprintf(" (modified at %s, after the judge session ended at %s, so by another process)", stamp(modified), mark.EndedAt)
		}
	}
	if opened, err := time.Parse(time.RFC3339, mark.OpenedAt); err == nil && modified.Before(opened) {
		return fmt.Sprintf(" (modified at %s, before the judge session opened at %s)", stamp(modified), mark.OpenedAt)
	}
	windowStart := mark.OpenedAt
	if checked, err := time.Parse(time.RFC3339, mark.CheckedAt); err == nil {
		if modified.Before(checked) {
			return fmt.Sprintf(" (modified at %s, before the guard check at %s found the judge session unchanged)", stamp(modified), mark.CheckedAt)
		}
		windowStart = mark.CheckedAt
	}
	return fmt.Sprintf(" (modified at %s, inside the judge session's window from %s to %s, so by the judge session or a process working beside it)", stamp(modified), windowStart, windowEnd)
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
