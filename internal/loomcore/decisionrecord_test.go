// decisionrecord_test.go covers a decision call's refusals over the record its record row wrote and over its entries.

package loomcore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDarnRecordRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	facts := func(currentRow string, set func(*loomcore.DarnRecordFacts)) loomcore.DarnRecordFacts {
		f := loomcore.DarnRecordFacts{
			RecordPath: "/w/_lym/discussion/decision-record.md", UnderLym: "discussion/decision-record.md",
			RecordRow: "Record-Write", CurrentRow: currentRow, PreflightRow: "Preflight",
		}
		set(&f)
		return f
	}
	const absent = "the run has no decision record at /w/_lym/discussion/decision-record.md; "
	tests := []struct {
		name               string
		facts              loomcore.DarnRecordFacts
		want               string
		wantReadsCommitted bool
		wantReadsHistory   bool
	}{
		{
			name:  "AbsentWithNoStatusFileStartsTheRun",
			facts: facts("", func(*loomcore.DarnRecordFacts) {}),
			want:  absent + `the record exists once Record-Write has run; way forward: run "lym loom start", then re-run the verb once the run passed Record-Write`,
		},
		{
			name:  "AbsentAtPreflightResumesTheRun",
			facts: facts("Preflight", func(*loomcore.DarnRecordFacts) {}),
			want:  absent + `the record exists once Record-Write has run; way forward: run "lym loom resume", then re-run the verb`,
		},
		{
			name:  "AbsentAtItsRecordRowResumesTheRun",
			facts: facts("Record-Write", func(*loomcore.DarnRecordFacts) {}),
			want:  absent + `the record exists once Record-Write has run; way forward: run "lym loom resume", then re-run the verb`,
		},
		{
			name:               "AbsentPastItsRowWithACommittedCopyIsRestored",
			facts:              facts("Code-Write", func(f *loomcore.DarnRecordFacts) { f.CommittedFound = true }),
			want:               absent + `way forward: restore the record from HEAD with "git -C _lym checkout HEAD -- discussion/decision-record.md", then re-run the verb`,
			wantReadsCommitted: true,
		},
		{
			name:               "AbsentPastItsRowWithNoCopyRedoesTheRow",
			facts:              facts("Code-Write", func(*loomcore.DarnRecordFacts) {}),
			want:               absent + `way forward: run "lym loom goto --to Record-Write", then "lym loom resume", then re-run the verb`,
			wantReadsCommitted: true,
		},
		{
			name:               "UncommittedAtItsRecordRowResumesTheRun",
			facts:              facts("Record-Write", func(f *loomcore.DarnRecordFacts) { f.WorkingFound = true }),
			want:               `the decision record is not committed at HEAD; way forward: run "lym loom resume", which commits the record and support log, then re-run the verb`,
			wantReadsCommitted: true,
		},
		{
			name:               "UncommittedPastItsRowRedoesTheRow",
			facts:              facts("Code-Write", func(f *loomcore.DarnRecordFacts) { f.WorkingFound = true }),
			want:               `the decision record is not committed at HEAD; way forward: run "lym loom goto --to Record-Write", then "lym loom resume", which commits the existing record and support log without overwriting them, then re-run the verb`,
			wantReadsCommitted: true,
		},
		{
			name: "DiffersFromItsCommittedCopy",
			facts: facts("Code-Write", func(f *loomcore.DarnRecordFacts) {
				f.WorkingFound, f.CommittedFound = true, true
			}),
			want:               `the decision record differs from its committed copy; way forward: when the working record differs from the committed one only by the entries or PATTERN bullets a failed call's commit-failed refusal reported, run "lym fabric commit" under _lym, which records that call's entries, then re-run the refused call alone, never the failed one; otherwise restore the record to its committed copy with "git -C _lym checkout HEAD -- discussion/decision-record.md", then re-run the verb`,
			wantReadsCommitted: true,
		},
		{
			name: "LostAnEntryItsHistoryHeld",
			facts: facts("Code-Write", func(f *loomcore.DarnRecordFacts) {
				f.WorkingFound, f.CommittedFound, f.MatchesCommitted = true, true, true
				f.LostEntries = []string{"lost E", "lost F"}
			}),
			want:               `the decision record is missing an entry its history held: lost E; lost F; way forward: restore the entry and commit the record under _lym, then re-run the verb`,
			wantReadsCommitted: true,
			wantReadsHistory:   true,
		},
		{
			name: "SafeToAppend",
			facts: facts("Code-Write", func(f *loomcore.DarnRecordFacts) {
				f.WorkingFound, f.CommittedFound, f.MatchesCommitted = true, true, true
			}),
			wantReadsCommitted: true,
			wantReadsHistory:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.DarnRecordRefusal(tt.facts); got != tt.want {
				t.Errorf("DarnRecordRefusal(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
			if got := tt.facts.ReadsCommitted(); got != tt.wantReadsCommitted {
				t.Errorf("ReadsCommitted() = %v; want %v", got, tt.wantReadsCommitted)
			}
			if got := tt.facts.ReadsHistory(); got != tt.wantReadsHistory {
				t.Errorf("ReadsHistory() = %v; want %v", got, tt.wantReadsHistory)
			}
		})
	}
}

