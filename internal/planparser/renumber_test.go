// renumber_test.go pins `InsertCard` and `RemoveCard`.
// It checks the renumbered plan and the refusals that leave the plan directory untouched.
// It checks that an apply that fails at any step is reversed.

package planparser_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	renumberJournalName = "renumber-journal.json"
	renumberOverview    = "00-overview.md"
)

// renumberFixture is a plan of four cards plus archived generations.
// Its `journalPath` lies in a directory that does not exist yet.
type renumberFixture struct {
	root        string
	planDir     string
	journalPath string
	first       int
	// frozen names the plan files the call may not rewrite a reference in.
	frozen []string
}

// newRenumberFixture writes cards alpha, beta, gamma and delta numbered from first.
// The framing holds card references and a command example that no renumber may change.
// The plan section holds a list and two ranges.
// gamma's intent holds card references, and delta's Card Index line holds a bare reference.
func newRenumberFixture(t *testing.T, first int) renumberFixture {
	t.Helper()
	return newRenumberFixtureWithBeta(t, first, "beta")
}

// newRenumberFixtureWithBeta writes the four-card plan numbered from first, with the second card named betaSlug.
func newRenumberFixtureWithBeta(t *testing.T, first int, betaSlug string) renumberFixture {
	t.Helper()
	root := t.TempDir()
	planDir := filepath.Join(root, "plan")

	plan := plankit.Plan{
		Framing: fmt.Sprintf("Covers cards %d–%d.\n\nRun `lym loom insert-card %d slug` to add one.", first+1, first+2, first+2),
		Sections: []plankit.Section{
			{Heading: "Shared Decisions", Body: fmt.Sprintf("- **Applies to:** cards %d, %d\n- **Spans:** cards %d–%d\n- **Pair:** cards %d–%d", first+1, first+2, first, first+2, first, first+1)},
		},
		Cards: []plankit.Card{
			{Number: first, Slug: "alpha", Summary: "intent of alpha", Intent: fmt.Sprintf("Stands alone; see card %d.", first)},
			{Number: first + 1, Slug: betaSlug, Summary: "intent of beta", Commit: fmt.Sprintf("%d: beta", first+1)},
			{Number: first + 2, Slug: "gamma", Summary: "intent of gamma", Intent: gammaIntent(first)},
			// delta's Card Index line holds a bare reference to a card that moves, which the scan leaves alone.
			{Number: first + 3, Slug: "delta", Summary: fmt.Sprintf("intent of delta after card %d", first+2), Intent: "intent of delta"},
		},
	}
	if first != 1 {
		plan.FirstCard = first
	}
	plankit.Write(t, planDir, plan)
	plankit.WriteTree(t, planDir, map[string]string{
		"archive-1/00-overview.md":                "archived overview\n",
		"archive-1/01-old.md":                     "# Card 1 — old\n",
		"round-1/prior-generation/02-prior.md":    "# Card 2 — prior\n",
		"round-1/prior-generation/00-overview.md": "prior overview\n",
	})

	return renumberFixture{root: root, planDir: planDir, journalPath: filepath.Join(root, "scratch", "sub", renumberJournalName), first: first}
}

func gammaIntent(first int) string {
	return fmt.Sprintf("Builds on card %d and wraps cards %d, %d.", first+1, first+2, first+3)
}

// insertSecondProse maps each prose line of the fixture to its text once a card is inserted second:
// every bare reference moves up by one.
func insertSecondProse(first int) map[string]string {
	return map[string]string{
		fmt.Sprintf("Covers cards %d–%d.", first+1, first+2):            fmt.Sprintf("Covers cards %d–%d.", first+2, first+3),
		fmt.Sprintf("- **Applies to:** cards %d, %d", first+1, first+2): fmt.Sprintf("- **Applies to:** cards %d, %d", first+2, first+3),
		gammaIntent(first): fmt.Sprintf("Builds on card %d and wraps cards %d, %d.", first+2, first+3, first+4),
	}
}

// insertSecondMentions are the lines left holding a range the card inserted second falls inside or ends at.
func insertSecondMentions(first int) []string {
	return []string{
		renumberOverview + ": " + fmt.Sprintf("- **Spans:** cards %d–%d", first, first+2),
		renumberOverview + ": " + fmt.Sprintf("- **Pair:** cards %d–%d", first, first+1),
	}
}

// insertThirdProse maps each prose line of the fixture that changes once a card is inserted third:
// a reference to the second card stays, and later ones move up by one.
func insertThirdProse(first int) map[string]string {
	return map[string]string{
		fmt.Sprintf("- **Applies to:** cards %d, %d", first+1, first+2): fmt.Sprintf("- **Applies to:** cards %d, %d", first+1, first+3),
		gammaIntent(first): fmt.Sprintf("Builds on card %d and wraps cards %d, %d.", first+1, first+3, first+4),
	}
}

// insertThirdMentions are the lines left holding a range the card inserted third ends at;
// the range ending before it stays unlisted.
func insertThirdMentions(first int) []string {
	return []string{
		renumberOverview + ": " + fmt.Sprintf("Covers cards %d–%d.", first+1, first+2),
		renumberOverview + ": " + fmt.Sprintf("- **Spans:** cards %d–%d", first, first+2),
	}
}

