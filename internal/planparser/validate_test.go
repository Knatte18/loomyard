// validate_test.go covers the format-5 checks of Validate and ValidateFormat.
// The check IDs are the distinct ValidationError.Check values in contracts/specs/loom-plan-checks-spec.md.
// The golden happy-path test reuses the golden fixture under testdata/goodplan.
// It materializes exactly the paths its checked entries name, under a hermetic t.TempDir() worktree root.
// Three paths stay absent on purpose, which proves their exemptions positively rather than by omission.
// The Custom card's path-shaped target is internal/output/emit.go.
// The post-rename side of the Rename pair is internal/boardengine/rowsjson.go.
// Card 2's Create-group target is internal/boardcli/list_json_test.go.
// With those absent, the whole Validate run returns zero findings.
// The findings table runs plans that vary from the golden one, each row asserting one check's findings.

package planparser_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// validCard returns a fully well-formed format-4 Card at position number with slug.
// It has Type Edit, exactly one recognized type label, and a single path-shaped Targets entry.
// Its single TargetGroups entry mirrors that Edit label and carries its own Refs.
// It has a present-but-empty Uses:, a non-empty Intent:, and a non-empty one-line ImpactSummary:.
// It has no retired labels and no malformed Rename bullets, and its Commit: has a correct prefix.
// A test starts from this baseline and mutates only the field its check cares about.
func validCard(number int, slug string) planparser.Card {
	targets := []string{fmt.Sprintf("pkg/card%d.go", number)}
	return planparser.Card{
		Number:           number,
		Slug:             slug,
		Title:            slug,
		TypeLabelCount:   1,
		Targets:          targets,
		TargetGroups:     []planparser.TargetGroup{{Type: planparser.CardTypeEdit, Refs: targets}},
		HasUses:          true,
		Uses:             []string{},
		HasIntent:        true,
		Intent:           "intent for " + slug,
		HasImpactSummary: true,
		ImpactSummary:    "impact for " + slug,
		Commit:           fmt.Sprintf("%d: %s", number, slug),
	}
}

// cardOfType returns a well-formed format-4 Card at number with slug.
// Its Targets and single-entry TargetGroups agree on typ and refs.
// Reassigning Targets on an already-returned Card does not update its separately-held TargetGroups entry,
// so this is how a fixture whose type differs from validCard's is built.
func cardOfType(number int, slug string, typ planparser.CardType, refs []string) planparser.Card {
	card := validCard(number, slug)
	card.Targets = refs
	card.TargetGroups = []planparser.TargetGroup{{Type: typ, Refs: refs}}
	return card
}

// countFor returns how many of findings carry the given Check name.
// Tests assert on this count rather than on exact Detail text: Detail is for humans, Check is the stable contract.
func countFor(findings []planparser.ValidationError, check string) int {
	n := 0
	for _, f := range findings {
		if f.Check == check {
			n++
		}
	}
	return n
}

// materializeFiles writes an empty placeholder file at each of paths under root.
// It creates parent directories as needed, and it supplies the files a path-missing fixture must find on disk.
func materializeFiles(t *testing.T, root string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("materialize %s: mkdir: %v", p, err)
		}
		if err := os.WriteFile(full, []byte("placeholder\n"), 0o644); err != nil {
			t.Fatalf("materialize %s: write: %v", p, err)
		}
	}
}

// TestValidate_GoldenFixture_ZeroFindings round-trips the format-4 golden fixture through Validate.
// The fixture lives in testdata/goodplan.
// It materializes the paths the fixture's checked entries name under a t.TempDir() worktree root.
// It leaves out the Custom card's path-shaped target and the Rename pair's post-rename side.
// It also leaves out card 2's own Create-group target.
// Zero findings means every check passes on the happy path, including card 2's multi-label Edit-plus-Create shape.
func TestValidate_GoldenFixture_ZeroFindings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	plan, err := planparser.ParsePlan(goodPlanDir())
	if err != nil {
		t.Fatalf("ParsePlan(%q) error = %v; want nil", goodPlanDir(), err)
	}

	root := t.TempDir()
	materializeFiles(t, root,
		"internal/boardcli/list.go",          // card 3's Uses
		"internal/output/envelope.go",        // card 2's Uses
		"internal/boardengine/legacyrows.go", // card 4's target
		"internal/boardengine/rows.go",       // card 5's Rename pair pre-rename (Old) side
		"cmd/lym/helppins.go",                // card 6's target
		"internal/boardcli/doc.go",           // card 7's first target
		"docs/boardcli-json.md",              // card 7's second target
		// These three paths are left out on purpose.
		// internal/output/emit.go is card 3's own Custom target, which is exempt.
		// internal/boardengine/rowsjson.go is card 5's Rename New side, which is never checked.
		// internal/boardcli/list_json_test.go is card 2's own Create-group target, which is exempt.
	)

	findings := planparser.Validate(plan, root)
	if len(findings) != 0 {
		t.Errorf("Validate(goldenFixture, materializedRoot) = %+v; want zero findings", findings)
	}
}

// findingRow is one plan variant of the golden fixture and the findings of one check it must earn.
type findingRow struct {
	name  string
	check string
	// overview holds old and new string pairs applied to the golden overview.
	overview []string
	// files replace files of the golden plan directory; an empty text removes the file.
	files []planFile
	// disk lists worktree files beside the ones the golden plan names.
	disk []string
	// adjust sets what a plan's files cannot spell on the parsed plan.
	adjust     func(plan *planparser.Plan)
	formatOnly bool
	// want holds the card id of each finding of check, empty for a plan-level finding.
	want []string
	// refs, when set, holds the Ref of each finding of check.
	refs []string
	// detail and lacks are substrings every finding of check must and must not carry.
	detail []string
	lacks  []string
	// silent lists further checks that must report nothing.
	silent []string
	// sequence, when set, is the Check of every finding in order.
	sequence []string
}

// planFile is one file of a plan directory.
type planFile struct{ name, text string }

const (
	// firstCardID is the finding id of the golden plan's first card.
	firstCardID = "1-json-row-type"
	intentLine  = "**Intent:** placeholder.\n"
	summaryLine = "**ImpactSummary:** placeholder.\n"
)

// goldenSlugs are the card slugs of the golden plan in card order.
var goldenSlugs = []string{"json-row-type", "json-flag", "json-emission", "legacy-rows-delete", "rowmapper-rename", "helppins-move", "json-docs"}

