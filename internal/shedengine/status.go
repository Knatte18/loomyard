// status.go declares the persisted status-file shape and its JSON tags.
// The State type here is not internal/state, the persistence package.
// Keep the two apart when reading identifiers here and in their callers.

package shedengine

import (
	"encoding/json"
	"fmt"
	"time"
)

// State is the status file's lifecycle field.
// It holds every outcome a run returns, and also running and failed, which a run never returns.
type State string

// The legal State values.
// A persisted value outside this set, including the empty string, is illegal.
// StateAwaiting is the planned hand-off halt.
// It behaves like blocked wherever a halt is observed, but it is no failure and spends no bounce budget.
// StateCancelled is the state a finished cancel writes, never StateDone.
// Shed itself never writes it.
const (
	StateRunning   State = "running"
	StatePaused    State = "paused"
	StateDone      State = "done"
	StateBlocked   State = "blocked"
	StateFailed    State = "failed"
	StateAwaiting  State = "awaiting"
	StateCancelled State = "cancelled"
)

// valid reports whether s is one of the legal State constants.
// The empty string is not one:
// State is a mandatory enum string read from a file an external actor seeds,
// so a typo or a partial seed must not be silently treated as running, or as done.
func (s State) valid() bool {
	switch s {
	case StateRunning, StatePaused, StateDone, StateBlocked, StateFailed, StateAwaiting, StateCancelled:
		return true
	default:
		return false
	}
}

// Ended reports whether s is a state a run ends in, done or cancelled.
func (s State) Ended() bool {
	return s == StateDone || s == StateCancelled
}

// Activity is the human-facing summary written on every persist.
type Activity struct {
	Now  string `json:"now"`
	Last string `json:"last"`
	Wait string `json:"wait"`
}

// The kinds of GateSpan.Kind.
const (
	// GateSpanKindGate is one run of a gate entry's closure.
	GateSpanKindGate = "gate"
	// GateSpanKindHeld is the time a gate entry was pending and held the run.
	GateSpanKindHeld = "held"
	// GateSpanKindRework is the time from a delivered re-prompt to the writer's next arrival or the run's end.
	GateSpanKindRework = "rework"
)

// GateSpan is one span of a gate entry, as a history entry stores it.
type GateSpan struct {
	// Gate is the gate entry's name as recorded.
	Gate string `json:"gate"`
	// Kind is one of the GateSpanKind constants.
	Kind string `json:"kind"`
	// Start and End are RFC 3339 UTC times with fractional seconds, so a sub-second span keeps its length.
	Start string `json:"start"`
	End   string `json:"end"`
}

// CallerShed is the caller label of the automatic steps that lym itself takes.
const CallerShed = "shed"