// removeSecondProse maps gamma's intent to its text once the second card is removed:
// the reference naming the removed card stays, and the later one moves down by one.
func removeSecondProse(first int) map[string]string {
	return map[string]string{gammaIntent(first): fmt.Sprintf("Builds on card %d and wraps cards %d, %d.", first+1, first+1, first+2)}
}

// removeSecondMentions are the lines left naming the removed second card, the framing's range among them.
func removeSecondMentions(first int) []string {
	return []string{
		renumberOverview + ": " + fmt.Sprintf("Covers cards %d–%d.", first+1, first+2),
		renumberOverview + ": " + fmt.Sprintf("- **Applies to:** cards %d, %d", first+1, first+2),
		renumberOverview + ": " + fmt.Sprintf("- **Spans:** cards %d–%d", first, first+2),
		renumberOverview + ": " + fmt.Sprintf("- **Pair:** cards %d–%d", first, first+1),
		fmt.Sprintf("%02d-gamma.md: **Intent:** ", first+1) + fmt.Sprintf("Builds on card %d and wraps cards %d, %d.", first+1, first+1, first+2),
	}
}

// removeLastMentions are the lines left naming the removed last card: gamma's intent alone.
func removeLastMentions(first int) []string {
	return []string{fmt.Sprintf("%02d-gamma.md: **Intent:** ", first+2) + gammaIntent(first)}
}

// snapshot returns the content of every file under root, keyed by slash-separated relative path.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot of %s failed: %v", root, err)
	}
	return files
}

