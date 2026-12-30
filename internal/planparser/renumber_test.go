// renumber_test.go pins the plan's write paths:
// inserting and removing cards, restoring an interrupted renumber, rewriting refs, approving and appending amendments.
// Each case checks the plan tree a call leaves, or the refusal it gives.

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

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	renumberJournalName = "renumber-journal.json"
	renumberOverview    = "00-overview.md"
)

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
			diff = append(diff, fmt.Sprintf("changed: %s = %q, want %q", name, got, content))
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			diff = append(diff, "extra: "+name)
		}
	}
	sort.Strings(diff)
	t.Fatalf("tree differs from the expected one: %v", diff)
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

// rewriteSite is the plan directory a row's call runs on and the renumber journal's path.
// The journal's directory does not exist until a call or a row creates it.
type rewriteSite struct {
	plan    string
	journal string
}

// fileChange is one plan file a call changes; a file no change names stays byte for byte.
type fileChange struct {
	file string
	// to renames the file.
	to string
	// edits are old and new pairs applied to the content in one pass.
	edits []string
	// content replaces the whole content, and creates a missing file.
	content string
	removed bool
}

// applyChanges returns before with changes applied.
// Every change reads before, so one change's new name never feeds another.
func applyChanges(before map[string]string, changes []fileChange) map[string]string {
	want := maps.Clone(before)
	for _, c := range changes {
		delete(want, c.file)
	}
	for _, c := range changes {
		if c.removed {
			continue
		}
		name, content := c.file, c.content
		if c.to != "" {
			name = c.to
		}
		if content == "" {
			content = strings.NewReplacer(c.edits...).Replace(before[c.file])
		}
		want[name] = content
	}
	return want
}

// rewriteCall is the plan write a row runs on its site through ops; it returns the write's report as lines.
type rewriteCall func(t *testing.T, ops planparser.RenumberIO, s rewriteSite) ([]string, error)

// rewriteRow is one case of the table of plan rewrites.
type rewriteRow struct {
	name string
	// plan returns a fresh plan directory.
	plan func(t *testing.T) string
	// prepare, when set, changes the plan directory or the journal's directory before the call.
	prepare func(t *testing.T, s rewriteSite)
	faults  []fault
	call    rewriteCall
	// changes is what a successful call does to the tree.
	changes []fileChange
	// restores expects the tree as plan wrote it, before prepare.
	restores   bool
	wantReport []string
	// wantErr and wantText, when either is set, expect a refusal that leaves the tree as it was.
	wantErr  error
	wantText string
	// wantJournal expects the journal on disk afterwards.
	// A failed reversal keeps it and leaves the tree half applied, so that tree is not compared.
	wantJournal bool
}

// renumberReport renders result and checks that each located reference points at its line in planDir.
func renumberReport(t *testing.T, planDir string, result *planparser.RenumberResult) []string {
	t.Helper()
	lineOf := func(file string, line int) string {
		data, err := os.ReadFile(filepath.Join(planDir, file))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		if line < 1 || line > len(lines) {
			t.Fatalf("%s has no line %d", file, line)
		}
		return lines[line-1]
	}

	var report []string
	for _, m := range result.Moved {
		report = append(report, fmt.Sprintf("moved %d->%d", m.OldNumber, m.NewNumber))
	}
	for _, name := range result.Created {
		report = append(report, "created "+name)
	}
	for _, name := range result.Removed {
		report = append(report, "removed "+name)
	}
	for _, r := range result.RewrittenRefs {
		if got := lineOf(r.File, r.Line); !strings.Contains(got, r.To) {
			t.Errorf("RewrittenRef %+v points at %q", r, got)
		}
		report = append(report, "rewritten "+r.File+": "+r.From+" -> "+r.To)
	}
	mentions := func(kind string, found []planparser.ProseMention) {
		for _, p := range found {
			if got := strings.TrimSpace(lineOf(p.File, p.Line)); got != p.Text {
				t.Errorf("%s mention %+v points at %q", kind, p, got)
			}
			report = append(report, kind+" "+p.File+": "+p.Text)
		}
	}
	mentions("mention", result.ProseMentions)
	mentions("frozen", result.FrozenMentions)
	return report
}

// insertCard returns a call that inserts a card of slug and intent at position, leaving the frozen files as they are.
func insertCard(position int, slug, intent string, frozen ...string) rewriteCall {
	return func(t *testing.T, ops planparser.RenumberIO, s rewriteSite) ([]string, error) {
		result, err := planparser.InsertCard(ops, s.plan, s.journal, frozen, position, slug, intent)
		if err != nil {
			return nil, err
		}
		return renumberReport(t, s.plan, result), nil
	}
}

// insertNew returns a call that inserts the card "new" at position, leaving the frozen files as they are.
func insertNew(position int, frozen ...string) rewriteCall {
	return insertCard(position, "new", "a new card", frozen...)
}

// removeCard returns a call that removes the card at position, leaving the frozen files as they are.
func removeCard(position int, frozen ...string) rewriteCall {
	return func(t *testing.T, ops planparser.RenumberIO, s rewriteSite) ([]string, error) {
		result, err := planparser.RemoveCard(ops, s.plan, s.journal, frozen, position)
		if err != nil {
			return nil, err
		}
		return renumberReport(t, s.plan, result), nil
	}
}

// restoreRenumber restores an interrupted renumber and reports each file it removes or restores.
func restoreRenumber(_ *testing.T, ops planparser.RenumberIO, s rewriteSite) ([]string, error) {
	result, err := planparser.RestoreRenumber(ops, s.plan, s.journal)
	if err != nil {
		return nil, err
	}
	var report []string
	for _, name := range result.Removed {
		report = append(report, "removed "+name)
	}
	for _, name := range result.Restored {
		report = append(report, "restored "+name)
	}
	return report, nil
}

