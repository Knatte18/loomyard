// gate.go declares the gate contract: the types a caller uses to attach validators to a gated run and read its report.
// It also holds the package-private helpers for them.
// The gate loop knows nothing about any provider's own hook payloads, per the Shuttle Provider-Seam Invariant in doc.go.

package shuttleengine

import (
	"fmt"
	"time"
)

// gateFindingsFileName is the file name a failed gate's findings are written to inside the run directory.
// Each failed attempt overwrites it.
const gateFindingsFileName = "gate-findings.md"

// GateResult is one gate closure invocation's verdict.
type GateResult struct {
	// Passed reports whether the gate found no defect.
	Passed bool
	// Findings is the detailed what-is-wrong text, empty when Passed.
	// It is written to a per-run findings file and never sent inline.
	Findings string
	// Pending reports that the gate has no verdict yet and holds the run.
	// The wait loop keeps polling, re-evaluating at turn boundaries, without re-prompting or counting a failure.
	// Only a PassOnCap or MayHold entry may return it, and a Pending result is never Passed.
	// The run deadline and liveness checks keep running while an entry is pending,
	// and a deadline or liveness finalize evaluates the entry's Final closure instead.
	Pending bool
	// Send is one line to be sent to the writer when the result is Pending, empty for none.
	// The closure never sends it: it is sent only at a turn boundary.
	Send string
	// SendFailedWayForward is the clause quoted in the warning logged when sending Send fails.
	SendFailedWayForward string
	// Delivered, when non-nil, is set true each time Send has been delivered to the writer.
	// A closure that offers Send until it is delivered reads it to stop offering.
	Delivered *bool
	// Reprompted, when non-nil, is told once the re-prompt of this failing result has been delivered.
	// A closure that must offer its findings until the writer has them records that there.
	Reprompted RepromptRecorder
	// Terminal marks a failing result the run finalizes at once, with no re-prompt.
	// The entry's failure count is not incremented for it.
	// Its Findings text rides GateOutcome.Reason to the producer:
	// the findings file is deleted with the run directory.
	// Only a must-pass entry may return it.
	Terminal bool
	// WriterOnly marks a failing result meant for the writer alone, which no cold fixer is handed.
	// Otherwise it is as any failing result:
	// the findings are written, the entry's failure counts and the writer is re-prompted.
	WriterOnly bool
	// Waited is how long the closure waited for something the writer has no part in, whatever its answer.
	// The run deadline is moved by it, so the wait takes none of the writer's time.
	Waited time.Duration
}

// RepromptRecorder records that a failing result's re-prompt reached the writer.
// It is an interface rather than a func, so a GateResult stays comparable.
type RepromptRecorder interface {
	RecordReprompt()
}

// Gate is a mechanical validator a gated run consults at each arrival and at its single final verdict.
// It evaluates the run's declared output artifacts and reports a GateResult.
// It takes no argument, because the validators take materially different path shapes,
// so a closure captures its own paths.
type Gate func() (GateResult, error)

// GateEntry is one gate in a GateSpec: a validator closure with its own re-prompt budget.
// A closure answers passed, failed or pending.
// A pending answer holds the run at a turn boundary.
type GateEntry struct {
	// Name labels the entry in GateOutcome.Entries and in the re-prompt log line.
	Name string
	// Gate is the validator this entry consults.
	Gate Gate
	// Forked, when non-nil, is the closure evaluated in place of Gate for a run whose record carries fork authorization.
	// Final keeps precedence over it at a final evaluation.
	Forked Gate
	// Final, when non-nil, is the closure evaluated in place of Gate at the final verdict,
	// so a pending-capable entry is read there without its opening and consuming transitions.
	// Only a PassOnCap or MayHold entry may set it.
	// Final can therefore never let a must-pass entry through.
	Final Gate
	// Expired, when non-nil, is a read-only probe reporting whether the entry's wait has run out; nil means none.
	// It sends, counts and writes nothing, and only an entry whose Attempts is above zero is probed.
	// It is called only while the writer is not at an idle boundary.
	// At an idle boundary the entry's own closure handles its expiry,
	// so a wait bound ends the run even when the writer never ends its turn.
	Expired func() (bool, error)
	// Attempts is the entry's re-prompt budget: how many consecutive failures re-prompt the agent before the entry gives up.
	// 0 means the entry is off: it is skipped at every arrival, whatever its PassOnCap.
	Attempts int
	// PassOnCap lets the run through, rather than failing it, once the entry has failed Attempts consecutive times:
	// from then on the entry's closure is not run again and the entry is reported let through.
	// The count lives in memory for one shuttle run, so after an attach a capped entry starts from zero and can fire again,
	// and a pass before the cap resets the count, so the entry can fire again later;
	// a request that must not repeat makes its own closure idempotent.
	// A PassOnCap entry may also pend and set Final; every other entry needs MayHold for that.
	PassOnCap bool
	// MayHold lets a must-pass entry return Pending and set Final.
	// It permits those two and nothing else:
	// the entry stays must-pass, a failure sets GateOutcome.Passed false, and a Pending result never counts as passed.
	// A Pending result at a turn boundary holds the run exactly as a PassOnCap entry's does.
	MayHold bool
	// Reprompt, when non-nil, renders the re-prompt line sent after this entry fails with budget remaining.
	// It replaces the default line; nil keeps the default.
	// It receives the findings file's path.
	Reprompt func(findingsPath string) string
}

// GateSpec is the ordered list of gate entries a gated run consults at each arrival.
// An empty or nil list means ungated.
type GateSpec []GateEntry

// GateEntryState is one entry's state at the final arrival a GateOutcome reports.
type GateEntryState string

