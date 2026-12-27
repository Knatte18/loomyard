// away.go holds the hub's away record: whether the operator is away from each orch, and since when.
// An orch with no value of its own follows the nearest orch above it that has one.

package slackengine

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// HookCommand is the command run at each prompt and turn end, given the engine's name as its argument.
// What it prints at a prompt is context for the session.
const HookCommand = "lym slack hook"

// awayTimeLayout is how a state line writes the time a state began.
const awayTimeLayout = "2006-01-02 15:04 -07:00"

// AwaySetting is one change to an orch's own value of whether the operator is away from it.
type AwaySetting string

const (
	// AwayOn makes the operator away from the orch, whatever is set above it.
	AwayOn AwaySetting = "on"
	// AwayOff makes the operator present at the orch, whatever is set above it.
	AwayOff AwaySetting = "off"
	// AwayInherit takes the orch's own value away, so it follows the orch above it.
	AwayInherit AwaySetting = "inherit"
	// AwayEnded makes the operator present at the orch until away is next set, at the orch or above it.
	// It changes nothing for an orch the operator is present at.
	AwayEnded AwaySetting = "ended"
	// AwayShown makes the operator away from the orch, and changes nothing for an orch they are away from already.
	AwayShown AwaySetting = "shown"
)

// AwaySettingOf returns the setting that gives an orch a value of its own, away or present.
func AwaySettingOf(away bool) AwaySetting {
	if away {
		return AwayOn
	}
	return AwayOff
}

// awayRecord is the away file's content, keyed by the orch's creel name.
type awayRecord struct {
	Orchs map[string]awayEntry `json:"orchs"`
}

// awayEntry is what the away file holds of one orch.
// With neither On nor Off set, the orch has no value of its own,
// and a non-zero Since then says that no away set above it by that time counts for it.
type awayEntry struct {
	On  bool `json:"on"`
	Off bool `json:"off,omitempty"`
	// Since is when the operator went away or came back, zero when neither has happened.
	Since time.Time `json:"since"`
	// SetAt is when the away was last set, a repeat included, zero in an entry of a build that did not record it.
	SetAt       time.Time `json:"set_at,omitzero"`
	Answered    int64     `json:"answered"`
	Undecided   string    `json:"undecided,omitempty"`
	UndecidedAt time.Time `json:"undecided_at,omitzero"`
}

// hasOwn reports whether the entry holds a value of the orch's own.
func (entry awayEntry) hasOwn() bool { return entry.On || entry.Off }

// lastSet returns when the entry's own value was last set.
func (entry awayEntry) lastSet() time.Time {
	if entry.SetAt.IsZero() {
		return entry.Since
	}
	return entry.SetAt
}

// with returns the entry after setting at now, where before is the state the orch had until then.
// It drops the undecided prompt, which newer evidence of where the operator is outranks.
func (entry awayEntry) with(setting AwaySetting, before Away, now time.Time) awayEntry {
	entry.Undecided, entry.UndecidedAt = "", time.Time{}
	since := before.Since
	switch setting {
	case AwayOn, AwayShown:
		if setting == AwayShown && before.On {
			return entry
		}
		if !before.On {
			since = now
		}
		entry.On, entry.Off, entry.Since, entry.SetAt = true, false, since, now
	case AwayOff:
		if before.On {
			since = now
		}
		entry.On, entry.Off, entry.Since, entry.SetAt = false, true, since, time.Time{}
	case AwayInherit:
		entry.On, entry.Off, entry.Since, entry.SetAt = false, false, time.Time{}, time.Time{}
	case AwayEnded:
		if before.On {
			entry.On, entry.Off, entry.Since, entry.SetAt = false, false, now, time.Time{}
		}
	}
	return entry
}