// requireSameTree fails when after differs from before in any file's presence or bytes.
func requireSameTree(t *testing.T, before, after map[string]string) {
	t.Helper()
	if maps.Equal(before, after) {
		return
	}
	var diff []string
	for name, content := range before {
		if got, ok := after[name]; !ok {
			diff = append(diff, "missing: "+name)
		} else if got != content {
			diff = append(diff, "changed: "+name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			diff = append(diff, "extra: "+name)
		}
	}
	sort.Strings(diff)
	t.Fatalf("tree differs from before: %v", diff)
}

// fault fails the next times calls of one file system operation on the file with the given base name.
type fault struct {
	op    string
	base  string
	times int
}

// faultyIO returns a RenumberIO over the real file system that fails according to faults.
func faultyIO(faults ...*fault) planparser.RenumberIO {
	ops := planparser.OSRenumberIO()
	injected := func(op, name string) error {
		for _, f := range faults {
			if f.op == op && f.base == filepath.Base(name) && f.times > 0 {
				f.times--
				return fmt.Errorf("injected %s failure on %s", op, f.base)
			}
		}
		return nil
	}
	ops.ReadFile = func(name string) ([]byte, error) {
		if err := injected("ReadFile", name); err != nil {
			return nil, err
		}
		return os.ReadFile(name)
	}
	ops.WriteFile = func(name string, data []byte, perm os.FileMode) error {
		if err := injected("WriteFile", name); err != nil {
			return err
		}
		return os.WriteFile(name, data, perm)
	}
	ops.Rename = func(oldpath, newpath string) error {
		if err := injected("Rename", oldpath); err != nil {
			return err
		}
		return os.Rename(oldpath, newpath)
	}
	ops.Remove = func(name string) error {
		if err := injected("Remove", name); err != nil {
			return err
		}
		return os.Remove(name)
	}
	ops.MkdirAll = func(path string, perm os.FileMode) error {
		if err := injected("MkdirAll", path); err != nil {
			return err
		}
		return os.MkdirAll(path, perm)
	}
	return ops
}

// renumberCall runs one verb against a fixture with the given file seam.
type renumberCall func(ops planparser.RenumberIO, fx renumberFixture) (*planparser.RenumberResult, error)

func insertAt(offset int) renumberCall {
	return func(ops planparser.RenumberIO, fx renumberFixture) (*planparser.RenumberResult, error) {
		return planparser.InsertCard(ops, fx.planDir, fx.journalPath, fx.frozen, fx.first+offset, "new", "a new card")
	}
}

func removeAt(offset int) renumberCall {
	return func(ops planparser.RenumberIO, fx renumberFixture) (*planparser.RenumberResult, error) {
		return planparser.RemoveCard(ops, fx.planDir, fx.journalPath, fx.frozen, fx.first+offset)
	}
}

func TestRenumber(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		first     int
		strayTemp bool
		call      func(offset int) renumberCall
		offset    int
		wantSlugs []string
		// wantMoved is each move's old and new offset from the first card, in apply order.
		wantMoved [][2]int
		// wantProse maps each prose line the call rewrites, by its text before the call, to its text after it; nil when none is.
		wantProse func(first int) map[string]string
		// wantMentions lists the lines left holding a bare reference the call cannot rewrite, as "file: text"; nil when none is.
		wantMentions func(first int) []string
	}{
		{name: "insert at a middle position", first: 1, call: insertAt, offset: 1, wantSlugs: []string{"alpha", "new", "beta", "gamma", "delta"}, wantMoved: [][2]int{{3, 4}, {2, 3}, {1, 2}}, wantProse: insertSecondProse, wantMentions: insertSecondMentions},
		{name: "insert at the third position", first: 1, call: insertAt, offset: 2, wantSlugs: []string{"alpha", "beta", "new", "gamma", "delta"}, wantMoved: [][2]int{{3, 4}, {2, 3}}, wantProse: insertThirdProse, wantMentions: insertThirdMentions},
		{name: "insert one past the last card", first: 1, call: insertAt, offset: 4, wantSlugs: []string{"alpha", "beta", "gamma", "delta", "new"}},
		{name: "insert ignores a stray temporary journal", first: 1, strayTemp: true, call: insertAt, offset: 4, wantSlugs: []string{"alpha", "beta", "gamma", "delta", "new"}},
		{name: "remove at a middle position", first: 1, call: removeAt, offset: 1, wantSlugs: []string{"alpha", "gamma", "delta"}, wantMoved: [][2]int{{2, 1}, {3, 2}}, wantProse: removeSecondProse, wantMentions: removeSecondMentions},
		{name: "remove the last card", first: 1, call: removeAt, offset: 3, wantSlugs: []string{"alpha", "beta", "gamma"}, wantMentions: removeLastMentions},
		{name: "insert on a plan starting above 1", first: 5, call: insertAt, offset: 1, wantSlugs: []string{"alpha", "new", "beta", "gamma", "delta"}, wantMoved: [][2]int{{3, 4}, {2, 3}, {1, 2}}, wantProse: insertSecondProse, wantMentions: insertSecondMentions},
		{name: "remove on a plan starting above 1", first: 5, call: removeAt, offset: 1, wantSlugs: []string{"alpha", "gamma", "delta"}, wantMoved: [][2]int{{2, 1}, {3, 2}}, wantProse: removeSecondProse, wantMentions: removeSecondMentions},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRenumberFixture(t, tc.first)
			if tc.strayTemp {
				plankit.WriteTree(t, filepath.Dir(fx.journalPath), map[string]string{renumberJournalName + ".tmp": "stray"})
			}
			before := snapshot(t, fx.root)
			beforePlan, err := planparser.ParsePlan(fx.planDir)
			if err != nil {
				t.Fatalf("ParsePlan before: %v", err)
			}

			result, err := tc.call(tc.offset)(planparser.OSRenumberIO(), fx)
			if err != nil {
				t.Fatalf("renumber failed: %v", err)
			}
			after := snapshot(t, fx.root)

			plan, err := planparser.ParsePlan(fx.planDir)
			if err != nil {
				t.Fatalf("ParsePlan after: %v", err)
			}
			var gotSlugs []string
			for i, c := range plan.Cards {
				gotSlugs = append(gotSlugs, c.Slug)
				if c.Number != tc.first+i {
					t.Errorf("card %q numbered %d; want %d", c.Slug, c.Number, tc.first+i)
				}
			}
			if !slices.Equal(gotSlugs, tc.wantSlugs) {
				t.Fatalf("card order = %v; want %v", gotSlugs, tc.wantSlugs)
			}
			for _, f := range planparser.ValidateFormat(plan, fx.root) {
				if f.Check == "index-file-mismatch" || f.Check == "card-numbering" {
					t.Errorf("ValidateFormat reported %v", f)
				}
			}

			wantSummaries := map[string]string{"new": "a new card"}
			for _, c := range beforePlan.Cards {
				wantSummaries[c.Slug] = c.Summary
			}
			for _, c := range plan.Cards {
				if c.Summary != wantSummaries[c.Slug] {
					t.Errorf("card %q Card Index text = %q; want %q", c.Slug, c.Summary, wantSummaries[c.Slug])
				}
			}

			var prosePairs []string
			if tc.wantProse != nil {
				for from, to := range tc.wantProse(tc.first) {
					prosePairs = append(prosePairs, from, to)
				}
			}
			prose := strings.NewReplacer(prosePairs...)

			var gotMoved [][2]int
			for _, m := range result.Moved {
				gotMoved = append(gotMoved, [2]int{m.OldNumber - tc.first, m.NewNumber - tc.first})
				oldContent := before["plan/"+m.OldFile]
				oldNumber, newNumber := fmt.Sprint(m.OldNumber), fmt.Sprint(m.NewNumber)
				want := prose.Replace(strings.NewReplacer("# Card "+oldNumber+" —", "# Card "+newNumber+" —", "`"+oldNumber+": ", "`"+newNumber+": ").Replace(oldContent))
				if after["plan/"+m.NewFile] != want {
					t.Errorf("moved card %s = %q; want %q", m.NewFile, after["plan/"+m.NewFile], want)
				}
				if _, ok := after["plan/"+m.OldFile]; ok && m.OldFile != m.NewFile {
					t.Errorf("old file %s still exists beside the moved card", m.OldFile)
				}
			}
			if !slices.Equal(gotMoved, tc.wantMoved) {
				t.Errorf("Moved = %v; want %v", gotMoved, tc.wantMoved)
			}

			for name, content := range before {
				if strings.HasPrefix(name, "plan/archive-1/") || strings.HasPrefix(name, "plan/round-1/") {
					if after[name] != content {
						t.Errorf("%s changed", name)
					}
				}
			}
			framedBefore, err := planparser.OverviewWithoutCardIndex([]byte(before["plan/"+renumberOverview]))
			if err != nil {
				t.Fatal(err)
			}
			framedAfter, err := planparser.OverviewWithoutCardIndex([]byte(after["plan/"+renumberOverview]))
			if err != nil {
				t.Fatal(err)
			}
			if want := prose.Replace(string(framedBefore)); string(framedAfter) != want {
				t.Errorf("overview outside the Card Index = %q; want %q", framedAfter, want)
			}

			if _, ok := after["scratch/sub/"+renumberJournalName]; ok {
				t.Errorf("journal left on disk")
			}
			if _, ok := after["scratch/sub/"+renumberJournalName+".tmp"]; ok {
				t.Errorf("temporary journal left on disk")
			}

			for _, created := range result.Created {
				stub := fmt.Sprintf("# Card %d — new\n", tc.first+tc.offset)
				if got := after["plan/"+created]; got != stub {
					t.Errorf("new card file %s = %q; want %q", created, got, stub)
				}
			}

			var wantMentions []string
			if tc.wantMentions != nil {
				wantMentions = tc.wantMentions(tc.first)
			}
			var gotMentions []string
			for _, p := range result.ProseMentions {
				gotMentions = append(gotMentions, p.File+": "+p.Text)
				lines := strings.Split(after["plan/"+p.File], "\n")
				if p.Line < 1 || p.Line > len(lines) || strings.TrimSpace(lines[p.Line-1]) != p.Text {
					t.Errorf("ProseMention %+v does not point at its line", p)
				}
			}
			if !slices.Equal(gotMentions, wantMentions) {
				t.Errorf("ProseMentions = %q; want %q", gotMentions, wantMentions)
			}
		})
	}
}