// restoreTwice expects the first restore, under the injected faults, to fail, and reports the re-run.
func restoreTwice(t *testing.T, ops planparser.RenumberIO, s rewriteSite) ([]string, error) {
	if _, err := planparser.RestoreRenumber(ops, s.plan, s.journal); !errors.Is(err, planparser.ErrRenumberRestoreFailed) {
		t.Fatalf("first RestoreRenumber() error = %v; want ErrRenumberRestoreFailed", err)
	}
	return restoreRenumber(t, planparser.OSRenumberIO(), s)
}

// interrupted returns a prepare step that leaves behind the journal of a failed call whose reversal also failed.
func interrupted(call rewriteCall) func(t *testing.T, s rewriteSite) {
	return func(t *testing.T, s rewriteSite) {
		t.Helper()
		_, err := call(t, faultyIO(&fault{op: "WriteFile", base: renumberOverview, times: 2}), s)
		if !errors.Is(err, planparser.ErrRenumberReversalFailed) {
			t.Fatalf("interrupted call error = %v; want ErrRenumberReversalFailed", err)
		}
	}
}

// journalHolding returns a prepare step that writes content to the file named name beside the journal.
func journalHolding(name, content string) func(t *testing.T, s rewriteSite) {
	return func(t *testing.T, s rewriteSite) {
		t.Helper()
		plankit.WriteTree(t, filepath.Dir(s.journal), map[string]string{name: content})
	}
}

// refsPlan returns a builder of a plan of cards 1 to 4 whose second card is named betaSlug, with archived generations.
// Its framing holds card references and a command example that no renumber may change.
// Its Shared Decisions hold a list and two ranges.
// Gamma's intent holds card references.
// Delta's Card Index line holds a bare reference.
func refsPlan(betaSlug string) func(t *testing.T) string {
	return func(t *testing.T) string {
		t.Helper()
		dir := writePlanFiles(t, map[string]string{
			renumberOverview: "---\nformat: 5\napproved: true\n---\n\n# Plan: refs\n\n" +
				"Covers cards 2–3.\n\nRun `lym loom insert-card 3 slug` to add one.\n\n## Card Index\n\n" +
				"1 — alpha — intent of alpha\n2 — " + betaSlug + " — intent of beta\n3 — gamma — intent of gamma\n" +
				"4 — delta — intent of delta after card 3\n\n## Shared Decisions\n\n" +
				"- **Applies to:** cards 2, 3\n- **Spans:** cards 1–3\n- **Pair:** cards 1–2\n",
			"01-alpha.md":            "# Card 1 — alpha\n\n**Intent:** Stands alone; see card 1.\n",
			"02-" + betaSlug + ".md": "# Card 2 — " + betaSlug + "\n\n**Commit:** `2: beta`\n",
			"03-gamma.md":            "# Card 3 — gamma\n\n**Intent:** Builds on card 2 and wraps cards 3, 4.\n",
			"04-delta.md":            "# Card 4 — delta\n\n**Intent:** intent of delta\n",
		})
		plankit.WriteTree(t, dir, map[string]string{
			"archive-1/00-overview.md":             "archived overview\n",
			"archive-1/01-old.md":                  "# Card 1 — old\n",
			"round-1/prior-generation/02-prior.md": "# Card 2 — prior\n",
		})
		return dir
	}
}

// cardIDPlan returns the directory of a plan of cards 8 to 11 whose framing and intents name cards by card id.
// Numbering from 8 makes a move cross from one digit to two.
func cardIDPlan(t *testing.T) string {
	return writePlanFiles(t, map[string]string{
		renumberOverview: "---\nformat: 5\napproved: true\nfirst_card: 8\n---\n\n# Plan: ids\n\n" +
			"Order: 9-beta then 10-gamma; card 9 is bare.\n\n## Card Index\n\n" +
			"8 — alpha — intent of alpha\n9 — beta — intent of beta\n10 — gamma — intent of gamma\n11 — delta — intent of delta\n",
		"08-alpha.md": "# Card 8 — alpha\n\n**Intent:** Feeds `10-gamma` and `09-beta.md`; see 9-beta, not 9-betamax, 9-beta-two or x10-gamma.\n",
		"09-beta.md":  "# Card 9 — beta\n\n**Intent:** intent of beta\n",
		"10-gamma.md": "# Card 10 — gamma\n\n**Intent:** intent of gamma\n",
		"11-delta.md": "# Card 11 — delta\n\n**Intent:** Follows 10-gamma, run with `--card 9-beta`.\n",
	})
}

// fromFivePlan returns the directory of a plan of cards 5 and 6 that each name card 6.
func fromFivePlan(t *testing.T) string {
	return writePlanFiles(t, map[string]string{
		renumberOverview: "---\nformat: 5\napproved: true\nfirst_card: 5\n---\n\n# Plan: five\n\nCovers card 6.\n\n" +
			"## Card Index\n\n5 — alpha — intent of alpha\n6 — beta — intent of beta\n",
		"05-alpha.md": "# Card 5 — alpha\n\n**Intent:** Feeds card 6.\n",
		"06-beta.md":  "# Card 6 — beta\n\n**Intent:** intent of beta\n",
	})
}

