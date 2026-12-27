// held.go holds the relay's hold of a run whose halt only the operator settles.

package relayengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// The halt stamp a hand-back's notice ends with: `; class: <class>; settle: <verdict>; halts_at_row: <n>; halt: <key>`.
const (
	haltStampOpening   = "; class: "
	haltStampSeparator = "; "
	haltStampKeyValue  = ": "
	haltStampClass     = "class"
	haltStampSettle    = "settle"
	haltStampHalt      = "halt"
)

// operatorHoldWhy is the why of every hold the relay places.
const operatorHoldWhy = "the halt is stamped settle: operator, so the run waits for the operator"

// ErrRunOwnedElsewhere marks a hold refused because another machine owns the run, which no retry on this machine passes.
var ErrRunOwnedElsewhere = errors.New("relayengine: another machine owns the run")

// haltStamp is what the relay reads of a halt stamp.
// said is the text ahead of the stamp.
type haltStamp struct {
	class, settle, halt, said string
}

// heldHalt is what the relay keeps of one halt it holds a run for.
type heldHalt struct {
	// Slug is the run's slug, and Note the hold's reason.
	Slug string `json:"slug"`
	Note string `json:"note"`
	// Halt is the halt's key, and Step the step only the operator can take, empty for a halt that names none.
	Halt string `json:"halt,omitempty"`
	Step string `json:"step,omitempty"`
	// Said is what the halt's hand-back said ahead of its stamp, which the user note of a halt that names no step gives.
	Said string `json:"said,omitempty"`
	// Error is the halt's error text, which that note gives for a halt taken up with no hand-back.
	Error string `json:"error,omitempty"`
	// HoldOwed reports that the hold has not succeeded yet.
	HoldOwed bool `json:"hold_owed,omitempty"`
	// NoteOwed reports that the user note of the step has not been filed yet.
	NoteOwed bool `json:"note_owed,omitempty"`
	// OnStep reports that the halt was taken up as an operator's step, which owes it a user note.
	OnStep bool `json:"on_step,omitempty"`
	// Refused reports a hold the relay never places: one refused for good, or one over an escalated round.
	Refused bool `json:"refused,omitempty"`
	// EscalationOwed reports that the orch has not been sent the line of an escalated round taken over.
	EscalationOwed bool `json:"escalation_owed,omitempty"`
}

// stands reports whether the relay's hold of the run succeeded.
func (h heldHalt) stands() bool {
	return !h.HoldOwed && !h.Refused
}

// takenAsStep reports whether the halt was taken up as an operator's step.
// A record that does not say reads as so when it names a step or still owes its note.
func (h heldHalt) takenAsStep() bool {
	return h.OnStep || h.Step != "" || h.NoteOwed
}

// readHaltStamp reads the halt stamp line ends with, and reports false for a line that carries none whole.
// A stamp carries a class, a settle verdict and a halt key;
// any later field, such as an autonomy stamp, is passed over.
func readHaltStamp(line string) (haltStamp, bool) {
	cut := strings.LastIndex(line, haltStampOpening)
	if cut < 0 {
		return haltStamp{}, false
	}
	fields := map[string]string{}
	for _, part := range strings.Split(line[cut+len(haltStampSeparator):], haltStampSeparator) {
		if key, value, found := strings.Cut(part, haltStampKeyValue); found {
			fields[key] = strings.TrimSpace(value)
		}
	}
	stamp := haltStamp{class: fields[haltStampClass], settle: fields[haltStampSettle], halt: fields[haltStampHalt], said: strings.TrimSpace(line[:cut])}
	return stamp, stamp.class != "" && stamp.settle != "" && stamp.halt != ""
}