// newCardIDFixture writes cards alpha, beta, gamma and delta numbered from 8.
// The plan's framing, alpha's intent and delta's intent name cards by card id.
// Numbering from 8 makes a move cross from one digit to two.
func newCardIDFixture(t *testing.T) renumberFixture {
	t.Helper()
	root := t.TempDir()
	planDir := filepath.Join(root, "plan")
	plankit.Write(t, planDir, plankit.Plan{
		FirstCard: 8,
		Framing:   "Order: 9-beta then 10-gamma; card 9 is bare.",
		Cards: []plankit.Card{
			{Number: 8, Slug: "alpha", Summary: "intent of alpha", Intent: "Feeds `10-gamma` and `09-beta.md`; see 9-beta, not 9-betamax, 9-beta-two or x10-gamma."},
			{Number: 9, Slug: "beta", Summary: "intent of beta"},
			{Number: 10, Slug: "gamma", Summary: "intent of gamma"},
			{Number: 11, Slug: "delta", Summary: "intent of delta", Intent: "Follows 10-gamma, run with `--card 9-beta`."},
		},
	})
	return renumberFixture{root: root, planDir: planDir, journalPath: filepath.Join(root, "scratch", renumberJournalName), first: 8}
}

// TestRenumber_RewritesCardIDs covers the card-id rewrite of a renumber.
// Every `<N>-<slug>` and zero-padded file form naming a moved card moves to the new number.
// The rewrite applies in a moved card, in a card that keeps its number, and in the overview.
// A token that runs on into a longer slug or word and a removed card's id stay.
// A card id is never read as a bare reference.
// A bare reference moves with its card unless it names the removed one, which is reported.
// A frozen file keeps every reference, and each line holding a stale one is reported once.
func TestRenumber_RewritesCardIDs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		framing     = "Order: 9-beta then 10-gamma; card 9 is bare."
		alphaIntent = "**Intent:** Feeds `10-gamma` and `09-beta.md`; see 9-beta, not 9-betamax, 9-beta-two or x10-gamma."
	)
	frozenFiles := []string{renumberOverview, "08-alpha.md"}
	frozenLines := []string{renumberOverview + ": " + framing, "08-alpha.md: " + alphaIntent}

	tests := []struct {
		name   string
		call   renumberCall
		frozen []string
		// wantLines are lines each named plan file must hold afterwards.
		wantLines map[string]string
		// wantRewritten are the rewritten refs as "file: from -> to", in report order.
		wantRewritten []string
		// wantMentions are the prose mentions as "file: text".
		wantMentions []string
		// wantFrozen are the frozen mentions as "file: text".
		wantFrozen []string
	}{
		{
			name: "Insert",
			call: insertAt(1),
			wantLines: map[string]string{
				renumberOverview: "Order: 10-beta then 11-gamma; card 10 is bare.",
				"08-alpha.md":    "**Intent:** Feeds `11-gamma` and `10-beta.md`; see 10-beta, not 9-betamax, 9-beta-two or x10-gamma.",
				"12-delta.md":    "**Intent:** Follows 11-gamma, run with `--card 10-beta`.",
			},
			wantRewritten: []string{
				renumberOverview + ": card 9 -> card 10",
				renumberOverview + ": 9-beta -> 10-beta",
				renumberOverview + ": 10-gamma -> 11-gamma",
				"08-alpha.md: 10-gamma -> 11-gamma",
				"08-alpha.md: 09-beta -> 10-beta",
				"08-alpha.md: 9-beta -> 10-beta",
				"12-delta.md: 10-gamma -> 11-gamma",
				"12-delta.md: 9-beta -> 10-beta",
			},
		},
		{
			name: "Remove",
			call: removeAt(1),
			wantLines: map[string]string{
				renumberOverview: "Order: 9-beta then 9-gamma; card 9 is bare.",
				"08-alpha.md":    "**Intent:** Feeds `9-gamma` and `09-beta.md`; see 9-beta, not 9-betamax, 9-beta-two or x10-gamma.",
				"10-delta.md":    "**Intent:** Follows 9-gamma, run with `--card 9-beta`.",
			},
			wantRewritten: []string{
				renumberOverview + ": 10-gamma -> 9-gamma",
				"08-alpha.md: 10-gamma -> 9-gamma",
				"10-delta.md: 10-gamma -> 9-gamma",
			},
			wantMentions: []string{renumberOverview + ": Order: 9-beta then 9-gamma; card 9 is bare."},
		},
		{
			name:   "Insert_FrozenFiles",
			call:   insertAt(1),
			frozen: frozenFiles,
			wantLines: map[string]string{
				renumberOverview: framing,
				"08-alpha.md":    alphaIntent,
				"12-delta.md":    "**Intent:** Follows 11-gamma, run with `--card 10-beta`.",
			},
			wantRewritten: []string{
				"12-delta.md: 10-gamma -> 11-gamma",
				"12-delta.md: 9-beta -> 10-beta",
			},
			wantFrozen: frozenLines,
		},
		{
			name:   "Remove_FrozenFiles",
			call:   removeAt(1),
			frozen: frozenFiles,
			wantLines: map[string]string{
				renumberOverview: framing,
				"08-alpha.md":    alphaIntent,
				"10-delta.md":    "**Intent:** Follows 9-gamma, run with `--card 9-beta`.",
			},
			wantRewritten: []string{"10-delta.md: 10-gamma -> 9-gamma"},
			wantFrozen:    frozenLines,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newCardIDFixture(t)
			fx.frozen = tt.frozen

			result, err := tt.call(planparser.OSRenumberIO(), fx)
			if err != nil {
				t.Fatalf("renumber failed: %v", err)
			}
			after := snapshot(t, fx.planDir)

			for file, want := range tt.wantLines {
				if !slices.Contains(strings.Split(after[file], "\n"), want) {
					t.Errorf("%s = %q; want a line %q", file, after[file], want)
				}
			}

			var gotRewritten []string
			for _, r := range result.RewrittenRefs {
				gotRewritten = append(gotRewritten, r.File+": "+r.From+" -> "+r.To)
				lines := strings.Split(after[r.File], "\n")
				if r.Line < 1 || r.Line > len(lines) || !strings.Contains(lines[r.Line-1], r.To) {
					t.Errorf("RewrittenRef %+v does not point at its line", r)
				}
			}
			if !slices.Equal(gotRewritten, tt.wantRewritten) {
				t.Errorf("RewrittenRefs = %q; want %q", gotRewritten, tt.wantRewritten)
			}

			var gotMentions []string
			for _, p := range result.ProseMentions {
				gotMentions = append(gotMentions, p.File+": "+p.Text)
			}
			if !slices.Equal(gotMentions, tt.wantMentions) {
				t.Errorf("ProseMentions = %q; want %q", gotMentions, tt.wantMentions)
			}

			var gotFrozen []string
			for _, p := range result.FrozenMentions {
				gotFrozen = append(gotFrozen, p.File+": "+p.Text)
				lines := strings.Split(after[p.File], "\n")
				if p.Line < 1 || p.Line > len(lines) || strings.TrimSpace(lines[p.Line-1]) != p.Text {
					t.Errorf("FrozenMention %+v does not point at its line", p)
				}
			}
			if !slices.Equal(gotFrozen, tt.wantFrozen) {
				t.Errorf("FrozenMentions = %q; want %q", gotFrozen, tt.wantFrozen)
			}
		})
	}
}