// listedPlanFiles returns the files of a plan of cards 1 to 26 whose overview opens with framing.
// A removed above zero leaves that card out and numbers the cards after it one lower; each slug keeps the first number.
func listedPlanFiles(framing string, removed int) map[string]string {
	files := map[string]string{}
	index := ""
	for original := 1; original <= 26; original++ {
		number := original
		switch {
		case original == removed:
			continue
		case removed > 0 && original > removed:
			number--
		}
		index += fmt.Sprintf("%d — c%d — intent\n", number, original)
		files[fmt.Sprintf("%02d-c%d.md", number, original)] = fmt.Sprintf("# Card %d — c%d\n\n**Intent:** intent\n", number, original)
	}
	files[renumberOverview] = "---\nformat: 5\napproved: true\n---\n\n# Plan: listed\n\n" + framing + "\n## Card Index\n\n" + index
	return files
}

// listedRow returns the row that removes card 3 from a plan whose framing names cards in word ranges, mixed lists and table cells.
// Some of them stand behind a blockquote or list marker.
func listedRow() rewriteRow {
	const (
		before = "Ranges: cards 4 to 8, then cards 21 through 23.\n" +
			"List: cards 1, 4 to 9, 12, 13, 18, 20, 25 and 26.\n" +
			"Choice: card 5 or 6.\n" +
			"Slash: cards 15/16.\n" +
			"Serial: cards 4, 5, & 6.\n" +
			"Spans: cards 2 to 5.\n" +
			"Dots: cards 4..8.\n" +
			"Split card 5 to 4 files.\n" +
			"Wrapped: cards 4 to\n8 run last.\n\n" +
			"> cards 4 and\n> 5\n\n" +
			"| Cards | Tests | Card owner | Notes |\n| --- | ---: | --- | --- |\n" +
			"| 4 | 1 | none | a \\| b |\n" +
			"| **1, 4 to 6** | 2 | none | after card 8 |\n" +
			"| 3 | 2 | none | x |\n" +
			"| 5 (tests) | 2 | none | x |\n" +
			"| _5_ (tests) | 2 | none | x |\n" +
			"| 1 | 2 | 7 | x |\n" +
			"| 1 | 2 | none | 5, 6 |\n" +
			"| 2 | 5 | none | x |\n\n" +
			"> | Card | Tests |\n> | --- | --- |\n> | 6 | 1 |\n\n" +
			"- | Card | Tests |\n  | --- | --- |\n  | 5 | 2 |\n\n" +
			"Card | Tests\n--- | ---\n- | 5\n"
		after = "Ranges: cards 3 to 7, then cards 20 through 22.\n" +
			"List: cards 1, 3 to 8, 11, 12, 17, 19, 24 and 25.\n" +
			"Choice: card 4 or 5.\n" +
			"Slash: cards 14/15.\n" +
			"Serial: cards 3, 4, & 5.\n" +
			"Spans: cards 2 to 5.\n" +
			"Dots: cards 4..8.\n" +
			"Split card 5 to 4 files.\n" +
			"Wrapped: cards 4 to\n8 run last.\n\n" +
			"> cards 4 and\n> 5\n\n" +
			"| Cards | Tests | Card owner | Notes |\n| --- | ---: | --- | --- |\n" +
			"| 3 | 1 | none | a \\| b |\n" +
			"| **1, 3 to 5** | 2 | none | after card 7 |\n" +
			"| 3 | 2 | none | x |\n" +
			"| 5 (tests) | 2 | none | x |\n" +
			"| _5_ (tests) | 2 | none | x |\n" +
			"| 1 | 2 | 7 | x |\n" +
			"| 1 | 2 | none | 5, 6 |\n" +
			"| 2 | 5 | none | x |\n\n" +
			"> | Card | Tests |\n> | --- | --- |\n> | 5 | 1 |\n\n" +
			"- | Card | Tests |\n  | --- | --- |\n  | 4 | 2 |\n\n" +
			"Card | Tests\n--- | ---\n- | 5\n"
		rewritten = "rewritten " + renumberOverview + ": "
		mention   = "mention " + renumberOverview + ": "
	)

	var changes []fileChange
	for name := range listedPlanFiles(before, 0) {
		changes = append(changes, fileChange{file: name, removed: true})
	}
	for name, content := range listedPlanFiles(after, 3) {
		changes = append(changes, fileChange{file: name, content: content})
	}
	var report []string
	for number := 4; number <= 26; number++ {
		report = append(report, fmt.Sprintf("moved %d->%d", number, number-1))
	}
	return rewriteRow{
		name:    "remove rewrites word ranges, mixed lists and card columns",
		plan:    func(t *testing.T) string { return writePlanFiles(t, listedPlanFiles(before, 0)) },
		call:    removeCard(3),
		changes: changes,
		wantReport: append(report,
			"removed 03-c3.md",
			rewritten+"cards 4 to 8 -> cards 3 to 7",
			rewritten+"cards 21 through 23 -> cards 20 through 22",
			rewritten+"cards 1, 4 to 9, 12, 13, 18, 20, 25 and 26 -> cards 1, 3 to 8, 11, 12, 17, 19, 24 and 25",
			rewritten+"card 5 or 6 -> card 4 or 5",
			rewritten+"cards 15/16 -> cards 14/15",
			rewritten+"cards 4, 5, & 6 -> cards 3, 4, & 5",
			rewritten+"4 -> 3",
			rewritten+"1, 4 to 6 -> 1, 3 to 5",
			rewritten+"card 8 -> card 7",
			rewritten+"6 -> 5",
			rewritten+"5 -> 4",
			mention+"Spans: cards 2 to 5.",
			mention+"Dots: cards 4..8.",
			mention+"Split card 5 to 4 files.",
			mention+"Wrapped: cards 4 to",
			mention+"8 run last.",
			mention+"> cards 4 and",
			mention+"> 5",
			mention+"| 3 | 2 | none | x |",
			mention+"| 5 (tests) | 2 | none | x |",
			mention+"| _5_ (tests) | 2 | none | x |",
			mention+"| 1 | 2 | 7 | x |",
			mention+"| 1 | 2 | none | 5, 6 |",
			mention+"| 2 | 5 | none | x |",
			mention+"- | 5",
		),
	}
}

