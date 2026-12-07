// held.go holds the module's hold of a run the settlement table holds at its level:
// a review round no accept or continue passes, and a halt the table leaves to the operator.

package autonomyengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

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

// heldRoundWhy is the why of every hold the module places.
const heldRoundWhy = "the held-round-hold row gives lym the hold of a run the settlement table holds at its level"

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
	// Escalated reports a hold that rests on the escalated round, which is read again before the hold is retried.
	Escalated bool `json:"escalated,omitempty"`
	// HoldOwed reports that the hold has not succeeded yet, and LineOwed that the held line has not reached Slack.
	HoldOwed bool `json:"hold_owed,omitempty"`
	LineOwed bool `json:"line_owed,omitempty"`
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

// holdHeldRound holds the run of item where the held-round-hold row gives lym the hold at the run's level.
// It reports whether the module's hold of the run for the item's halt succeeded.
// It acts on a run post, a question or a run notice whose line carries a halt stamp.
// A halt stamped `settle: operator` is held, and nothing more is posted, since lym already posted its knock-off.
// A review or budget escalation that HeldRound reads as held is held.
// One `[operator] held <slug>:` line then goes to Slack.
// A halt is taken up only once: a further notice of it holds and posts nothing.
// A hold or held line that fails is left owed for a later tick.
func (m *Module) holdHeldRound(ctx context.Context, item Item) bool {
	if !slices.Contains([]Kind{KindRunPost, KindQuestion, KindRunNotice}, item.Kind) || item.Slug == "" || m.deps.Hold == nil {
		return false
	}
	stamp, stamped := readHaltStamp(item.Line)
	if !stamped || !m.holdsAt(item.Slug) {
		return false
	}
	record, err := m.readRecord()
	if err != nil {
		logger.Warn("autonomyengine: the relay record does not read, so no held round is judged", "slug", item.Slug, "error", err)
		return false
	}
	// A halt key names a row and a count, which two runs can share.
	key := item.Slug + " " + stamp.halt
	if halt, taken := record.Held[key]; taken {
		return halt.stands()
	}

	halt := heldHalt{Slug: item.Slug, HoldOwed: true}
	switch {
	case stamp.settle == string(stopclass.VerdictOperator):
		halt.Note = fmt.Sprintf("the halt %s waits for the operator (settle: operator); "+
			"way forward: the operator settles the halt, then lifts the hold with `lym tender resume %s`", stamp.halt, item.Slug)
		if m.deps.HeldRound != nil {
			reading, held, err := m.deps.HeldRound(item.Slug)
			switch {
			case err != nil:
				logger.Warn("autonomyengine: the halted round does not read, so the hold note names the halt alone", "slug", item.Slug, "error", err)
			case held:
				halt.Note = reading
			}
		}
	case (stamp.class == string(stopclass.ClassReviewEscalation) || stamp.class == string(stopclass.ClassBudgetEscalation)) && m.deps.HeldRound != nil:
		reading, held, err := m.deps.HeldRound(item.Slug)
		if err != nil {
			logger.Warn("autonomyengine: the escalated round does not read, so it is not held", "slug", item.Slug, "error", err)
			return false
		}
		if !held {
			return false
		}
		halt.Note, halt.Escalated, halt.LineOwed = reading, true, m.deps.Slack != nil
	default:
		return false
	}

	// The halt is recorded before the hold, so a crash between the two leaves the hold owed.
	if err := m.putHeld(key, halt); err != nil {
		logger.Warn("autonomyengine: the held halt was not recorded, so the run is not held", "slug", item.Slug, "error", err)
		return false
	}
	halt = m.payHeld(ctx, key, halt)
	if err := m.putHeld(key, halt); err != nil {
		logger.Warn("autonomyengine: what the held halt still owes was not recorded", "slug", item.Slug, "error", err)
	}
	return halt.stands()
}

// holdsAt reports whether the held-round-hold row gives lym the hold at the level of the run slug.
func (m *Module) holdsAt(slug string) bool {
	level, read := m.deps.Level(slug)
	return stopclass.Decide(stopclass.ActionHeldRoundHold, level, read) == stopclass.VerdictLym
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

// payHeld tries the hold and the held line halt still owes, and returns halt with what stays owed.
// A hold that fails with ErrRunOwnedElsewhere is refused for good.
// Each failure is logged, and a failing hold recorded, once per episode.
func (m *Module) payHeld(ctx context.Context, key string, halt heldHalt) heldHalt {
	if halt.HoldOwed {
		step := "hold " + key
		retried := m.failing[step]
		err := m.noteStep(step, m.deps.Hold(halt.Slug, halt.Note))
		if err == nil {
			halt.HoldOwed = false
			m.record(halt.Slug, fmt.Sprintf("held %s: %s", halt.Slug, halt.Note), heldRoundWhy)
		} else {
			if errors.Is(err, ErrRunOwnedElsewhere) {
				halt.HoldOwed, halt.Refused = false, true
				delete(m.failing, step)
			}
			if !retried {
				m.record(halt.Slug, fmt.Sprintf("did not hold %s: %v", halt.Slug, err), heldRoundWhy)
			}
		}
	}
	if halt.LineOwed && m.deps.Slack != nil {
		line := fmt.Sprintf("[operator] held %s: %s", halt.Slug, halt.Note)
		if m.noteStep("post the held line of "+key, m.deps.Slack(ctx, line)) == nil {
			halt.LineOwed = false
		}
	}
	return halt
}

// retryHeld tries again every hold and held line still owed.
// An escalated round that no longer reads as held drops its halt, since the run moved on.
// A round that does not read, or a level that no longer gives lym the hold, leaves its halt owed.
func (m *Module) retryHeld(ctx context.Context) error {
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
		if !(halt.HoldOwed || halt.LineOwed) || !m.holdsAt(halt.Slug) {
			continue
		}
		if halt.HoldOwed && halt.Escalated {
			if m.deps.HeldRound == nil {
				continue
			}
			_, held, err := m.deps.HeldRound(halt.Slug)
			if err != nil {
				failures = append(failures, fmt.Errorf("read the escalated round of %s: %w", halt.Slug, err))
				continue
			}
			if !held {
				failures = append(failures, m.updateRecord(func(record *relayRecord) { delete(record.Held, key) }))
				continue
			}
		}
		failures = append(failures, m.putHeld(key, m.payHeld(ctx, key, halt)))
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
