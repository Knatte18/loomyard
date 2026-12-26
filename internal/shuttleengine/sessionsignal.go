// sessionsignal.go declares the provider-neutral session signals:
// what a provider's hook lines say a session did, with the hook-side time of each.
// The signals are a capability kept apart from the provider's events:
// a run's classification does not depend on them.

package shuttleengine

import "time"

// SessionSignalKind names what a hook line says the session did.
type SessionSignalKind string

// Kinds a SessionSignal can carry.
const (
	// SessionSignalTurnStart: the operator or a parent submitted a prompt, so the agent began a turn.
	SessionSignalTurnStart SessionSignalKind = "turn_start"
	// SessionSignalTurnEnd: the agent's turn ended, possibly with background work still outstanding.
	SessionSignalTurnEnd SessionSignalKind = "turn_end"
	// SessionSignalAPIErrorTurnEnd: the agent's turn ended because the provider's API failed.
	SessionSignalAPIErrorTurnEnd SessionSignalKind = "api_error_turn_end"
	// SessionSignalAsk: the session is waiting on an answer, through a question tool or a permission or elicitation dialog.
	SessionSignalAsk SessionSignalKind = "ask"
	// SessionSignalAskEnd: a call that may have waited on an answer has ended, whether it was allowed, denied or timed out,
	// or a dialog that belongs to no call was answered.
	SessionSignalAskEnd SessionSignalKind = "ask_end"
	// SessionSignalIdleNotice: the provider noticed the session sitting idle at its input.
	SessionSignalIdleNotice SessionSignalKind = "idle_notice"
	// SessionSignalSessionEnd: the provider reported the session ended.
	SessionSignalSessionEnd SessionSignalKind = "session_end"
	// SessionSignalSessionStart: the provider started or resumed the session, or restarted its context after a compaction.
	// A resume, a clear and a startup beside no running turn mean an idle session with an empty context.
	// Any other source says nothing about the session's state.
	SessionSignalSessionStart SessionSignalKind = "session_start"
	// SessionSignalFileEdit: the session, or one of its subagents or forks, edited a file.
	// It says nothing about the session's state.
	SessionSignalFileEdit SessionSignalKind = "file_edit"
)

// SessionStartSource is why a provider started a session's context.
// The empty source stands for a missing or unrecognised one.
type SessionStartSource string

// Sources a session start can carry.
const (
	// SessionStartStartup: the provider launched a new session.
	SessionStartStartup SessionStartSource = "startup"
	// SessionStartResume: the provider resumed an existing session.
	SessionStartResume SessionStartSource = "resume"
	// SessionStartClear: the session's context was cleared.
	SessionStartClear SessionStartSource = "clear"
	// SessionStartCompact: the session's context was restarted after a compaction.
	SessionStartCompact SessionStartSource = "compact"
)

// SessionSignal is one provider hook line read as a session fact.
type SessionSignal struct {
	// Kind discriminates which fact the signal carries.
	Kind SessionSignalKind
	// At is the hook-side time of the line; zero when the line has none.
	At time.Time
	// SessionID is the session id the hook line names; empty when it names none.
	SessionID string
	// Outstanding is a turn end's background tasks, each with the signal that reported it; empty on every other kind.
	Outstanding []BackgroundTask
	// ErrorText is an API-error turn end's text; empty on every other kind.
	ErrorText string
	// ModelRejected is true when an API-error turn end says the provider does not know the session's model.
	// A re-send does not clear that.
	// The provider decides which errors say so, and it is false on every other kind.
	ModelRejected bool
	// Reason is a session end's reason; empty on every other kind.
	Reason string
	// EndsProcess is true when a session end's reason ends the provider's process; the provider decides which reasons do.
	EndsProcess bool
	// Source is why a session started; empty on every other kind and on a start whose source the provider could not name.
	Source SessionStartSource
	// Instruction is a turn start's prompt text when it is an instruction typed into the session;
	// empty for a prompt the provider injects itself, for a command to the provider's own interface and on every other kind.
	Instruction string
	// FilePath is a file edit's file, as the provider's tool call named it; empty on every other kind.
	FilePath string
	// AgentID is the id of the subagent or fork that made a file edit, or whose call an ask or an ask end is about;
	// empty for the session itself and on every other kind.
	AgentID string
	// Call identifies the tool call an ask waits on or an ask end ended; equal values mean the same tool and input.
	// It is empty on an ask whose hook line names no call and on every other kind.
	// A dialog that belongs to no call carries a value of the provider's that equals no tool call's,
	// so it is an ask of its own, which the ask end with the same value ends.
	// An ask end with an empty Call covers every call of its agent.
	Call string
	// ContentHash is a hash of a file edit's file content right after the edit;
	// equal hashes mean equal content.
	// It is empty when the hook could not read the file and on every other kind.
	ContentHash string
	// Event is true when the same line also yields an event.
	Event bool
	// Raw is the exact hook payload line the signal was read from.
	Raw []byte
}

// SessionSignalParser is an optional capability of an engine:
// the provider's reading of a run's hook lines as session signals.
// An engine without it yields no session state.
type SessionSignalParser interface {
	// ParseSessionSignals parses data, the bytes of an events file from some offset, into signals in file order.
	// consumed is the byte count a following incremental read resumes from.
	// It ends at the last complete line, but trailing time-stamp lines with no payload line after them are left unread:
	// the next read then sees each such stamp together with its payload.
	// It is lenient: malformed or unrecognized lines are skipped.
	ParseSessionSignals(data []byte) (signals []SessionSignal, consumed int)
}

// SessionProber is an optional capability of an engine:
// the provider-specific facts a session state needs that no hook line carries.
// An engine without it leaves liveness unproven and reads no interrupt.
type SessionProber interface {
	// ProcessLiveness reports whether the process driving sessionID is alive, dead or unproven.
	// Dead needs positive evidence that the session's process is gone; every doubt reads unproven.
	ProcessLiveness(sessionID string) Liveness
	// TurnStartInterrupt reports whether the user interrupted the turn that turnStart began, with the interrupt's own time.
	// Any failure to read the provider's transcript reads as not interrupted.
	TurnStartInterrupt(turnStart SessionSignal) (at time.Time, interrupted bool)
}

// TurnProgress is what an engine reads of a turn start's turn: still running, finished, or not told.
type TurnProgress int

// Readings a TurnProgress can carry.
const (
	// TurnProgressUnknown: the engine cannot tell; the zero value.
	TurnProgressUnknown TurnProgress = iota
	// TurnInFlight: the turn is still running.
	TurnInFlight
	// TurnOver: the turn has finished.
	TurnOver
)

// TurnProgressReader is an optional capability of an engine: whether the turn a turn start began is still running.
// An engine without it leaves every turn start unknown, so the idle-pane override applies to them.
type TurnProgressReader interface {
	// TurnStartProgress reports whether the turn that turnStart began is in flight, over, or unknown to the engine.
	// Any failure to read reads unknown.
	TurnStartProgress(turnStart SessionSignal) TurnProgress
}