// renumberRows returns the rows for successful inserts and removes,
// and for the card-id rewrite with and without frozen files.
func renumberRows() []rewriteRow {
	const (
		framing     = "Order: 9-beta then 10-gamma; card 9 is bare."
		alphaIntent = "**Intent:** Feeds `10-gamma` and `09-beta.md`; see 9-beta, not 9-betamax, 9-beta-two or x10-gamma."
		spans       = "mention 00-overview.md: - **Spans:** cards 1–3"
		pair        = "mention 00-overview.md: - **Pair:** cards 1–2"
	)
	frozen := []string{renumberOverview, "08-alpha.md"}
	frozenReport := []string{"frozen 00-overview.md: " + framing, "frozen 08-alpha.md: " + alphaIntent}
	insertedIndex := []string{
		"8 — alpha — intent of alpha\n", "8 — alpha — intent of alpha\n9 — new — a new card\n",
		"9 — beta", "10 — beta", "10 — gamma", "11 — gamma", "11 — delta", "12 — delta",
	}
	removedIndex := []string{"9 — beta — intent of beta\n", "", "10 — gamma", "9 — gamma", "11 — delta", "10 — delta"}
	insertedMoves := []fileChange{
		{file: "09-new.md", content: "# Card 9 — new\n"},
		{file: "09-beta.md", to: "10-beta.md", edits: []string{"# Card 9", "# Card 10"}},
		{file: "10-gamma.md", to: "11-gamma.md", edits: []string{"# Card 10", "# Card 11"}},
		{file: "11-delta.md", to: "12-delta.md", edits: []string{"# Card 11", "# Card 12", "Follows 10-gamma", "Follows 11-gamma", "9-beta`", "10-beta`"}},
	}
	removedMoves := []fileChange{
		{file: "09-beta.md", removed: true},
		{file: "10-gamma.md", to: "09-gamma.md", edits: []string{"# Card 10", "# Card 9"}},
		{file: "11-delta.md", to: "10-delta.md", edits: []string{"# Card 11", "# Card 10", "Follows 10-gamma", "Follows 9-gamma"}},
	}

	return []rewriteRow{
		listedRow(),
		{
			name: "insert in the middle",
			plan: refsPlan("beta"),
			call: insertNew(2),
			changes: []fileChange{
				{file: renumberOverview, edits: []string{
					"Covers cards 2–3.", "Covers cards 3–4.",
					"1 — alpha — intent of alpha\n", "1 — alpha — intent of alpha\n2 — new — a new card\n",
					"2 — beta", "3 — beta", "3 — gamma", "4 — gamma", "4 — delta", "5 — delta",
					"cards 2, 3", "cards 3, 4",
				}},
				{file: "02-new.md", content: "# Card 2 — new\n"},
				{file: "02-beta.md", to: "03-beta.md", edits: []string{"# Card 2", "# Card 3", "`2: ", "`3: "}},
				{file: "03-gamma.md", to: "04-gamma.md", edits: []string{"# Card 3", "# Card 4", "card 2", "card 3", "cards 3, 4", "cards 4, 5"}},
				{file: "04-delta.md", to: "05-delta.md", edits: []string{"# Card 4", "# Card 5"}},
			},
			wantReport: []string{
				"moved 4->5", "moved 3->4", "moved 2->3", "created 02-new.md",
				"rewritten 00-overview.md: cards 2–3 -> cards 3–4",
				"rewritten 00-overview.md: cards 2, 3 -> cards 3, 4",
				"rewritten 04-gamma.md: card 2 -> card 3",
				"rewritten 04-gamma.md: cards 3, 4 -> cards 4, 5",
				"mention 00-overview.md: 5 — delta — intent of delta after card 3",
				spans, pair,
			},
		},
		{
			name:    "insert past the last card over a stray temporary journal",
			plan:    refsPlan("beta"),
			prepare: journalHolding(renumberJournalName+".tmp", "stray"),
			call:    insertNew(5),
			changes: []fileChange{
				{file: renumberOverview, edits: []string{"after card 3\n", "after card 3\n5 — new — a new card\n"}},
				{file: "05-new.md", content: "# Card 5 — new\n"},
			},
			wantReport: []string{"created 05-new.md"},
		},
		{
			name: "insert on a plan starting at 5",
			plan: fromFivePlan,
			call: insertNew(6),
			changes: []fileChange{
				{file: renumberOverview, edits: []string{
					"Covers card 6.", "Covers card 7.",
					"5 — alpha — intent of alpha\n", "5 — alpha — intent of alpha\n6 — new — a new card\n",
					"6 — beta", "7 — beta",
				}},
				{file: "05-alpha.md", edits: []string{"card 6", "card 7"}},
				{file: "06-new.md", content: "# Card 6 — new\n"},
				{file: "06-beta.md", to: "07-beta.md", edits: []string{"# Card 6", "# Card 7"}},
			},
			wantReport: []string{
				"moved 6->7", "created 06-new.md",
				"rewritten 00-overview.md: card 6 -> card 7",
				"rewritten 05-alpha.md: card 6 -> card 7",
			},
		},
		{
			name: "remove in the middle",
			plan: refsPlan("beta"),
			call: removeCard(2),
			changes: []fileChange{
				{file: renumberOverview, edits: []string{"2 — beta — intent of beta\n", "", "3 — gamma", "2 — gamma", "4 — delta", "3 — delta"}},
				{file: "02-beta.md", removed: true},
				{file: "03-gamma.md", to: "02-gamma.md", edits: []string{"# Card 3", "# Card 2", "cards 3, 4", "cards 2, 3"}},
				{file: "04-delta.md", to: "03-delta.md", edits: []string{"# Card 4", "# Card 3"}},
			},
			wantReport: []string{
				"moved 3->2", "moved 4->3", "removed 02-beta.md",
				"rewritten 02-gamma.md: cards 3, 4 -> cards 2, 3",
				"mention 00-overview.md: Covers cards 2–3.",
				"mention 00-overview.md: 3 — delta — intent of delta after card 3",
				"mention 00-overview.md: - **Applies to:** cards 2, 3",
				spans, pair,
				"mention 02-gamma.md: **Intent:** Builds on card 2 and wraps cards 2, 3.",
			},
		},
		{
			name: "remove the last card",
			plan: refsPlan("beta"),
			call: removeCard(4),
			changes: []fileChange{
				{file: renumberOverview, edits: []string{"4 — delta — intent of delta after card 3\n", ""}},
				{file: "04-delta.md", removed: true},
			},
			wantReport: []string{"removed 04-delta.md", "mention 03-gamma.md: **Intent:** Builds on card 2 and wraps cards 3, 4."},
		},
		{
			name: "insert rewrites card ids",
			plan: cardIDPlan,
			call: insertNew(9),
			changes: append([]fileChange{
				{file: renumberOverview, edits: append([]string{framing, "Order: 10-beta then 11-gamma; card 10 is bare."}, insertedIndex...)},
				{file: "08-alpha.md", edits: []string{"`10-gamma`", "`11-gamma`", "`09-beta.md`", "`10-beta.md`", "see 9-beta,", "see 10-beta,"}},
			}, insertedMoves...),
			wantReport: []string{
				"moved 11->12", "moved 10->11", "moved 9->10", "created 09-new.md",
				"rewritten 00-overview.md: card 9 -> card 10",
				"rewritten 00-overview.md: 9-beta -> 10-beta",
				"rewritten 00-overview.md: 10-gamma -> 11-gamma",
				"rewritten 08-alpha.md: 10-gamma -> 11-gamma",
				"rewritten 08-alpha.md: 09-beta -> 10-beta",
				"rewritten 08-alpha.md: 9-beta -> 10-beta",
				"rewritten 12-delta.md: 10-gamma -> 11-gamma",
				"rewritten 12-delta.md: 9-beta -> 10-beta",
			},
		},
		{
			name: "remove rewrites card ids",
			plan: cardIDPlan,
			call: removeCard(9),
			changes: append([]fileChange{
				{file: renumberOverview, edits: append([]string{"then 10-gamma", "then 9-gamma"}, removedIndex...)},
				{file: "08-alpha.md", edits: []string{"`10-gamma`", "`9-gamma`"}},
			}, removedMoves...),
			wantReport: []string{
				"moved 10->9", "moved 11->10", "removed 09-beta.md",
				"rewritten 00-overview.md: 10-gamma -> 9-gamma",
				"rewritten 08-alpha.md: 10-gamma -> 9-gamma",
				"rewritten 10-delta.md: 10-gamma -> 9-gamma",
				"mention 00-overview.md: Order: 9-beta then 9-gamma; card 9 is bare.",
			},
		},
		{
			name:    "insert leaves frozen files",
			plan:    cardIDPlan,
			call:    insertNew(9, frozen...),
			changes: append([]fileChange{{file: renumberOverview, edits: insertedIndex}}, insertedMoves...),
			wantReport: append([]string{
				"moved 11->12", "moved 10->11", "moved 9->10", "created 09-new.md",
				"rewritten 12-delta.md: 10-gamma -> 11-gamma",
				"rewritten 12-delta.md: 9-beta -> 10-beta",
			}, frozenReport...),
		},
		{
			name:    "remove leaves frozen files",
			plan:    cardIDPlan,
			call:    removeCard(9, frozen...),
			changes: append([]fileChange{{file: renumberOverview, edits: removedIndex}}, removedMoves...),
			wantReport: append([]string{
				"moved 10->9", "moved 11->10", "removed 09-beta.md",
				"rewritten 10-delta.md: 10-gamma -> 9-gamma",
			}, frozenReport...),
		},
	}
}