const (
	// GateEntryPassed marks an entry whose closure ran and passed.
	GateEntryPassed GateEntryState = "passed"
	// GateEntryFailed marks the entry whose closure ran and failed, stopping the evaluation.
	GateEntryFailed GateEntryState = "failed"
	// GateEntryLetThrough marks a PassOnCap entry past its cap, whose closure was not run.
	GateEntryLetThrough GateEntryState = "let_through"
	// GateEntryOff marks an entry with Attempts 0, wherever it sits in the list.
	GateEntryOff GateEntryState = "off"
	// GateEntryWaiting marks the entry whose closure returned pending, which counts as passed only for a PassOnCap entry.
	GateEntryWaiting GateEntryState = "waiting"
	// GateEntryNotReached marks a non-off entry after the entry that stopped the evaluation.
	GateEntryNotReached GateEntryState = "not_reached"
)

// GateEntryOutcome is one entry's line in GateOutcome.Entries.
type GateEntryOutcome struct {
	// Name is the entry's GateEntry.Name.
	Name string
	// Attempts counts the re-prompts sent for this entry.
	Attempts int
	// State is the entry's state at the final arrival.
	State GateEntryState
	// Spans are the time spans this entry took on the run clock, in the order they started; nil when none was recorded.
	Spans []GateSpan
}

// GateSpanKind names what a GateSpan measured.
type GateSpanKind string

const (
	// GateSpanGate is one run of the entry's closure.
	GateSpanGate GateSpanKind = "gate"
	// GateSpanHeld is the time the entry was pending and held the run.
	GateSpanHeld GateSpanKind = "held"
	// GateSpanRework is the time from a delivered re-prompt for the entry to the writer's next arrival or the run's end.
	GateSpanRework GateSpanKind = "rework"
)

// GateSpan is one span of a gate entry, measured on the run clock.
// A span whose End reads before its Start is kept as recorded.
type GateSpan struct {
	Kind  GateSpanKind
	Start time.Time
	End   time.Time
}

// GateOutcome is a gated run's 1:1 gate report, carried on Result.Gate.
type GateOutcome struct {
	// Passed reports whether every entry that is neither off nor PassOnCap passed at the run's final arrival.
	Passed bool
	// Entries reports each entry in list order.
	Entries []GateEntryOutcome
	// Attempts counts re-prompts sent on this run over all entries, and nothing else:
	// a gate that passed first try reports 0;
	// a Done reached with no live session reports the re-prompts sent before the session was lost;
	// a deadline that expires after N sends reports N.
	Attempts int
	// FindingsPath is the absolute path of the findings file the failing entry wrote, or empty when Passed.
	// It is diagnostic text only: opening the path after Wait returns is a defect.
	// The run directory, and the findings file with it, is deleted on the Done cleanup every exhausted gate takes.
	// A producer that keeps the findings reads Findings.
	FindingsPath string
	// Findings is the findings text of the failing entry, empty when Passed.
	// It rides the outcome because the findings file dies with the run directory, so it is the text a producer keeps.
	Findings string
	// Reason is the Findings text of the terminal failing result, empty otherwise.
	// It rides the outcome because the run directory, and the findings file with it, is deleted,
	// so a terminal entry's explanation reaches the producer only here.
	Reason string
	// EndedEarly says why the run ended while its failing entry still had re-prompts left, and is empty otherwise:
	// on a pass, on a terminal failure and on a failure whose entry spent its budget.
	// The cause is a re-prompt that could not be sent, or a pane that showed no input box past the bound.
	// It is also an entry whose wait ran out, or a session that ended or a deadline that passed before the re-prompt.
	EndedEarly string
}

// endReworkSpans ends every open rework span of the run at the time at.
func (run *Run) endReworkSpans(at time.Time) {
	for i, since := range run.gateReworkSince {
		if since.IsZero() {
			continue
		}
		run.gateSpans[i] = append(run.gateSpans[i], GateSpan{Kind: GateSpanRework, Start: since, End: at})
		run.gateReworkSince[i] = time.Time{}
	}
}

// closeGateSpans ends the run's open held span, if there is one, at the time at.
func (run *Run) closeGateSpans(at time.Time) {
	if run.gateHeldAt < 0 || run.gateHeldAt >= len(run.gateSpans) {
		return
	}
	run.gateSpans[run.gateHeldAt] = append(run.gateSpans[run.gateHeldAt], GateSpan{Kind: GateSpanHeld, Start: run.gateHeldSince, End: at})
	run.gateHeldAt = -1
}

// withGateSpans returns a copy of outcome whose entries carry copies of the run's spans,
// so the memoised verdict is never written through.
func (run *Run) withGateSpans(outcome *GateOutcome) *GateOutcome {
	stamped := *outcome
	stamped.Entries = make([]GateEntryOutcome, len(outcome.Entries))
	copy(stamped.Entries, outcome.Entries)
	for i := range stamped.Entries {
		if i < len(run.gateSpans) && len(run.gateSpans[i]) != 0 {
			stamped.Entries[i].Spans = append([]GateSpan(nil), run.gateSpans[i]...)
		}
	}
	return &stamped
}

// gateRepromptText returns the default re-prompt text the agent receives after a failed gate attempt.
// It names findingsPath and tells the agent to read it, fix every finding, and end its turn.
// The text carries no newline, because a re-prompt must be one line.
// An entry whose `Reprompt` is set supplies its own line instead.
func gateRepromptText(findingsPath string) string {
	return fmt.Sprintf("Gate findings recorded at %s — read it, fix every finding, and end your turn.", findingsPath)
}
