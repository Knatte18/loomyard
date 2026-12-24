// away.go holds the hub's away record: whether the operator is away from each orch, and since when.

package slackengine

import (
	"fmt"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// HookCommand is the command run at each prompt and turn end, given the engine's name as its argument.
// What it prints at a prompt is context for the session.
const HookCommand = "lym slack hook"

// awayTimeLayout is how a state line writes the time a state began.
const awayTimeLayout = "2006-01-02 15:04 -07:00"

// awayRecord is the away file's content, keyed by the orch's creel name.
type awayRecord struct {
	Orchs map[string]Away `json:"orchs"`
}

// Away is whether the operator is away from one orch.
// The zero value is an operator who is present and never was away.
type Away struct {
	On bool `json:"on"`
	// Since is when the operator went away or came back, zero when neither has happened.
	Since time.Time `json:"since"`
	// Answered is the creel id of the operator's latest Slack message that a turn end has taken to answer.
	Answered int64 `json:"answered"`
	// Undecided is the provider's id of a prompt that ends the away unless it came through remote control.
	// It is empty when no prompt waits for its origin.
	Undecided string `json:"undecided,omitempty"`
	// UndecidedAt is when the undecided prompt was remembered, zero while none waits.
	UndecidedAt time.Time `json:"undecided_at,omitzero"`
}

// Line returns the one line that tells an orch the state.
func (away Away) Line() string {
	switch {
	case away.On:
		return "operator is away since " + away.Since.Format(awayTimeLayout) + ": ask nothing you may settle yourself"
	case away.Since.IsZero():
		return "operator is present"
	}
	return "operator is present since " + away.Since.Format(awayTimeLayout)
}

// Notice returns the body of the mail that tells an orch of a change to the state.
func (away Away) Notice() string {
	return RelayNoticePrefix + " " + away.Line()
}

// ReadAway returns the operator's state for the orch with creel name orch.
// An orch the file does not hold, or a missing file, reads as present.
func ReadAway(path, orch string) (Away, error) {
	record, err := readAwayRecord(path)
	return record.Orchs[orch], err
}

// AwayOrchs returns the creel names of the hub's orchs the operator is away from, sorted.
// A missing file holds none.
func AwayOrchs(path string) ([]string, error) {
	record, err := readAwayRecord(path)
	if err != nil {
		return nil, err
	}
	orchs := make([]string, 0, len(record.Orchs))
	for orch, away := range record.Orchs {
		if away.On {
			orchs = append(orchs, orch)
		}
	}
	sort.Strings(orchs)
	return orchs, nil
}

// readAwayRecord returns the away file's content, empty for a missing file.
func readAwayRecord(path string) (awayRecord, error) {
	record, _, err := state.ReadJSON[awayRecord](path, recordLockPath(path))
	if err != nil {
		return awayRecord{}, fmt.Errorf("slack: read the away file %s: %w", path, err)
	}
	return record, nil
}

// WriteAway records whether the operator is away from the orch with creel name orch, with now as the time of the change.
// It returns the stored state and reports whether it changed.
// A repeat keeps the time of the earlier change.
// A change drops the undecided prompt, and so does a repeat of the operator being away.
// Every other orch's state stays as it is.
func WriteAway(path, orch string, on bool, now time.Time) (Away, bool, error) {
	var stored Away
	changed := false
	err := updateAwayRecord(path, func(record *awayRecord) {
		stored = record.Orchs[orch]
		if stored.On == on {
			// Newer evidence that the operator is away outranks the older prompt.
			if on && stored.Undecided != "" {
				stored.Undecided, stored.UndecidedAt = "", time.Time{}
				record.Orchs[orch] = stored
			}
			return
		}
		stored.On, stored.Since, stored.Undecided, stored.UndecidedAt = on, now, "", time.Time{}
		record.Orchs[orch] = stored
		changed = true
	})
	return stored, changed, err
}

// MarkAnswered records id as the operator's latest Slack message to orch that a turn end has taken to answer.
func MarkAnswered(path, orch string, id int64) error {
	return updateAwayRecord(path, func(record *awayRecord) {
		stored := record.Orchs[orch]
		stored.Answered = id
		record.Orchs[orch] = stored
	})
}

// MarkUndecided records promptID as the prompt to orch whose origin decides whether the away ends.
// An empty promptID records that none does.
// now is when the prompt was remembered.
func MarkUndecided(path, orch, promptID string, now time.Time) error {
	return updateAwayRecord(path, func(record *awayRecord) {
		stored := record.Orchs[orch]
		stored.Undecided, stored.UndecidedAt = promptID, now
		if promptID == "" {
			stored.UndecidedAt = time.Time{}
		}
		record.Orchs[orch] = stored
	})
}

// dropAway removes the orch's entry from the away file, so a later orch of the same name reads as present.
func dropAway(path, orch string) error {
	return updateAwayRecord(path, func(record *awayRecord) { delete(record.Orchs, orch) })
}

// updateAwayRecord applies mutate to the away file's content, safe for concurrent use.
// The map mutate gets is never nil.
func updateAwayRecord(path string, mutate func(*awayRecord)) error {
	err := state.UpdateJSON(path, recordLockPath(path), func(current awayRecord, _ bool) (awayRecord, error) {
		if current.Orchs == nil {
			current.Orchs = map[string]Away{}
		}
		mutate(&current)
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("slack: write the away file %s: %w", path, err)
	}
	return nil
}