// faultRows fail one file operation of an insert or a remove, which must leave the tree as it was.
func faultRows() []rewriteRow {
	var rows []rewriteRow
	add := func(name string, plan func(t *testing.T) string, call rewriteCall, op, base string) {
		rows = append(rows, rewriteRow{name: name, plan: plan, call: call, faults: []fault{{op: op, base: base, times: 1}}, wantErr: planparser.ErrRenumberIOFailed})
	}
	refs, insert, remove := refsPlan("beta"), insertNew(2), removeCard(2)
	temp := renumberJournalName + ".tmp"

	add("insert: journal directory creation", refs, insert, "MkdirAll", "sub")
	add("insert: temporary journal write", refs, insert, "WriteFile", temp)
	add("insert: journal rename", refs, insert, "Rename", temp)
	add("insert: moved card write", refs, insert, "WriteFile", "05-delta.md")
	add("insert: last moved card write", refs, insert, "WriteFile", "03-beta.md")
	add("insert: moved card remove", refs, insert, "Remove", "04-delta.md")
	add("insert: new card write", refs, insert, "WriteFile", "02-new.md")
	add("insert: Card Index rewrite", refs, insert, "WriteFile", renumberOverview)
	add("insert: journal removal", refs, insert, "Remove", renumberJournalName)
	add("remove: journal directory creation", refs, remove, "MkdirAll", "sub")
	add("remove: temporary journal write", refs, remove, "WriteFile", temp)
	add("remove: journal rename", refs, remove, "Rename", temp)
	add("remove: deletion", refs, remove, "Remove", "02-beta.md")
	add("remove: moved card write", refs, remove, "WriteFile", "02-gamma.md")
	add("remove: moved card remove", refs, remove, "Remove", "03-gamma.md")
	add("remove: Card Index rewrite", refs, remove, "WriteFile", renumberOverview)
	add("remove: journal removal", refs, remove, "Remove", renumberJournalName)
	add("write of a card rewritten in place", cardIDPlan, insertNew(9), "WriteFile", "08-alpha.md")

	add("Card Index rewrite after a card changed only by a bare reference", refs, insert, "WriteFile", renumberOverview)
	rows[len(rows)-1].prepare = func(t *testing.T, s rewriteSite) {
		t.Helper()
		plankit.WriteTree(t, s.plan, map[string]string{"01-alpha.md": "# Card 1 — alpha\n\n**Intent:** Waits for card 4.\n"})
	}

	for _, verb := range []struct {
		name string
		call rewriteCall
	}{{"insert", insert}, {"remove", remove}} {
		rows = append(rows, rewriteRow{
			name:        verb.name + ": failure inside the reversal",
			plan:        refs,
			call:        verb.call,
			faults:      []fault{{op: "WriteFile", base: renumberOverview, times: 2}},
			wantErr:     planparser.ErrRenumberReversalFailed,
			wantJournal: true,
		})
	}
	return rows
}

