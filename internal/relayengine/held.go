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
type haltStamp struct {
	class, settle, halt string
}

// heldHalt is what the relay keeps of one halt it holds a run for.
type heldHalt struct {
	// Slug is the run's slug, and Note the hold's reason.
	Slug string `json:"slug"`
	Note string `json:"note"`
	// Halt is the halt's key, and Step the step only the operator can take, empty for a halt that names none.
	Halt string `json:"halt,omitempty"`
	Step string `json:"step,omitempty"`
	// HoldOwed reports that the hold has not succeeded yet.
	HoldOwed bool `json:"hold_owed,omitempty"`
	// NoteOwed reports that the user note of the step has not been filed yet.
	NoteOwed bool `json:"note_owed,omitempty"`
	// Refused reports a hold the relay never places: one refused for good, or one over an escalated round.
	Refused bool `json:"refused,omitempty"`
	// EscalationOwed reports that the orch has not been sent the line of an escalated round taken over.
	EscalationOwed bool `json:"escalation_owed,omitempty"`
}

// stands reports whether the relay's hold of the run succeeded.
func (h heldHalt) stands() bool {
	return !h.HoldOwed && !h.Refused
}

// readHaltStamp reads the halt stamp line ends with, and reports false for a line that carries none whole.
// A stamp carries a class, a settle verdict and a halt key; any later field, such as an autonomy stamp, is passed over.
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
	stamp := haltStamp{class: fields[haltStampClass], settle: fields[haltStampSettle], halt: fields[haltStampHalt]}
	return stamp, stamp.class != "" && stamp.settle != "" && stamp.halt != ""
}

// holdOperatorHalt holds the run of item when its line carries a halt stamped `settle: operator`.
// It reports whether the relay's hold of the run for that halt succeeded.
// It acts on a run post, a question or a run notice, at every autonomy level.
// It posts nothing, since the dobby posts the halt's knock-off.
// A halt of class operator-step whose step the run's status names also files one user note, unless the hold is refused.
// While the status does not yet read for that halt, the note stays owed.
// A halt is taken up only once: a further notice of it holds nothing more and files no second note.
// A hold or a note that fails is left owed for a later tick.
func (m *Relay) holdOperatorHalt(ctx context.Context, item Item) bool {
	if !slices.Contains([]Kind{KindRunPost, KindQuestion, KindRunNotice}, item.Kind) || item.Slug == "" || m.deps.Hold == nil {
		return false
	}
	stamp, stamped := readHaltStamp(item.Line)
	if !stamped || stamp.settle != string(stopclass.VerdictOperator) {
		return false
	}
	record, err := m.readRecord()
	if err != nil {
		logger.Warn("relayengine: the relay record does not read, so the run is not held", "slug", item.Slug, "error", err)
		return false
	}
	// A halt key names a row and a count, which two runs can share.
	key := item.Slug + " " + stamp.halt
	if halt, taken := record.Held[key]; taken {
		return halt.stands()
	}

	// The halt is recorded before the hold, so a crash between the two leaves the hold owed.
	step, read := "", true
	onOperatorStep := stamp.class == string(stopclass.ClassOperatorStep)
	if onOperatorStep {
		step, read = m.operatorStep(item.Slug, stamp.halt)
	}
	halt := heldHalt{Slug: item.Slug, Note: operatorHoldNote(item.Slug, stamp.halt, step), Halt: stamp.halt, Step: step, HoldOwed: true}
	halt.NoteOwed = onOperatorStep && m.deps.Verb != nil && (step != "" || !read)
	if err := m.putHeld(key, halt); err != nil {
		logger.Warn("relayengine: the held halt was not recorded, so the run is not held", "slug", item.Slug, "error", err)
		return false
	}
	halt = m.payHold(key, halt)
	// A step not read yet is left to a later tick.
	if halt.NoteOwed && halt.Step != "" && !halt.Refused {
		halt = m.payNote(ctx, key, halt)
	}
	if err := m.putHeld(key, halt); err != nil {
		logger.Warn("relayengine: what the held halt still owes was not recorded", "slug", item.Slug, "error", err)
	}
	return halt.stands()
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
