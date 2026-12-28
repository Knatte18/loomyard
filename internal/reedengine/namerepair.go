// namerepair.go holds the per-hub watchdog's name repair, which keeps two display mirrors of a strand's full name,
// the tmux pane title and the provider session's own name, equal to the strand record's name.
// Delivery and lookup resolve only through the strand record, so a repair here changes only the display.

package reedengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// nameRepairCycle is the base wait between name-repair passes, and the wait again after a pass that repaired something.
const nameRepairCycle = 10 * time.Second

// nameRepairCeiling is the longest wait the name-repair loop backs off to while nothing drifts.
const nameRepairCeiling = 60 * time.Second

// nameRepairTiming is the name-repair loop's cadence and its timer seam.
type nameRepairTiming struct {
	// Base is the wait after a pass that repaired something, and the first wait.
	Base time.Duration
	// Ceiling caps the backed-off wait.
	Ceiling time.Duration
	// After returns a channel that fires once the given wait has passed.
	After func(time.Duration) <-chan time.Time
}

// nameRepairDefaultTiming returns the production timing: the base and ceiling constants over the wall clock.
func nameRepairDefaultTiming() nameRepairTiming {
	return nameRepairTiming{Base: nameRepairCycle, Ceiling: nameRepairCeiling, After: time.After}
}

// SessionNamer is the provider seam for reading and repairing a provider session's own name.
// reedengine declares SessionNamer and never implements it.
// Implementations are keyed by the opaque provider tag that each strand carries.
// The session ID is opaque to reed and is handed to the implementation unread.
type SessionNamer interface {
	// PaneSession returns the id of the provider session running in the process tree of panePID, a pane's first process.
	// It answers false when it finds none.
	PaneSession(panePID int) (sessionID string, found bool)
	// SessionNameDrift reports whether the provider session's current name differs from want.
	// An implementation that cannot read the name logs why and answers false.
	SessionNameDrift(sessionID, workdir, want string) bool
	// SessionIdle reports whether capture, a pane's screen contents, shows a session ready to take a typed rename.
	SessionIdle(capture string) bool
	// RenameText returns the literal text typed, before Enter, to rename the session to want.
	RenameText(want string) string
}

// titleRepair is one pane whose title has drifted from its strand's name.
type titleRepair struct {
	GUID     string
	PaneID   string
	OldTitle string
	Name     string
}

// planTitleRepairs lists every strand bound to a live pane whose title differs from the strand's name.
// A strand with no pane binding, no name, or a pane that is absent or dead is skipped.
// It does no I/O.
func planTitleRepairs(strands []Strand, live []LivePane) []titleRepair {
	panes := make(map[string]LivePane, len(live))
	for _, p := range live {
		panes[p.ID] = p
	}
	var repairs []titleRepair
	for _, s := range strands {
		if s.PaneID == "" || s.Name == "" {
			continue
		}
		p, ok := panes[s.PaneID]
		if !ok || p.Dead {
			continue
		}
		if p.Title != s.Name {
			repairs = append(repairs, titleRepair{GUID: s.GUID, PaneID: s.PaneID, OldTitle: p.Title, Name: s.Name})
		}
	}
	return repairs
}

// sessionNameCheck is one strand whose provider session name a pass checks, with the namer that checks it.
type sessionNameCheck struct {
	Strand Strand
	// PanePID is the pid of the first process of the strand's pane.
	PanePID int
	Namer   SessionNamer
}

// planSessionNameChecks lists the strands whose provider session name a pass checks.
// A strand is listed when it has a name, a session ID, a pane that live holds as not dead and a namer for its tag.
// It does no I/O.
func planSessionNameChecks(strands []Strand, live []LivePane, namers map[string]SessionNamer) []sessionNameCheck {
	panePIDs := make(map[string]int, len(live))
	for _, p := range live {
		if !p.Dead {
			panePIDs[p.ID] = p.PID
		}
	}
	var checks []sessionNameCheck
	for _, s := range strands {
		if s.SessionID == "" || s.Name == "" {
			continue
		}
		panePID, alive := panePIDs[s.PaneID]
		if s.PaneID == "" || !alive {
			continue
		}
		namer, ok := namers[s.Provider]
		if !ok || namer == nil {
			continue
		}
		checks = append(checks, sessionNameCheck{Strand: s, PanePID: panePID, Namer: namer})
	}
	return checks
}

// WatchNames repairs drifted pane titles and session names in repeated passes until ctx ends.
// The wait between passes starts at a base interval and doubles up to a ceiling across passes that repair nothing.
// A pass that repairs something resets the wait to the base interval.
// A held op lock defers a pass rather than queueing behind it.
// namers maps a strand's provider tag to the namer that repairs its session name;
// a strand whose tag has no namer, or a nil map, gets no session-name repair.
// It never writes to stdout or stderr, and a failure inside a pass is only logged.
func (e *Engine) WatchNames(ctx context.Context, namers map[string]SessionNamer) error {
	return e.watchNames(ctx, namers, nameRepairDefaultTiming())
}

