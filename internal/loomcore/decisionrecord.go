// decisionrecord.go decides a decision call's refusals over the record a record row wrote and over the call's entries.
// Each refusal names its way forward by the row the run stands at.

package loomcore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
)

const (
	decisionWayUncommitted  = `way forward: run "lym loom resume", which commits the record and support log, then re-run the verb`
	decisionWayEntryMissing = `way forward: restore the entry and commit the record under _lym, then re-run the verb`

	decisionWayPattern   = `way forward: pass --pattern-entry and --pattern-action together, --pattern-text only for adds or changes, and both --pattern-old and --pattern-new for background alone`
	decisionWayFromAlone = `way forward: put every entry's fields in the --from file and drop --title, --decision, --rationale and the --pattern-* flags`
	decisionWayFromFile  = `way forward: write the --from file as a non-empty JSON array of objects with the keys title, decision, rationale and, for a PATTERN change, pattern_entry, pattern_action and pattern_text, or pattern_old and pattern_new, then re-run the verb`
	decisionWayFromKeys  = `way forward: set pattern_entry and pattern_action together, pattern_text only for adds or changes, and both pattern_old and pattern_new for background alone, then re-run the verb`
	decisionWayFromTwice = `way forward: give each entry of the --from file its own title and its own PATTERN entry, or record the second in a later call`

	decisionWayDropsCreateAlone = `way forward: record the dropping decision as its own call`
)

// DecisionWayDropsCreateShape is the way forward of a --drops-create target its plan card does not spell.
const DecisionWayDropsCreateShape = `way forward: pass --drops-create with the Create target as the plan card spells it, without backticks or line breaks`

// DecisionWayDiffers returns the way forward for a record whose working copy differs from its committed copy.
// underLym is the record's path inside _lym.
func DecisionWayDiffers(underLym string) string {
	return fmt.Sprintf(`way forward: when the working record differs from the committed one only by the entries or PATTERN bullets a failed call's commit-failed refusal reported, run "lym fabric commit" under _lym, which records that call's entries, then re-run the refused call alone, never the failed one; otherwise restore the record to its committed copy with "git -C _lym checkout HEAD -- %s", then re-run the verb`, underLym)
}

// DarnRecordFacts is what a decision call read of the record its run's record row writes.
// CommittedFound and MatchesCommitted come from HEAD's copy and need setting only when ReadsCommitted,
// and LostEntries comes from the history and needs setting only when ReadsHistory.
type DarnRecordFacts struct {
	// RecordPath is the record's path, which the refusal of an absent record names.
	RecordPath string
	// UnderLym is the record's path inside the _lym directory, which a restore way forward names.
	UnderLym string
	// RecordRow is the row that writes the record.
	RecordRow string
	// CurrentRow is the row the run stands at, empty for a run with no status file.
	CurrentRow string
	// PreflightRow is the recipe's first row, which stands before RecordRow.
	PreflightRow string
	// WorkingFound reports whether the record's working copy is on disk.
	WorkingFound bool
	// CommittedFound reports whether HEAD holds the record.
	CommittedFound bool
	// MatchesCommitted reports whether the working copy equals HEAD's copy.
	MatchesCommitted bool
	// LostEntries are the findings for the added entries the record's history held and the working copy lacks.
	LostEntries []string
}

// writePending reports whether RecordRow has yet to finish: the run stands at it or before it, or has no status file.
func (f DarnRecordFacts) writePending() bool {
	return f.CurrentRow == "" || f.CurrentRow == f.PreflightRow || f.CurrentRow == f.RecordRow
}

// ReadsCommitted reports whether the refusal turns on HEAD's copy of the record.
// It does for a working copy on disk, and for an absent one of a run past RecordRow.
func (f DarnRecordFacts) ReadsCommitted() bool {
	return f.WorkingFound || !f.writePending()
}

// ReadsHistory reports whether the refusal turns on the record's committed history:
// the working copy equals HEAD's, so only a lost entry can still refuse the call.
func (f DarnRecordFacts) ReadsHistory() bool {
	return f.WorkingFound && f.CommittedFound && f.MatchesCommitted
}

