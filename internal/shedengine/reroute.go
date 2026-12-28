// reroute.go implements the reroute edge: a Stuck verdict moves the run to a row's `OnReroute` target.
// A row reroutes at most `rerouteCap` times before a human resumes it.

package shedengine

import (
	"errors"
	"fmt"
	"strings"
)

// rerouteCap is how many times a row reroutes since its latest Done or reroute-cap halt before the next reroute halts the run.
const rerouteCap = 3

// rerouteCount counts row's OutcomeReroute entries in history after its latest Done or RerouteCapped entry.
func rerouteCount(history []HistoryEntry, row string) int {
	count := 0
	for i := len(history) - 1; i >= 0; i-- {
		entry := history[i]
		if entry.Producer != row {
			continue
		}
		if entry.Outcome == Done || entry.RerouteCapped {
			return count
		}
		if entry.Outcome == OutcomeReroute {
			count++
		}
	}
	return count
}

// rerouteCapWayForward returns the trailing clause of a reroute-cap halt.
// Without a told clause it names the step verb.
func (s *Shed) rerouteCapWayForward() string {
	if s.RerouteCapWayForward != "" {
		return s.RerouteCapWayForward
	}
	return fmt.Sprintf("%s resumes the row and grants it %d more reroutes", runVerb("step", s.RunID), rerouteCap)
}

// rerouteStuck carries out the chosen arm of a Stuck verdict of def that carries OutputPointer.Reroute.
// st is the status read at the start of the step, and startedAt the time the producer call began.
// armReroute moves the run to def.OnReroute with a reroute history entry and spends no bounce budget.
// armRerouteCapped blocks the run at def with a RerouteCapped entry.
// armRerouteUnwired fails the run, since a row with no OnReroute is a wiring fault.
func (s *Shed) rerouteStuck(st Status, def ProducerDef, output OutputPointer, startedAt string, arm outcomeArm) (StepResult, error) {
	at := nowRFC3339()
	if arm == armRerouteUnwired {
		nextHistory := appendOrFold(st.History, HistoryEntry{Producer: def.Name, Outcome: Stuck, Output: output.Path, At: at, StartedAt: startedAt, GateAttempts: output.GateAttempts, GateSpans: output.GateSpans, BudgetExempt: output.BudgetExempt, Machine: s.Machine, Block: def.Block})
		failErr := fmt.Errorf("shedengine: producer %q returned a reroute verdict but has no OnReroute", def.Name)
		if persistErr := s.persist(transition{producer: st.CurrentProducer, state: StateFailed, errorText: failErr.Error(), history: nextHistory}); persistErr != nil {
			return StepResult{}, errors.Join(failErr, persistErr)
		}
		return StepResult{}, failErr
	}

	if arm == armReroute {
		nextHistory := appendOrFold(st.History, HistoryEntry{Producer: def.Name, Outcome: OutcomeReroute, Output: output.Path, At: at, StartedAt: startedAt, GateAttempts: output.GateAttempts, GateSpans: output.GateSpans, RoutedTo: def.OnReroute, Machine: s.Machine, Block: def.Block})
		next, reason, err := s.routedState(def)
		if err != nil {
			return StepResult{}, err
		}
		if err := s.persistRouted(transition{producer: def.OnReroute, state: next, history: nextHistory, pauseReason: reason, clearConditions: next == StatePaused}); err != nil {
			return StepResult{}, err
		}
		return StepResult{Producer: def.Name, Outcome: Stuck, Output: output.Path, Next: def.OnReroute, State: next, Reason: reason, History: nextHistory}, nil
	}

	count := rerouteCount(st.History, def.Name)
	nextHistory := appendOrFold(st.History, HistoryEntry{Producer: def.Name, Outcome: Stuck, Output: output.Path, At: at, StartedAt: startedAt, GateAttempts: output.GateAttempts, GateSpans: output.GateSpans, BudgetExempt: true, RerouteCapped: true, Machine: s.Machine, Block: def.Block})
	reason := fmt.Sprintf("%s: %s rerouted to %s %d times since its last done; %s; way forward: %s", ReasonRerouteCapReached, def.Name, def.OnReroute, count, stuckReason(output.Reason), s.rerouteCapWayForward())
	if err := s.persist(transition{producer: st.CurrentProducer, state: StateBlocked, errorText: reason, history: nextHistory}); err != nil {
		return StepResult{}, err
	}
	var report string
	if producerReport := strings.TrimSpace(output.Reason); producerReport != "" {
		report = fmt.Sprintf("%s: %s rerouted to %s %d times since its last done; way forward: %s\n\n%s", ReasonRerouteCapReached, def.Name, def.OnReroute, count, s.rerouteCapWayForward(), producerReport)
	}
	return StepResult{Producer: def.Name, Outcome: Stuck, Output: output.Path, Next: st.CurrentProducer, State: StateBlocked, Reason: reason, HaltReport: report, History: nextHistory}, nil
}
