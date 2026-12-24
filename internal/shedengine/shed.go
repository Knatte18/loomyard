// shed.go declares the Shed engine struct, the run-level result types RunOutcome and Result,
// and the default bounce budget, used when neither ProducerDef nor Shed sets MaxBounces.

package shedengine

// Shed walks one flat, ordered producer list.
// It honors resume, crash-recovery, and pause uniformly, at producer granularity.
// It is a plain exported-field struct on purpose:
// there is no New constructor, which would leave a bare struct literal as a second, unvalidated door.
// Run validates every field below before it touches anything.
type Shed struct {
	Producers []ProducerDef
	// StatusPath is the durable status file; the caller supplies it, and it is never derived.
	StatusPath string
	// LockPath is the run lock, held non-blocking for the whole of one Run.
	LockPath string
	// StatusLockPath is the status file's lock, which each read and write of that file takes itself.
	// It must name a file other than LockPath.
	// It is acquired in blocking form,
	// so a shared path would hang on the first persist rather than fail.
	StatusLockPath string
	// MaxBounces is the default that a ProducerDef.MaxBounces of 0 inherits.
	// A 0 here falls back to defaultMaxBounces.
	// The budget is per producer and per episode, counted from the persisted history,
	// so a crash-restart loop gets no fresh budget on each restart.
	MaxBounces int
	// CommitStatus is called after every successful status-file write.
	// The caller supplies it; nil means commit nothing.
	// It receives the transition's current_producer and state as plain strings, not State.
	// The owner can therefore build a per-transition commit message.
	// A caller in another package thereby never has to import this engine's enum type.
	//
	// It is called outside the status file's write lock, and must never be called inside it.
	// A synchronous network push inside that lock would block every reader of the status file.
	// Such a push would stall "lym loom status --watch" for its duration.
	CommitStatus func(producer, state string) error
	// Transient classifies a producer's returned error into the transient mark it records.
	// The caller supplies it, so this package never imports the packages whose failures it classifies.
	// Nil means no error is ever classified.
	// It runs only on a producer's returned error, never on a verdict.
	Transient func(error) TransientClass
	// RunID is the run-id that the verbs address this run by.
	// Every way-forward text naming a shed verb names it, so a slug-addressed run stays reachable.
	// The caller supplies it;
	// the empty string names the run-id-less form, which addresses self.
	RunID string
	// MissingStatusWayForward is the trailing "way forward:" clause for a missing status file.
	// The caller supplies it;
	// the empty string falls back to a generic clause.
	MissingStatusWayForward string
	// PauseWayForward is the command a busy refusal names to stop the run at a producer boundary.
	// The caller supplies it;
	// the empty string falls back to `lym shed pause <run-id> --after <current_producer>`.
	PauseWayForward string
	// RerouteCapWayForward is the trailing "way forward:" clause of a reroute-cap halt.
	// The caller supplies it;
	// the empty string falls back to the run verb that resumes the row.
	RerouteCapWayForward string
	// BudgetWayForward is the trailing "way forward:" clause of a bounce-budget-exhausted halt.
	// The caller supplies it;
	// the empty string falls back to the run verb that resumes the row and grants it one more budget.
	BudgetWayForward string
	// ResumedBy is the caller label of the process stepping this run, recorded when the step resumes a halted run.
	// The caller supplies it, for reports only; the empty string records none.
	ResumedBy string
	// LockedCheck is called once Run or Step holds the run lock, before the status file is read or written.
	// A non-nil error refuses the drive and is returned wrapped by ErrLockedCheckRefused.
	// The refusal calls no producer and leaves the status file untouched.
	// The error's own trailing "way forward:" clause stays last after the wrap.
	// The caller supplies it; nil means no check.
	LockedCheck func() error
	// Restore puts the run's worktree back in a state its producers can work in.
	// Run and Step call it once they hold the run lock and LockedCheck passed, before any producer, unless the run is done.
	// A non-nil error halts the run blocked at its current row, for an unmet precondition, and calls no producer.
	// The error's own trailing "way forward:" clause stays last.
	// The caller supplies it; nil means nothing to restore.
	Restore func() error
	// Machine is the name of the machine driving this run, stamped on every history entry the shed appends.
	// The caller supplies it and this package never reads it; the empty string stamps nothing.
	Machine string
}

// RunOutcome is the whole run's terminal classification.
type RunOutcome string

// The legal RunOutcome values.
// The first four have the same string values as State's four clean-exit values.
// RunYielded has no State twin: the run ended on a step that yielded, and it stays at the same row, still running.
const (
	RunDone     RunOutcome = "done"
	RunBlocked  RunOutcome = "blocked"
	RunPaused   RunOutcome = "paused"
	RunAwaiting RunOutcome = "awaiting"
	RunYielded  RunOutcome = "yielded"
)

// Result is what Run reports on a clean exit.
// A caller must branch on Outcome before reading Reason.
// Result is meaningless unless the returned error is nil.
// The zero RunOutcome is the empty string, which is not one of the legal values.
type Result struct {
	Outcome RunOutcome
	// HaltedProducer is the producer current_producer named when Run returned.
	HaltedProducer string
	// Reason is set only alongside RunBlocked and RunAwaiting.
	Reason string
	// HaltReport is the blocked halt's reason with its line breaks kept; Reason holds it on one line.
	// It is set only alongside a RunBlocked, when the producer whose report the halt quotes gave a reason.
	// That is the halting producer, or at a bounce budget halt the routed-in Stuck.
	// A reroute-cap halt quotes its halting producer.
	HaltReport string
	// History is the full persisted history as it stands when Run returns.
	// It includes the entries that earlier invocations appended.
	History []HistoryEntry
}

// defaultMaxBounces is the budget used when both ProducerDef.MaxBounces and Shed.MaxBounces are 0.
const defaultMaxBounces = 10
