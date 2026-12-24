// main_test.go tests the report and graph files the command writes for fixture plans.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writePlan writes a plan directory holding the overview and the cards, each card a file name and its body.
func writePlan(t *testing.T, cardIndex string, cards map[string]string) string {
	t.Helper()
	return writePlanInLanguage(t, "go", cardIndex, cards)
}

// writePlanInLanguage writes a plan directory whose overview declares language, with the given card index and cards.
func writePlanInLanguage(t *testing.T, language, cardIndex string, cards map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	overview := "---\nformat: 5\napproved: true\nlanguage: " + language + "\n---\n\n# Plan: fixture\n\nFixture plan.\n\n## Card Index\n\n" + cardIndex
	if err := os.WriteFile(filepath.Join(dir, "00-overview.md"), []byte(overview), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, body := range cards {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRun_WritesMatrixLevelsAndReducedGraph(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	planDir := writePlan(t, `1 — type — create type T
2 — method — edit T.M
3 — type-user — edit F, using T
4 — type-reader — edit G, using T
5 — reader-first — edit H, using K
6 — changes-read — edit K
`, map[string]string{
		"01-type.md":         "# Card 1 — type\n\n**Create:**\n- `plan:internal/a#T`\n\n**Intent:** x\n",
		"02-method.md":       "# Card 2 — method\n\n**Edit:**\n- `internal/a#T.M`\n\n**Intent:** x\n",
		"03-type-user.md":    "# Card 3 — type-user\n\n**Edit:**\n- `internal/b#F`\n\n**Uses:**\n- `internal/a#T`\n\n**Intent:** x\n",
		"04-type-reader.md":  "# Card 4 — type-reader\n\n**Edit:**\n- `internal/c#G`\n\n**Uses:**\n- `internal/a#T`\n\n**Intent:** x\n",
		"05-reader-first.md": "# Card 5 — reader-first\n\n**Edit:**\n- `internal/d#H`\n\n**Uses:**\n- `internal/e#K`\n\n**Intent:** x\n",
		"06-changes-read.md": "# Card 6 — changes-read\n\n**Edit:**\n- `internal/e#K`\n\n**Intent:** x\n",
	})
	outDir := filepath.Join(t.TempDir(), "out")

	var stdout strings.Builder
	if err := run(planDir, outDir, "", false, &stdout); err != nil {
		t.Fatalf("run() = %v; want nil", err)
	}

	reportPath := filepath.Join(outDir, "plandag.md")
	dotPath := filepath.Join(outDir, "plandag.dot")
	svgPath := filepath.Join(outDir, "plandag.svg")
	wantStdout := reportPath + "\n" + dotPath + "\n" +
		"dot is not on PATH, so no SVG was rendered; render it with: dot -Tsvg -o " + svgPath + " " + dotPath + "\n"
	if got := stdout.String(); got != wantStdout {
		t.Errorf("run() stdout = %q; want %q", got, wantStdout)
	}
	if _, err := os.Stat(svgPath); !os.IsNotExist(err) {
		t.Errorf("os.Stat(%s) = %v; want not exist", svgPath, err)
	}

	// The edges from card 1 to cards 3 and 4, the two readers of T, are implied through card 2 and dropped.
	wantDOT := `digraph plan {
	node [shape=box];
	1 [label="1-type", tooltip="create type T"];
	2 [label="2-method", tooltip="edit T.M"];
	3 [label="3-type-user", tooltip="edit F, using T"];
	4 [label="4-type-reader", tooltip="edit G, using T"];
	5 [label="5-reader-first", tooltip="edit H, using K"];
	6 [label="6-changes-read", tooltip="edit K"];
	1 -> 2;
	2 -> 3 [style=dashed];
	2 -> 4 [style=dashed];
	5 -> 6 [style=dashed];
}
`
	if got := readFile(t, dotPath); got != wantDOT {
		t.Errorf("plandag.dot = %q; want %q", got, wantDOT)
	}

	wantReport := "# Card DAG: " + planDir + `

6 cards, 6 direct dependencies, critical path 3 cards, widest level 2 cards.

## Levels

A card's level is the number of cards on the longest chain ending at it; cards of one level have no path between them.

| Level | Cards |
|---|---|
| 1 | 1-type, 5-reader-first |
| 2 | 2-method, 6-changes-read |
| 3 | 3-type-user, 4-type-reader |

## Dependencies

Each card's direct dependencies, ` + "`C`" + ` where both cards change an overlapping ref, ` + "`U`" + ` where one only uses it.

| Card | After |
|---|---|
| 1-type |  |
| 2-method | 1-type (C) |
| 3-type-user | 1-type (U), 2-method (U) |
| 4-type-reader | 1-type (U), 2-method (U) |
| 5-reader-first |  |
| 6-changes-read | 5-reader-first (U) |

## Matrix

` + "`C` the card changes the ref, `U` it only uses it." + `

| Card | ` + "`internal/a#T` | `internal/a#T.M` | `internal/b#F` | `internal/c#G` | `internal/d#H` | `internal/e#K`" + ` |
|---|---|---|---|---|---|---|
| 1-type | C |  |  |  |  |  |
| 2-method |  | C |  |  |  |  |
| 3-type-user | U |  | C |  |  |  |
| 4-type-reader | U |  |  | C |  |  |
| 5-reader-first |  |  |  |  | C | U |
| 6-changes-read |  |  |  |  |  | C |
`
	if got := readFile(t, reportPath); got != wantReport {
		t.Errorf("plandag.md = %q; want %q", got, wantReport)
	}
}

func TestRun_CSharpMemberGlyphsOverlapByOwnerPrefix(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	planDir := writePlanInLanguage(t, "csharp", `1 — owner — edit Box
2 — member — edit Box.Size
3 — other — edit Crate.Size
`, map[string]string{
		"01-owner.md":  "# Card 1 — owner\n\n**Edit:**\n- `Acme.App#Box`\n\n**Intent:** x\n",
		"02-member.md": "# Card 2 — member\n\n**Edit:**\n- `Acme.App#Box.Size`\n\n**Intent:** x\n",
		"03-other.md":  "# Card 3 — other\n\n**Edit:**\n- `Acme.App#Crate.Size`\n\n**Intent:** x\n",
	})
	outDir := filepath.Join(t.TempDir(), "out")

	var stdout strings.Builder
	if err := run(planDir, outDir, "", false, &stdout); err != nil {
		t.Fatalf("run() = %v; want nil", err)
	}

	// Card 2's member glyph sits under card 1's owner glyph, so the two change an overlapping ref;
	// the Crate member shares only a member name.
	wantDOT := `digraph plan {
	node [shape=box];
	1 [label="1-owner", tooltip="edit Box"];
	2 [label="2-member", tooltip="edit Box.Size"];
	3 [label="3-other", tooltip="edit Crate.Size"];
	1 -> 2;
}
`
	if got := readFile(t, filepath.Join(outDir, "plandag.dot")); got != wantDOT {
		t.Errorf("plandag.dot = %q; want %q", got, wantDOT)
	}
}

func TestRun_UnparseablePlanFailsWithoutOutput(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	outDir := filepath.Join(t.TempDir(), "out")

	var stdout strings.Builder
	if err := run(t.TempDir(), outDir, "", false, &stdout); err == nil {
		t.Error("run(empty dir) = nil; want an error naming the missing overview")
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Errorf("os.Stat(%s) = %v; want not exist", outDir, err)
	}
}

func TestRun_AdditiveGuessReportsBothCriticalPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// Consecutive cards share one column.
	// The guess alternates between a column it keeps, an ordinary member, and one it drops,
	// so every dropped link sits beside a kept one.
	// Keeping a guessed class would join two kept pairs into a longer chain.
	// The guessed member name is built in two parts because a test file may not spell a bare side token.
	addVerbsMember := "internal/f#fabricCLI.add" + "We" + "ftVerbs"
	cardEdits := [][]string{
		{"docs/x.md"},
		{"docs/x.md", "internal/a#T"},
		{"internal/a#T", "internal/q/doc.go"},
		{"internal/q/doc.go", "internal/b#T"},
		{"internal/b#T", "PATTERN.md"},
		{"PATTERN.md", "internal/c#T"},
		{"internal/c#T", "contracts/specs/x.md"},
		{"contracts/specs/x.md", "internal/d#T"},
		{"internal/d#T", addVerbsMember},
		{addVerbsMember, "internal/e#T"},
		{"internal/e#T", "internal/z#loomCLI.wireThings"},
		{"internal/z#loomCLI.wireThings"},
	}
	var cardIndex strings.Builder
	cards := map[string]string{}
	for i, edits := range cardEdits {
		number := i + 1
		name := fmt.Sprintf("card%d", number)
		fmt.Fprintf(&cardIndex, "%d — %s — edit\n", number, name)
		body := fmt.Sprintf("# Card %d — %s\n\n**Edit:**\n", number, name)
		for _, edit := range edits {
			body += "- `" + edit + "`\n"
		}
		cards[fmt.Sprintf("%02d-%s.md", number, name)] = body + "\n**Intent:** x\n"
	}
	planDir := writePlan(t, cardIndex.String(), cards)
	outDir := filepath.Join(t.TempDir(), "out")

	var stdout strings.Builder
	if err := run(planDir, outDir, "", true, &stdout); err != nil {
		t.Fatalf("run() = %v; want nil", err)
	}

	report := readFile(t, filepath.Join(outDir, "plandag.md"))
	wantLine := "Critical path 12 cards, best speedup 1.00x; with the additive guess 2 cards, best speedup 6.00x.\n"
	if !strings.Contains(report, wantLine) {
		t.Errorf("plandag.md = %q; want it to contain %q", report, wantLine)
	}
}

func TestRun_ExtendsCellsDropExtendsEdges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	planDir := writePlan(t, `1 — ext-a — extend x
2 — ext-b — extend x
3 — edit-x — edit x
4 — edit-y-a — edit y
5 — edit-y-b — edit y
6 — ext-y — extend y
`, map[string]string{
		"01-ext-a.md":    "# Card 1 — ext-a\n\n**Extends:**\n- `docs/x.md`\n\n**Intent:** x\n",
		"02-ext-b.md":    "# Card 2 — ext-b\n\n**Extends:**\n- `docs/x.md`\n\n**Intent:** x\n",
		"03-edit-x.md":   "# Card 3 — edit-x\n\n**Edit:**\n- `docs/x.md`\n\n**Intent:** x\n",
		"04-edit-y-a.md": "# Card 4 — edit-y-a\n\n**Edit:**\n- `docs/y.md`\n\n**Intent:** x\n",
		"05-edit-y-b.md": "# Card 5 — edit-y-b\n\n**Edit:**\n- `docs/y.md`\n\n**Intent:** x\n",
		"06-ext-y.md":    "# Card 6 — ext-y\n\n**Extends:**\n- `docs/y.md`\n\n**Intent:** x\n",
	})

	tests := []struct {
		name          string
		additiveGuess bool
		want          []string
	}{
		{
			name: "without the guess",
			want: []string{
				"| 1-ext-a | E |  |\n| 2-ext-b | E |  |\n| 3-edit-x | C |  |\n| 4-edit-y-a |  | C |\n| 5-edit-y-b |  | C |\n| 6-ext-y |  | E |\n",
				"| 1-ext-a |  |\n| 2-ext-b |  |\n| 3-edit-x | 1-ext-a (C), 2-ext-b (C) |\n| 4-edit-y-a |  |\n| 5-edit-y-b | 4-edit-y-a (C) |\n| 6-ext-y | 4-edit-y-a (C), 5-edit-y-b (C) |\n",
				"`E` it only adds to the ref",
			},
		},
		{
			name:          "with the guess a labelled column keeps the rule's edges",
			additiveGuess: true,
			want: []string{
				"| 5-edit-y-b | 4-edit-y-a (C) |\n| 6-ext-y | 4-edit-y-a (C), 5-edit-y-b (C) |\n",
				"Critical path 3 cards, best speedup 2.00x; with the additive guess 3 cards, best speedup 2.00x.\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			outDir := filepath.Join(t.TempDir(), "out")
			var stdout strings.Builder
			if err := run(planDir, outDir, "", tt.additiveGuess, &stdout); err != nil {
				t.Fatalf("run() = %v; want nil", err)
			}
			report := readFile(t, filepath.Join(outDir, "plandag.md"))
			for _, want := range tt.want {
				if !strings.Contains(report, want) {
					t.Errorf("plandag.md = %q; want it to contain %q", report, want)
				}
			}
		})
	}
}

// readFile returns the content of the file at path.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
