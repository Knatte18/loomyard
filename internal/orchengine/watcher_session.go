// watcher_session.go declares what the cycle needs of the live orchestrator session.

package orchengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Session is the seam between the cycle machine and the live orchestrator session.
type Session interface {
	// StrandPresence reports whether the strand guid is live, exited in its pane, or down.
	StrandPresence(guid string) (StrandPresence, error)
	// ReadEvents returns the events past offset and the offset read through.
	ReadEvents(guid string, offset int64) ([]shuttleengine.Event, int64, error)
	// ContextTokens returns the context reading of the run identified by guid as of turnEnd;
	// a reading with Known false means unreadable.
	ContextTokens(guid string, turnEnd shuttleengine.Event) (shuttleengine.ContextReading, error)
	// SessionIdle probes whether the session shows an empty input box with no turn in progress.
	// It also reports whether the pane is too short to tell.
	SessionIdle(guid string) (shuttleengine.IdleProbe, error)
	// SessionState returns the session's state as read from the run's files.
	SessionState(guid string) (shuttleengine.RunSessionState, error)
	// StrandName returns the current full name of the strand guid.
	StrandName(guid string) (string, error)
	// ClassifySkillLoad classifies the load turn of skills that turnEnd ended in the run identified by guid.
	ClassifySkillLoad(guid string, turnEnd shuttleengine.Event, skills []string) (shuttleengine.SkillLoadReport, error)
	// CompactedSince returns the newest compaction boundary after since in the transcript turnEnd names.
	// It also returns the turn ends that follow it, for the run identified by guid.
	CompactedSince(guid string, turnEnd shuttleengine.Event, since time.Time) (shuttleengine.CompactionBoundary, bool, error)
	// UsageLimit returns the usage-limit reading of the transcript turnEnd names, for the run identified by guid.
	UsageLimit(guid string, turnEnd shuttleengine.Event) (shuttleengine.UsageLimit, error)
	// SwitchAccountOnLimit records the usage limit turnEnd names for the run identified by guid.
	// It reports whether the run's worktree now resolves to another account, so the session must restart.
	SwitchAccountOnLimit(guid string, turnEnd shuttleengine.Event) (bool, error)
	// RefusedResume reports whether turnEnd is the first turn end of a refused resume of the run identified by guid.
	RefusedResume(guid string, turnEnd shuttleengine.Event) (bool, error)
	// Interrupt stops the session's running turn with the provider's interrupt key, sent only into a pane showing one.
	// It fails with shuttleengine.ErrNoRunningTurn when the pane shows none.
	// It fails with shuttleengine.ErrTurnNotShown instead when the session's state says that one runs.
	// It fails with shuttleengine.ErrRewindPickerOpen when it closed an open rewind picker.
	Interrupt(guid string) error
	// InterruptSettle returns the wait after an interrupt key before the pane of the run identified by guid is read again.
	InterruptSettle(guid string) (time.Duration, error)
}