// HistoryEntry is one producer call's durable record.
// One entry can stand for a run of consecutive calls,
// where a budget-exempt Stuck is folded into an identical exempt Stuck immediately before it.
type HistoryEntry struct {
	Producer string  `json:"producer"`
	Outcome  Outcome `json:"outcome"`
	Output   string  `json:"output"`
	// At is the RFC 3339 UTC time the call's verdict was recorded.
	At string `json:"at"`
	// StartedAt is the RFC 3339 UTC time the producer call began, empty on an entry no producer call wrote.
	// The time between one entry's end and the next entry's StartedAt is time no step ran.
	// A status file written before the field existed decodes as empty.
	StartedAt string `json:"started_at,omitempty"`
	// GateAttempts is the gate's own re-prompt count.
	// The producer-gate contract requires it: an explicit attempt counter bounds the loop.
	// Nil means this call's producer applied no gate.
	// A non-nil 0 is a gate that passed on its first try, a verdict distinct from ungated.
	// Collapsing the two into nil would silently lose it.
	GateAttempts *int `json:"gate_attempts,omitempty"`
	// GateSpans are the time spans this call's gate entries took, in the order they started.
	// A status file written before the field existed decodes as nil, and a nil list is not written.
	GateSpans []GateSpan `json:"gate_spans,omitempty"`
	// BudgetExempt is true on a Stuck entry that is not counted against the bounce budget.
	// Such an entry is one the producer marked, a Halt, or one at a row with no OnStuck; absent, it decodes as false.
	BudgetExempt bool `json:"budget_exempt,omitempty"`
	// Repeats is the number of further identical calls folded into this entry, zero when none.
	Repeats int `json:"repeats,omitempty"`
	// LastAt is the RFC 3339 UTC time of the most recent folded call, empty when none;
	// At keeps the first call's time.
	LastAt string `json:"last_at,omitempty"`
	// RoutedTo names the row a reroute entry sent the run to, or the row a Stuck entry's OnStuck edge bounced it to.
	// It is empty on every other entry, and on a Stuck entry written by an older binary.
	// A status file written before the field existed decodes as empty.
	RoutedTo string `json:"routed_to,omitempty"`
	// RerouteCapped is true on the Stuck entry of a reroute-cap halt, which resets the row's reroute count.
	// A status file written before the field existed decodes as false.
	RerouteCapped bool `json:"reroute_capped,omitempty"`
	// BudgetCapped is true on the Stuck entry of a bounce-budget-exhausted halt.
	// A resume of that halt grants one more budget, and a goto onto it grants none.
	// A status file written before the field existed decodes as false.
	BudgetCapped bool `json:"budget_capped,omitempty"`
	// GenerationStart is true on a Stuck entry that started a new review generation, which restarts the row's bounce count at that entry.
	// A status file written before the field existed decodes as false.
	GenerationStart bool `json:"generation_start,omitempty"`
	// By is the caller label of the goto or resume that wrote this entry, empty on every other entry.
	// A status file written before the field existed decodes as empty.
	By string `json:"by,omitempty"`
	// Reason is the entry gate's text on a skipped entry,
	// and the producer's trimmed reason, line breaks kept, on a Stuck entry its row's OnStuck edge routed onward.
	// It is empty on every other entry.
	// A status file written before the field existed decodes as empty.
	Reason string `json:"reason,omitempty"`
	// Machine is the machine whose shed appended this entry; empty when none was given, and on goto or resume entries.
	// A status file written before the field existed decodes as empty.
	Machine string `json:"machine,omitempty"`
	// Block is the block path of the row that wrote this entry.
	// It is the enclosing block rows' names, outermost first, joined by "/", and it is empty outside every block.
	// A status file written before the field existed decodes as empty.
	Block string `json:"block,omitempty"`
	// StuckCause is the cause a Stuck entry's producer named, empty on every other entry and on a Stuck that named none.
	// A status file written before the field existed decodes as empty.
	StuckCause StuckCause `json:"stuck_cause,omitempty"`
	// HaltFacts are the facts the Go driver's hand-back of the halt this entry records wrote on it.
	// They are empty on every other entry, and a fold into the entry clears them.
	// A status file written before the fields existed decodes them as empty.
	HaltFacts
}

// HaltFacts are what a hand-back records about a halt beside the autonomy level.
// The JSON keys are the stamps a hand-back's notice carries.
type HaltFacts struct {
	// Class is the settlement table's class of the halt.
	Class string `json:"class,omitempty"`
	// Settle is the verdict of who settles the halt: orch or operator.
	Settle string `json:"settle,omitempty"`
	// HaltsAtRow is the halt count at the halt's row, the halt itself among them.
	HaltsAtRow int `json:"halts_at_row,omitempty"`
	// Halt is the halt's key, distinct for every stop, which readers treat as an opaque string.
	Halt string `json:"halt,omitempty"`
}

// CancelFinish records how a cancel ended.
type CancelFinish struct {
	// EndedAt is the RFC 3339 time the cancel finished.
	EndedAt string `json:"ended_at"`
	// Remove is true when the finished cancel removed the pair, false when it kept it.
	Remove bool `json:"remove"`
}