// TestRenumber_CardIDRewriteFailureReversed covers a renumber that fails writing a card it rewrote in place:
// every file, that card included, is back as it was.
func TestRenumber_CardIDRewriteFailureReversed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	fx := newCardIDFixture(t)
	before := snapshot(t, fx.root)

	_, err := insertAt(1)(faultyIO(&fault{op: "WriteFile", base: "08-alpha.md", times: 1}), fx)
	if !errors.Is(err, planparser.ErrRenumberIOFailed) {
		t.Fatalf("InsertCard() error = %v; want ErrRenumberIOFailed", err)
	}
	requireSameTree(t, before, snapshot(t, fx.root))
}

func TestRenumber_Refusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	verbs := map[string]func(ops planparser.RenumberIO, fx renumberFixture, position int, slug, intent string) error{
		"insert": func(ops planparser.RenumberIO, fx renumberFixture, position int, slug, intent string) error {
			_, err := planparser.InsertCard(ops, fx.planDir, fx.journalPath, fx.frozen, position, slug, intent)
			return err
		},
		"remove": func(ops planparser.RenumberIO, fx renumberFixture, position int, _, _ string) error {
			_, err := planparser.RemoveCard(ops, fx.planDir, fx.journalPath, fx.frozen, position)
			return err
		},
	}

	tests := []struct {
		name  string
		verbs []string
		// prepare changes the fixture before the call and may return a fault-injecting seam.
		prepare  func(t *testing.T, fx renumberFixture) planparser.RenumberIO
		position int
		slug     string
		intent   string
		want     error
		wantText string
	}{
		{name: "journal present", verbs: []string{"insert", "remove"}, position: 2, slug: "new", intent: "x", want: planparser.ErrRenumberJournalExists,
			prepare: func(t *testing.T, fx renumberFixture) planparser.RenumberIO {
				plankit.WriteTree(t, filepath.Dir(fx.journalPath), map[string]string{renumberJournalName: "{}"})
				return planparser.OSRenumberIO()
			}},
		{name: "journal unreadable", verbs: []string{"insert", "remove"}, position: 2, slug: "new", intent: "x", want: planparser.ErrRenumberIOFailed,
			prepare: func(t *testing.T, fx renumberFixture) planparser.RenumberIO {
				return faultyIO(&fault{op: "ReadFile", base: renumberJournalName, times: 1})
			}},
		{name: "overview missing", verbs: []string{"insert", "remove"}, position: 2, slug: "new", intent: "x", wantText: "plan overview not found",
			prepare: func(t *testing.T, fx renumberFixture) planparser.RenumberIO {
				if err := os.Remove(filepath.Join(fx.planDir, renumberOverview)); err != nil {
					t.Fatal(err)
				}
				return planparser.OSRenumberIO()
			}},
		{name: "card file not in the Card Index", verbs: []string{"insert", "remove"}, position: 2, slug: "new", intent: "x", want: planparser.ErrRenumberPlanInconsistent,
			prepare: func(t *testing.T, fx renumberFixture) planparser.RenumberIO {
				plankit.WriteTree(t, fx.planDir, map[string]string{"09-orphan.md": "# Card 9 — orphan\n"})
				return planparser.OSRenumberIO()
			}},
		{name: "heading number differs from the Card Index", verbs: []string{"insert", "remove"}, position: 2, slug: "new", intent: "x", want: planparser.ErrRenumberPlanInconsistent,
			prepare: func(t *testing.T, fx renumberFixture) planparser.RenumberIO {
				plankit.WriteTree(t, fx.planDir, map[string]string{"02-beta.md": "# Card 7 — beta\n"})
				return planparser.OSRenumberIO()
			}},
		{name: "insert below the first card", verbs: []string{"insert"}, position: 0, slug: "new", intent: "x", want: planparser.ErrRenumberInput},
		{name: "insert more than one past the last card", verbs: []string{"insert"}, position: 6, slug: "new", intent: "x", want: planparser.ErrRenumberInput},
		{name: "remove below the first card", verbs: []string{"remove"}, position: 0, want: planparser.ErrRenumberInput},
		{name: "remove past the last card", verbs: []string{"remove"}, position: 5, want: planparser.ErrRenumberInput},
		{name: "slug with a path separator", verbs: []string{"insert"}, position: 2, slug: "a/b", intent: "x", want: planparser.ErrRenumberInput},
		{name: "slug escaping the directory", verbs: []string{"insert"}, position: 2, slug: "../x", intent: "x", want: planparser.ErrRenumberInput},
		{name: "slug with a double hyphen", verbs: []string{"insert"}, position: 2, slug: "a--b", intent: "x", want: planparser.ErrRenumberInput},
		{name: "empty slug", verbs: []string{"insert"}, position: 2, slug: "", intent: "x", want: planparser.ErrRenumberInput},
		{name: "blank intent", verbs: []string{"insert"}, position: 2, slug: "new", intent: " \t ", want: planparser.ErrRenumberInput},
		{name: "intent with a line break", verbs: []string{"insert"}, position: 2, slug: "new", intent: "one\ntwo", want: planparser.ErrRenumberInput},
		{name: "remove the only card", verbs: []string{"remove"}, position: 1, want: planparser.ErrRenumberInput,
			prepare: func(t *testing.T, fx renumberFixture) planparser.RenumberIO {
				plankit.Write(t, fx.planDir, plankit.Plan{Cards: []plankit.Card{{Number: 1, Slug: "only"}}})
				for _, name := range []string{"01-alpha.md", "02-beta.md", "03-gamma.md", "04-delta.md"} {
					if err := os.Remove(filepath.Join(fx.planDir, name)); err != nil {
						t.Fatal(err)
					}
				}
				return planparser.OSRenumberIO()
			}},
	}
	for _, tc := range tests {
		for _, verb := range tc.verbs {
			t.Run(tc.name+"/"+verb, func(t *testing.T) {
				t.Parallel()
				fx := newRenumberFixture(t, 1)
				ops := planparser.OSRenumberIO()
				if tc.prepare != nil {
					ops = tc.prepare(t, fx)
				}
				before := snapshot(t, fx.root)

				err := verbs[verb](ops, fx, tc.position, tc.slug, tc.intent)
				if err == nil {
					t.Fatalf("renumber succeeded; want a refusal")
				}
				if tc.want != nil && !errors.Is(err, tc.want) {
					t.Errorf("error = %v; want it to wrap %v", err, tc.want)
				}
				if !strings.Contains(err.Error(), tc.wantText) {
					t.Errorf("error = %q; want it to contain %q", err, tc.wantText)
				}
				requireSameTree(t, before, snapshot(t, fx.root))
			})
		}
	}
}