// cardFile returns the card file of number and slug holding body.
func cardFile(number int, slug string, body ...string) planFile {
	return planFile{
		name: fmt.Sprintf("%02d-%s.md", number, slug),
		text: fmt.Sprintf("# Card %d — %s\n\n", number, slug) + strings.Join(body, ""),
	}
}

// goldenCard returns a replacement for the golden plan's card number.
func goldenCard(number int, body ...string) planFile {
	return cardFile(number, goldenSlugs[number-1], body...)
}

// first returns the replacement of the golden plan's first card alone.
func first(body ...string) []planFile {
	return []planFile{goldenCard(1, body...)}
}

// group returns a type or field label with one backticked bullet per ref.
func group(label string, refs ...string) string {
	text := "**" + label + ":**\n"
	for _, ref := range refs {
		text += "- `" + ref + "`\n"
	}
	return text
}

// arrow joins the two sides of an arrow bullet, to be passed to group as one ref.
func arrow(from, to string) string {
	return from + "` -> `" + to
}

// editCard is a well-formed Edit card body over refs.
func editCard(refs ...string) string {
	return group("Edit", refs...) + intentLine + summaryLine
}

// renameBody is a well-formed Rename card body over one pair.
func renameBody(from, to string) string {
	return group("Rename", arrow(from, to)) + intentLine
}

// verifying is a well-formed Create card body carrying the Verify value command.
func verifying(command string) string {
	return group("Create", "internal/boardcli#RowJSON") + intentLine + "**Verify:** " + command + "\n"
}

// indexedPlan replaces the golden plan's cards with cards of slug "a" holding bodies, numbered by numbers.
// frontmatter is added to the overview's frontmatter.
func indexedPlan(frontmatter string, numbers []int, bodies ...string) []planFile {
	index := ""
	var files []planFile
	for i, slug := range goldenSlugs {
		files = append(files, planFile{name: fmt.Sprintf("%02d-%s.md", i+1, slug)})
	}
	for i, number := range numbers {
		index += fmt.Sprintf("%d — a — card\n", number)
		files = append(files, cardFile(number, "a", bodies[i]))
	}
	overview := "---\nformat: 5\napproved: true\n" + frontmatter + "---\n\n# Plan: variant\n\nFraming.\n\n## Card Index\n\n" + index
	return append(files, planFile{name: "00-overview.md", text: overview})
}

// underLanguage is the overview replacement that gives the golden plan another language.
func underLanguage(language string) []string {
	return []string{"language: go", "language: " + language}
}

// frontmatterRows covers the overview, index, language and card-file checks.
func frontmatterRows() []findingRow {
	mismatch := func(name, language string, want []string, targets ...string) findingRow {
		return findingRow{
			name: name, check: "plan-language-mismatch", want: want,
			files:  indexedPlan("language: "+language+"\n", []int{1}, editCard(targets...)),
			detail: []string{"language:", "language: none"},
		}
	}
	return []findingRow{
		{name: "format 3", check: "format-unrecognized", overview: []string{"format: 5", "format: 3"}, want: []string{""}},
		{
			name: "format-unrecognized comes before plan-unapproved and both before card findings", check: "plan-unapproved",
			overview: []string{"format: 5", "format: 3", "approved: true", "approved: false"},
			files:    first(intentLine), want: []string{""},
			sequence: []string{"format-unrecognized", "plan-unapproved", "card-type-missing"},
		},
		{name: "ValidateFormat never reports approval", check: "plan-unapproved", overview: []string{"approved: true", "approved: false"}, formatOnly: true},

		{
			name: "an unrecognized language silences the alphabet-gated checks", check: "plan-language-unrecognized",
			overview: underLanguage("cobol"), files: first(editCard("boardcli.RowJSON", "//internal/boardcli")),
			want: []string{""}, silent: []string{"bare-symbol-target", "directory-target"},
		},
		{name: "csharp is a language", check: "plan-language-unrecognized", overview: underLanguage("csharp")},
		{name: "none is a language", check: "plan-language-unrecognized", overview: underLanguage("none")},
		{name: "an absent language is go", check: "plan-language-unrecognized", overview: []string{"language: go\n", ""}},

		mismatch("go with only a .cs file", "go", []string{""}, "//src/Foo.cs"),
		mismatch("go with a .go and a .cs file", "go", nil, "//a.go", "//src/Foo.cs"),
		mismatch("a member glyph may name the plan's own code", "go", nil, "internal/x#Foo", "//src/Foo.cs"),
		mismatch("a go package self glyph is own code", "go", nil, "internal/x#", "//src/Foo.cs"),
		mismatch("none has no files of its own", "none", nil, "//src/Foo.cs"),

		{
			name: "a gap in the Card Index", check: "index-file-mismatch",
			overview: []string{"7 — json-docs", "8 — json-docs"},
			files:    []planFile{{name: "07-json-docs.md"}, cardFile(8, "json-docs", editCard("doc.go"))},
			want:     []string{"8-json-docs"},
		},
		{
			name: "an unlistable plan directory is a finding, not silence", check: "index-file-mismatch",
			adjust: func(plan *planparser.Plan) { plan.Dir = filepath.Join(plan.Dir, "gone") },
			want:   []string{""},
		},
		{
			name: "amendment and lens review files are no cards", check: "index-file-mismatch",
			files: []planFile{
				{planparser.AmendmentsFileName, "# Amendments\n"},
				{planparser.LensReviewFileName, "# Lens review\n"},
				{"lens-review.lens-pattern-fit.md", "# Lens review\n"},
			},
		},
		{name: "numbering from first_card", check: "index-file-mismatch", files: indexedPlan("first_card: 7\n", []int{7, 8}, editCard("a.go"), editCard("b.go"))},
		{
			name: "a gap after first_card", check: "index-file-mismatch",
			files: indexedPlan("first_card: 7\n", []int{7, 9}, editCard("a.go"), editCard("b.go")),
			want:  []string{"9-a"},
		},
		{
			name: "an invalid first_card", check: "index-file-mismatch",
			files: indexedPlan("first_card: 0\n", []int{1}, editCard("a.go")),
			want:  []string{""},
		},
		{
			name: "a card heading with another number", check: "card-numbering",
			files: []planFile{{"01-json-row-type.md", "# Card 2 — json-row-type\n\n" + editCard("a.go")}},
			want:  []string{firstCardID},
		},
	}
}