// DarnRecordRefusal returns why a decision call may not append to the record RecordRow wrote, empty when it may.
// The record is safe once RecordRow committed it and nothing touched it since:
// it exists, is committed, equals its committed copy and holds every added entry its history held.
// An absent record of a run past RecordRow is restored from HEAD when HEAD holds one, else RecordRow runs again.
func DarnRecordRefusal(f DarnRecordFacts) string {
	if !f.WorkingFound {
		prefix := fmt.Sprintf("the run has no decision record at %s; ", f.RecordPath)
		switch {
		case f.CurrentRow == "":
			return prefix + fmt.Sprintf(`the record exists once %s has run; way forward: run "lym loom start", then re-run the verb once the run passed %s`, f.RecordRow, f.RecordRow)
		case f.writePending():
			return prefix + fmt.Sprintf(`the record exists once %s has run; way forward: run "lym loom resume", then re-run the verb`, f.RecordRow)
		case f.CommittedFound:
			return prefix + fmt.Sprintf(`way forward: restore the record from HEAD with "git -C _lym checkout HEAD -- %s", then re-run the verb`, f.UnderLym)
		}
		return prefix + fmt.Sprintf(`way forward: run "lym loom goto --to %s", then "lym loom resume", then re-run the verb`, f.RecordRow)
	}
	if !f.CommittedFound {
		if f.writePending() {
			return "the decision record is not committed at HEAD; " + decisionWayUncommitted
		}
		return "the decision record is not committed at HEAD; " + fmt.Sprintf(`way forward: run "lym loom goto --to %s", then "lym loom resume", which commits the existing record and support log without overwriting them, then re-run the verb`, f.RecordRow)
	}
	if !f.MatchesCommitted {
		return "the decision record differs from its committed copy; " + DecisionWayDiffers(f.UnderLym)
	}
	if len(f.LostEntries) > 0 {
		return "the decision record is missing an entry its history held: " + strings.Join(f.LostEntries, "; ") + "; " + decisionWayEntryMissing
	}
	return ""
}

// BackgroundTextEdit is one edit of a PATTERN background: Old is the text it replaces and New the text it puts there.
type BackgroundTextEdit struct{ Old, New string }

// BackgroundEditFacts is what a decision call read of one edit of a PATTERN entry's background.
type BackgroundEditFacts struct {
	// ID is the entry ID the edit names.
	ID string
	// Committed reports whether the committed PATTERN overview holds the entry.
	Committed bool
	// Held reports whether the hub's store holds the entry as a PATTERN entry.
	// Background is the one it holds, and needs setting only when Held.
	Held       bool
	Background string
	// Declared holds the edits of this entry that the record declares, in record order.
	Declared []BackgroundTextEdit
	// Edit is the edit the call declares. It takes the place of a declared edit of the same old text.
	Edit BackgroundTextEdit
}