// referenceCardFour rewrites the first card so it keeps its number under an insert at the second position.
// It changes only by its bare reference to card 4.
func referenceCardFour(t *testing.T, fx renumberFixture) {
	t.Helper()
	plankit.WriteTree(t, fx.planDir, map[string]string{"01-alpha.md": "# Card 1 — alpha\n\n**Intent:** Waits for card 4.\n"})
}

func TestRenumber_IOFailureReversed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		call  renumberCall
		fault fault
		// prepare, when set, changes the fixture before the call.
		prepare func(t *testing.T, fx renumberFixture)
		// want is the sentinel the failure ends in; an ErrRenumberReversalFailed row keeps the journal.
		want error
	}{
		{name: "insert: journal directory creation", call: insertAt(1), fault: fault{op: "MkdirAll", base: "sub", times: 1}},
		{name: "insert: temporary journal write", call: insertAt(1), fault: fault{op: "WriteFile", base: renumberJournalName + ".tmp", times: 1}},
		{name: "insert: journal rename", call: insertAt(1), fault: fault{op: "Rename", base: renumberJournalName + ".tmp", times: 1}},
		{name: "insert: moved card write", call: insertAt(1), fault: fault{op: "WriteFile", base: "05-delta.md", times: 1}},
		{name: "insert: last moved card write", call: insertAt(1), fault: fault{op: "WriteFile", base: "03-beta.md", times: 1}},
		{name: "insert: moved card remove", call: insertAt(1), fault: fault{op: "Remove", base: "04-delta.md", times: 1}},
		{name: "insert: new card write", call: insertAt(1), fault: fault{op: "WriteFile", base: "02-new.md", times: 1}},
		{name: "insert: Card Index rewrite", call: insertAt(1), fault: fault{op: "WriteFile", base: renumberOverview, times: 1}},
		{name: "insert: journal removal", call: insertAt(1), fault: fault{op: "Remove", base: renumberJournalName, times: 1}},
		{name: "insert: Card Index rewrite after a card changed only by a bare reference", call: insertAt(1), prepare: referenceCardFour, fault: fault{op: "WriteFile", base: renumberOverview, times: 1}},
		{name: "remove: journal directory creation", call: removeAt(1), fault: fault{op: "MkdirAll", base: "sub", times: 1}},
		{name: "remove: temporary journal write", call: removeAt(1), fault: fault{op: "WriteFile", base: renumberJournalName + ".tmp", times: 1}},
		{name: "remove: journal rename", call: removeAt(1), fault: fault{op: "Rename", base: renumberJournalName + ".tmp", times: 1}},
		{name: "remove: deletion", call: removeAt(1), fault: fault{op: "Remove", base: "02-beta.md", times: 1}},
		{name: "remove: moved card write", call: removeAt(1), fault: fault{op: "WriteFile", base: "02-gamma.md", times: 1}},
		{name: "remove: moved card remove", call: removeAt(1), fault: fault{op: "Remove", base: "03-gamma.md", times: 1}},
		{name: "remove: Card Index rewrite", call: removeAt(1), fault: fault{op: "WriteFile", base: renumberOverview, times: 1}},
		{name: "remove: journal removal", call: removeAt(1), fault: fault{op: "Remove", base: renumberJournalName, times: 1}},
		{name: "insert: failure inside the reversal", call: insertAt(1), fault: fault{op: "WriteFile", base: renumberOverview, times: 2}, want: planparser.ErrRenumberReversalFailed},
		{name: "remove: failure inside the reversal", call: removeAt(1), fault: fault{op: "WriteFile", base: renumberOverview, times: 2}, want: planparser.ErrRenumberReversalFailed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRenumberFixture(t, 1)
			if tc.prepare != nil {
				tc.prepare(t, fx)
			}
			before := snapshot(t, fx.root)
			injected := tc.fault

			_, err := tc.call(faultyIO(&injected), fx)

			if tc.want == planparser.ErrRenumberReversalFailed {
				if !errors.Is(err, planparser.ErrRenumberReversalFailed) {
					t.Fatalf("error = %v; want ErrRenumberReversalFailed", err)
				}
				if _, statErr := os.Stat(fx.journalPath); statErr != nil {
					t.Errorf("journal not kept after a failed reversal: %v", statErr)
				}
				return
			}
			if !errors.Is(err, planparser.ErrRenumberIOFailed) {
				t.Fatalf("error = %v; want ErrRenumberIOFailed", err)
			}
			requireSameTree(t, before, snapshot(t, fx.root))
		})
	}
}