// cardFieldRows covers the checks of a card's own labels and fields.
func cardFieldRows() []findingRow {
	const uses = "//internal/output/envelope.go"
	empty := func(name string, body ...string) findingRow {
		return findingRow{name: name, check: "card-field-empty", files: first(body...), want: []string{firstCardID}}
	}
	emptyGroup := empty("an empty Create group beside a populated Edit group", editCard("a.go"), group("Create"))
	emptyGroup.detail = []string{"**Create:**"}

	// entryLine returns an entry line whose rule text is exactly length runes of filler.
	entryLine := func(length int, filler string) string {
		return "- `PATTERN-x` — " + strings.Repeat(filler, length)
	}
	limit := pattern.MaxEntryTextChars
	longName := "PATTERN-x" + strings.Repeat("n", 60)
	entries := func(name, text string, length int) findingRow {
		row := findingRow{name: name, check: "pattern-entry-line-cap", formatOnly: true, files: first(group("Create", "internal/boardcli#RowJSON"), intentLine, "\n", text)}
		if length > 0 {
			row.want = []string{firstCardID}
			row.detail = []string{fmt.Sprintf("rule text at %d", length), "`PATTERN-x`", fmt.Sprintf("over the %d cap", limit)}
		}
		return row
	}

	return []findingRow{
		{name: "no type label", check: "card-type-missing", files: first(intentLine), want: []string{firstCardID}},
		{
			name: "two Custom groups beside an Edit group are one finding", check: "card-custom-not-alone",
			files: first(group("Custom", "a.go"), group("Custom", "b.go"), editCard("c.go")),
			want:  []string{firstCardID},
		},
		{name: "two Custom groups alone", check: "card-custom-not-alone", files: first(group("Custom", "a.go"), group("Custom", "b.go"), intentLine)},
		{
			name: "two retired labels", check: "card-retired-label",
			files: first(editCard("a.go"), "**Context:**\n**verify:**\n"),
			want:  []string{firstCardID, firstCardID},
		},
		{name: "a Custom card's absolute path", check: "card-path-malformed", files: first(group("Custom", "/abs/path.go"), intentLine), want: []string{firstCardID}},
		{name: "a symbol is no path", check: "card-path-malformed", files: first(editCard("..BadSymbol"))},

		{name: "a Custom card with no Intent", check: "card-missing-field", files: first(group("Custom", "a.go")), want: []string{firstCardID}},
		{
			name: "a Create-plus-Edit card with no ImpactSummary", check: "card-missing-field",
			files: first(group("Create", "a.go"), group("Edit", "b.go"), intentLine),
			want:  []string{firstCardID},
		},
		emptyGroup,
		empty("a type label with no targets", group("Edit"), "**Uses:**\n- `"+uses+"`\n", intentLine, summaryLine),
		empty("an empty Uses", editCard("a.go"), group("Uses")),
		empty("an empty After", editCard("a.go"), group("After")),
		empty("an empty Intent", group("Edit", "a.go"), "**Intent:**\n", summaryLine),
		empty("an empty ImpactSummary", group("Edit", "a.go"), intentLine, "**ImpactSummary:**\n"),
		{
			name: "a Custom card's target in its own Uses", check: "card-field-overlap",
			files: first(group("Custom", "shared.go"), group("Uses", "shared.go"), intentLine),
			want:  []string{firstCardID},
		},
		{
			name: "a second ImpactSummary line", check: "impact-summary-multiline",
			files: first(editCard("a.go"), "an unwanted second line\n"),
			want:  []string{firstCardID},
		},
		{
			name: "a Custom card's wrong Commit prefix", check: "commit-subject-mismatch",
			files: first(group("Custom", "a.go"), intentLine, "**Commit:** `2: wrong prefix`\n"),
			want:  []string{firstCardID},
		},

		entries("one rune over the cap", "```\n"+entryLine(limit+1, "x")+"\n```\n", limit+1),
		entries("exactly the cap", "```\n"+entryLine(limit, "x")+"\n```\n", 0),
		entries("at the cap behind a long name, marker and link", "```\n- `"+longName+"` — "+strings.Repeat("x", limit)+" (test) — [background](pattern/"+longName+".md)\n```\n", 0),
		entries("multibyte runes under the rune cap", "```\n"+entryLine(limit, "é")+"\n```\n", 0),
		entries("over the cap outside a fence", entryLine(limit+1, "x")+"\n", 0),
		entries("a fence with an info string", "```markdown\n"+entryLine(limit+1, "x")+"\n```\n", limit+1),
		entries("an unclosed fence", "```\n"+entryLine(limit+1, "x")+"\n", limit+1),
		entries("only the second fenced block is over", "```\nshort\n```\n"+entryLine(limit+5, "x")+"\n```\n"+entryLine(limit+2, "x")+"\n```\n", limit+2),
	}
}