// refusalRows returns the rows for renumber calls that are refused before anything is written.
func refusalRows() []rewriteRow {
	golden := func(t *testing.T) string { return goodPlanVariant(t, nil) }
	refs := refsPlan("beta")
	onlyCard := func(t *testing.T) string {
		return writePlanFiles(t, map[string]string{"00-overview.md": minimalOverview, "01-only.md": minimalCardFile(1, "only", "a.go")})
	}

	return []rewriteRow{
		{name: "journal present", plan: golden, prepare: journalHolding(renumberJournalName, "{}"), call: insertNew(2), wantErr: planparser.ErrRenumberJournalExists, wantJournal: true},
		{name: "journal unreadable", plan: golden, faults: []fault{{op: "ReadFile", base: renumberJournalName, times: 1}}, call: removeCard(2), wantErr: planparser.ErrRenumberIOFailed},
		{
			name:     "overview missing",
			plan:     func(t *testing.T) string { return goodPlanVariant(t, map[string]string{renumberOverview: ""}) },
			call:     insertNew(2),
			wantText: "plan overview not found",
		},
		{
			name: "card file not in the Card Index",
			plan: func(t *testing.T) string {
				return goodPlanVariant(t, map[string]string{"09-orphan.md": "# Card 9 — orphan\n"})
			},
			call:    removeCard(2),
			wantErr: planparser.ErrRenumberPlanInconsistent,
		},
		{name: "position outside the plan", plan: refs, call: insertNew(6), wantErr: planparser.ErrRenumberPosition, wantText: "choose a position from 1 to 5"},
		{name: "slug escaping the directory", plan: refs, call: insertCard(2, "../x", "x"), wantErr: planparser.ErrRenumberSlug, wantText: "joined by single hyphens"},
		{name: "intent with a line break", plan: refs, call: insertCard(2, "new", "one\ntwo"), wantErr: planparser.ErrRenumberIntent, wantText: "one non-empty line"},
		{name: "remove the only card", plan: onlyCard, call: removeCard(1), wantErr: planparser.ErrRenumberOnlyCard, wantText: "insert the replacement card first"},
	}
}

// restoreRows returns the rows for restoring an interrupted call, and for refused restores.
func restoreRows() []rewriteRow {
	refs := refsPlan("beta")
	journal := func(content string) func(t *testing.T, s rewriteSite) {
		return journalHolding(renumberJournalName, content)
	}
	outside := func(name string) func(t *testing.T, s rewriteSite) {
		return journal(fmt.Sprintf(`{"files":{"00-overview.md":""},"created":["%s"]}`, name))
	}
	insertReport := []string{
		"removed 05-delta.md", "removed 04-gamma.md", "removed 03-beta.md", "removed 02-new.md",
		"restored 00-overview.md", "restored 02-beta.md", "restored 03-gamma.md", "restored 04-delta.md",
	}
	refused := func(name string, prepare func(t *testing.T, s rewriteSite), want error) rewriteRow {
		return rewriteRow{name: name, plan: refs, prepare: prepare, call: restoreRenumber, wantErr: want, wantJournal: true}
	}

	unread := refused("restore: journal read fails", journal("{}"), planparser.ErrRenumberIOFailed)
	unread.faults = []fault{{op: "ReadFile", base: renumberJournalName, times: 1}}

	return []rewriteRow{
		{name: "restore: interrupted insert", plan: refs, prepare: interrupted(insertNew(2)), call: restoreRenumber, restores: true, wantReport: insertReport},
		{
			name: "restore: interrupted remove", plan: refs, prepare: interrupted(removeCard(2)), call: restoreRenumber, restores: true,
			wantReport: []string{
				"removed 02-gamma.md", "removed 03-delta.md",
				"restored 00-overview.md", "restored 02-beta.md", "restored 03-gamma.md", "restored 04-delta.md",
			},
		},
		{
			name: "restore: moved card whose slug the card slug rule rejects", plan: refsPlan("Odd_Slug"), prepare: interrupted(insertNew(2)), call: restoreRenumber, restores: true,
			wantReport: []string{
				"removed 05-delta.md", "removed 04-gamma.md", "removed 03-Odd_Slug.md", "removed 02-new.md",
				"restored 00-overview.md", "restored 02-Odd_Slug.md", "restored 03-gamma.md", "restored 04-delta.md",
			},
		},
		{
			name: "restore: write failure partway, then a re-run", plan: refs, prepare: interrupted(insertNew(2)), call: restoreTwice, restores: true,
			faults:     []fault{{op: "WriteFile", base: "04-delta.md", times: 1}},
			wantReport: insertReport,
		},
		{name: "restore: temporary journal alone", plan: refs, prepare: journalHolding(renumberJournalName+".tmp", "{}"), call: restoreRenumber, wantErr: planparser.ErrRenumberNoJournal},
		refused("restore: undecodable journal", journal("not json"), planparser.ErrRenumberJournalInvalid),
		refused("restore: name escaping the plan directory", outside("../x.md"), planparser.ErrRenumberJournalInvalid),
		refused("restore: name that is neither overview nor card file", outside("notes.md"), planparser.ErrRenumberJournalInvalid),
		unread,
	}
}

