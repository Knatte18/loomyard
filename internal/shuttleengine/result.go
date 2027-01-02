// result.go declares the report a completed run returns to its caller.

package shuttleengine

import (
	"time"
)

// Result is a completed run's terminal report: its outcome, the agent's last message, and the run directory.
// A caller acts on it through SessionID, for a resume, or StrandGUID, for interrupt, send and diagnosis.
// The run directory is removed for a cleaned-up OutcomeDone and present otherwise.
// LastAssistantMessage is empty, since a turn end without output never ends a run.
type Result struct {
	Outcome              Outcome
	SessionID            string
	StrandGUID           string
	LastAssistantMessage string
	RunDir               string
	// Engine is the resolved name of the engine that drove the run: the record's, or the engine set's default.
	// It is empty only on the zero Result of a Start refused before a run exists.
	Engine string
	// ForkAudit is set only when the record carries fork authorization, the run is OutcomeDone, and the audit succeeded;
	// otherwise it is nil; the Spec that started this Call does not decide it.
	// A nil ForkAudit therefore reads as "not audited", never as "audited, found nothing".
	// It stays nil on a done run whose audit could not be read, the one path where the returned error is also non-nil.
	ForkAudit *ForkAudit
	// Gate reports this run's gate, and is set only for a run started via RunGated or AttachGated whose gate closure ran.
	// Nil means the run had no gate, never that the gate passed.
	// A gated run whose closure could not run at all, from an infrastructure error, also leaves it nil.
	// The error is then returned alongside Result instead.
	Gate *GateOutcome
	// NotStarted is true only when the provider never became ready and the error matches ErrNotStarted;
	// it is false on every other return, including a died or timeout outcome reached in Wait.
	// RunGated returns such a start with a nil error, so this field tells a never-ready start from a run that died.
	NotStarted bool
	// SetupScreen is true only on a NotStarted result whose start error matched ErrSetupScreen.
	// Such a start ended on the provider's first-run setup or login screen.
	SetupScreen bool
	// StartError is the text of the error that start returned on the not-started branch.
	// It names the cause and ends with the pane's last lines; it is empty on every other return.
	StartError string
	// APIError is the provider's error text from the turn end that ended an OutcomeAPIError run.
	// On an OutcomeDied run it is the text of the API-error stall the session stood in when it died.
	// It is empty on every other run.
	APIError string
	// DeathCause is SessionCauseAPIError on a run that died, or ended api-error, on an API-error stall that stood.
	// It is empty on every other run, one a rejected model ended or a stop ended included.
	DeathCause string
	// EndedShells holds each background shell outstanding at the run's end, whatever ended it, in turn-end order.
	EndedShells []EndedShell
	// StartedAt is the run's creation time from its state, zero when the record's time does not parse.
	StartedAt time.Time
	// EndedAt is the run clock's time when the run was classified.
	EndedAt time.Time
	// Usage is the session's token reading, forks included.
	// It is read at every terminal outcome, and is known only when the engine implements UsageReader and reads the session.
	Usage SessionUsage
	// SessionStates is the states recorded for the run during its wait, in order, one per change of state or cause.
	// It is nil when the wait read none, as an engine that cannot parse session signals gives.
	// It is a report only: no classification reads it.
	SessionStates []SessionState
}

// EndedShell is one background shell that was still outstanding when a run ended.
type EndedShell struct {
	// Label is the shell's command, empty when the provider reported none.
	Label string
	// ID is the provider's id for the shell.
	ID string
	// Signal is SignalPayload or SignalTranscript, whichever reported the shell.
	Signal string
	// Outstanding is how long the shell had been outstanding, from when the run first saw it to the run's end.
	Outstanding time.Duration
}