func TestRestoreRenumber(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const journalOutside = `{"files":{"00-overview.md":""},"created":["%s"]}`
	outside := func(name string) string { return fmt.Sprintf(journalOutside, name) }

	tests := []struct {
		name     string
		betaSlug string
		// interrupt, when set, leaves a journal by failing the reversal of that call.
		interrupt renumberCall
		// journal is written verbatim when nothing was interrupted.
		journal string
		// tempOnly writes the temporary journal alone.
		tempOnly bool
		// restoreFault fails one operation of the restore.
		restoreFault *fault
		want         error
	}{
		{name: "interrupted insert", betaSlug: "beta", interrupt: insertAt(1)},
		{name: "interrupted remove", betaSlug: "beta", interrupt: removeAt(1)},
		{name: "moved card whose slug the card slug rule rejects", betaSlug: "Odd_Slug", interrupt: insertAt(1)},
		{name: "write failure partway, then a re-run", betaSlug: "beta", interrupt: insertAt(1), restoreFault: &fault{op: "WriteFile", base: "04-delta.md", times: 1}, want: planparser.ErrRenumberRestoreFailed},
		{name: "no journal", betaSlug: "beta", want: planparser.ErrRenumberNoJournal},
		{name: "temporary journal alone", betaSlug: "beta", tempOnly: true, want: planparser.ErrRenumberNoJournal},
		{name: "undecodable journal", betaSlug: "beta", journal: "not json", want: planparser.ErrRenumberJournalInvalid},
		{name: "journal read fails", betaSlug: "beta", journal: "{}", restoreFault: &fault{op: "ReadFile", base: renumberJournalName, times: 1}, want: planparser.ErrRenumberIOFailed},
		{name: "name escaping the directory", betaSlug: "beta", journal: outside("../x.md"), want: planparser.ErrRenumberJournalInvalid},
		{name: "name inside an archive", betaSlug: "beta", journal: outside("archive-1/01-a.md"), want: planparser.ErrRenumberJournalInvalid},
		{name: "name inside a prior generation", betaSlug: "beta", journal: outside("round-1/prior-generation/01-a.md"), want: planparser.ErrRenumberJournalInvalid},
		{name: "name with a backslash", betaSlug: "beta", journal: outside(`a\\b.md`), want: planparser.ErrRenumberJournalInvalid},
		{name: "name that is neither overview nor card file", betaSlug: "beta", journal: outside("notes.md"), want: planparser.ErrRenumberJournalInvalid},
		{name: "card file name with a space", betaSlug: "beta", journal: outside("01 spaced.md"), want: planparser.ErrRenumberJournalInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRenumberFixtureWithBeta(t, 1, tc.betaSlug)
			original := snapshot(t, fx.root)

			switch {
			case tc.interrupt != nil:
				_, err := tc.interrupt(faultyIO(&fault{op: "WriteFile", base: renumberOverview, times: 2}), fx)
				if !errors.Is(err, planparser.ErrRenumberReversalFailed) {
					t.Fatalf("interrupted call error = %v; want ErrRenumberReversalFailed", err)
				}
			case tc.journal != "":
				plankit.WriteTree(t, filepath.Dir(fx.journalPath), map[string]string{renumberJournalName: tc.journal})
			case tc.tempOnly:
				plankit.WriteTree(t, filepath.Dir(fx.journalPath), map[string]string{renumberJournalName + ".tmp": "{}"})
			}
			before := snapshot(t, fx.root)

			ops := planparser.OSRenumberIO()
			if tc.restoreFault != nil {
				injected := *tc.restoreFault
				ops = faultyIO(&injected)
			}
			result, err := planparser.RestoreRenumber(ops, fx.planDir, fx.journalPath)

			switch {
			case tc.want == nil:
				if err != nil {
					t.Fatalf("RestoreRenumber failed: %v", err)
				}
				requireSameTree(t, original, snapshot(t, fx.root))
				if !slices.Contains(result.Restored, renumberOverview) {
					t.Errorf("Restored = %v; want it to hold the overview", result.Restored)
				}
			case errors.Is(tc.want, planparser.ErrRenumberRestoreFailed):
				if !errors.Is(err, tc.want) {
					t.Fatalf("error = %v; want %v", err, tc.want)
				}
				if _, statErr := os.Stat(fx.journalPath); statErr != nil {
					t.Fatalf("journal not kept after a failed restore: %v", statErr)
				}
				if _, err := planparser.RestoreRenumber(planparser.OSRenumberIO(), fx.planDir, fx.journalPath); err != nil {
					t.Fatalf("re-run failed: %v", err)
				}
				requireSameTree(t, original, snapshot(t, fx.root))
			default:
				if !errors.Is(err, tc.want) {
					t.Fatalf("error = %v; want %v", err, tc.want)
				}
				requireSameTree(t, before, snapshot(t, fx.root))
			}
		})
	}
}