// holdOperatorHalt holds the run of item when its line carries a halt stamped `settle: operator`.
// It reports whether the relay's hold of the run for that halt succeeded.
// It acts on a run post, a question or a run notice, at every autonomy level.
// It posts nothing to Slack.
// A halt of class operator-step also files one user note, unless the hold is refused.
// So does every such halt of a run under an approved goal.
// While the status does not yet read for that halt, the note waits for the next tick.
// A halt is held once.
// Its note is filed once, at the first notice that takes the halt up as an operator's step.
// A hold or a note that fails is left owed for a later tick.
func (m *Relay) holdOperatorHalt(ctx context.Context, item Item) bool {
	if !slices.Contains([]Kind{KindRunPost, KindQuestion, KindRunNotice}, item.Kind) || item.Slug == "" || m.deps.Hold == nil {
		return false
	}
	stamp, stamped := readHaltStamp(item.Line)
	if !stamped || stamp.settle != string(stopclass.VerdictOperator) {
		return false
	}
	project, err := m.goalProject(item.Slug)
	if err != nil {
		logger.Warn("relayengine: the halt was not taken up, so the run is not held", "slug", item.Slug, "error", err)
		return false
	}
	onOperatorStep := stamp.class == string(stopclass.ClassOperatorStep) || project != ""
	halt, err := m.takeUpHalt(ctx, heldHalt{Slug: item.Slug, Halt: stamp.halt, Said: stamp.said}, onOperatorStep, func() (string, bool) {
		return m.operatorStep(item.Slug, stamp.halt)
	})
	if err != nil {
		logger.Warn("relayengine: the halt was not taken up, so the run is not held", "slug", item.Slug, "error", err)
		return false
	}
	return halt.stands()
}

// HoldOperatorStep holds the run slug over its halt haltKey and files the halt's user note.
// The halt waits on a step only the operator can take, and errorText is its error text.
// A halt already taken up as an operator's step changes nothing.
// It returns an error when the halt could not be taken up.
func (m *Relay) HoldOperatorStep(ctx context.Context, slug, haltKey, errorText string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deps.Hold == nil {
		return nil
	}
	_, err := m.takeUpHalt(ctx, heldHalt{Slug: slug, Halt: haltKey, Error: errorText}, true, func() (string, bool) {
		step, _ := dobbyengine.OperatorStep(errorText)
		return step, true
	})
	return err
}

// takeUpHalt holds the run over halt, and files the halt's user note when onOperatorStep, once per halt.
// A halt first taken up as no operator's step gets its note once it is one.
// halt names the run's slug, the halt's key and what is known of its words.
// stepOf gives the step of an operator's step, with whether it read.
// It returns what the relay keeps of the halt,
// and an error when the relay record does not read or the halt could not be recorded.
func (m *Relay) takeUpHalt(ctx context.Context, halt heldHalt, onOperatorStep bool, stepOf func() (step string, read bool)) (heldHalt, error) {
	record, err := m.readRecord()
	if err != nil {
		return heldHalt{}, fmt.Errorf("read the relay record: %w", err)
	}
	// A halt key names a row and a count, which two runs can share.
	key := halt.Slug + " " + halt.Halt
	if kept, taken := record.Held[key]; taken {
		if !onOperatorStep || kept.takenAsStep() {
			return kept, nil
		}
		return m.takeUpAsStep(ctx, key, kept, stepOf)
	}

	// The halt is recorded before the hold, so a crash between the two leaves the hold owed.
	step, read := "", true
	if onOperatorStep {
		step, read = stepOf()
	}
	halt.Note, halt.Step, halt.HoldOwed = operatorHoldNote(halt.Slug, halt.Halt, step), step, true
	halt.NoteOwed = onOperatorStep && m.deps.Verb != nil
	halt.OnStep = halt.NoteOwed
	if err := m.putHeld(key, halt); err != nil {
		return heldHalt{}, fmt.Errorf("record the held halt: %w", err)
	}
	halt = m.payHold(key, halt)
	// The status may be written only after the notice, so a step not read yet is left to the next tick.
	if halt.NoteOwed && read && !halt.Refused {
		halt = m.payNote(ctx, key, halt)
	}
	if err := m.putHeld(key, halt); err != nil {
		logger.Warn("relayengine: what the held halt still owes was not recorded", "slug", halt.Slug, "error", err)
	}
	return halt, nil
}

// takeUpAsStep records the halt kept under key as an operator's step and files its user note.
// It returns what the relay keeps of the halt after that.
func (m *Relay) takeUpAsStep(ctx context.Context, key string, kept heldHalt, stepOf func() (step string, read bool)) (heldHalt, error) {
	if m.deps.Verb == nil {
		return kept, nil
	}
	step, read := stepOf()
	kept.Step, kept.NoteOwed, kept.OnStep = step, true, true
	if err := m.putHeld(key, kept); err != nil {
		return heldHalt{}, fmt.Errorf("record the held halt: %w", err)
	}
	if read && !kept.Refused {
		kept = m.payNote(ctx, key, kept)
		if err := m.putHeld(key, kept); err != nil {
			logger.Warn("relayengine: what the held halt still owes was not recorded", "slug", kept.Slug, "error", err)
		}
	}
	return kept, nil
}