// BackgroundEditRefusal returns why the edit of f may not be declared, empty when it may.
// The entry must be held and not committed, and the old text must stand exactly once in its background.
// A new text that keeps the old one must not already read as made there.
// Made in order with the declared edits, the edit must read as made at the end.
// So must every declared edit that reads as made without it.
func BackgroundEditRefusal(f BackgroundEditFacts) string {
	const (
		wayCopy  = "way forward: copy the place word for word from the background that `lym heddle get %s` prints"
		wayApart = "way forward: strike the entry's declared changes with --pattern-action withdraws, then declare them again, with changes that meet in one place as one edit"
	)
	slug := strings.ToLower(f.ID)
	if f.Committed {
		return fmt.Sprintf("the background of %s is a committed file, which the task's own commits change; way forward: record the decision without the --pattern-* flags and name the edit in its text", f.ID)
	}
	if !f.Held {
		return fmt.Sprintf("heddle holds no PATTERN entry %s; way forward: name an entry PATTERN.local.md holds", f.ID)
	}
	switch strings.Count(f.Background, f.Edit.Old) {
	case 0:
		for _, declared := range f.Declared {
			if declared.Old != f.Edit.Old && strings.Contains(declared.New, f.Edit.Old) {
				return fmt.Sprintf("the old text %q of %s stands only in what the declared edit of %q writes; way forward: declare that edit again, with its old text %q and the final new text", f.Edit.Old, f.ID, declared.Old, declared.Old)
			}
		}
		return fmt.Sprintf("the background of %s does not hold the old text %q; "+wayCopy, f.ID, f.Edit.Old, slug)
	case 1:
	default:
		return fmt.Sprintf("the background of %s holds the old text %q more than once; "+wayCopy+", with enough of the text around it to name one place", f.ID, f.Edit.Old, slug)
	}
	if keepsOldAndReadsAsMade(f.Background, f.Edit) {
		return fmt.Sprintf("the background of %s already holds the new text of the edit of %q, so the landing would count the edit as made and change nothing; way forward: take more of the text around the place into both the old and the new text, or leave the edit out when the background already reads as you want", f.ID, f.Edit.Old)
	}

	edits := slices.Clone(f.Declared)
	if at := slices.IndexFunc(edits, func(e BackgroundTextEdit) bool { return e.Old == f.Edit.Old }); at >= 0 {
		edits[at] = f.Edit
	} else {
		edits = append(edits, f.Edit)
	}
	if unmadeBackgroundEdits(f.Background, []BackgroundTextEdit{f.Edit})[f.Edit.Old] {
		return fmt.Sprintf("the edit of %q brings that old text of %s back, so a repeated landing would make it again; way forward: take more of the text around it into both the old and the new text", f.Edit.Old, f.ID)
	}
	unmade, unmadeWithout := unmadeBackgroundEdits(f.Background, edits), unmadeBackgroundEdits(f.Background, f.Declared)
	if unmade[f.Edit.Old] {
		return fmt.Sprintf("beside the declared edits of %s, the edit of %q is not left made once, so the landing would go wrong; "+wayApart, f.ID, f.Edit.Old)
	}
	for _, e := range edits {
		if unmade[e.Old] && !unmadeWithout[e.Old] {
			return fmt.Sprintf("with this edit of %s, the declared edit of %q is not left made once, so the landing would go wrong; "+wayApart, f.ID, e.Old)
		}
	}
	return ""
}

// unmadeBackgroundEdits makes edits in order on background and returns the old texts of those not left made once.
// Such an edit did not find its old text exactly once, kept its old text and already read as made at its turn,
// or the background does not read as holding it at the end.
func unmadeBackgroundEdits(background string, edits []BackgroundTextEdit) map[string]bool {
	unmade := map[string]bool{}
	for _, e := range edits {
		if strings.Count(background, e.Old) != 1 || keepsOldAndReadsAsMade(background, e) {
			unmade[e.Old] = true
			continue
		}
		background = strings.TrimSpace(strings.Replace(background, e.Old, e.New, 1))
	}
	for _, e := range edits {
		// An old text that stands again, outside an edit that keeps it, would be replaced a second time.
		if !backgroundReadsAs(background, e) || (!strings.Contains(e.New, e.Old) && strings.Contains(background, e.Old)) {
			unmade[e.Old] = true
		}
	}
	return unmade
}

// keepsOldAndReadsAsMade reports whether the new text of e holds its old text,
// and the trimmed background already holds that new text.
func keepsOldAndReadsAsMade(background string, e BackgroundTextEdit) bool {
	return strings.Contains(e.New, e.Old) && backgroundReadsAs(background, e)
}