// refShapeRows covers the checks of a ref's shape and of the paths it names.
func refShapeRows() []findingRow {
	silent := func(name, check string, body ...string) findingRow {
		return findingRow{name: name, check: check, files: first(body...)}
	}
	firing := func(name, check string, body ...string) findingRow {
		return findingRow{name: name, check: check, files: first(body...), want: []string{firstCardID}}
	}
	underNone := func(row findingRow) findingRow {
		row.overview = underLanguage("none")
		return row
	}
	redundant := func(name string, want []string, body ...string) findingRow {
		row := silent(name, "redundant-package-target", body...)
		row.refs = want
		for range want {
			row.want = append(row.want, firstCardID)
		}
		return row
	}
	resign := func(name, target string) findingRow {
		row := firing(name, "resign-not-member", editCard(arrow(target, "func Thing(count int)")))
		row.refs = []string{target}
		return row
	}

	namespace := resign("a namespace self glyph re-signed", "Glyphchain.Sharp#")
	namespace.overview = underLanguage("csharp")
	namespace.detail = []string{"a namespace self glyph"}

	directory := firing("an extensionless slashed path", "directory-target", editCard("//internal/foo/Makefile"))
	directory.detail = []string{`"internal/foo/Makefile#"`, "file self glyph"}

	csharpGlyph := firing("a C# member glyph under go", "glyph-malformed", editCard("Glyphchain.Sharp#Renderer.Draw(int)"))
	csharpGlyph.detail = []string{"`language: csharp`"}

	csharpProsa := firing("csharp Prosa admits self glyphs only", "prosa-symbol-target",
		group("Prosa", "src/Foo.cs#", "Glyphchain.Sharp#", "Glyphchain.Sharp#Renderer.Title"), intentLine)
	csharpProsa.overview = underLanguage("csharp")

	slashedCsharp := firing("a slashed member glyph no alphabet takes", "glyph-malformed", editCard("a/b#Draw(int)"))
	slashedCsharp.overview = underLanguage("csharp")
	// The golden plan's other cards hold Go glyphs, which are malformed under csharp too.
	slashedCsharp.adjust = func(plan *planparser.Plan) { plan.Cards = plan.Cards[:1] }

	doubled := firing("a doubled hash is this check's alone", "glyph-malformed", editCard("internal/foo#Bar#extra"))
	doubled.silent = []string{"bare-symbol-target", "directory-target", "card-path-malformed", "path-missing"}

	pathMissing := func(name string, detail []string, body ...string) findingRow {
		row := firing(name, "path-missing", body...)
		row.detail = detail
		return row
	}
	remedy := `spell it as "`
	remedied := pathMissing("a root-relative self glyph names the remedy", []string{remedy}, editCard("doc.go#"))
	unremedied := pathMissing("no remedy when the joined path is missing too", nil, editCard("nothing.md#"))
	unremedied.lacks = []string{remedy}
	pathShaped := pathMissing("no remedy for a path-shaped ref", nil, editCard("//sub/dir"))
	pathShaped.lacks = []string{remedy}
	pathShaped.disk = []string{"internal/boardcli/sub/dir"}

	csharpRoot := silent("csharp: a slash-free self glyph has no path to check", "path-missing", editCard("README.md#"))
	csharpRoot.overview = underLanguage("csharp")

	return []findingRow{
		firing("a bare symbol", "bare-symbol-target", editCard("pkg.Symbol")),
		underNone(silent("a bare symbol under none", "bare-symbol-target", editCard("pkg.Symbol"))),
		directory,
		silent("a slash-free extensionless name", "directory-target", editCard("//Makefile")),
		underNone(silent("a directory under none", "directory-target", editCard("//internal/foo"))),
		doubled,
		csharpGlyph,
		slashedCsharp,
		underNone(silent("a malformed glyph under none", "glyph-malformed", editCard("internal/foo#Bar#extra"))),

		silent("a unit self glyph Prosa target", "prosa-symbol-target", group("Prosa", "internal/boardcli#"), intentLine),
		firing("only the Prosa group's symbol is flagged", "prosa-symbol-target",
			group("Edit", "pkg.EditSymbol"), group("Prosa", "internal/foo#ProsaMember"), intentLine, summaryLine),
		csharpProsa,
		underNone(silent("a Prosa path under none", "prosa-symbol-target", group("Prosa", "//doc.go"), intentLine)),
		underNone(firing("a Prosa symbol under none", "prosa-symbol-target", group("Prosa", "pkg.Symbol"), intentLine)),

		pathMissing("an absent Edit path is reported, not the Create path before it", []string{"missing-edit.go"},
			group("Create", "//missing-create.go"), editCard("//missing-edit.go")),
		{
			name: "one absent Old side of two Rename groups", check: "path-missing",
			files: first(group("Rename", arrow("//missing-old.go", "//missing-new.go")), group("Rename", arrow("//present-old.go", "//present-new.go")), intentLine),
			disk:  []string{"present-old.go"}, want: []string{firstCardID},
		},
		firing("a Custom card's Uses but not its targets", "path-missing", group("Custom", "//missing-target.go"), group("Uses", "//missing-uses.go"), intentLine),
		remedied,
		unremedied,
		pathShaped,
		{
			name: "a Create target or Rename destination of any card satisfies a path", check: "path-missing",
			files: []planFile{
				goldenCard(1, group("Create", "//new-file.go"), intentLine),
				goldenCard(2, editCard("//new-file.go"), group("Uses", "//internal/boardengine/rowsjson.go")),
			},
		},
		silent("a unit self glyph of a package on disk", "path-missing", editCard("internal/boardcli#")),
		csharpRoot,
		underNone(silent("a glyph under none", "path-missing", editCard("internal/foo/missing.go#"))),

		redundant("each contained member is one finding", []string{"pkg/a#One", "pkg/a#Two"}, editCard("pkg/a#", "pkg/a#One", "pkg/a#Two", "pkg/a#One")),
		redundant("a file of the package", []string{"pkg/a/file.go#"}, editCard("pkg/a#", "pkg/a/file.go#")),
		redundant("a handle of the package", []string{"plan:pkg/a#Fresh"}, editCard("pkg/a#", "plan:pkg/a#Fresh")),
		redundant("another unit", nil, editCard("pkg/a#", "pkg/b#Thing", "pkg/a/sub/file.go#")),
		{
			name: "the member on a different card", check: "redundant-package-target",
			files: []planFile{goldenCard(1, editCard("pkg/a#")), goldenCard(2, editCard("pkg/a#Thing"))},
		},
		{
			name: "a rename handle belongs to the old glyph's unit, which is flagged", check: "redundant-package-target",
			files: []planFile{goldenCard(1, renameBody("pkg/a#Old", "plan:pkg/b#Moved")), goldenCard(2, editCard("pkg/a#", "plan:pkg/b#Moved"))},
			want:  []string{"2-json-flag"}, refs: []string{"plan:pkg/b#Moved"},
		},
		{
			name: "a rename handle leaves the draft unit clean", check: "redundant-package-target",
			files: []planFile{goldenCard(1, renameBody("pkg/a#Old", "plan:pkg/b#Moved")), goldenCard(2, editCard("pkg/b#", "plan:pkg/b#Moved"))},
		},
		underNone(redundant("none has no packages", nil, editCard("pkg/a#", "pkg/a#Thing"))),
		{
			name: "a namespace self glyph is no package", check: "redundant-package-target",
			overview: underLanguage("csharp"), files: first(editCard("Glyphchain.Sharp#", "Glyphchain.Sharp#Renderer.Title")),
		},

		namespace,
		resign("a file self glyph re-signed", "pkg/a/file.go#"),
		resign("a package self glyph re-signed", "pkg/a#"),
		resign("a handle re-signed", "plan:pkg/a#Thing"),
		silent("a member glyph re-signed", "resign-not-member", editCard(arrow("pkg/a#Thing", "func Thing(count int)"))),
		silent("a malformed glyph is left to glyph-malformed", "resign-not-member", editCard(arrow("pkg/a##Thing", "func Thing(count int)"))),
		underNone(silent("a path re-signed under none", "resign-not-member", editCard(arrow("pkg/a/file.go", "func Thing(count int)")))),
	}
}

