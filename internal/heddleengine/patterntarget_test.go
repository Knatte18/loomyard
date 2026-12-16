// patterntarget_test.go covers the pattern-file target: its refusals, its rendered file and the declared changes.

package heddleengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPatternEntryRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		slug    string
		text    string
		targets []string
		want    string
	}{
		{"BesideAnotherTarget", "pattern-a", "- `PATTERN-a` — a.", []string{PatternFileTarget, claudeFileTarget}, "alone"},
		{"NoEntryLine", "pattern-a", "just prose", []string{PatternFileTarget}, "no PATTERN entry line"},
		{"SlugOfAnotherEntry", "pattern-b", "- `PATTERN-a` — a.", []string{PatternFileTarget}, "use the slug pattern-a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var store Store
			err := store.Set(tt.slug, Patch{Text: &tt.text, Order: orderOf(1), Targets: tt.targets})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Set(%s) = %v; want an error naming %q", tt.slug, err, tt.want)
			}
		})
	}

	t.Run("OverviewOverTheCap", func(t *testing.T) {
		t.Parallel()
		var entries []pattern.LocalEntry
		for size := 0; size <= pattern.MaxOverviewBytes; size += pattern.MaxEntryTextChars {
			id := "PATTERN-" + strings.Repeat("n", len(entries)+1)
			entries = append(entries, pattern.LocalEntry{ID: id, Rule: strings.Repeat("x", pattern.MaxEntryTextChars)})
		}
		var store Store
		if err := store.ImportPatternEntries(entries); err == nil || !strings.Contains(err.Error(), "over the 16384 cap") {
			t.Errorf("ImportPatternEntries() = %v; want the overview cap refused", err)
		}
	})

	t.Run("ImportOverAnEntryOfAnotherTarget", func(t *testing.T) {
		t.Parallel()
		store := Store{Entries: []Entry{entryFor("pattern-b", "Claude text.", 1, claudeFileTarget)}}
		err := store.ImportPatternEntries([]pattern.LocalEntry{{ID: "PATTERN-a", Rule: "a."}, {ID: "PATTERN-b", Rule: "b."}})
		if err == nil || !strings.Contains(err.Error(), "lym heddle remove pattern-b") {
			t.Errorf("ImportPatternEntries() = %v; want the slug held by another entry refused", err)
		}
		if _, found := store.Get("pattern-a"); found {
			t.Errorf("the import stored pattern-a before it refused pattern-b; want nothing stored")
		}
	})
}

// TestPatternFileRender pins the rendered file, and that the rules read back from the anchor are its overview.
func TestPatternFileRender(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var store Store
	if err := store.ImportPatternEntries([]pattern.LocalEntry{
		{ID: "PATTERN-b", Topic: "Code", Rule: "Rule b.", Background: "Why b."},
		{ID: "PATTERN-a", Topic: "Code", Rule: "Rule a."},
	}); err != nil {
		t.Fatal(err)
	}
	// A broken entry written into the store by hand costs only itself.
	store.Entries = append(store.Entries, entryFor("pattern-broken", "no entry line", 99, PatternFileTarget))
	f := newRenderFixture(t, store)
	f.excluded = append(f.excluded, PatternLocalFile)

	report := mustRender(t, f, PatternFileTarget)
	if !slices.Equal(report.Written, []string{PatternLocalFile}) {
		t.Errorf("written = %v; want %s alone", report.Written, PatternLocalFile)
	}
	const overview = "# Local PATTERN entries\n\n## Code\n\n- `PATTERN-b` — Rule b. — [background](#pattern-b)\n- `PATTERN-a` — Rule a.\n"
	if got, want := f.readAnchor(t, PatternLocalFile), Marker+"\n\n"+overview+"\n# PATTERN-b\n\nWhy b.\n"; got != want {
		t.Errorf("%s = %q; want %q", PatternLocalFile, got, want)
	}
	if rules, err := pattern.ReadRules(f.anchor, f.anchor); err != nil || string(rules) != overview {
		t.Errorf("ReadRules() = %q, %v; want %q", rules, err, overview)
	}

	saveStore(t, f.bolt, Store{})
	if report := mustRender(t, f, PatternFileTarget); !slices.Equal(report.Removed, []string{PatternLocalFile}) {
		t.Errorf("removed = %v; want %s once the store holds no PATTERN entry", report.Removed, PatternLocalFile)
	}
}

func TestApplyPatternChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	held := pattern.LocalEntry{ID: "PATTERN-a", Topic: "Code", Rule: "Old.", Background: "Why a."}
	tests := []struct {
		name      string
		entries   []pattern.LocalEntry
		changes   []PatternChange
		committed bool
		want      []pattern.LocalEntry
		// foreign is the slug of a claude-file entry the store holds beside the PATTERN entries, empty for none.
		foreign string
		wantErr string
	}{
		{
			name:    "ChangeKeepsTopicAndBackground",
			entries: []pattern.LocalEntry{held},
			changes: []PatternChange{{ID: "PATTERN-a", Rule: "New. (test) — [background](pattern/PATTERN-a.md)"}},
			want:    []pattern.LocalEntry{{ID: "PATTERN-a", Topic: "Code", Rule: "New. (test)", Background: "Why a."}},
		},
		{
			name:    "AddWithNoCommittedFormIsStored",
			entries: []pattern.LocalEntry{held},
			changes: []PatternChange{{ID: "PATTERN-new", Rule: "Added."}},
			want:    []pattern.LocalEntry{held, {ID: "PATTERN-new", Rule: "Added."}},
		},
		{
			name:      "AddBesideACommittedFormIsLeftToIt",
			entries:   []pattern.LocalEntry{held},
			changes:   []PatternChange{{ID: "PATTERN-new", Rule: "Added."}},
			committed: true,
			want:      []pattern.LocalEntry{held},
		},
		{
			name:      "HeldEntryChangesBesideACommittedForm",
			entries:   []pattern.LocalEntry{held},
			changes:   []PatternChange{{ID: "PATTERN-a", Remove: true}},
			committed: true,
		},
		{name: "RepositoryWithoutTheLocalFormStoresNothing", changes: []PatternChange{{ID: "PATTERN-new", Rule: "Added."}}},
		{
			name:      "RemovalLeavesAnEntryOfAnotherTarget",
			entries:   []pattern.LocalEntry{held},
			changes:   []PatternChange{{ID: "PATTERN-x", Remove: true}},
			committed: true,
			want:      []pattern.LocalEntry{held},
			foreign:   "pattern-x",
		},
		{
			name:    "AddOverAnEntryOfAnotherTargetIsRefused",
			entries: []pattern.LocalEntry{held},
			changes: []PatternChange{{ID: "PATTERN-x", Rule: "Added."}},
			foreign: "pattern-x",
			wantErr: "lym heddle remove pattern-x",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var store Store
			if err := store.ImportPatternEntries(tt.entries); err != nil {
				t.Fatal(err)
			}
			if tt.foreign != "" {
				store.Entries = append(store.Entries, entryFor(tt.foreign, "Claude text.", 99, claudeFileTarget))
			}
			changed, err := store.ApplyPatternChanges(tt.changes, tt.committed)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("ApplyPatternChanges(%+v) = %v; want an error naming %q", tt.changes, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ApplyPatternChanges(%+v) = %v", tt.changes, err)
			}
			if _, found := store.Get(tt.foreign); tt.foreign != "" && !found {
				t.Errorf("ApplyPatternChanges(%+v) dropped the entry %s of another target", tt.changes, tt.foreign)
			}
			if got := store.patternEntries(); !slices.Equal(got, tt.want) {
				t.Errorf("entries after ApplyPatternChanges(%+v) = %+v; want %+v", tt.changes, got, tt.want)
			}
			if want := !slices.Equal(tt.entries, tt.want); changed != want {
				t.Errorf("ApplyPatternChanges(%+v) changed = %v; want %v", tt.changes, changed, want)
			}
			if again, err := store.ApplyPatternChanges(tt.changes, tt.committed); err != nil || again {
				t.Errorf("a repeated ApplyPatternChanges(%+v) = %v, %v; want no change", tt.changes, again, err)
			}
		})
	}
}
