// multillm.go implements MultiLLMProducer, the adapter over one seat table of a chair and its advisors.
// The chair's result decides the step as a single run's does, unless a writer seat ended the step first;
// that seat's ending then decides it.

package shedadapters

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// multiLLMEngineLabel is the short engine label that the producer's log lines and error text carry.
const multiLLMEngineLabel = "seats"

// SeatRunner is the seam for driving one table of seats.
// Probe reports which seats of a previous session are still live.
// Resume completes a table whose chair is live, and Run starts the table fresh.
type SeatRunner interface {
	Probe(table seatengine.Table) (seatengine.LiveTable, error)
	Resume(table seatengine.Table, live seatengine.LiveTable) (seatengine.Result, error)
	Run(table seatengine.Table) (seatengine.Result, error)
}

// Compile-time proof that *seatengine.Engine satisfies SeatRunner.
var _ SeatRunner = (*seatengine.Engine)(nil)

// MultiLLMProducer is a producer over one table of seats, a chair and its advisors.
// The chair's result decides the step, and an advisor's result is logged only,
// since an advisor's death weakens nothing the chair decided;
// a writer that ended the step decides it instead.
// A chair that started and timed out is Stuck, not an error, so the run halts blocked with a reason that can be resumed.
// Such a Stuck names the session-timeout cause.
// A Stuck for a gate that did not pass names the gate-attempts cause,
// or the gate-parent cause when the entry that failed is one the producer was told only the run's parent settles.
type MultiLLMProducer struct {
	name  string
	table seatengine.Table
	// tables, when set, builds the table for each call and table is unused.
	tables TableSource
	seats  SeatRunner
	now    func() time.Time
	// prepareFreshSpawn, when non-nil, runs on the fresh path after the probe and before the archive.
	// It returns the prompt amendment the lead's fresh prompt ends with.
	prepareFreshSpawn func() (string, error)
	// gateFindingsPath, when non-empty, is the file an exhausted chair gate's findings are kept in.
	gateFindingsPath string
	// parentGates names the gate entries whose failure only the run's parent settles.
	parentGates []string
}

var _ shedengine.ShedProducer = (*MultiLLMProducer)(nil)

// TableSource builds the seatengine.Table for one producer call, evaluated once per call.
// It is a function so the table's stencils and directives are read at call time, never captured at construction.
type TableSource func() (seatengine.Table, error)

// NewMultiLLMProducer returns a MultiLLMProducer identified as name, running table through seats.
// A nil now defaults to time.Now; it resolves only the archive filename's same-second collision suffix.
// The table is validated on every call, not at construction.
func NewMultiLLMProducer(name string, table seatengine.Table, seats SeatRunner, now func() time.Time) *MultiLLMProducer {
	if now == nil {
		now = time.Now
	}
	return &MultiLLMProducer{name: name, table: table, seats: seats, now: now}
}

// NewMultiLLMProducerSourced returns a MultiLLMProducer identified as name.
// It builds its table from tables on every call and runs it through seats.
// A non-nil prepareFreshSpawn runs only when no chair is live, before the stale outputs are archived.
// Its error fails the call with nothing archived and no seat started.
// The text it returns is appended to the lead's prompt.
// A nil now defaults to time.Now.
func NewMultiLLMProducerSourced(name string, tables TableSource, seats SeatRunner, now func() time.Time, prepareFreshSpawn func() (string, error)) *MultiLLMProducer {
	if now == nil {
		now = time.Now
	}
	return &MultiLLMProducer{name: name, tables: tables, seats: seats, now: now, prepareFreshSpawn: prepareFreshSpawn}
}

// KeepGateFindings sets the file an exhausted chair gate's findings are kept in, which the Stuck reason names.
// It returns the producer so a constructor call can chain it.
// A later call whose chair gate passed leaves the file in place; an empty path keeps no findings file.
func (p *MultiLLMProducer) KeepGateFindings(path string) *MultiLLMProducer {
	p.gateFindingsPath = path
	return p
}

// ParentSettlesGates names the gate entries whose failure only the run's parent settles.
// That holds whether their attempts ran out or the gate ended at once.
// A Stuck on such an entry names the gate-parent cause, so the run waits for the parent instead of a fresh session.
// It returns the producer so a constructor call can chain it.
func (p *MultiLLMProducer) ParentSettlesGates(names ...string) *MultiLLMProducer {
	p.parentGates = names
	return p
}

