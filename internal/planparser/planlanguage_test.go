// planlanguage_test.go covers how a plan's language names a row of the language table.
// It covers the row each name resolves to, a name no row carries and parts written with either name of one row.
// It also covers a row with no glyph alphabet and the test files a row names.

package planparser_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/glyph"
)

// languageFindings returns the checks of plan's format findings that judge its language.
func languageFindings(t *testing.T, plan *planparser.Plan) []planparser.ValidationError {
	t.Helper()
	var found []planparser.ValidationError
	for _, finding := range planparser.ValidateFormat(plan, t.TempDir()) {
		if strings.HasPrefix(finding.Check, "plan-language-") {
			found = append(found, finding)
		}
	}
	return found
}

func TestPlanLanguage_NamesARowByItsNameOrItsGlyphAlphabet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name            string
		planDefault     langtable.PlanDefault
		language        string
		target          string
		wantRow         string
		wantGlyphs      bool
		wantGoToolchain bool
	}{
		{"NoLanguageNamesGo", langtable.HubWithLanguages, "", "internal/a/a.go", "go", true, true},
		{"NoLanguageNamesNoneInAHubThatListsNone", langtable.HubWithoutLanguages, "", "src/Makefile", "none", false, false},
		{"Go", langtable.HubWithLanguages, "go", "internal/a/a.go", "go", true, true},
		{"GoInAHubThatListsNone", langtable.HubWithoutLanguages, "go", "internal/a/a.go", "go", true, true},
		{"TheCSharpAlphabetNamesDotnet", langtable.HubWithLanguages, "csharp", "src/A.cs", "dotnet", true, false},
		{"Dotnet", langtable.HubWithLanguages, "dotnet", "src/A.cs", "dotnet", true, false},
		{"None", langtable.HubWithLanguages, "none", "internal/a/a.go", "none", false, false},
		{"Python", langtable.HubWithLanguages, "python", "app/a.py", "python", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			plankit.Write(t, dir, plankit.Plan{Language: tt.language, Cards: []plankit.Card{partCard(1, "a", "Create", tt.target)}})
			parsed, err := planparser.ParsePlan(tt.planDefault, dir)
			if err != nil {
				t.Fatalf("ParsePlan() = _, %v; want nil error", err)
			}
			plan, err := parsed.Reparse()
			if err != nil {
				t.Fatalf("Reparse() = _, %v; want nil error", err)
			}
			row, ok := plan.Row()
			if !ok || row.Name != tt.wantRow {
				t.Errorf("Row() = %q, %v; want %q, true", row.Name, ok, tt.wantRow)
			}
			if got := plan.GlyphLanguage(); got != tt.wantGlyphs {
				t.Errorf("GlyphLanguage() = %v; want %v", got, tt.wantGlyphs)
			}
			if got := plan.GoToolchain(); got != tt.wantGoToolchain {
				t.Errorf("GoToolchain() = %v; want %v", got, tt.wantGoToolchain)
			}
			if got := languageFindings(t, plan); len(got) != 0 {
				t.Errorf("language findings = %+v; want none", got)
			}
		})
	}

	checkEveryLanguageInOnePlan(t)

	// A Python module named like a source file of another language stays a Python member.
	const module = "app.rs#load"
	moduleDir := t.TempDir()
	plankit.Write(t, moduleDir, plankit.Plan{Language: "python", Cards: []plankit.Card{partCard(1, "a", "Edit", module)}})
	modulePlan, err := planparser.ParsePlan(langtable.HubWithLanguages, moduleDir)
	if err != nil {
		t.Fatalf("ParsePlan() = _, %v; want nil error", err)
	}
	if got, err := planparser.ParseRef(modulePlan, module); err != nil || got.Lang != "python" {
		t.Errorf("ParseRef(%q) = %q, %v; want the alphabet python", module, got.Lang, err)
	}

	t.Run("AGlyphAlphabetNamesTheGoPlanKind", func(t *testing.T) {
		t.Parallel()
		alphabets := []struct {
			alphabet string
			want     bool
		}{{"go", true}, {"csharp", false}, {"python", false}, {"", false}}
		for _, tt := range alphabets {
			if got := planparser.GoToolchainAlphabet(tt.alphabet); got != tt.want {
				t.Errorf("GoToolchainAlphabet(%q) = %v; want %v", tt.alphabet, got, tt.want)
			}
		}
	})

	t.Run("ANameNoRowCarriesIsRefused", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		plankit.Write(t, dir, plankit.Plan{Language: "zig", Cards: []plankit.Card{partCard(1, "a", "Create", "src/main.zig")}})
		plan, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
		if err != nil {
			t.Fatalf("ParsePlan() = _, %v; want nil error", err)
		}
		if _, ok := plan.Row(); ok || plan.GlyphLanguage() {
			t.Errorf("Row() ok = %v, GlyphLanguage() = %v; want false, false", ok, plan.GlyphLanguage())
		}
		if !plan.IsTestFile("src/main.zig") {
			t.Errorf("IsTestFile(%q) = false; want true for a language that names no row", "src/main.zig")
		}
		got := languageFindings(t, plan)
		if len(got) != 1 || got[0].Check != "plan-language-unrecognized" || !strings.Contains(got[0].Detail, "dotnet, csharp") {
			t.Errorf("language findings = %+v; want one plan-language-unrecognized naming the rows' names and glyph alphabets", got)
		}
	})

	t.Run("PartsWrittenCSharpAndDotnetJoin", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		parts := []planparser.JoinPart{
			{Name: "alpha", Dir: writePart(t, root, "alpha", plankit.Plan{Language: "csharp", Cards: []plankit.Card{partCard(1, "a", "Create", "src/A/A.cs")}})},
			{Name: "beta", Dir: writePart(t, root, "beta", plankit.Plan{Language: "dotnet", Cards: []plankit.Card{partCard(1, "b", "Create", "src/B/B.cs")}})},
		}
		if _, err := planparser.JoinParts(langtable.HubWithLanguages, filepath.Join(t.TempDir(), "plan"), "Joined task", parts); err != nil {
			t.Errorf("JoinParts(csharp, dotnet) = _, %v; want nil error", err)
		}
	})
}

