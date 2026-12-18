// held.go holds the module's hold of a run whose halt only the operator settles.

package autonomyengine

import (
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

// operatorHoldWhy is the why of every hold the module places.
const operatorHoldWhy = "the halt is stamped settle: operator, so the run waits for the operator"

// ErrRunOwnedElsewhere marks a hold refused because another machine owns the run, which no retry on this machine passes.
var ErrRunOwnedElsewhere = errors.New("autonomyengine: another machine owns the run")

// haltStamp is what the module reads of a halt stamp.
type haltStamp struct {
	class, settle, halt string
}

// heldHalt is what the module keeps of one halt it holds a run for.
type heldHalt struct {
	// Slug is the run's slug, and Note the hold's reason.
	Slug string `json:"slug"`
	Note string `json:"note"`
	// Escalated marks an older build's hold over an escalated round, which this build never writes.
	Escalated bool `json:"escalated,omitempty"`
	// HoldOwed reports that the hold has not succeeded yet.
	HoldOwed bool `json:"hold_owed,omitempty"`
	// Refused reports a hold refused for good.
	Refused bool `json:"refused,omitempty"`
}

// stands reports whether the module's hold of the run succeeded.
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
// It reports whether the module's hold of the run for that halt succeeded.
// It acts on a run post, a question or a run notice, at every autonomy level.
// It posts nothing, since the dobby posts the halt's knock-off.
// A halt is taken up only once: a further notice of it holds nothing more.
// A hold that fails is left owed for a later tick.
func (m *Module) holdOperatorHalt(item Item) bool {
	if !slices.Contains([]Kind{KindRunPost, KindQuestion, KindRunNotice}, item.Kind) || item.Slug == "" || m.deps.Hold == nil {
		return false
	}
	stamp, stamped := readHaltStamp(item.Line)
	if !stamped || stamp.settle != string(stopclass.VerdictOperator) {
		return false
	}
	record, err := m.readRecord()
	if err != nil {
		logger.Warn("autonomyengine: the relay record does not read, so the run is not held", "slug", item.Slug, "error", err)
		return false
	}
	// A halt key names a row and a count, which two runs can share.
	key := item.Slug + " " + stamp.halt
	if halt, taken := record.Held[key]; taken {
		return halt.stands()
	}

	// The halt is recorded before the hold, so a crash between the two leaves the hold owed.
	halt := heldHalt{Slug: item.Slug, Note: m.operatorHoldNote(item.Slug, stamp), HoldOwed: true}
	if err := m.putHeld(key, halt); err != nil {
		logger.Warn("autonomyengine: the held halt was not recorded, so the run is not held", "slug", item.Slug, "error", err)
		return false
	}
	halt = m.payHold(key, halt)
	if err := m.putHeld(key, halt); err != nil {
		logger.Warn("autonomyengine: what the held halt still owes was not recorded", "slug", item.Slug, "error", err)
	}
	return halt.stands()
}

// operatorHoldNote returns the reason the hold of the run slug carries for the halt stamp names.
// A halt of class operator-step names the step the run's status still gives for that halt, then the resume.
// Any other halt, and one whose status does not read or names no step, names the halt alone.
func (m *Module) operatorHoldNote(slug string, stamp haltStamp) string {
	if stamp.class == string(stopclass.ClassOperatorStep) && m.deps.RunState != nil {
		status, found, err := m.deps.RunState(slug)
		if err != nil {
			logger.Warn("autonomyengine: the run's state does not read, so the hold note names the halt alone", "slug", slug, "error", err)
		}
		step, named := dobbyengine.OperatorStep(status.Error)
		if err == nil && found && named && (status.Halt == "" || status.Halt == stamp.halt) {
			return fmt.Sprintf("the halt %s waits for a step only the operator can take: %s; "+
				"then lift this hold with `lym tender resume %s` and resume the run with `lym loom resume` in its worktree", stamp.halt, step, slug)
		}
	}
	return fmt.Sprintf("the halt %s waits for the operator (settle: operator); "+
		"way forward: the operator settles the halt, then lifts the hold with `lym tender resume %s`", stamp.halt, slug)
}

// putHeld records halt under key.
func (m *Module) putHeld(key string, halt heldHalt) error {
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
func (m *Module) payHold(key string, halt heldHalt) heldHalt {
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

// retryHeld tries again every hold still owed.
// An owed hold over an escalated round is dropped untried, since the round may have moved on.
func (m *Module) retryHeld() error {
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
		switch {
		case !halt.HoldOwed:
		case halt.Escalated:
			failures = append(failures, m.updateRecord(func(record *relayRecord) { delete(record.Held, key) }))
		default:
			failures = append(failures, m.putHeld(key, m.payHold(key, halt)))
		}
	}
	return errors.Join(failures...)
}

// pruneHeld drops the held halts of runs no longer under this dobby, once the run listing is known.
func (m *Module) pruneHeld() error {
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