// Call runs one MultiLLMProducer iteration.
// It resumes a live chair, or else archives every seat's stale outputs and runs the table fresh.
func (p *MultiLLMProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name, multiLLMEngineLabel); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	table := p.table
	if p.tables != nil {
		built, err := p.tables()
		if err != nil {
			return p.errorExit(ctx, "build table", err)
		}
		table = built
	}
	table.RowName = p.name

	// Nothing may be archived before the probe, because archiving renames files a live seat may be about to write.
	// A chair found not live leaves no advisor live either,
	// so the preparation and the archive never run beside a live seat.
	live, err := p.seats.Probe(table)
	if err != nil {
		return p.errorExit(ctx, "seat probe", err)
	}
	if live.Chair != nil {
		result, err := p.seats.Resume(table, live)
		if err != nil {
			return p.errorExit(ctx, "seat resume", err)
		}
		return p.mapOutcome(ctx, table, result)
	}

	freshTable := table
	if p.prepareFreshSpawn != nil {
		amendment, err := p.prepareFreshSpawn()
		if err != nil {
			return p.errorExit(ctx, "prepare fresh spawn", err)
		}
		freshTable.Amendment = amendment
	}
	if err := archiveStaleOutputs(table.Outputs(), p.now); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): archive stale outputs: %w", p.name, multiLLMEngineLabel, err)
	}
	result, err := p.seats.Run(freshTable)
	if err != nil {
		return p.errorExit(ctx, "seat run", err)
	}
	return p.mapOutcome(ctx, table, result)
}

// errorExit returns the context error when ctx is cancelled;
// otherwise it returns err wrapped with the producer's name, the engine label and what failed.
// An error wrapping seatengine.ErrSeatNotStopped is returned over a cancellation;
// the seat may still be live and writing the step's files.
func (p *MultiLLMProducer) errorExit(ctx context.Context, what string, err error) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if cerr := cancelErr(ctx, p.name, multiLLMEngineLabel); cerr != nil && !errors.Is(err, seatengine.ErrSeatNotStopped) {
		return "", shedengine.OutputPointer{}, cerr
	}
	return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): %s: %w", p.name, multiLLMEngineLabel, what, err)
}