// refRows returns the rows for rewriting refs, approving a plan and appending amendments.
func refRows() []rewriteRow {
	indexed := func(index string, cards map[string]string) func(t *testing.T) string {
		return func(t *testing.T) string {
			files := maps.Clone(cards)
			files[renumberOverview] = strings.Replace(minimalOverview, "1 — only — the only card", index, 1)
			return writePlanFiles(t, files)
		}
	}
	rewrite := func(subs ...map[string]string) rewriteCall {
		return func(_ *testing.T, _ planparser.RenumberIO, s rewriteSite) ([]string, error) {
			for _, sub := range subs {
				if err := planparser.RewriteRefs(langtable.HubWithLanguages, s.plan, sub); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}
	}
	// approvalAfter runs steps on the plan directory and reports whether the plan is then approved.
	approvalAfter := func(steps ...func(planDir string) error) rewriteCall {
		return func(_ *testing.T, _ planparser.RenumberIO, s rewriteSite) ([]string, error) {
			for _, step := range steps {
				if err := step(s.plan); err != nil {
					return nil, err
				}
			}
			plan, err := planparser.ParsePlan(langtable.HubWithLanguages, s.plan)
			if err != nil {
				return nil, err
			}
			return []string{fmt.Sprintf("approved=%v", plan.Approved)}, nil
		}
	}
	amend := func(amendments ...planparser.Amendment) rewriteCall {
		return func(_ *testing.T, _ planparser.RenumberIO, s rewriteSite) ([]string, error) {
			for _, a := range amendments {
				if err := planparser.AppendAmendment(s.plan, a); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}
	}
	golden := func(t *testing.T) string { return goodPlanVariant(t, nil) }
	unapproved := func(t *testing.T) string {
		data, err := os.ReadFile(filepath.Join(goodPlanDir(), renumberOverview))
		if err != nil {
			t.Fatal(err)
		}
		return goodPlanVariant(t, map[string]string{renumberOverview: strings.Replace(string(data), "approved: true\n", "approved: false\n", 1)})
	}

	// internal/bar.go is canonicalized to internal/bar.go# at parse time, so the key is the canonical form.
	subs := map[string]string{
		"internal/foo#Old":      "internal/foo#Renamed",
		"plan:internal/foo#New": "internal/foo#Bound",
		"internal/bar.go#":      "internal/baz.go#",
	}
	const editBar = "**Edit:**\n- `internal/foo/bar.go`\n"
	const barCard = "# Card 1 — card1\n\n" + editBar + "**Intent:** placeholder.\n"
	barPlan := indexed("1 — card1 — placeholder", map[string]string{"01-card1.md": barCard})
	changeCard := func(planDir string) error {
		return os.WriteFile(filepath.Join(planDir, "01-card1.md"), []byte(barCard+"More.\n"), 0o644)
	}
	rewriteBar := func(planDir string) error {
		return planparser.RewriteRefs(langtable.HubWithLanguages, planDir, map[string]string{"internal/foo/bar.go#": "internal/foo/baz.go#"})
	}

	return []rewriteRow{
		{
			name: "rewrite: targets, uses and rename pairs, twice",
			plan: indexed("1 — card1 — placeholder", map[string]string{"01-card1.md": "# Card 1 — card1\n\n" +
				"**Rename:**\n- `internal/foo#Old` -> `plan:internal/foo#New`\n" +
				"**Uses:**\n- `internal/bar.go`\n" +
				"**Intent:** discusses internal/bar.go in prose, not as a bullet.\n"}),
			call: rewrite(subs, subs),
			changes: []fileChange{{file: "01-card1.md", edits: []string{
				"`internal/foo#Old` -> `plan:internal/foo#New`", "`internal/foo#Renamed` -> `internal/foo#Bound`",
				"- `internal/bar.go`", "- `internal/baz.go#`",
			}}},
		},
		{
			name: "rewrite: two cards spelling one ref differently",
			plan: indexed("1 — card1 — placeholder\n2 — card2 — placeholder", map[string]string{
				"01-card1.md": "# Card 1 — card1\n\n" + editBar + "**Intent:** placeholder.\n",
				"02-card2.md": "# Card 2 — card2\n\n" + editBar + "**Uses:**\n- `internal/foo#Bar`\n**Intent:** placeholder.\n",
			}),
			call: rewrite(map[string]string{"internal/foo/bar.go#": "internal/foo/baz.go#"}),
			changes: []fileChange{
				{file: "01-card1.md", edits: []string{"- `internal/foo/bar.go`", "- `internal/foo/baz.go#`"}},
				{file: "02-card2.md", edits: []string{"- `internal/foo/bar.go`", "- `internal/foo/baz.go#`"}},
			},
		},
		{name: "rewrite: nothing to substitute", plan: barPlan, call: rewrite(nil, map[string]string{"internal/none#Nothing": "internal/none#Something"})},
		{name: "rewrite: missing plan directory", plan: func(t *testing.T) string { return t.TempDir() }, call: rewrite(map[string]string{"a#B": "a#C"}), wantText: "planparser:"},
		{name: "approve: leaves the plan's files as they are", plan: unapproved, call: approvalAfter(planparser.RecordApproval), wantReport: []string{"approved=true"}},
		{
			name:       "approve: a changed card ends the approval",
			plan:       barPlan,
			call:       approvalAfter(planparser.RecordApproval, changeCard),
			changes:    []fileChange{{file: "01-card1.md", content: barCard + "More.\n"}},
			wantReport: []string{"approved=false"},
		},
		{
			name:       "approve: a rewrite of refs keeps the approval",
			plan:       barPlan,
			call:       approvalAfter(planparser.RecordApproval, rewriteBar),
			changes:    []fileChange{{file: "01-card1.md", edits: []string{"- `internal/foo/bar.go`", "- `internal/foo/baz.go#`"}}},
			wantReport: []string{"approved=true"},
		},
		{
			name:       "approve: a rewrite of refs approves no changed plan",
			plan:       barPlan,
			call:       approvalAfter(planparser.RecordApproval, changeCard, rewriteBar),
			changes:    []fileChange{{file: "01-card1.md", content: strings.Replace(barCard, "- `internal/foo/bar.go`", "- `internal/foo/baz.go#`", 1) + "More.\n"}},
			wantReport: []string{"approved=false"},
		},
		{name: "approve: carries the flag of an earlier build", plan: golden, call: approvalAfter(planparser.CarryFlag), wantReport: []string{"approved=true"}},
		{name: "approve: carries no flag that is false", plan: unapproved, call: approvalAfter(planparser.CarryFlag), wantReport: []string{"approved=false"}},
		{name: "approve: missing overview", plan: func(t *testing.T) string { return t.TempDir() }, call: approvalAfter(planparser.RecordApproval), wantText: "plan overview not found"},
		{
			name: "approve: no frontmatter",
			plan: func(t *testing.T) string {
				return writePlanFiles(t, map[string]string{renumberOverview: "# Plan: none\n\nNo fence anywhere.\n"})
			},
			call:     approvalAfter(planparser.RecordApproval),
			wantText: "missing required frontmatter",
		},
		{
			name: "amend: creates the file, then appends",
			plan: golden,
			call: amend(
				planparser.Amendment{Timestamp: "2026-09-06T10:00:00Z", Card: "1-only", OldGlyph: "plan:internal/foo#NewThing", NewGlyph: "internal/foo#NewThing", Tier: "syntactic", SHA: "abc123"},
				planparser.Amendment{Timestamp: "t2", Card: "2-b", OldGlyph: "o2", NewGlyph: "n2", Tier: "resolve", SHA: "sha2"},
			),
			changes: []fileChange{{file: planparser.AmendmentsFileName, content: "# Amendments\n" +
				"- Timestamp: 2026-09-06T10:00:00Z, Card: 1-only, OldGlyph: plan:internal/foo#NewThing, NewGlyph: internal/foo#NewThing, Tier: syntactic, SHA: abc123\n" +
				"- Timestamp: t2, Card: 2-b, OldGlyph: o2, NewGlyph: n2, Tier: resolve, SHA: sha2\n"}},
		},
		{
			name: "amend: unreadable amendments file",
			plan: golden,
			// A directory of the file's name cannot be read as a file, so the read fails other than as not-exist.
			prepare: func(t *testing.T, s rewriteSite) {
				if err := os.Mkdir(filepath.Join(s.plan, planparser.AmendmentsFileName), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			call:     amend(planparser.Amendment{}),
			wantText: "planparser:",
		},
	}
}

//testtiming:keep pins the per-card surface-lexeme rewrite across two cards
func TestPlanRewrites(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range slices.Concat(renumberRows(), faultRows(), refusalRows(), restoreRows(), refRows()) {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := rewriteSite{plan: tt.plan(t), journal: filepath.Join(t.TempDir(), "sub", renumberJournalName)}
			written := snapshot(t, s.plan)
			if tt.prepare != nil {
				tt.prepare(t, s)
			}
			before := snapshot(t, s.plan)
			var faults []*fault
			for _, f := range tt.faults {
				faults = append(faults, &f)
			}

			report, err := tt.call(t, faultyIO(faults...), s)

			refused := tt.wantErr != nil || tt.wantText != ""
			switch {
			case !refused && err != nil:
				t.Fatalf("call failed: %v", err)
			case refused && err == nil:
				t.Fatalf("call succeeded; want a refusal")
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Errorf("error = %v; want it to wrap %v", err, tt.wantErr)
			}
			if refused && !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("error = %q; want it to contain %q", err, tt.wantText)
			}
			if !slices.Equal(report, tt.wantReport) {
				t.Errorf("report = %q; want %q", report, tt.wantReport)
			}

			if _, err := os.Stat(s.journal); (err == nil) != tt.wantJournal {
				t.Errorf("journal stat = %v; want it kept: %v", err, tt.wantJournal)
			}
			if _, err := os.Stat(s.journal + ".tmp"); !refused && err == nil {
				t.Errorf("temporary journal left on disk")
			}
			if errors.Is(tt.wantErr, planparser.ErrRenumberReversalFailed) {
				return
			}
			want := applyChanges(before, tt.changes)
			if tt.restores {
				want = written
			}
			requireSameTree(t, want, snapshot(t, s.plan))
		})
	}
}