// CancelIntent is a cancel recorded in the run's status file, by the machine that started it.
type CancelIntent struct {
	// StartedAt is the RFC 3339 time the cancel started.
	StartedAt string `json:"started_at"`
	// Machine is the machine that started the cancel.
	Machine string `json:"machine"`
	// Remove is true for a cancel that removes the pair, false for one that keeps it.
	Remove bool `json:"remove"`
	// Finish is nil until the cancel has ended.
	Finish *CancelFinish `json:"finish,omitempty"`
}

// PauseIntent is a pause recorded in the run's status file, held until a resume clears it.
type PauseIntent struct {
	// By is the caller label of the pause.
	By string `json:"by"`
	// At is the RFC 3339 time the pause was recorded.
	At string `json:"at"`
	// HoldReason says why the run is held; empty is a plain pause.
	HoldReason string `json:"hold_reason,omitempty"`
	// HoldLift names what lifts the hold, zero when it names nothing.
	// A status file written before the field existed decodes as zero.
	HoldLift PauseLift `json:"hold_lift,omitzero"`
}

// PauseLift names what lifts a hold of a run.
// At most one field is set, and the zero value names nothing.
type PauseLift struct {
	// Landed is the slug of the board entry whose landing lifts the hold.
	Landed string `json:"landed,omitempty"`
	// Step is the step of the operator the hold waits for.
	Step string `json:"step,omitempty"`
	// At is the time the hold waits for.
	At time.Time `json:"at,omitzero"`
}

// Takeover is the entry another machine's adopt writes into a run's status file when it takes the run over.
type Takeover struct {
	// Machine is the machine that owns the run after the takeover.
	Machine string `json:"machine"`
	// Subject is the adopt subject that moved the run.
	Subject string `json:"subject"`
	// At is the RFC 3339 time the takeover was recorded.
	At string `json:"at"`
}