// backgroundReadsAs reports whether the trimmed background holds the new text of e.
// The blanks at an end of that text may be gone where the trim of the background cut them.
// Such a cut form counts only where the old text stands nowhere outside it.
func backgroundReadsAs(background string, e BackgroundTextEdit) bool {
	cutStart, cutEnd := strings.TrimLeftFunc(e.New, unicode.IsSpace), strings.TrimRightFunc(e.New, unicode.IsSpace)
	first, last := strings.Index(background, e.Old), strings.LastIndex(background, e.Old)
	return strings.Contains(background, e.New) ||
		strings.HasPrefix(background, cutStart) && first < len(cutStart) ||
		strings.HasSuffix(background, cutEnd) && (last < 0 || last >= len(background)-len(cutEnd)) ||
		background == strings.TrimSpace(e.New)
}

// DecisionEntry is one decision of a call: the per-entry flags of a one-entry call, or one object of the --from file.
type DecisionEntry struct {
	Title         string `json:"title"`
	Decision      string `json:"decision"`
	Rationale     string `json:"rationale"`
	PatternEntry  string `json:"pattern_entry"`
	PatternAction string `json:"pattern_action"`
	PatternText   string `json:"pattern_text"`
	// PatternOld and PatternNew are the text a background edit replaces and the text it puts there.
	PatternOld string `json:"pattern_old"`
	PatternNew string `json:"pattern_new"`
}

// DecisionEntryFacts is what a decision call was told of its entries.
// Data and ReadErr come from the --from file and need setting only when ReadsFrom.
type DecisionEntryFacts struct {
	// Flags holds the per-entry flags; every field is empty when none was passed.
	Flags DecisionEntry
	// From names the --from file, empty for a one-entry call.
	From string
	// Data is the --from file's bytes, and ReadErr the failure of reading it.
	Data    []byte
	ReadErr error
	// WithdrawsAction is the PATTERN-change action that strikes a bullet, which takes no text.
	WithdrawsAction string
	// BackgroundAction is the PATTERN-change action that takes an old and a new text in place of the entry's text.
	BackgroundAction string
}

// ReadsFrom reports whether the entries come from the --from file, with no per-entry flag passed beside it.
func (f DecisionEntryFacts) ReadsFrom() bool {
	return f.From != "" && f.Flags == DecisionEntry{}
}

// DecisionEntries returns the entries a call carries, or the refusal text when they are not a well-formed set.
// Every call refuses an entry with an empty title, decision or rationale, or a partial PATTERN-change form.
// A --from call also refuses any per-entry flag beside the file,
// a file that is unreadable, is not one JSON array of entries with nothing after it, or holds no entry,
// an unknown key, and two entries that share a title or a PATTERN entry ID.
func DecisionEntries(f DecisionEntryFacts) ([]DecisionEntry, string) {
	if f.From == "" {
		for _, flag := range []struct{ name, value string }{{"title", f.Flags.Title}, {"decision", f.Flags.Decision}, {"rationale", f.Flags.Rationale}} {
			if strings.TrimSpace(flag.value) == "" {
				return nil, fmt.Sprintf("--%s is empty; way forward: pass --%s with the text to record", flag.name, flag.name)
			}
		}
		if f.patternFormBroken(f.Flags) {
			return nil, "the --pattern-* flags are one form; " + decisionWayPattern
		}
		return []DecisionEntry{f.Flags}, ""
	}
	if !f.ReadsFrom() {
		return nil, "--from carries every entry, and a per-entry flag was passed beside it; " + decisionWayFromAlone
	}
	if f.ReadErr != nil {
		return nil, fmt.Sprintf("read the --from file: %s; %s", f.ReadErr, decisionWayFromFile)
	}
	decoder := json.NewDecoder(bytes.NewReader(f.Data))
	var entries []DecisionEntry
	err := decoder.Decode(&entries)
	if err == nil {
		// Anything after the array, a stray closing bracket included, must be the end of the file.
		if err = decoder.Decode(&json.RawMessage{}); err == io.EOF {
			err = nil
		} else {
			err = errors.New("data follows the array")
		}
	}
	if err != nil {
		return nil, fmt.Sprintf("the --from file %s is not one JSON array of entries: %s; %s", f.From, err, decisionWayFromFile)
	}
	if len(entries) == 0 {
		return nil, fmt.Sprintf("the --from file %s holds no entry; %s", f.From, decisionWayFromFile)
	}
	if n, key := unknownEntryKey(f.Data); key != "" {
		return nil, fmt.Sprintf("entry %d of the --from file has an unknown field %q; %s", n, key, decisionWayFromFile)
	}
	titles := map[string]int{}
	patternIDs := map[string]int{}
	for i, entry := range entries {
		n := i + 1
		for _, field := range []struct{ name, value string }{{"title", entry.Title}, {"decision", entry.Decision}, {"rationale", entry.Rationale}} {
			if strings.TrimSpace(field.value) == "" {
				return nil, fmt.Sprintf("entry %d of the --from file has an empty %s; %s", n, field.name, decisionWayFromFile)
			}
		}
		if f.patternFormBroken(entry) {
			return nil, fmt.Sprintf("entry %d of the --from file: the pattern_* keys are one form; %s", n, decisionWayFromKeys)
		}
		title := strings.TrimSpace(entry.Title)
		if first, ok := titles[title]; ok {
			return nil, fmt.Sprintf("entries %d and %d of the --from file share the title %q; %s", first, n, title, decisionWayFromTwice)
		}
		titles[title] = n
		if id := strings.TrimSpace(entry.PatternEntry); id != "" {
			if first, ok := patternIDs[id]; ok {
				return nil, fmt.Sprintf("entries %d and %d of the --from file both change %s; %s", first, n, id, decisionWayFromTwice)
			}
			patternIDs[id] = n
		}
	}
	return entries, ""
}