// mapOutcome returns the outcome and output pointer of the step that result describes.
// The first writer seat in table order that ended the step decides it, whatever the chair's outcome.
// Otherwise the chair's result decides:
// done maps to Done with the chair's first output as the pointer;
// when its gate failed, it maps to Stuck with the pointer and the gate's attempts and reason;
// a chair that started and timed out maps to Stuck with an empty pointer path, because its outputs may not exist,
// and a reason naming the elapsed time, the limit, the last session state and the way forward;
// a chair that never started is an engine-level error wrapping shuttleengine.ErrNotStarted;
// that error carries the chair's start error text when shuttle reported one;
// a chair that started and died is an engine-level error wrapping shuttleengine.ErrAgentDied.
// A chair whose session died stalled on an API error also wraps shuttleengine.ErrAgentDiedOnAPIError and its text,
// and a chair that ended api-error on an uncleared stall maps the same way.
// A genuine success survives cancellation.
func (p *MultiLLMProducer) mapOutcome(ctx context.Context, table seatengine.Table, result seatengine.Result) (shedengine.Outcome, shedengine.OutputPointer, error) {
	for _, advisor := range result.Advisors {
		logger.Info("shedadapters: advisor seat result", "producer", p.name, "engine", multiLLMEngineLabel, "seat", advisor.Name, "outcome", advisor.Outcome, "startError", advisor.StartError, "notified", advisor.Notified, "strandGUID", advisor.StrandGUID)
	}

	var writer seatengine.SeatResult
	writerEnded := false
	for _, seat := range result.Advisors {
		if seat.Writer && seat.EndedStep {
			writer, writerEnded = seat, true
			break
		}
	}

	chair := result.Chair
	ended := chair.Outcome
	if shuttleengine.EndedOnAPIErrorStall(ended, chair.DeathCause) {
		ended = shuttleengine.OutcomeDied
	}
	step := decideLead(leadFacts{
		writerEnded: writerEnded,
		ended:       ended,
		outputs:     len(result.ChairOutputs),
		gateFailed:  chair.Gate != nil && !chair.Gate.Passed,
		notStarted:  chair.NotStarted,
		startError:  chair.StartError != "",
	})
	switch step {
	case leadExitAsWriter:
		return p.writerExit(ctx, table, writer)

	case leadFailNoOutputs:
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): shuttle reported %s but the chair has no outputs", p.name, multiLLMEngineLabel, shuttleengine.OutcomeDone)

	case leadStuckGate:
		if cerr := cancelErr(ctx, p.name, multiLLMEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		logger.Warn("shedadapters: chair's gate did not pass", "producer", p.name, "engine", multiLLMEngineLabel, "attempts", chair.Gate.Attempts, "findingsPath", chair.Gate.FindingsPath, "sessionID", chair.SessionID, "strandGUID", chair.StrandGUID)
		return shedengine.Stuck, shedengine.OutputPointer{Path: result.ChairOutputs[0], GateAttempts: gateAttemptsPointer(chair.Gate), GateSpans: gateSpansOf(chair.Gate), Reason: gateFailedReason(chair.Gate, p.gateFindingsPath), StuckCause: gateStuckCause(chair.Gate, p.parentGates)}, nil

	case leadPass:
		return shedengine.Done, shedengine.OutputPointer{Path: result.ChairOutputs[0], GateAttempts: gateAttemptsPointer(chair.Gate), GateSpans: gateSpansOf(chair.Gate)}, nil

	case leadFailNotStartedWithError, leadFailNotStarted, leadFailDied, leadStuckTimeout:
		if cerr := cancelErr(ctx, p.name, multiLLMEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		logger.Warn("shedadapters: chair died or timed out", "producer", p.name, "engine", multiLLMEngineLabel, "sessionID", chair.SessionID, "strandGUID", chair.StrandGUID, "runDir", chair.RunDir, "outcome", chair.Outcome)
		switch step {
		case leadFailNotStartedWithError:
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): shuttle run outcome %s: %w: %s", p.name, multiLLMEngineLabel, chair.Outcome, chair.NotStartedCause(), chair.StartError)
		case leadFailNotStarted:
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): shuttle run outcome %s: %w", p.name, multiLLMEngineLabel, chair.Outcome, chair.NotStartedCause())
		case leadFailDied:
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): shuttle run outcome %s: %w", p.name, multiLLMEngineLabel, chair.Outcome, diedError(chair))
		}
		reason := fmt.Sprintf("%s (%s): the chair's session timed out and was stopped; %s; %s", p.name, multiLLMEngineLabel, timeoutDetail(chair, table.Chair().Timeout, table.Timeout), timeoutWayForward)
		return shedengine.Stuck, shedengine.OutputPointer{GateAttempts: gateAttemptsPointer(chair.Gate), GateSpans: gateSpansOf(chair.Gate), Reason: reason, StuckCause: shedengine.StuckSessionTimeout}, nil

	default:
		if cerr := cancelErr(ctx, p.name, multiLLMEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		logger.Warn("shedadapters: unrecognized shuttle outcome", "producer", p.name, "engine", multiLLMEngineLabel, "sessionID", chair.SessionID, "strandGUID", chair.StrandGUID, "runDir", chair.RunDir, "outcome", chair.Outcome)
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): unrecognized shuttle outcome %q", p.name, multiLLMEngineLabel, chair.Outcome)
	}
}

// diedError returns the error for a died run, which wraps shuttleengine.ErrAgentDied.
// A run whose session died or ended stalled on an API error also gets shuttleengine.ErrAgentDiedOnAPIError and its text.
func diedError(run shuttleengine.Result) error {
	switch {
	case run.DeathCause != shuttleengine.SessionCauseAPIError:
		return shuttleengine.ErrAgentDied
	case run.APIError == "":
		return fmt.Errorf("%w (%w)", shuttleengine.ErrAgentDied, shuttleengine.ErrAgentDiedOnAPIError)
	}
	return fmt.Errorf("%w (%w: %s)", shuttleengine.ErrAgentDied, shuttleengine.ErrAgentDiedOnAPIError, run.APIError)
}

// writerResumeWayForward is the way forward every writer exit ends with.
const writerResumeWayForward = "way forward: re-run the row with lym loom resume, which starts every part over unless the chair is still live"

// timeoutWayForward is the way forward a chair timeout's Stuck reason ends with.
// A timed-out chair is stopped before the step ends, so a resume never finds it live.
const timeoutWayForward = "way forward: run lym loom resume, which starts the row over in a fresh session"

