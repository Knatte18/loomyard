// patterntarget_test.go covers the pattern-file target: its refusals, its rendered files and the declared changes.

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

func TestPatternFileRender(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		fileA   = "pattern.local/PATTERN-a.md"
		fileB   = "pattern.local/PATTERN-b.md"
		fileC   = "pattern.local/PATTERN-c.md"
		ownFile = "pattern.local/PATTERN-own.md"
	)
	f := newRenderFixture(t, Store{})
	f.excluded = append(f.excluded, PatternLocalFile, "pattern.local")
	// The worktree starts with the single file an earlier render wrote, and with a file of the user's own.
	f.writeAnchor(t, PatternLocalFile, Marker+"\n\n# Local PATTERN entries\n\n- `PATTERN-b` — Rule b. — [background](#pattern-b)\n\n# PATTERN-b\n\nWhy b.\n")
	f.writeAnchor(t, ownFile, "mine\n")

	entryA := pattern.LocalEntry{ID: "PATTERN-a", Topic: "Code", Rule: "Rule a.", Background: "Why a."}
	entryB := pattern.LocalEntry{ID: "PATTERN-b", Topic: "Code", Rule: "Rule b.", Background: "Why b, as [a](#pattern-a) and [x](docs/x.md) say."}
	entryC := pattern.LocalEntry{ID: "PATTERN-c", Topic: "Code", Rule: "Rule c."}
	changedB, bareA, grownC := entryB, entryA, entryC
	changedB.Background = "Another why b."
	bareA.Background = ""
	grownC.Background = "Why c."
	// The steps share the worktree, so each renders over what the one before it left.
	steps := []struct {
		name    string
		entries []pattern.LocalEntry
		// written and removed are the reported files.
		written, removed []string
		// backgrounds maps each background file heddle holds after the step to its text below the marker.
		backgrounds map[string]string
	}{
		{
			name: "TheSingleFileIsSplit", entries: []pattern.LocalEntry{entryB, entryA, entryC},
			written:     []string{fileB, fileA, PatternLocalFile},
			backgrounds: map[string]string{fileA: "# PATTERN-a\n\nWhy a.\n", fileB: "# PATTERN-b\n\nWhy b, as [a](PATTERN-a.md) and [x](../docs/x.md) say.\n"},
		},
		{
			name: "NothingChanged", entries: []pattern.LocalEntry{entryB, entryA, entryC},
			backgrounds: map[string]string{fileA: "# PATTERN-a\n\nWhy a.\n", fileB: "# PATTERN-b\n\nWhy b, as [a](PATTERN-a.md) and [x](../docs/x.md) say.\n"},
		},
		{
			name: "OneBackgroundChanged", entries: []pattern.LocalEntry{changedB, entryA, entryC},
			written:     []string{fileB},
			backgrounds: map[string]string{fileA: "# PATTERN-a\n\nWhy a.\n", fileB: "# PATTERN-b\n\nAnother why b.\n"},
		},
		{
			name: "OneEntryGoneOneBackgroundLostAndOneAdded", entries: []pattern.LocalEntry{bareA, grownC},
			written: []string{fileC, PatternLocalFile}, removed: []string{fileA, fileB},
			backgrounds: map[string]string{fileC: "# PATTERN-c\n\nWhy c.\n"},
		},
		{name: "NoEntryLeft", removed: []string{PatternLocalFile, fileC}},
	}
	for _, step := range steps {
		var store Store
		if err := store.ImportPatternEntries(step.entries); err != nil {
			t.Fatal(err)
		}
		// A broken entry written into the store by hand costs only itself.
		store.Entries = append(store.Entries, entryFor("pattern-broken", "no entry line", 99, PatternFileTarget))
		saveStore(t, f.bolt, store)

		report := mustRender(t, f, PatternFileTarget)
		if !slices.Equal(report.Written, step.written) || !slices.Equal(report.Removed, step.removed) {
			t.Errorf("%s: written %v, removed %v; want %v and %v", step.name, report.Written, report.Removed, step.written, step.removed)
		}
		for file, want := range step.backgrounds {
			if got := f.readAnchor(t, file); got != Marker+"\n\n"+want {
				t.Errorf("%s: %s = %q; want the marker and %q", step.name, file, got, want)
			}
		}
		if got := f.readAnchor(t, ownFile); got != "mine\n" {
			t.Errorf("%s: %s = %q; want the user's file untouched", step.name, ownFile, got)
		}
		if len(step.entries) == 0 {
			continue
		}
		overview := f.readAnchor(t, PatternLocalFile)
		if strings.Contains(overview, "\n# PATTERN-") {
			t.Errorf("%s: %s = %q; want no background in it", step.name, PatternLocalFile, overview)
		}
		links := 0
		for _, rest := range strings.Split(overview, "[background](")[1:] {
			target, _, _ := strings.Cut(rest, ")")
			links++
			if _, held := step.backgrounds[target]; !held || !f.anchorHas(target) {
				t.Errorf("%s: the overview links %s; want a background file that exists", step.name, target)
			}
		}
		if links != len(step.backgrounds) {
			t.Errorf("%s: the overview holds %d links; want %d", step.name, links, len(step.backgrounds))
		}
	}

	// A file of the user's own in a background's place is left alone, and the directory goes with its last file.
	owned := pattern.LocalEntry{ID: "PATTERN-own", Rule: "Rule own.", Background: "Why own."}
	var store Store
	if err := store.ImportPatternEntries([]pattern.LocalEntry{owned}); err != nil {
		t.Fatal(err)
	}
	saveStore(t, f.bolt, store)
	if report := mustRender(t, f, PatternFileTarget); !slices.Equal(report.Unwritten, []string{ownFile}) || f.readAnchor(t, ownFile) != "mine\n" {
		t.Errorf("unwritten = %v, %s = %q; want the user's file left and reported", report.Unwritten, ownFile, f.readAnchor(t, ownFile))
	}
	f.writeAnchor(t, ownFile, Marker+"\n\nold\n")
	saveStore(t, f.bolt, Store{})
	if report := mustRender(t, f, PatternFileTarget); !slices.Equal(report.Removed, []string{PatternLocalFile, ownFile}) || f.anchorHas("pattern.local") {
		t.Errorf("removed = %v, directory left = %v; want every rendered file and the directory gone", report.Removed, f.anchorHas("pattern.local"))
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
		{
			name:    "BackgroundEditsKeepTheRule",
			entries: []pattern.LocalEntry{{ID: "PATTERN-a", Topic: "Code", Rule: "Old.", Background: "- One.\n- Two."}},
			changes: []PatternChange{
				{ID: "PATTERN-a", OldBackground: "- One.\n", NewBackground: "- First \"one\".\n"},
				{ID: "PATTERN-a", OldBackground: "- Two.", NewBackground: "- Two.\n- Three.\n"},
			},
			committed: true,
			want:      []pattern.LocalEntry{{ID: "PATTERN-a", Topic: "Code", Rule: "Old.", Background: "- First \"one\".\n- Two.\n- Three."}},
		},
		{
			name:    "BackgroundEditThatOnlyIndentsIsMade",
			entries: []pattern.LocalEntry{{ID: "PATTERN-a", Rule: "Old.", Background: "- A.\n- B."}},
			changes: []PatternChange{{ID: "PATTERN-a", OldBackground: "- B.", NewBackground: "  - B."}},
			want:    []pattern.LocalEntry{{ID: "PATTERN-a", Rule: "Old.", Background: "- A.\n  - B."}},
		},
		{
			name:    "BackgroundEditBesideALineThatAlreadyReadsSoIsMade",
			entries: []pattern.LocalEntry{{ID: "PATTERN-a", Rule: "Old.", Background: "- B.\n- C.\n- B."}},
			changes: []PatternChange{{ID: "PATTERN-a", OldBackground: "\n- B.", NewBackground: "\n\n- B."}},
			want:    []pattern.LocalEntry{{ID: "PATTERN-a", Rule: "Old.", Background: "- B.\n- C.\n\n- B."}},
		},
		{
			name:    "BackgroundEditOfATextNotHeldIsRefused",
			entries: []pattern.LocalEntry{held},
			changes: []PatternChange{{ID: "PATTERN-a", OldBackground: "Gone.", NewBackground: "New."}},
			wantErr: "lym heddle get pattern-a",
		},
		{
			name:    "BackgroundEditOfAnEntryNotHeldIsRefused",
			entries: []pattern.LocalEntry{held},
			changes: []PatternChange{{ID: "PATTERN-new", OldBackground: "Why", NewBackground: "New."}},
			wantErr: "no PATTERN entry PATTERN-new",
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