// watchNames runs the name-repair loop with the cadence and timer taken from t.
func (e *Engine) watchNames(ctx context.Context, namers map[string]SessionNamer, t nameRepairTiming) error {
	wait := t.Base
	var passFailures logger.Episode
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.After(wait):
		}
		repaired, err := e.repairNames(namers)
		if err != nil {
			passFailures.Fail("reed: name repair pass failed", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		} else {
			passFailures.Recover("reed: name repair pass works again", "socket", e.Socket(), "session", e.SessionName())
		}
		wait = NextWakeCadence(wait, t.Base, t.Ceiling, repaired)
	}
}

// repairNames runs one repair pass and reports whether it repaired any pane title or session name.
// A session that is not up, or a held op lock, makes the pass do nothing.
func (e *Engine) repairNames(namers map[string]SessionNamer) (repaired bool, err error) {
	acquired, err := e.withTryOpLock(func() error {
		up, err := e.tmux.hasSession(e.SessionName())
		if err != nil {
			return fmt.Errorf("check session: %w", err)
		}
		if !up {
			return nil
		}
		st, err := e.loadOrInitStateLocked()
		if err != nil {
			return err
		}
		live, windows, err := e.listStrandAndWindowPanes(st)
		if err != nil {
			return fmt.Errorf("list panes: %w", err)
		}
		live = presentPanes(st.Strands, live, windows)

		for _, r := range planTitleRepairs(st.Strands, live) {
			if err := e.tmux.run("select-pane", "-t", r.PaneID, "-T", r.Name); err != nil {
				e.calleeFailures.Fail("title:"+r.GUID, "reed: could not repair pane title", "socket", e.Socket(), "session", e.SessionName(), "guid", r.GUID, "err", err)
				continue
			}
			e.calleeFailures.Recover("title:"+r.GUID, "reed: pane title repair works again", "socket", e.Socket(), "session", e.SessionName(), "guid", r.GUID)
			logger.Info("reed: repaired pane title", "socket", e.Socket(), "session", e.SessionName(), "guid", r.GUID, "old", r.OldTitle, "name", r.Name)
			repaired = true
		}

		for _, check := range planSessionNameChecks(st.Strands, live, namers) {
			if e.repairSessionName(check) {
				repaired = true
			}
		}
		return nil
	})
	if !acquired && err == nil {
		logger.Debug("reed: op lock held, deferring this name repair tick", "socket", e.Socket(), "session", e.SessionName())
	}
	return repaired, err
}

// repairSessionName renames the provider session in check's pane by typing the namer's rename text there.
// The session is the one the pane runs now, or the strand record's when the namer finds none.
// It acts only when the session name has drifted and the pane is idle, and the operator is not active.
// It reports whether it typed the rename.
func (e *Engine) repairSessionName(check sessionNameCheck) bool {
	namer, s := check.Namer, check.Strand
	// A provider may give a resumed session a new id, which the strand record does not learn.
	sessionID := s.SessionID
	if running, found := namer.PaneSession(check.PanePID); found {
		sessionID = running
	}
	if !namer.SessionNameDrift(sessionID, e.geom.PaneCwd, s.Name) {
		return false
	}
	capture, err := e.tmux.output("capture-pane", "-p", "-t", s.PaneID)
	if err != nil {
		e.nameRepairFailures.Fail("capture:"+s.GUID, "reed: could not capture pane for session name repair", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID, "err", err)
		return false
	}
	e.nameRepairFailures.Recover("capture:"+s.GUID, "reed: session name repair captures the pane again", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID)
	if !namer.SessionIdle(capture) {
		logger.Debug("reed: session busy, deferring session name repair", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID)
		return false
	}
	active, quiet, err := e.operatorActiveLocked(s.PaneID)
	if err != nil {
		e.activityFailures.Fail("reed: operator activity unreadable, not holding the session rename", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID, "err", err)
	} else {
		e.activityFailures.Recover("reed: operator activity readable again for session name repair", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID)
		if active {
			logger.Debug("reed: operator active, deferring session name repair", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID, "quiet", quiet)
			return false
		}
	}
	if err := e.pasteSubmitLocked(s.PaneID, namer.RenameText(s.Name), true); err != nil {
		e.nameRepairFailures.Fail("rename:"+s.GUID, "reed: could not type the session rename", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID, "err", err)
		return false
	}
	e.nameRepairFailures.Recover("rename:"+s.GUID, "reed: session rename types again", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID)
	logger.Info("reed: repaired session name", "socket", e.Socket(), "session", e.SessionName(), "guid", s.GUID, "name", s.Name)
	return true
}
