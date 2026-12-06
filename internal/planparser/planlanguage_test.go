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
		language        string
		target          string
		wantRow         string
		wantGlyphs      bool
		wantGoToolchain bool
	}{
		{"NoLanguageNamesGo", "", "internal/a/a.go", "go", true, true},
		{"Go", "go", "internal/a/a.go", "go", true, true},
		{"TheCSharpAlphabetNamesDotnet", "csharp", "src/A.cs", "dotnet", true, false},
		{"Dotnet", "dotnet", "src/A.cs", "dotnet", true, false},
		{"None", "none", "internal/a/a.go", "none", false, false},
		{"PythonHasNoGlyphs", "python", "app/a.py", "python", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			plankit.Write(t, dir, plankit.Plan{Language: tt.language, Cards: []plankit.Card{partCard(1, "a", "Create", tt.target)}})
			plan, err := planparser.ParsePlan(dir)
			if err != nil {
				t.Fatalf("ParsePlan() = _, %v; want nil error", err)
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
		plankit.Write(t, dir, plankit.Plan{Language: "rust", Cards: []plankit.Card{partCard(1, "a", "Create", "src/lib.rs")}})
		plan, err := planparser.ParsePlan(dir)
		if err != nil {
			t.Fatalf("ParsePlan() = _, %v; want nil error", err)
		}
		if _, ok := plan.Row(); ok || plan.GlyphLanguage() {
			t.Errorf("Row() ok = %v, GlyphLanguage() = %v; want false, false", ok, plan.GlyphLanguage())
		}
		if !plan.IsTestFile("src/lib.rs") {
			t.Errorf("IsTestFile(%q) = false; want true for a language that names no row", "src/lib.rs")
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
		if _, err := planparser.JoinParts(filepath.Join(t.TempDir(), "plan"), "Joined task", parts); err != nil {
			t.Errorf("JoinParts(csharp, dotnet) = _, %v; want nil error", err)
		}
	})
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
	if plan.GlyphLanguage() || plan.GoToolchain() || plan.ResignsMembers() {
		t.Errorf("GlyphLanguage(), GoToolchain(), ResignsMembers() = %v, %v, %v; want all false",
			plan.GlyphLanguage(), plan.GoToolchain(), plan.ResignsMembers())
	}
	if want := []string{"internal/a/a.go"}; !slices.Equal(plan.Cards[0].Targets, want) {
		t.Errorf("Cards[0].Targets = %q; want %q, a path no glyph canonicalized", plan.Cards[0].Targets, want)
	}
	if got := languageFindings(t, plan); len(got) != 0 {
		t.Errorf("language findings = %+v; want none", got)
	}
}