// Status is the whole status file.
//
// Field ownership follows who writes each field.
// CurrentProducer, State, PauseReason, Error, Activity, and History are Shed-owned and rewritten on every persist.
// There are two exceptions.
// A history entry's HaltFacts are written in a write of their own, after the persist that appended the entry.
// A finished cancel sets State to cancelled and clears Error, HaltKind and the activity's Wait.
// PauseRequested is shared write-to-clear.
// An outside actor sets it true; Shed writes it false, exactly once, in the persist that records StatePaused.
// PauseBefore and PauseAfter are set from outside.
// Shed clears them together in the persist that records StatePaused for a fired condition, and in Goto's persist.
// Shed also clears PauseAfter and PauseAfterBy alone, in the persist that records a halt whose call the pause ended.
// PauseRequestedBy, PauseBeforeBy and PauseAfterBy are set from outside beside the request they accompany.
// They are cleared in the same write as the request.
// EnteredRow is Shed-owned.
type Status struct {
	// CurrentProducer names the row the run is at;
	// empty means the run is at its start, the first row of its producer list.
	CurrentProducer string `json:"current_producer"`
	State           State  `json:"state"`
	Error           string `json:"error"`
	// Transient is the TransientClass of the failure that put the run in StateFailed, empty on every other write.
	// A status file written before the field existed decodes as empty.
	Transient string `json:"transient,omitempty"`
	// Refusal is the RefusalKind of the refusal that put the run in StateFailed, empty on every other write.
	// A status file written before the field existed decodes as empty.
	Refusal string `json:"refusal,omitempty"`
	// HaltKind is the kind the producer named for the Halt Stuck that put the run in StateBlocked.
	// It is empty on every other write.
	// A status file written before the field existed decodes as empty.
	HaltKind string `json:"halt_kind,omitempty"`
	// ParentNotice is the one-line notice an awaiting producer handed for the run's parent, empty on every other write.
	// A status file written before the field existed decodes as empty.
	ParentNotice string `json:"parent_notice,omitempty"`
	// PendingBy is the caller label of a step that resumed a halted run, waiting for the next appended history entry to carry it.
	// A status file written before the field existed decodes as empty.
	PendingBy string `json:"pending_by,omitempty"`
	// EnteredRow names the row the run entered, so the row is called again without evaluating its gate.
	// Its entry gate held or a goto bypassed it. A status without the field, or naming another row, reads as not entered.
	EnteredRow     string `json:"entered_row,omitempty"`
	PauseRequested bool   `json:"pause_requested"`
	// PauseRequestedBy is the outside actor's caller label for PauseRequested, cleared when the request is consumed.
	// A status file written before the field existed decodes as empty.
	PauseRequestedBy string `json:"pause_requested_by,omitempty"`
	// PauseBefore names the row the run pauses before running, empty when none is recorded.
	PauseBefore string `json:"pause_before,omitempty"`
	// PauseBeforeBy is the caller label of the outside actor that recorded PauseBefore, cleared with the conditions.
	// A status file written before the field existed decodes as empty.
	PauseBeforeBy string `json:"pause_before_by,omitempty"`
	// PauseAfter names the row the run pauses after it returns a routed running outcome, empty when none is recorded.
	PauseAfter string `json:"pause_after,omitempty"`
	// PauseAfterBy is the caller label of the outside actor that recorded PauseAfter, cleared with the conditions.
	// A status file written before the field existed decodes as empty.
	PauseAfterBy string `json:"pause_after_by,omitempty"`
	// PauseReason is why the run is paused, set by every write that records StatePaused.
	// It is empty on every other write. A status file written before the field existed decodes as empty.
	PauseReason string         `json:"pause_reason,omitempty"`
	Activity    Activity       `json:"activity"`
	History     []HistoryEntry `json:"history"`
	// Product is an opaque, product-owned payload Shed round-trips verbatim and never inspects, validates, or interprets.
	// It carries no compatibility claim for loom's own schema.
	Product json.RawMessage `json:"product,omitempty"`
	// Cancel is the run's cancel intent, written by the cancel verb and never by Shed.
	// A status file written before the field existed decodes as nil.
	Cancel *CancelIntent `json:"cancel,omitempty"`
	// PauseIntent is the run's pause intent, written by the pause verb and never by Shed.
	// A status file written before the field existed decodes as nil.
	PauseIntent *PauseIntent `json:"pause_intent,omitempty"`
	// Takeover is the entry another machine's takeover of the run wrote, never written by Shed.
	// A status file written before the field existed decodes as nil.
	Takeover *Takeover `json:"takeover,omitempty"`
}

// ParseStatusTolerant decodes data, the bytes of a status.json, such as one read from a git tree.
// Unknown keys are ignored and no State value is checked,
// so a finished or older record still decodes.
func ParseStatusTolerant(data []byte) (Status, error) {
	var st Status
	if err := json.Unmarshal(data, &st); err != nil {
		return Status{}, err
	}
	return st, nil
}

// StatusLastMachine returns the Machine of the last history entry of the status record in data.
// It returns "" when the history is empty.
// Unknown keys are ignored and no State value is checked.
func StatusLastMachine(data []byte) (string, error) {
	st, err := ParseStatusTolerant(data)
	if err != nil {
		return "", fmt.Errorf("parse the status record: %w", err)
	}
	if len(st.History) == 0 {
		return "", nil
	}
	return st.History[len(st.History)-1].Machine, nil
}

// StatusRecorded reports whether data parses as a status record.
// Unknown keys are ignored and no State value is checked.
func StatusRecorded(data []byte) (bool, error) {
	if _, err := ParseStatusTolerant(data); err != nil {
		return false, fmt.Errorf("parse the status record: %w", err)
	}
	return true, nil
}

// StatusUnfinished reports whether the status record in data names a state no run ends in.
// Unknown keys are ignored and no State value is checked.
func StatusUnfinished(data []byte) (bool, error) {
	st, err := ParseStatusTolerant(data)
	if err != nil {
		return false, fmt.Errorf("parse the status record: %w", err)
	}
	return !st.State.Ended(), nil
}
