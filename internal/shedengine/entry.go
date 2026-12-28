// entry.go implements the entry gate: the check a row's EntryGate makes when the run enters the row.
// A row whose gate does not hold is skipped.

package shedengine

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/state"
)

// enter evaluates def's entry gate when the run enters def, st being the status read at the start of the step.
// An ungated row, and a row st names as entered, are returned as they are without an evaluation.
// A holding gate persists the row as entered and returns it to call.
// A gate that does not hold appends a skipped entry carrying its reason and routes by def's skip target;
// it spends no bounce budget, and the next row is entered in the same call, so consecutive skips chain.
// The returned ProducerDef is the row to call, and a non-nil StepResult means the call ended the step:
// the chain paused at a row, or a skip finished the run.
func (s *Shed) enter(st Status, def ProducerDef) (ProducerDef, *StepResult, error) {
	var chain []string
	for {
		// The step's own pause checks cover the first row;
		// a later row of the chain, gated or not, is checked here, before its gate is evaluated or the row is called.
		if len(chain) > 0 && st.PauseBefore != "" && st.PauseBefore == def.Name {
			reason := labelled(conditionReason("before", st.PauseBefore), st.PauseBeforeBy)
			if err := s.persist(transition{producer: def.Name, state: StatePaused, history: st.History, pauseReason: reason, consumePause: st.PauseRequested, clearConditions: true}); err != nil {
				return def, nil, err
			}
			return def, &StepResult{Next: def.Name, State: StatePaused, Reason: reason, History: st.History}, nil
		}
		if def.EntryGate == nil || st.EnteredRow == def.Name {
			return def, nil, nil
		}
		if len(chain) >= len(s.Producers) {
			failErr := fmt.Errorf("shedengine: the entry gates skipped %s and reached %q again, so the skips form a chain longer than the producer list; way forward: fix the settings the entry gates read, or move the run with %s, then resume it", strings.Join(chain, ", "), def.Name, s.address().gotoRow("<producer>"))
			return def, nil, s.failEntry(def.Name, st.History, failErr)
		}

		holds, gateReason, err := def.EntryGate()
		if err != nil {
			failErr := fmt.Errorf("shedengine: the entry gate of %q could not be evaluated: %w; way forward: fix what the gate reads, then resume the run with %s", def.Name, err, s.address().verb("step"))
			return def, nil, s.failEntry(def.Name, st.History, failErr)
		}
		if holds {
			if err := s.markEntered(def.Name); err != nil {
				return def, nil, err
			}
			return def, nil, nil
		}

		chain = append(chain, def.Name)
		nextHistory := appendOrFold(st.History, HistoryEntry{Producer: def.Name, Outcome: OutcomeSkipped, At: nowRFC3339(), Reason: gateReason, Machine: s.Machine, Block: def.Block})
		skipTo := def.skipTarget()
		if skipTo == "" {
			if err := s.persistRouted(transition{producer: def.Name, state: StateDone, history: nextHistory}); err != nil {
				return def, nil, err
			}
			return def, &StepResult{Next: def.Name, State: StateDone, History: nextHistory}, nil
		}
		next, pauseReason, err := s.routedState(def)
		if err != nil {
			return def, nil, err
		}
		if err := s.persistRouted(transition{producer: skipTo, state: next, history: nextHistory, pauseReason: pauseReason, clearConditions: next == StatePaused}); err != nil {
			return def, nil, err
		}
		if next == StatePaused {
			return def, &StepResult{Next: skipTo, State: next, Reason: pauseReason, History: nextHistory}, nil
		}

		// validate has already rejected an OnDone or SkipTo naming no producer in the list.
		def, _ = findProducer(s.Producers, skipTo)
		var found bool
		st, found, err = state.ReadJSON[Status](s.StatusPath, s.StatusLockPath)
		if err != nil {
			return def, nil, fmt.Errorf("shedengine: read status file %q: %w", s.StatusPath, err)
		}
		if !found {
			return def, nil, fmt.Errorf("shedengine: status file %q vanished mid-run; Shed refuses to create one", s.StatusPath)
		}
	}
}

// failEntry writes the status failed at row, with failErr's text and the history as it stands.
// It returns an error that wraps failErr.
// The row is left not entered, so a resume evaluates its gate again.
func (s *Shed) failEntry(row string, history []HistoryEntry, failErr error) error {
	if persistErr := s.persist(transition{producer: row, state: StateFailed, errorText: failErr.Error(), history: history}); persistErr != nil {
		return errors.Join(failErr, persistErr)
	}
	return failErr
}

// markEntered records row as the entered row of the status file, touching no other field.
func (s *Shed) markEntered(row string) error {
	return state.UpdateJSON(s.StatusPath, s.StatusLockPath, func(cur Status, found bool) (Status, error) {
		if !found {
			return Status{}, fmt.Errorf("shedengine: status file %q vanished mid-run; Shed refuses to create one", s.StatusPath)
		}
		cur.EnteredRow = row
		return cur, nil
	})
}