// Away is whether the operator is away from one orch.
// The zero value is an operator who is present and never was away.
type Away struct {
	On bool
	// Inherited reports that the orch has no value of its own and follows the orch above it.
	// It is false for an orch with none above it.
	Inherited bool
	// Since is when the operator went away or came back, zero when neither has happened.
	Since time.Time
	// Answered is the creel id of the operator's latest Slack message that a turn end has taken to answer.
	Answered int64
	// Undecided is the provider's id of a prompt that ends the away unless it came through remote control.
	// It is empty when no prompt waits for its origin.
	Undecided string
	// UndecidedAt is when the undecided prompt was remembered, zero while none waits.
	UndecidedAt time.Time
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

// AwayChange is an orch the operator went away from or came back to, with the state it then has.
type AwayChange struct {
	Orch string
	Away Away
}

// AwayChanges lists every orch that one setting changed, sorted by name.
type AwayChanges []AwayChange

// Hold reports whether orch is among the changed orchs.
func (changes AwayChanges) Hold(orch string) bool {
	return slices.ContainsFunc(changes, func(change AwayChange) bool { return change.Orch == orch })
}

// TellOthers mails each changed orch except orch its notice through post.
// It logs each orch it could not tell and returns their names.
// Nothing else tells an orch that the operator is back, since a turn names no present operator.
func (changes AwayChanges) TellOthers(orch string, post func(receiver, body string) error) (notTold []string) {
	for _, change := range changes {
		if change.Orch == orch {
			continue
		}
		if err := post(change.Orch, change.Away.Notice()); err != nil {
			logger.Warn("slackengine: an orch was not told that the operator's state changed above it", "orch", change.Orch, "error", err)
			notTold = append(notTold, change.Orch)
		}
	}
	return notTold
}

// AwayRecord is the hub's record of whether the operator is away from each orch.
// The zero value names no record.
type AwayRecord struct {
	// Path is the away file, and a missing file holds no value for any orch.
	Path string
	// Above maps the creel name of each orch that stands below another to the nearest one above it, with no loop.
	// A nil Above has no orch below another.
	Above func() (map[string]string, error)
}

// Read returns the operator's state for the orch with creel name orch.
func (r AwayRecord) Read(orch string) (Away, error) {
	record, err := readAwayRecord(r.Path)
	if err != nil || record.Orchs[orch].hasOwn() || isHubOrch(orch) {
		return record.resolve(orch, nil), err
	}
	above, err := r.above()
	return record.resolve(orch, above), err
}

// AwayOrchs returns the creel names of the hub's orchs the operator is away from, sorted.
func (r AwayRecord) AwayOrchs() ([]string, error) {
	away := []string{}
	record, err := readAwayRecord(r.Path)
	if err != nil {
		return nil, err
	}
	// With no value on, no orch is away, whatever stands above it.
	if !slices.ContainsFunc(slices.Collect(maps.Values(record.Orchs)), func(entry awayEntry) bool { return entry.On }) {
		return away, nil
	}
	above, err := r.above()
	if err != nil {
		return nil, err
	}
	for _, orch := range record.names(above) {
		if record.resolve(orch, above).On {
			away = append(away, orch)
		}
	}
	return away, nil
}

// Set applies setting to the orch with creel name orch, with now as its time.
// It returns the state orch then has, and every orch that went from away to present or back with it.
// A repeat keeps the time the state began.
// While which orch stands above which does not read, a setting that does not depend on it is still made:
// the orchs that follow orch are then not among the changed, and an orch with no value of its own is.
func (r AwayRecord) Set(orch string, setting AwaySetting, now time.Time) (Away, AwayChanges, error) {
	above, orderErr := r.above()
	if orderErr != nil {
		needed, err := r.needsOrder(orch, setting)
		if err != nil {
			return Away{}, nil, err
		}
		if needed {
			return Away{}, nil, orderErr
		}
		logger.Warn("slackengine: the orchs that follow this one are not told of its change", "orch", orch, "error", orderErr)
	}
	if _, below := above[orch]; setting == AwayInherit && !below {
		return Away{}, nil, fmt.Errorf("slack: no orch stands above %s, so it has no away to inherit; "+
			"way forward: set it with `lym slack away` or `lym slack back`, or for a beam fix the pair record the lym log names as unreadable", orch)
	}
	var stored Away
	var changes AwayChanges
	err := updateAwayRecord(r.Path, func(record *awayRecord) {
		before := awayRecord{Orchs: maps.Clone(record.Orchs)}
		record.Orchs[orch] = record.Orchs[orch].with(setting, before.resolve(orch, above), now)
		if setting == AwayShown {
			record.dropUndecidedBelow(orch, above)
		}
		stored = record.resolve(orch, above)
		for _, name := range record.names(above) {
			away := record.resolve(name, above)
			// With the order unread, what orch had by following is unknown.
			unknown := orderErr != nil && name == orch && !isHubOrch(orch) && !before.Orchs[orch].hasOwn()
			if unknown || away.On != before.resolve(name, above).On {
				changes = append(changes, AwayChange{Orch: name, Away: away})
			}
		}
	})
	if err != nil {
		return Away{}, nil, err
	}
	return stored, changes, nil
}

// MarkAnswered records id as the operator's latest Slack message to orch that a turn end has taken to answer.
func (r AwayRecord) MarkAnswered(orch string, id int64) error {
	return updateAwayRecord(r.Path, func(record *awayRecord) {
		entry := record.Orchs[orch]
		entry.Answered = id
		record.Orchs[orch] = entry
	})
}

// MarkUndecided records promptID as the prompt to orch whose origin decides whether the away ends.
// An empty promptID records that none does.
// now is when the prompt was remembered.
func (r AwayRecord) MarkUndecided(orch, promptID string, now time.Time) error {
	return updateAwayRecord(r.Path, func(record *awayRecord) {
		entry := record.Orchs[orch]
		entry.Undecided, entry.UndecidedAt = promptID, now
		if promptID == "" {
			entry.UndecidedAt = time.Time{}
		}
		record.Orchs[orch] = entry
	})
}

// needsOrder reports whether applying setting to orch depends on which orch stands above it.
func (r AwayRecord) needsOrder(orch string, setting AwaySetting) (bool, error) {
	switch {
	case setting == AwayInherit:
		return true, nil
	case setting != AwayEnded && setting != AwayShown, isHubOrch(orch):
		return false, nil
	}
	record, err := readAwayRecord(r.Path)
	return !record.Orchs[orch].hasOwn(), err
}

// isHubOrch reports whether orch is the creel name of a hub's own orch, which has none above it.
func isHubOrch(orch string) bool {
	slug, err := slugOf(orch)
	return err == nil && slug == ""
}

// Drop removes the orch's entry from the away file, so a later orch of the same name starts with no value of its own.
func (r AwayRecord) Drop(orch string) error {
	return updateAwayRecord(r.Path, func(record *awayRecord) { delete(record.Orchs, orch) })
}

// above returns the nearest orch above each orch that has one.
func (r AwayRecord) above() (map[string]string, error) {
	if r.Above == nil {
		return nil, nil
	}
	above, err := r.Above()
	if err != nil {
		return nil, fmt.Errorf("slack: read which orch stands above which: %w", err)
	}
	return above, nil
}

// names returns the orchs the record or above names, sorted.
func (record awayRecord) names(above map[string]string) []string {
	all := map[string]bool{}
	for orch := range record.Orchs {
		all[orch] = true
	}
	for orch := range above {
		all[orch] = true
	}
	return slices.Sorted(maps.Keys(all))
}

// dropUndecidedBelow drops the prompt that waits for its origin at each orch that follows orch.
func (record awayRecord) dropUndecidedBelow(orch string, above map[string]string) {
	for name, entry := range record.Orchs {
		if entry.hasOwn() || entry.Undecided == "" {
			continue
		}
		source, below := above[name]
		for below && source != orch && !record.Orchs[source].hasOwn() {
			source, below = above[source]
		}
		if below && source == orch {
			entry.Undecided, entry.UndecidedAt = "", time.Time{}
			record.Orchs[name] = entry
		}
	}
}

// resolve returns the state of orch, where above names the nearest orch above each orch that has one.
func (record awayRecord) resolve(orch string, above map[string]string) Away {
	own := record.Orchs[orch]
	away := Away{On: own.On, Since: own.Since, Answered: own.Answered, Undecided: own.Undecided, UndecidedAt: own.UndecidedAt}
	source, below := above[orch]
	if own.hasOwn() || !below {
		return away
	}
	away.Inherited = true
	for next, more := above[source]; more && !record.Orchs[source].hasOwn(); next, more = above[source] {
		source = next
	}
	followed := record.Orchs[source]
	if followed.On && !followed.lastSet().After(own.Since) {
		return away
	}
	away.On = followed.On
	switch {
	case followed.Since.After(own.Since):
		away.Since = followed.Since
	case followed.On:
		away.Since = followed.lastSet()
	}
	if away.UndecidedAt.Before(followed.lastSet()) {
		away.Undecided, away.UndecidedAt = "", time.Time{}
	}
	return away
}

// readAwayRecord returns the away file's content, empty for a missing file.
func readAwayRecord(path string) (awayRecord, error) {
	record, _, err := state.ReadJSON[awayRecord](path, recordLockPath(path))
	if err != nil {
		return awayRecord{}, fmt.Errorf("slack: read the away file %s: %w", path, err)
	}
	return record, nil
}

// updateAwayRecord applies mutate to the away file's content, safe for concurrent use.
// The map mutate gets is never nil.
func updateAwayRecord(path string, mutate func(*awayRecord)) error {
	err := state.UpdateJSON(path, recordLockPath(path), func(current awayRecord, _ bool) (awayRecord, error) {
		if current.Orchs == nil {
			current.Orchs = map[string]awayEntry{}
		}
		mutate(&current)
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("slack: write the away file %s: %w", path, err)
	}
	return nil
}
