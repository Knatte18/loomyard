// replayforeign.go replays a local commit's changes to the record of other hubs' entries onto origin's record.

package boardengine

import (
	"bytes"
	"encoding/json"
	"slices"
)

// parseForeignWaits decodes the top-level foreign_waits of a board.json read from a commit.
// An absent or empty file, or an absent key, yields none.
func parseForeignWaits(data []byte) (map[string]ForeignEntry, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var decoded struct {
		ForeignWaits map[string]ForeignEntry `json:"foreign_waits"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, err
	}
	return decoded.ForeignWaits, nil
}

// changeForeignWaits sets onto origin's record each fact the commit added or changed about another hub's entry.
// An entry that origin holds as done stays done, unless the commit itself reopened it.
// A fact the commit dropped is dropped from origin's record when no entry of origin waits on it.
func (r *replayRun) changeForeignWaits() {
	record := r.store.foreign.withUnread(nil)
	for ref, entry := range r.commitForeign {
		current, held := record.Entries[ref]
		before := r.parentForeign[ref]
		landed := current.State == ForeignDone && before.State != ForeignDone
		if entry == before || (held && (current == entry || landed)) {
			continue
		}
		record.Entries[ref] = entry
		r.applied = true
	}
	waited := ForeignRefs(r.store.tasks)
	for ref := range r.parentForeign {
		_, kept := r.commitForeign[ref]
		_, held := record.Entries[ref]
		if kept || !held || slices.Contains(waited, ref) {
			continue
		}
		delete(record.Entries, ref)
		r.applied = true
	}
	r.store.foreign = record
}