// memberOf returns a member glyph of row's language, in a unit spelled as its alphabet takes one.
// The unit is a file or directory below src, or a dotted name.
func memberOf(t *testing.T, row langtable.Row) string {
	t.Helper()
	for _, unit := range []string{"src/" + row.Name, "src/" + row.Name + "/a" + row.Files.SourceExtensions[0], "src." + row.Name} {
		member := unit + "#Member"
		if _, err := glyph.Parse(glyph.Language(row.Plan.GlyphAlphabet), member); err == nil {
			return member
		}
	}
	t.Fatalf("no unit spelling of memberOf parses in the glyph alphabet of the row %s; add its spelling", row.Name)
	return ""
}

// checkEveryLanguageInOnePlan checks plans over the languages of the shipped table that have a glyph alphabet.
// Each such language is in turn the plan's own, beside each other one and beside all of them.
// Every member is read in its own file's language, and no check of a ref's language or grammar fires.
func checkEveryLanguageInOnePlan(t *testing.T) {
	t.Helper()
	var rows []langtable.Row
	for _, row := range langtable.Shipped().Rows() {
		if row.Plan.GlyphAlphabet != "" {
			rows = append(rows, row)
		}
	}
	check := func(own langtable.Row, held []langtable.Row) {
		var cards []plankit.Card
		var wantGo bool
		for i, row := range held {
			file := "src/" + row.Name + "/a" + row.Files.SourceExtensions[0]
			cards = append(cards, partCard(i+1, row.Name, "Edit", file, memberOf(t, row)))
			wantGo = wantGo || row.Plan.Kind == langtable.PlanGo
		}
		dir := t.TempDir()
		plankit.Write(t, dir, plankit.Plan{Language: own.Name, Cards: cards})
		plan, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
		if err != nil {
			t.Fatalf("ParsePlan() of a %s plan = _, %v; want nil error", own.Name, err)
		}
		for i, row := range held {
			member := cards[i].Groups[0].Targets[1]
			if got, err := planparser.ParseRef(plan, member); err != nil || string(got.Lang) != row.Plan.GlyphAlphabet {
				t.Errorf("ParseRef(%q) in a %s plan of %d languages = %q, %v; want the alphabet %s", member, own.Name, len(held), got.Lang, err, row.Plan.GlyphAlphabet)
			}
		}
		if got := plan.GoToolchain(); got != wantGo {
			t.Errorf("GoToolchain() of a %s plan of %d languages = %v; want %v", own.Name, len(held), got, wantGo)
		}
		for _, finding := range planparser.ValidateFormat(plan, t.TempDir()) {
			if strings.HasPrefix(finding.Check, "plan-language-") || finding.Check == "glyph-malformed" {
				t.Errorf("a %s plan of %d languages: finding %v; want none", own.Name, len(held), finding)
			}
		}
	}
	for _, own := range rows {
		check(own, rows)
		for _, other := range rows {
			if other.Name != own.Name {
				check(own, []langtable.Row{other, own})
			}
		}
	}
}

// extraRowTable is a table with the go row and an extra row that names only none kinds and no glyph alphabet.
const extraRowTable = `languages:
  - name: go
    files: {source_extensions: [.go]}
    gate: {scope: go-packages, red_first: go-overlay, build_cache: go, extras: go}
    plan: {glyph_alphabet: go, kind: go, formatter: go-format}
  - name: extra
    files: {source_extensions: [.ex]}
    gate: {scope: whole, red_first: none, build_cache: none, extras: none}
    plan: {kind: none, formatter: none}
`

func TestPlanLanguage_ARowWithNoGlyphAlphabetTurnsTheGlyphChecksOff(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	table, err := langtable.Parse([]byte(extraRowTable))
	if err != nil {
		t.Fatalf("langtable.Parse() = _, %v; want nil error", err)
	}
	dir := t.TempDir()
	plankit.Write(t, dir, plankit.Plan{Language: "extra", Cards: []plankit.Card{partCard(1, "a", "Edit", "internal/a/a.go")}})
	plan, err := planparser.ParsePlanIn(table, dir)
	if err != nil {
		t.Fatalf("ParsePlanIn() = _, %v; want nil error", err)
	}
	if row, ok := plan.Row(); !ok || row.Name != "extra" {
		t.Errorf("Row() = %q, %v; want extra, true", row.Name, ok)
	}
	resigns := plan.ResignsMember("Shop.Cart#Cart.Add(int)")
	if plan.GlyphLanguage() || plan.GoToolchain() || resigns {
		t.Errorf("GlyphLanguage(), GoToolchain(), ResignsMember() = %v, %v, %v; want all false",
			plan.GlyphLanguage(), plan.GoToolchain(), resigns)
	}
	if want := []string{"internal/a/a.go"}; !slices.Equal(plan.Cards[0].Targets, want) {
		t.Errorf("Cards[0].Targets = %q; want %q, a path no glyph canonicalized", plan.Cards[0].Targets, want)
	}
	if got := languageFindings(t, plan); len(got) != 0 {
		t.Errorf("language findings = %+v; want none", got)
	}
}
