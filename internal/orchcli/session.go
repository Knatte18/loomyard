// session.go declares runnerSession, the production adapter for orchengine.Session.
// It is built over a shuttle Runner and a reed strand seam.

package orchcli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// runnerSession adapts a *shuttleengine.Runner and a strandOps to orchengine.Session.
type runnerSession struct {
	runner  *shuttleengine.Runner
	strands strandOps
}

var _ orchengine.Session = runnerSession{}

// StrandPresence reports what reed shows of the strand guid.
func (s runnerSession) StrandPresence(guid string) (orchengine.StrandPresence, error) {
	logger.Debug("orch: strand liveness probe", "strandGUID", guid)
	strands, err := s.strands.Strands()
	if err != nil {
		return orchengine.StrandDown, err
	}
	strand, tracked := trackedStrand(strands, guid)
	return strandPresence(strand, tracked), nil
}

// strandPresence classifies the reed status of the orch strand, tracked false for a strand reed does not track.
// A strand reads exited only when its pane is present here and its session ended in it:
// the pane is dead, or back at the shell it started with.
// A strand a caller holds for its own relaunch, or asked to remove, reads down.
func strandPresence(strand reedengine.StrandStatus, tracked bool) orchengine.StrandPresence {
	switch {
	case !tracked:
		return orchengine.StrandDown
	case strand.Live:
		return orchengine.StrandLive
	case strand.Held || strand.Retiring:
		return orchengine.StrandDown
	case strand.Down == reedengine.DownPaneDead || strand.Down == reedengine.DownStartShell:
		return orchengine.StrandExited
	}
	return orchengine.StrandDown
}

// ReadEvents returns the events of the strand guid from offset on, and the offset to read from next.
func (s runnerSession) ReadEvents(guid string, offset int64) ([]shuttleengine.Event, int64, error) {
	return s.runner.ReadEvents(guid, offset)
}

// ContextTokens reports the context token reading of the strand guid at turnEnd.
func (s runnerSession) ContextTokens(guid string, turnEnd shuttleengine.Event) (shuttleengine.ContextReading, error) {
	return s.runner.ContextTokens(guid, turnEnd)
}

// SessionIdle probes the strand guid's session for idleness by capturing its pane through tmux.
func (s runnerSession) SessionIdle(guid string) (shuttleengine.IdleProbe, error) {
	logger.Debug("orch: session idle probe", "strandGUID", guid)
	return s.runner.SessionIdle(guid)
}

// SessionState reports the state of the strand guid's run, reading only the run's files.
func (s runnerSession) SessionState(guid string) (shuttleengine.RunSessionState, error) {
	return s.runner.SessionState(guid)
}

// StrandName returns the name that reed gives the tracked strand guid, the name callers address the strand by.
func (s runnerSession) StrandName(guid string) (string, error) {
	strands, err := s.strands.Strands()
	if err != nil {
		return "", err
	}
	strand, tracked := trackedStrand(strands, guid)
	if !tracked {
		return "", fmt.Errorf("orch: reed tracks no strand with guid %q", guid)
	}
	return strand.Name, nil
}

// Interrupt interrupts the strand guid's pane, and refuses a pane that is not a ready agent pane.
// It sends the provider's interrupt key only into a pane showing a running turn, and closes an open rewind picker once.
func (s runnerSession) Interrupt(guid string) error {
	logger.Debug("orch: interrupt session", "strandGUID", guid)
	return s.runner.Interrupt(guid)
}

// InterruptSettle returns the settle duration that follows an interrupt of the strand guid.
func (s runnerSession) InterruptSettle(guid string) (time.Duration, error) {
	return s.runner.InterruptSettle(guid)
}

// ClassifySkillLoad classifies the strand guid's skill loading for the turn ending at turnEnd.
func (s runnerSession) ClassifySkillLoad(guid string, turnEnd shuttleengine.Event, skills []string) (shuttleengine.SkillLoadReport, error) {
	return s.runner.ClassifySkillLoad(guid, turnEnd, skills)
}

// CompactedSince finds the compaction of the strand guid's run after since, as of the turn ending at turnEnd.
func (s runnerSession) CompactedSince(guid string, turnEnd shuttleengine.Event, since time.Time) (shuttleengine.CompactionBoundary, bool, error) {
	return s.runner.CompactedSince(guid, turnEnd, since)
}

// UsageLimit returns the usage limit the strand guid reports at turnEnd.
func (s runnerSession) UsageLimit(guid string, turnEnd shuttleengine.Event) (shuttleengine.UsageLimit, error) {
	return s.runner.UsageLimit(guid, turnEnd)
}

// SwitchAccountOnLimit records the usage limit turnEnd names for the strand guid's run.
// It reports whether the run's worktree now resolves to another account.
func (s runnerSession) SwitchAccountOnLimit(guid string, turnEnd shuttleengine.Event) (bool, error) {
	return s.runner.SwitchAccountOnLimit(guid, turnEnd)
}

// RefusedResume reports whether turnEnd is the first turn end of a refused resume of the strand guid's run.
func (s runnerSession) RefusedResume(guid string, turnEnd shuttleengine.Event) (bool, error) {
	return s.runner.RefusedResume(guid, turnEnd)
}

// TentingChanged reports whether the strand guid's run runs inside tenter where a launch now would not, or the other way.
// A move into tenter that tenter's check start refuses is an error.
func (s runnerSession) TentingChanged(guid string) (bool, error) {
	return s.runner.TentingChanged(guid)
}