// operatorStep returns the step only the operator can take that the run slug's status gives for the halt haltKey.
// The step is empty where the status names none.
// read is false where the status does not read, is not written or stands at another halt,
// so a later read may still give the step.
func (m *Relay) operatorStep(slug, haltKey string) (step string, read bool) {
	if m.deps.RunState == nil {
		return "", true
	}
	status, found, err := m.deps.RunState(slug)
	if m.noteStep("read the operator's step of "+slug, err) != nil || !found || (status.Halt != "" && status.Halt != haltKey) {
		return "", false
	}
	step, _ = dobbyengine.OperatorStep(status.Error)
	return step, true
}

// operatorHoldNote returns the reason the hold of the run slug carries for its halt haltKey.
// A halt waiting on the operator's step names that step, then the resume; any other names the halt alone.
func operatorHoldNote(slug, haltKey, step string) string {
	if step != "" {
		return fmt.Sprintf("the halt %s waits for a step only the operator can take: %s; "+
			"then lift this hold with `lym tender resume %s` and resume the run with `lym loom resume` in its worktree", haltKey, step, slug)
	}
	return fmt.Sprintf("the halt %s waits for the operator (settle: operator); "+
		"way forward: the operator settles the halt, then lifts the hold with `lym tender resume %s`", haltKey, slug)
}

// putHeld records halt under key.
func (m *Relay) putHeld(key string, halt heldHalt) error {
	return m.updateRecord(func(record *relayRecord) {
		if record.Held == nil {
			record.Held = map[string]heldHalt{}
		}
		record.Held[key] = halt
	})
}

// payHold tries the hold halt still owes, and returns halt with what stays owed.
// A hold that fails with ErrRunOwnedElsewhere is refused for good.
// A failure is logged and recorded once per episode.
func (m *Relay) payHold(key string, halt heldHalt) heldHalt {
	step := "hold " + key
	retried := m.failing[step]
	err := m.noteStep(step, m.deps.Hold(halt.Slug, halt.Note))
	if err == nil {
		halt.HoldOwed = false
		m.record(halt.Slug, fmt.Sprintf("held %s: %s", halt.Slug, halt.Note), operatorHoldWhy)
		return halt
	}
	if errors.Is(err, ErrRunOwnedElsewhere) {
		halt.HoldOwed, halt.Refused = false, true
		delete(m.failing, step)
	}
	if !retried {
		m.record(halt.Slug, fmt.Sprintf("did not hold %s: %v", halt.Slug, err), operatorHoldWhy)
	}
	return halt
}

// retryHeld tries again every hold and every user note still owed.
// A run whose hold was refused for good files no note.
func (m *Relay) retryHeld(ctx context.Context) error {
	if m.deps.Hold == nil {
		return nil
	}
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	var failures []error
	for _, key := range slices.Sorted(maps.Keys(record.Held)) {
		halt := record.Held[key]
		noteOwed := halt.NoteOwed && !halt.Refused && m.deps.Verb != nil
		if !halt.HoldOwed && !noteOwed {
			continue
		}
		if halt.HoldOwed {
			halt = m.payHold(key, halt)
		}
		if noteOwed && !halt.Refused {
			halt = m.payNote(ctx, key, halt)
		}
		failures = append(failures, m.putHeld(key, halt))
	}
	return errors.Join(failures...)
}

// pruneHeld drops the held halts of runs no longer under this dobby, once the run listing is known.
func (m *Relay) pruneHeld() error {
	if m.deps.Runs == nil {
		return nil
	}
	runs, known := m.deps.Runs()
	if !known {
		return nil
	}
	record, err := m.readRecord()
	if err != nil || len(record.Held) == 0 {
		return err
	}
	return m.updateRecord(func(record *relayRecord) {
		maps.DeleteFunc(record.Held, func(_ string, halt heldHalt) bool { return !slices.Contains(runs, halt.Slug) })
	})
}