// handleAndRenameRows covers the handle and rename checks.
func handleAndRenameRows() []findingRow {
	const handle = "plan:internal/foo#NewThing"
	declaring := group("Create", arrow(handle, "func NewThing() *Thing")) + intentLine
	using := editCard("a.go") + group("Uses", handle)

	pair := func(name, check, from, to string) findingRow {
		return findingRow{name: name, check: check, files: first(renameBody(from, to)), want: []string{firstCardID}}
	}
	selfOld := pair("a self glyph old side with a handle new side", "rename-from-not-glyph", "internal/foo/old.go#", handle)
	selfOld.silent = []string{"rename-to-not-handle"}

	leaves := func(name, language string, findings int, tests []string, testPairs ...string) findingRow {
		body := renameBody("internal/foo#Old", "plan:internal/foo#New")
		if len(testPairs) > 0 {
			body = group("Rename", append([]string{arrow("internal/foo#Old", "plan:internal/foo#New")}, testPairs...)...) + intentLine
		}
		row := findingRow{
			name: name, check: "rename-leaves-test", overview: underLanguage(language),
			files: []planFile{goldenCard(1, body), goldenCard(2, editCard(tests...))},
		}
		for range findings {
			row.want = append(row.want, firstCardID)
		}
		return row
	}

	namespacePair := func(name, language string, want []string, files ...planFile) findingRow {
		return findingRow{
			name: name, check: "rename-namespace-pair", overview: underLanguage(language), files: files,
			disk: []string{"Program.cs"}, want: want,
		}
	}
	refused := namespacePair("a namespace pair is refused", "csharp", []string{firstCardID}, goldenCard(1, renameBody("Glyphchain.Sharp#", "Glyphchain.Core#")))
	refused.detail = []string{"Edit cards", "root file", "move the pair to a card after it"}

	return []findingRow{
		{name: "a handle with no declaration", check: "handle-dangling", files: first(using), want: []string{firstCardID}},
		{name: "handle checks run under none", check: "handle-dangling", overview: underLanguage("none"), files: first(using), want: []string{firstCardID}},
		{
			name: "a Rename to-side declares a handle", check: "handle-dangling",
			files: []planFile{goldenCard(1, renameBody("internal/foo#Old", handle)), goldenCard(2, using)},
		},
		{
			name: "one handle declared twice", check: "handle-collision",
			files: []planFile{goldenCard(1, declaring), goldenCard(2, declaring)}, want: []string{""},
		},
		{
			name: "a Create and a Rename to-side claiming one handle", check: "handle-collision",
			files: []planFile{goldenCard(1, declaring), goldenCard(2, renameBody("internal/bar#OldThing", handle))}, want: []string{""},
		},
		{name: "a malformed Create arrow", check: "handle-malformed", files: first(group("Create", "this bullet has -> an arrow"), intentLine), want: []string{firstCardID}},
		{name: "a handle naming no unit", check: "handle-malformed", files: first(editCard("a.go"), group("Uses", "plan:noUnitAtAll")), want: []string{firstCardID}},

		{
			name: "two Rename bullets with no arrow", check: "rename-format",
			files: first(group("Rename", "this bullet has no arrow", "neither does this one"), intentLine),
			want:  []string{firstCardID, firstCardID},
		},
		pair("a path-shaped new side", "rename-to-not-handle", "internal/foo#OldThing", "//internal/nested/dir"),
		pair("a path-shaped old side", "rename-from-not-glyph", "//internal/nested/dir", handle),
		selfOld,
		{name: "pair shapes are not read under none", check: "rename-to-not-handle", overview: underLanguage("none"), files: first(renameBody("package.OldThing", "internal/foo#NewThing")), silent: []string{"rename-from-not-glyph"}},
		{name: "a Rename card with no mechanic section", check: "rename-mechanic-missing", overview: []string{"## Rename mechanic", "## Notes"}, want: []string{""}},
		{
			name: "no Rename card needs no mechanic section", check: "rename-mechanic-missing",
			overview: []string{"## Rename mechanic", "## Notes"}, files: []planFile{goldenCard(5, editCard("a.go"))},
		},

		leaves("a test named after the renamed symbol and its case", "go", 2, []string{"internal/foo#TestOld_Empty", "internal/foo#TestOld"}),
		{
			name: "a method test named after the type and method", check: "rename-leaves-test",
			files: []planFile{goldenCard(1, renameBody("internal/foo#Cache.Get", "plan:internal/foo#Cache.Fetch")), goldenCard(2, editCard("internal/foo#TestCache_Get"))},
			want:  []string{firstCardID},
		},
		leaves("a test of a longer name", "go", 0, []string{"internal/foo#TestOldest"}),
		leaves("a test in another unit", "go", 0, []string{"internal/bar#TestOld"}),
		leaves("a test in the external test package", "go", 1, []string{"internal/foo_test#TestOld"}),
		leaves("a test renamed by its own pair", "go", 0, []string{"internal/foo#TestOld"}, arrow("internal/foo#TestOld", "plan:internal/foo#TestNew")),
		leaves("test names are read under go only", "none", 0, []string{"internal/foo#TestOld"}),

		refused,
		namespacePair("a root file pair on disk", "csharp", nil, goldenCard(1, renameBody("Program.cs#", "App.cs#"))),
		namespacePair("an old side an earlier card creates", "csharp", nil,
			goldenCard(1, group("Create", "Tool.cs#"), intentLine), goldenCard(2, renameBody("Tool.cs#", "Util.cs#"))),
		namespacePair("an old side an earlier card renames into", "csharp", nil,
			goldenCard(1, renameBody("Program.cs#", "Old.cs#")), goldenCard(2, renameBody("Old.cs#", "New.cs#"))),
		namespacePair("a slashed pair is not read", "csharp", nil, goldenCard(1, renameBody("src/A.cs#", "src/B.cs#"))),
		namespacePair("go leaves the pair to path-missing", "go", nil, goldenCard(1, renameBody("Glyphchain.Sharp#", "Glyphchain.Core#"))),
	}
}