// patternFormBroken reports whether an entry's PATTERN-change fields are partial, or hold one its action does not take.
func (f DecisionEntryFacts) patternFormBroken(entry DecisionEntry) bool {
	if action := strings.TrimSpace(entry.PatternAction); action != "" && action == f.BackgroundAction {
		return entry.PatternEntry == "" || entry.PatternText != "" ||
			strings.TrimSpace(entry.PatternOld) == "" || strings.TrimSpace(entry.PatternNew) == ""
	}
	return entry.PatternOld != "" || entry.PatternNew != "" ||
		(entry.PatternEntry != "") != (entry.PatternAction != "") || (entry.PatternEntry == "" && entry.PatternText != "") ||
		(strings.TrimSpace(entry.PatternAction) == f.WithdrawsAction && entry.PatternText != "")
}

// unknownEntryKey returns the 1-based number of the first entry in data with an undefined key, and that key.
// It returns 0 and an empty key when every key is defined, or when data is not an array of objects.
// The decoding of the entries must stay tolerant of unknown keys, so do not fold this check into it.
func unknownEntryKey(data []byte) (int, string) {
	var objects []map[string]json.RawMessage
	if err := json.Unmarshal(data, &objects); err != nil {
		return 0, ""
	}
	known := map[string]bool{
		"title": true, "decision": true, "rationale": true,
		"pattern_entry": true, "pattern_action": true, "pattern_text": true, "pattern_old": true, "pattern_new": true,
	}
	for i, object := range objects {
		keys := make([]string, 0, len(object))
		for key := range object {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			if !known[key] {
				return i + 1, key
			}
		}
	}
	return 0, ""
}

// DropsCreateRefusal returns the refusal text for --drops-create targets that cannot be recorded, or empty when they can.
// The flag belongs to one entry, so a call recording several entries is refused,
// and a target that is empty or holds a backtick or a line break cannot be written as a line.
func DropsCreateRefusal(targets []string, entryCount int) string {
	if len(targets) == 0 {
		return ""
	}
	if entryCount > 1 {
		return "--drops-create applies to one entry and this call records several; " + decisionWayDropsCreateAlone
	}
	for _, target := range targets {
		if strings.TrimSpace(target) == "" || strings.ContainsAny(target, "`\n\r") {
			return fmt.Sprintf("--drops-create target %q is empty or holds a backtick or a line break; %s", target, DecisionWayDropsCreateShape)
		}
	}
	return ""
}