func TestDecisionEntries(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		fromFileWay = `way forward: write the --from file as a non-empty JSON array of objects with the keys title, decision, rationale and, for a PATTERN change, pattern_entry, pattern_action and pattern_text, or pattern_old and pattern_new, then re-run the verb`
		patternWay  = `way forward: pass --pattern-entry and --pattern-action together, --pattern-text only for adds or changes, and both --pattern-old and --pattern-new for background alone`
		twiceWay    = `way forward: give each entry of the --from file its own title and its own PATTERN entry, or record the second in a later call`
	)
	one := loomcore.DecisionEntry{Title: "T", Decision: "D", Rationale: "R"}
	fromFile := func(data string) loomcore.DecisionEntryFacts {
		return loomcore.DecisionEntryFacts{From: "calls.json", Data: []byte(data), WithdrawsAction: "withdraws", BackgroundAction: "background"}
	}
	tests := []struct {
		name          string
		facts         loomcore.DecisionEntryFacts
		want          []loomcore.DecisionEntry
		wantRefusal   string
		wantReadsFrom bool
	}{
		{name: "OneEntryFromItsFlags", facts: loomcore.DecisionEntryFacts{Flags: one}, want: []loomcore.DecisionEntry{one}},
		{
			name:        "AnEmptyFlagIsRefused",
			facts:       loomcore.DecisionEntryFacts{Flags: loomcore.DecisionEntry{Title: "T", Decision: " ", Rationale: "R"}},
			wantRefusal: "--decision is empty; way forward: pass --decision with the text to record",
		},
		{
			name:        "APartialPatternFormIsRefused",
			facts:       loomcore.DecisionEntryFacts{Flags: loomcore.DecisionEntry{Title: "T", Decision: "D", Rationale: "R", PatternEntry: "PATTERN-x"}},
			wantRefusal: "the --pattern-* flags are one form; " + patternWay,
		},
		{
			name: "ABackgroundEditWithADescriptionForItsTextsIsRefused",
			facts: loomcore.DecisionEntryFacts{
				Flags:            loomcore.DecisionEntry{Title: "T", Decision: "D", Rationale: "R", PatternEntry: "PATTERN-x", PatternAction: "background", PatternText: "x"},
				BackgroundAction: "background",
			},
			wantRefusal: "the --pattern-* flags are one form; " + patternWay,
		},
		{
			name: "AWithdrawalWithTextIsRefused",
			facts: loomcore.DecisionEntryFacts{
				Flags:           loomcore.DecisionEntry{Title: "T", Decision: "D", Rationale: "R", PatternEntry: "PATTERN-x", PatternAction: "withdraws", PatternText: "x"},
				WithdrawsAction: "withdraws",
			},
			wantRefusal: "the --pattern-* flags are one form; " + patternWay,
		},
		{
			name:        "AFlagBesideTheFromFileIsRefusedUnread",
			facts:       loomcore.DecisionEntryFacts{From: "calls.json", Flags: loomcore.DecisionEntry{Title: "T"}},
			wantRefusal: "--from carries every entry, and a per-entry flag was passed beside it; way forward: put every entry's fields in the --from file and drop --title, --decision, --rationale and the --pattern-* flags",
		},
		{
			name:          "AnUnreadableFromFileIsRefused",
			facts:         loomcore.DecisionEntryFacts{From: "calls.json", ReadErr: errors.New("boom")},
			wantRefusal:   "read the --from file: boom; " + fromFileWay,
			wantReadsFrom: true,
		},
		{
			name:          "DataAfterTheArrayIsRefused",
			facts:         fromFile(`[{"title":"a","decision":"b","rationale":"c"}] ]`),
			wantRefusal:   "the --from file calls.json is not one JSON array of entries: data follows the array; " + fromFileWay,
			wantReadsFrom: true,
		},
		{
			name:          "AnEmptyArrayIsRefused",
			facts:         fromFile(`[]`),
			wantRefusal:   "the --from file calls.json holds no entry; " + fromFileWay,
			wantReadsFrom: true,
		},
		{
			name:          "AnUnknownKeyIsRefused",
			facts:         fromFile(`[{"title":"a","decision":"b","rationale":"c","why":"d"}]`),
			wantRefusal:   `entry 1 of the --from file has an unknown field "why"; ` + fromFileWay,
			wantReadsFrom: true,
		},
		{
			name:          "AnEntryWithAnEmptyRationaleIsRefused",
			facts:         fromFile(`[{"title":"a","decision":"b","rationale":""}]`),
			wantRefusal:   "entry 1 of the --from file has an empty rationale; " + fromFileWay,
			wantReadsFrom: true,
		},
		{
			name:          "AnEntryWithAPartialPatternFormIsRefused",
			facts:         fromFile(`[{"title":"a","decision":"b","rationale":"c","pattern_action":"adds"}]`),
			wantRefusal:   "entry 1 of the --from file: the pattern_* keys are one form; way forward: set pattern_entry and pattern_action together, pattern_text only for adds or changes, and both pattern_old and pattern_new for background alone, then re-run the verb",
			wantReadsFrom: true,
		},
		{
			name:          "TwoEntriesSharingATitleAreRefused",
			facts:         fromFile(`[{"title":"a","decision":"b","rationale":"c"},{"title":" a ","decision":"d","rationale":"e"}]`),
			wantRefusal:   `entries 1 and 2 of the --from file share the title "a"; ` + twiceWay,
			wantReadsFrom: true,
		},
		{
			name: "TwoEntriesChangingOnePatternEntryAreRefused",
			facts: fromFile(`[{"title":"a","decision":"b","rationale":"c","pattern_entry":"PATTERN-x","pattern_action":"adds","pattern_text":"t"},` +
				`{"title":"d","decision":"e","rationale":"f","pattern_entry":"PATTERN-x","pattern_action":"withdraws"}]`),
			wantRefusal:   "entries 1 and 2 of the --from file both change PATTERN-x; " + twiceWay,
			wantReadsFrom: true,
		},
		{
			name:  "AWellFormedFileCarriesEveryEntry",
			facts: fromFile(`[{"title":"a","decision":"b","rationale":"c"},{"title":"d","decision":"e","rationale":"f","pattern_entry":"PATTERN-x","pattern_action":"background","pattern_old":"g","pattern_new":"h"}]`),
			want: []loomcore.DecisionEntry{
				{Title: "a", Decision: "b", Rationale: "c"},
				{Title: "d", Decision: "e", Rationale: "f", PatternEntry: "PATTERN-x", PatternAction: "background", PatternOld: "g", PatternNew: "h"},
			},
			wantReadsFrom: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, refusal := loomcore.DecisionEntries(tt.facts)
			if refusal != tt.wantRefusal || !slices.Equal(got, tt.want) {
				t.Errorf("DecisionEntries(%+v) = %+v, %q; want %+v, %q", tt.facts, got, refusal, tt.want, tt.wantRefusal)
			}
			if got := tt.facts.ReadsFrom(); got != tt.wantReadsFrom {
				t.Errorf("ReadsFrom() = %v; want %v", got, tt.wantReadsFrom)
			}
		})
	}
}

func TestBackgroundEditRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		wayCopy  = "way forward: copy the place word for word from the background that `lym heddle get pattern-a` prints"
		wayApart = "way forward: strike the entry's declared changes with --pattern-action withdraws, then declare them again, with changes that meet in one place as one edit"
	)
	edit := func(oldText, newText string) loomcore.BackgroundTextEdit {
		return loomcore.BackgroundTextEdit{Old: oldText, New: newText}
	}
	held := func(background string, e loomcore.BackgroundTextEdit, declared ...loomcore.BackgroundTextEdit) loomcore.BackgroundEditFacts {
		return loomcore.BackgroundEditFacts{ID: "PATTERN-a", Held: true, Background: background, Declared: declared, Edit: e}
	}
	tests := []struct {
		name  string
		facts loomcore.BackgroundEditFacts
		want  string
	}{
		{"EditsOfSeparatePlaces", held("One. Two.", edit("Two.", "Second."), edit("One.", "First.")), ""},
		{"IndentOfABullet", held("- A.\n- B.", edit("- B.", "  - B.")), ""},
		{"NewTextEndingInALineBreak", held("- One.\n- Two.", edit("- Two.", "- Two.\n- Three.\n")), ""},
		{"DeclaredEditThatFitsNowhereBarsNothing", held("One.", edit("One.", "First."), edit("Gone.", "New.")), ""},
		{
			"CommittedEntry", loomcore.BackgroundEditFacts{ID: "PATTERN-a", Committed: true},
			"the background of PATTERN-a is a committed file, which the task's own commits change; way forward: record the decision without the --pattern-* flags and name the edit in its text",
		},
		{
			"EntryNotHeld", loomcore.BackgroundEditFacts{ID: "PATTERN-a"},
			"heddle holds no PATTERN entry PATTERN-a; way forward: name an entry PATTERN.local.md holds",
		},
		{
			"OldTextAbsent", held("One.", edit("Gone.", "New.")),
			`the background of PATTERN-a does not hold the old text "Gone."; ` + wayCopy,
		},
		{
			"OldTextTwice", held("One. One.", edit("One.", "New.")),
			`the background of PATTERN-a holds the old text "One." more than once; ` + wayCopy + ", with enough of the text around it to name one place",
		},
		{
			"EditThatBringsItsOwnOldTextBack", held("aab", edit("ab", "b")),
			`the edit of "ab" brings that old text of PATTERN-a back, so a repeated landing would make it again; way forward: take more of the text around it into both the old and the new text`,
		},
		{
			"NewTextTheBackgroundAlreadyHolds", held("- A.\n- B.", edit("- B.", "\n- B.")),
			`the background of PATTERN-a already holds the new text of the edit of "- B.", so the landing would count the edit as made and change nothing; way forward: take more of the text around the place into both the old and the new text, or leave the edit out when the background already reads as you want`,
		},
		{
			"NewTextAnEarlierEditWrites", held("- A. - B.", edit("- B.", "\n- B."), edit("A. ", "A.\n")),
			`beside the declared edits of PATTERN-a, the edit of "- B." is not left made once, so the landing would go wrong; ` + wayApart,
		},
		{
			"OldTextThatAnEarlierEditWrites", held("One.", edit("Two.", "Three."), edit("One.", "One. Two.")),
			`the old text "Two." of PATTERN-a stands only in what the declared edit of "One." writes; way forward: declare that edit again, with its old text "One." and the final new text`,
		},
		{
			"RedeclaredEditThatBreaksALaterOne", held("Alpha.", edit("Alpha.", "Delta."), edit("Alpha.", "Beta."), edit("Beta.", "Gamma.")),
			`with this edit of PATTERN-a, the declared edit of "Beta." is not left made once, so the landing would go wrong; ` + wayApart,
		},
		{
			"EditThatWritesAnEarlierOldTextAgain", held("Alpha. Beta.", edit("Alpha.", "New Beta."), edit("Beta.", "Gamma.")),
			`with this edit of PATTERN-a, the declared edit of "Beta." is not left made once, so the landing would go wrong; ` + wayApart,
		},
		{
			"EditThatAnEarlierOneLeavesNoPlaceFor", held("Alpha. Beta.", edit("Alpha. Beta.", "Gamma."), edit("Beta.", "Delta.")),
			`beside the declared edits of PATTERN-a, the edit of "Alpha. Beta." is not left made once, so the landing would go wrong; ` + wayApart,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.BackgroundEditRefusal(tt.facts); got != tt.want {
				t.Errorf("BackgroundEditRefusal(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
		})
	}
}

func TestDropsCreateRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		targets    []string
		entryCount int
		want       string
	}{
		{"NoTargetIsNoRefusal", nil, 2, ""},
		{"OneEntryWithAWritableTarget", []string{"internal/x/new.go"}, 1, ""},
		{"SeveralEntriesAreRefused", []string{"internal/x/new.go"}, 2, "--drops-create applies to one entry and this call records several; way forward: record the dropping decision as its own call"},
		{"ATargetWithABacktickIsRefused", []string{"a`b"}, 1, "--drops-create target \"a`b\" is empty or holds a backtick or a line break; " + loomcore.DecisionWayDropsCreateShape},
		{"ABlankTargetIsRefused", []string{" "}, 1, `--drops-create target " " is empty or holds a backtick or a line break; ` + loomcore.DecisionWayDropsCreateShape},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.DropsCreateRefusal(tt.targets, tt.entryCount); got != tt.want {
				t.Errorf("DropsCreateRefusal(%q, %d) = %q; want %q", tt.targets, tt.entryCount, got, tt.want)
			}
		})
	}
}