// orderRows covers the checks of a card's Uses and After against the card order.
func orderRows() []findingRow {
	const later = "internal/boardengine/legacyrows.go#"
	laterDetail := `card 1 Uses "` + later + `", which card 4 targets; a plan runs in card-number order, ` +
		`so move that work or reorder the cards so card 4's change comes before card 1`
	usesLater := func(name string, adjust func(*planparser.Plan)) findingRow {
		return findingRow{
			name: name, check: "uses-later-target", files: first(editCard("a.go"), group("Uses", later, later)),
			adjust: adjust, want: []string{firstCardID}, detail: []string{laterDetail},
		}
	}
	after := func(name, check, entry string, want []string) findingRow {
		row := findingRow{name: name, check: check, files: []planFile{goldenCard(2, editCard("a.go"), group("After", entry))}, want: want}
		if want == nil {
			row.silent = []string{"after-card-not-earlier"}
		}
		return row
	}
	second := []string{"2-json-flag"}

	return []findingRow{
		usesLater("a repeated Uses of a later card's Delete target is one finding", nil),
		usesLater("padding is trimmed and an empty entry ignored", func(plan *planparser.Plan) {
			plan.Cards[0].Uses = []string{"", "  " + later + "  ", "   "}
		}),
		{
			name: "a Uses of an earlier card's target", check: "uses-later-target",
			files: []planFile{goldenCard(2, editCard("a.go"), group("Uses", "internal/boardcli#RowJSON"))},
		},
		after("an earlier card's id", "after-card-unknown", firstCardID, nil),
		after("a padded id", "after-card-unknown", " "+firstCardID+" ", nil),
		after("a misspelt slug", "after-card-unknown", "1-json-row-tpye", second),
		after("the card's own id", "after-card-not-earlier", "2-json-flag", second),
	}
}

// verifyRows covers the checks of a card's Verify value.
func verifyRows() []findingRow {
	modules := []string{"nested/go.mod", "other/go.mod", "m/go.mod", "m/pkg/p.go"}
	overviewChain := []string{"go test ./internal/boardcli/...", "go test ./nested/pkg ./nope ./... && go vet all"}

	nested := func(name, command string, fires bool) findingRow {
		row := findingRow{name: name, check: "verify-nested-module", files: first(verifying(command)), disk: modules, formatOnly: true}
		if fires {
			row.want = []string{firstCardID}
		}
		return row
	}
	// spelled sets a Verify value that one card line cannot hold.
	spelled := func(name, command string) findingRow {
		row := nested(name, "true", true)
		row.adjust = func(plan *planparser.Plan) { plan.Cards[0].Verify = command }
		return row
	}

	wide := func(name, command string, findings int) findingRow {
		row := findingRow{
			name: name, check: "verify-module-wide", files: first(verifying(command)), formatOnly: true,
			detail: []string{"`lym gate test --wait --tier <n> --card <id>`", "run in the foreground under the gate rule in your standing instructions"},
			lacks:  []string{"background"},
		}
		for range findings {
			row.want = append(row.want, firstCardID)
		}
		return row
	}

	missing := func(name, command, ref string) findingRow {
		return findingRow{
			name: name, check: "verify-package-missing", files: first(verifying(command)), disk: modules, formatOnly: true,
			want: []string{firstCardID}, refs: []string{ref}, detail: []string{"correct the Verify line"},
		}
	}
	found := func(name string, files ...planFile) findingRow {
		return findingRow{name: name, check: "verify-package-missing", files: files, disk: modules, formatOnly: true}
	}
	runs := func(name, command string) findingRow {
		return found(name, goldenCard(1, verifying(command)))
	}

	externalTest := missing("an external test package names its package", "lym gate test ./internal/boardcli_test", "./internal/boardcli_test")
	externalTest.detail = append(externalTest.detail, "pass ./internal/boardcli")
	csharp := runs("csharp Verify values are not read", "lym gate test --wait --tier 0 ./nowhere")
	csharp.overview = underLanguage("csharp")
	nestedNone := nested("nested modules are a go matter", "go test ./nested/pkg", false)
	nestedNone.overview = underLanguage("none")

	return []findingRow{
		nested("a nested package from the root", "go test ./nested/pkg", true),
		{name: "the overview chain is not read for nested modules", check: "verify-nested-module", overview: overviewChain, disk: modules},
		nested("go -C into the module", "go -C nested test ./pkg", false),
		nested("cd into the module", "cd nested && go test ./pkg", false),
		nested("-C resolves against the cd", "cd nested && go -C .. test ./nested/pkg", true),
		nested("the -C= spelling", "go -C=nested test ../other/pkg", true),
		nested("a semicolon separates commands", "cd nested; go test ../other/pkg", true),
		spelled("a newline separates commands", "cd nested\ngo test ../other/pkg"),
		spelled("a line continuation joins one command", "go test \\\n./nested/pkg"),
		nested("a go command after a double pipe", "true || go test ./nested/pkg", true),
		nested("a go command after a pipe", "echo x | go test ./nested/pkg", true),
		nested("a separator inside quotes is text", `go test -run "A|B" ./nested/pkg`, true),
		nested("a cd in a pipeline stage ends the scan", "true | cd nested && go test ../other/pkg", false),
		nested("a cd after a double pipe ends the scan", "false || cd nested && go test ../other/pkg", false),
		nested("a leading env assignment is skipped", "GOFLAGS=-count=1 go test ./nested/pkg", true),
		nested("fields after -args are no packages", "go test ./pkg -args ./nested/x", false),
		nested("a cd to an absolute path ends the scan", "cd /abs && go test ./nested/pkg", false),
		nested("a -C out of the root ends the scan", "go -C .. test ./nested/pkg", false),
		nested("a flag value is no package", "go build -o ./nested/bin ./cmd/x", false),
		{
			name: "a module a later card creates", check: "verify-nested-module", formatOnly: true,
			files: []planFile{goldenCard(1, verifying("go test ./x/pkg")), goldenCard(2, group("Create", "//x/go.mod"), intentLine)},
		},
		{
			name: "a module the card itself creates", check: "verify-nested-module", formatOnly: true,
			files: first(group("Create", "//x/go.mod"), intentLine, "**Verify:** go test ./x/pkg\n"), want: []string{firstCardID},
		},
		nestedNone,

		wide("go test dot-dot-dot", "go test ./...", 1),
		wide("a build pattern after -C", "go -C sub build ./...", 1),
		wide("go vet all", "go vet all", 1),
		wide("a tier3 tag in a list", "go test -tags=tier1,tier3 ./internal/x", 1),
		wide("a tier2 tag as its own field", "go test -tags tier2 ./internal/x", 1),
		wide("one finding per command", "go test ./... && go vet all", 2),
		wide("a package-scoped test", "go test ./internal/x", 0),
		wide("a tier1 tag", "go test -tags tier1 ./internal/x", 0),
		wide("a tier2 tag on vet", "go vet -tags tier2 ./internal/x", 0),
		wide("a pattern after -args", "go test ./internal/x -args ./...", 0),
		{name: "the overview chain is not read for module-wide commands", check: "verify-module-wide", overview: overviewChain},

		csharp,
		missing("a gate test package", "lym gate test --wait --tier 0 ./nowhere", "./nowhere"),
		missing("a go vet package", "go vet ./nope", "./nope"),
		externalTest,
		{name: "the overview chain is not read for packages", check: "verify-package-missing", overview: overviewChain},
		missing("go -C resolves against the module", "go -C m test ./absent", "./absent"),
		missing("gate test -C", "lym gate test -C m ./absent", "./absent"),
		missing("gate test -C=", "lym gate test -C=m ./absent", "./absent"),
		missing("gate test --dir=", "lym gate test --dir=m ./absent", "./absent"),
		missing("gate test skips the --tags value", "lym gate test --tags integration ./nope", "./nope"),
		{
			name: "a directory only a later card creates", check: "verify-package-missing", formatOnly: true,
			files: []planFile{goldenCard(1, verifying("go test ./internal/new")), goldenCard(2, group("Create", "internal/new/n.go#"), intentLine)},
			want:  []string{firstCardID}, refs: []string{"./internal/new"},
		},
		runs("a directory on disk", "go test ./internal/boardcli"),
		found("a directory the card itself creates", goldenCard(1, group("Create", "internal/new/n.go#"), intentLine, "**Verify:** go test ./internal/new\n")),
		found("a rename's new side counts", goldenCard(1, renameBody("internal/old/o.go#Old", "plan:internal/new/n.go#New"), "**Verify:** go test ./internal/new\n")),
		found("an ancestor of a created directory", goldenCard(1, group("Create", "newroot/sub/s.go#"), intentLine, "**Verify:** go test ./newroot\n")),
		runs("module-wide pattern, import path and go file", "go test ./... example.com/x ./internal/absent/a_test.go"),
		runs("go -C into a directory of the module", "go -C m test ./pkg"),
		runs("gate test reading stops at --", "lym gate test ./internal/boardcli -- ./nope"),
		runs("go run is not read", "go run ./nope"),
		runs("an unplaceable cd ends the scan", "cd $DIR && go test ./nope"),
		runs("a cd in a pipeline stage ends the package scan", "true | cd internal && go test ./nope"),
		runs("an unplaceable go -C ends the scan", "go -C .. test ./x && go test ./nope"),
		runs("an unplaceable gate test -C ends the scan", "lym gate test -C .. ./x && go test ./nope"),
		found("a Move on an earlier card skips the Verify",
			goldenCard(1, group("Move", "//internal/old/o.go"), intentLine), goldenCard(2, verifying("go test ./nope"))),
	}
}