// timeoutDetail describes how a timed-out run went: the elapsed time, the limit it had and its last session state.
// The limit is seatTimeout when non-zero, else tableTimeout.
// A zero start or end time, or a zero limit, reads as "unknown",
// and a run whose wait recorded no session state reads as "none recorded".
func timeoutDetail(run shuttleengine.Result, seatTimeout, tableTimeout time.Duration) string {
	elapsed := "unknown"
	if !run.StartedAt.IsZero() && !run.EndedAt.IsZero() {
		elapsed = run.EndedAt.Sub(run.StartedAt).Round(time.Second).String()
	}
	limit := seatTimeout
	if limit == 0 {
		limit = tableTimeout
	}
	limitText := "unknown"
	if limit != 0 {
		limitText = limit.String()
	}
	lastState := "none recorded"
	if len(run.SessionStates) > 0 {
		last := run.SessionStates[len(run.SessionStates)-1]
		lastState = string(last.Name)
		if last.Cause != "" {
			lastState += " (cause " + last.Cause + ")"
		}
	}
	return fmt.Sprintf("elapsed %s, limit %s, last session state %s", elapsed, limitText, lastState)
}

// writerExit returns the outcome and output pointer of a step that the writer seat ended.
// The seat's name is also the name of its part.
// A start failure wraps shuttleengine.ErrNotStarted.
// It wraps shuttleengine.ErrSetupScreen too when the provider showed its setup screen.
// A died run or a wait error wraps shuttleengine.ErrAgentDied and names the writer;
// a run whose session died stalled on an API error also wraps shuttleengine.ErrAgentDiedOnAPIError with the error's text,
// and a run that ended api-error on an uncleared stall maps the same way.
// A timeout, a failed gate, an Accept error, and a writer lost at resume with its outputs missing are Stuck.
// The pointer is the seat's first output, so the part's files are committed.
// The reason names the seat and its part; a timeout's reason adds the elapsed time, the limit and the last session state.
// A timeout names the session-timeout cause, and a failed gate the gate-attempts or gate-parent cause.
// Any other end is an error naming the writer and its outcome.
// A cancelled context returns the context error first: no writer end is a success.
func (p *MultiLLMProducer) writerExit(ctx context.Context, table seatengine.Table, seat seatengine.SeatResult) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if cerr := cancelErr(ctx, p.name, multiLLMEngineLabel); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	logger.Warn("shedadapters: writer seat ended the step", "producer", p.name, "engine", multiLLMEngineLabel, "seat", seat.Name, "outcome", seat.Outcome, "startError", seat.StartError, "strandGUID", seat.StrandGUID)

	label := fmt.Sprintf("writer seat %s of part %s", seat.Name, seat.Name)
	stuck := func(reason string, gate *shuttleengine.GateOutcome, cause shedengine.StuckCause) (shedengine.Outcome, shedengine.OutputPointer, error) {
		return shedengine.Stuck, shedengine.OutputPointer{Path: seat.Outputs[0], GateAttempts: gateAttemptsPointer(gate), GateSpans: gateSpansOf(gate), Reason: reason + "; " + writerResumeWayForward, StuckCause: cause}, nil
	}
	gate := seat.Result.Gate

	switch {
	case seat.StartError != "":
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): %s did not start: %w: %s; %s", p.name, multiLLMEngineLabel, label, shuttleengine.Result{SetupScreen: seat.SetupScreen}.NotStartedCause(), seat.StartError, writerResumeWayForward)
	case seat.Outcome == shuttleengine.OutcomeDied || shuttleengine.EndedOnAPIErrorStall(seat.Outcome, seat.Result.DeathCause) || seat.WaitErr != nil:
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): %s ended without finishing (outcome %q, wait error %v): %w; %s", p.name, multiLLMEngineLabel, label, seat.Outcome, seat.WaitErr, diedError(seat.Result), writerResumeWayForward)
	case seat.Outcome == shuttleengine.OutcomeTimeout:
		var seatTimeout time.Duration
		for _, tableSeat := range table.Seats {
			if tableSeat.Name == seat.Name {
				seatTimeout = tableSeat.Timeout
			}
		}
		return stuck(label+" timed out; "+timeoutDetail(seat.Result, seatTimeout, table.Timeout), nil, shedengine.StuckSessionTimeout)
	case seat.Outcome == shuttleengine.OutcomeDone && gate != nil && !gate.Passed:
		return stuck(label+": "+gateFailedReason(gate, seat.GateFindingsPath), gate, gateStuckCause(gate, p.parentGates))
	case seat.AcceptErr != nil:
		return stuck(fmt.Sprintf("%s: its part did not pass the part check: %v", label, seat.AcceptErr), gate, "")
	case seat.StrandGUID == "" && seat.Outcome == "":
		return stuck(label+": its outputs were missing at resume", nil, "")
	default:
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): %s ended with the unrecognized outcome %q; %s", p.name, multiLLMEngineLabel, label, seat.Outcome, writerResumeWayForward)
	}
}