// partRows covers the part scope of a split plan's part directory.
func partRows() []findingRow {
	const handle = "plan:internal/foo#Ext"
	const newPath = "internal/ext/new.go"
	const spot = "internal/reg/reg.go"
	scope := &planparser.PartScope{Name: "p", Handles: []string{handle}, Paths: []string{newPath}, SpotPaths: []string{spot}}

	scoped := func(name, check string, part *planparser.PartScope, body ...string) findingRow {
		return findingRow{
			name: name, check: check, files: first(body...), formatOnly: true,
			adjust: func(plan *planparser.Plan) { plan.Part = part },
		}
	}
	user := editCard("//internal/boardcli/doc.go") + group("Uses", handle, "//"+newPath)

	exported := scoped("an export of another part is declared", "handle-dangling", scope, user)
	exported.silent = []string{"path-missing"}
	undeclared := scoped("a handle neither the plan nor the scope declares", "handle-dangling",
		&planparser.PartScope{Name: "p", Handles: []string{"plan:internal/foo#Other"}}, user)
	undeclared.want = []string{firstCardID}
	spotTarget := scoped("a shared spot as a target", "part-spot-target", scope, editCard("//"+spot))
	spotTarget.want = []string{firstCardID}
	spotTarget.refs = []string{spot + "#"}
	spotTarget.detail = []string{"**Intent:**"}

	return []findingRow{
		exported,
		undeclared,
		scoped("a handle the plan declares and the scope holds is no collision", "handle-collision", scope, group("Create", arrow(handle, "func Ext()")), intentLine),
		spotTarget,
		scoped("a shared spot as a use", "part-spot-target", scope, editCard("//internal/boardcli/doc.go"), group("Uses", "//"+spot)),
	}
}

// TestValidate_Findings runs each finding row over its variant of the golden plan.
// Its subtests also cover a two-card plan of repository-root filenames and the part scope a reparse keeps.
//
//testtiming:keep pins each check's findings and their order, which the zero-findings flow reaches only on the silent side
func TestValidate_Findings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	golden, err := os.ReadFile(filepath.Join(goodPlanDir(), "00-overview.md"))
	if err != nil {
		t.Fatalf("read the golden overview: %v", err)
	}

	rows := slices.Concat(frontmatterRows(), cardFieldRows(), refShapeRows(), handleAndRenameRows(), orderRows(), verifyRows(), partRows())
	for _, row := range rows {
		t.Run(row.check+"/"+row.name, func(t *testing.T) {
			t.Parallel()

			files := map[string]string{}
			for _, file := range row.files {
				files[file.name] = file.text
			}
			if row.overview != nil {
				for i := 0; i < len(row.overview); i += 2 {
					if !strings.Contains(string(golden), row.overview[i]) {
						t.Fatalf("the golden overview holds no %q", row.overview[i])
					}
				}
				files["00-overview.md"] = strings.NewReplacer(row.overview...).Replace(string(golden))
			}
			dir := goodPlanVariant(t, files)
			plan, err := planparser.ParsePlan(dir)
			if err != nil {
				t.Fatalf("ParsePlan(%q) error = %v; want nil", dir, err)
			}
			if row.adjust != nil {
				row.adjust(plan)
			}

			root := t.TempDir()
			materializeFiles(t, root,
				"internal/boardcli/list.go",
				"internal/output/envelope.go",
				"internal/boardengine/legacyrows.go",
				"internal/boardengine/rows.go",
				"cmd/lym/helppins.go",
				"internal/boardcli/doc.go",
				"docs/boardcli-json.md",
			)
			materializeFiles(t, root, row.disk...)

			validate := planparser.Validate
			if row.formatOnly {
				validate = planparser.ValidateFormat
			}
			findings := validate(plan, root)

			var cards, refs, sequence []string
			for _, f := range findings {
				sequence = append(sequence, f.Check)
				if f.Check != row.check {
					continue
				}
				cards = append(cards, f.Card)
				refs = append(refs, f.Ref)
				for _, want := range row.detail {
					if !strings.Contains(f.Detail, want) {
						t.Errorf("detail %q lacks %q", f.Detail, want)
					}
				}
				for _, unwanted := range row.lacks {
					if strings.Contains(f.Detail, unwanted) {
						t.Errorf("detail %q carries %q", f.Detail, unwanted)
					}
				}
			}
			if !slices.Equal(cards, row.want) {
				t.Errorf("%s findings by card = %q; want %q (all findings %+v)", row.check, cards, row.want, findings)
			}
			if row.refs != nil && !slices.Equal(refs, row.refs) {
				t.Errorf("%s refs = %q; want %q", row.check, refs, row.refs)
			}
			for _, check := range row.silent {
				if got := countFor(findings, check); got != 0 {
					t.Errorf("countFor(findings, %s) = %d; want 0", check, got)
				}
			}
			if row.sequence != nil && !slices.Equal(sequence, row.sequence) {
				t.Errorf("finding sequence = %q; want %q", sequence, row.sequence)
			}
		})
	}

	// A bare root filename reaches quarry only as a self glyph, since quarry rejects a bare token before resolution.
	t.Run("root filenames canonicalize to self glyphs", func(t *testing.T) {
		t.Parallel()

		dir := writePlanFiles(t, map[string]string{
			"00-overview.md": "---\nformat: 5\napproved: true\n---\n\n# Plan: root filenames\n\nFraming paragraph.\n\n" +
				"## Card Index\n\n1 — prose — document the licence\n2 — build — add a makefile\n",
			"01-prose.md": "# Card 1 — prose\n\n**Prosa:**\n- `LICENSE`\n**Intent:** rewrite the licence header.\n",
			"02-build.md": "# Card 2 — build\n\n**Create:**\n- `Makefile`\n**Intent:** add a makefile.\n",
		})
		plan, err := planparser.ParsePlan(dir)
		if err != nil {
			t.Fatalf("ParsePlan(%q) error = %v; want nil", dir, err)
		}
		if got, want := plan.Cards[0].Targets[0], "LICENSE#"; got != want {
			t.Errorf("Prosa target = %q; want %q", got, want)
		}
		if got, want := plan.Cards[1].Targets[0], "Makefile#"; got != want {
			t.Errorf("Create target = %q; want %q", got, want)
		}

		root := t.TempDir()
		materializeFiles(t, root, "LICENSE")
		if findings := planparser.Validate(plan, root); len(findings) != 0 {
			t.Errorf("findings = %v; want none", findings)
		}
	})

	t.Run("a reparsed plan keeps the scope", func(t *testing.T) {
		t.Parallel()

		plan, err := planparser.ParsePlan(goodPlanDir())
		if err != nil {
			t.Fatalf("ParsePlan() = _, %v; want nil error", err)
		}
		scope := &planparser.PartScope{Name: "p"}
		plan.Part = scope
		reparsed, err := plan.Reparse()
		if err != nil {
			t.Fatalf("Reparse() = _, %v; want nil error", err)
		}
		if reparsed.Part != scope {
			t.Errorf("Reparse().Part = %v; want the receiver's scope %v", reparsed.Part, scope)
		}
	})
}

func TestSymbolRenamePairs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	symbolPair := planparser.MovePair{Old: "internal/greeter#Hello", New: "plan:internal/greeter#Farewell"}
	otherSymbolPair := planparser.MovePair{Old: "internal/greeter#Bye", New: "plan:internal/greeter#Leave"}
	filePair := planparser.MovePair{Old: "internal/greeter/old.go#", New: "internal/greeter/new.go#"}
	cardWith := func(number int, pairs ...planparser.MovePair) planparser.Card {
		return planparser.Card{Number: number, Slug: "c", Pairs: pairs}
	}
	tests := []struct {
		name     string
		language string
		cards    []planparser.Card
		want     []planparser.MovePair
	}{
		{"member glyph to plan handle is returned", "go", []planparser.Card{cardWith(1, symbolPair)}, []planparser.MovePair{symbolPair}},
		{"file self glyph pair is not returned", "go", []planparser.Card{cardWith(1, filePair)}, nil},
		{"card with both returns only the symbol pair", "go", []planparser.Card{cardWith(1, filePair, symbolPair)}, []planparser.MovePair{symbolPair}},
		{"plan with no Rename card returns nil", "go", []planparser.Card{cardWith(1)}, nil},
		{"file self glyph pair under language csharp is not returned", "csharp", []planparser.Card{cardWith(1, planparser.MovePair{Old: "Program.cs#", New: "App.cs#"})}, nil},
		{"two-path pair under language none is not returned", "none", []planparser.Card{cardWith(1, planparser.MovePair{Old: "a/old.txt", New: "a/new.txt"})}, nil},
		{"bare symbols under language none are returned", "none", []planparser.Card{cardWith(1, planparser.MovePair{Old: "greeter.OldName", New: "greeter.NewName"})}, []planparser.MovePair{{Old: "greeter.OldName", New: "greeter.NewName"}}},
		{"pairs of two cards keep card order", "go", []planparser.Card{cardWith(1, symbolPair), cardWith(2, otherSymbolPair)}, []planparser.MovePair{symbolPair, otherSymbolPair}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan := &planparser.Plan{Format: 5, Language: tt.language}
			got := planparser.SymbolRenamePairs(plan, tt.cards)
			if !slices.Equal(got, tt.want) {
				t.Errorf("SymbolRenamePairs() = %v; want %v", got, tt.want)
			}
		})
	}
}
