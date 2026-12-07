// glyphchain_python_test.go drives python plans over a Python fixture through the glyph chain:
// resolve, both plan gates, the done-checks, drift detection and the scope guard.

package planglyph

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
)

// circleFile is the fixture module shapes.circle, under the src source root that holds no __init__.py.
const circleFile = "src/shapes/circle.py"

// TestGlyphChain_Python runs python plans over a copy of the Python fixture and asserts the exact findings of each step.
// A Python glyph parses, resolves, names a handle and is judged through its own alphabet.
// Its unit is a dotted module that the file's path below its source root spells.
func TestGlyphChain_Python(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	notFound := []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}}

	t.Run("gates and done-checks", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			cards    []string
			sections []plankit.Section
			// files are written into the fixture copy before the plan is checked.
			files        map[string]string
			planFindings []findingKey
			dispatch     []findingKey
			// canonical is the handle card 1's file must hold once the plan gate has canonicalized it, when set.
			canonical string
			// build is the code change the cards describe, applied to the fixture copy after both gates.
			build []codeEdit
			// doneChecks is the exact finding set DoneChecks reports over every card once build is applied.
			// DoneChecks runs when either field is set.
			doneChecks []findingKey
			// gap names a known defect the row's assertions record rather than fix.
			gap string
		}{
			{
				name:  "a module function, a method, a property and a nested class resolve found",
				cards: []string{editCard("shapes.circle#area", "shapes.circle#Circle.scale", "shapes.circle#Circle.radius", "shapes.circle#Circle.Style")},
			},
			{
				name:  "a module, a package and a nested package module resolve found as self glyphs",
				cards: []string{editCard("shapes.circle#", "shapes#", "shapes.geo.square#")},
			},
			{
				name:  "a function of a test module under a directory with no package resolves found",
				cards: []string{editCard("test_circle#test_area")},
			},
			{
				name:  "a Python file resolves found as a path and as a path self glyph",
				cards: []string{editCard(circleFile, "src/shapes/geo/square.py#")},
			},
			{
				name:  "a non-source file resolves found as a path self glyph",
				cards: []string{editCard("README.md")},
				files: map[string]string{"README.md": "# fixture\n"},
			},
			{
				name:         "a method its class does not declare is glyph-not-found at both gates",
				cards:        []string{editCard("shapes.circle#Circle.missing")},
				planFindings: notFound,
				dispatch:     notFound,
			},
			{
				name:         "a module the source root does not hold is glyph-not-found",
				cards:        []string{editCard("src.shapes.circle#area")},
				planFindings: notFound,
				dispatch:     notFound,
			},
			{
				name:      "a Create handle of a module function canonicalizes to its name and passes its done-check once built",
				cards:     []string{createCard(&createLeg{draft: "plan:shapes.circle#draft", head: "def perimeter(radius):"}), editCard("plan:shapes.circle#draft")},
				canonical: "plan:shapes.circle#perimeter",
				build:     []codeEdit{appendText(circleFile, "\n\ndef perimeter(radius):\n    return 2 * radius\n")},
			},
			{
				name:       "a Create handle of a module function not yet built is create-not-done",
				cards:      []string{createCard(&createLeg{draft: "plan:shapes.circle#draft", head: "def perimeter(radius):"})},
				canonical:  "plan:shapes.circle#perimeter",
				doneChecks: []findingKey{{"create-not-done", "1-card1", SeverityBlocking}},
			},
			{
				name:       "a Create handle of a method canonicalizes to a module function and fails its done-check once built",
				cards:      []string{createCard(&createLeg{draft: "plan:shapes.circle#Circle.draft", head: "def perimeter(self):"})},
				canonical:  "plan:shapes.circle#perimeter",
				build:      []codeEdit{replaceText(circleFile, "    class Style:", "    def perimeter(self):\n        return 2 * self._radius\n\n    class Style:")},
				doneChecks: []findingKey{{"create-not-done", "1-card1", SeverityBlocking}},
				gap:        "a Python Create head is named with no owner, so a method's handle drops its class",
			},
			{
				name:         "a Create of a name the module already declares is create-already-exists",
				cards:        []string{createCard(&createLeg{draft: "plan:shapes.circle#area", head: "def area(radius):"})},
				planFindings: []findingKey{{"create-already-exists", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"create-already-exists", "1-card1", SeverityBlocking}},
			},
			{
				name:         "a Create handle body the Python alphabet rejects is handle-name-failed and create-new-unit",
				cards:        []string{createCard(&createLeg{draft: "plan:shapes.circle#Circle.draw(int)", head: "def draw(self, count):"})},
				planFindings: []findingKey{{"create-new-unit", "1-card1", SeverityInformational}, {"handle-name-failed", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"create-new-unit", "1-card1", SeverityInformational}, {"handle-name-failed", "1-card1", SeverityBlocking}},
				gap:          "a handle body the Python alphabet rejects is named as Go, so its unit reads as a missing Go directory",
			},
			{
				name:      "a module function renames to the canonical handle and passes its done-check once renamed",
				cards:     []string{renameCard("shapes.circle#area", "plan:shapes.geo.square#surface")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:shapes.circle#surface",
				build:     []codeEdit{replaceText(circleFile, "def area(radius):", "def surface(radius):")},
			},
			{
				name:      "a module function rename not yet made is rename-not-done for its old and its new side",
				cards:     []string{renameCard("shapes.circle#area", "plan:shapes.geo.square#surface")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:shapes.circle#surface",
				doneChecks: []findingKey{
					{"rename-not-done", "1-card1", SeverityBlocking},
					{"rename-not-done", "1-card1", SeverityBlocking},
				},
			},
			{
				name:         "a method rename is handle-name-failed at both gates",
				cards:        []string{renameCard("shapes.circle#Circle.scale", "plan:shapes.circle#Circle.resize")},
				sections:     []plankit.Section{renameMechanic},
				planFindings: []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
				gap:          "a Python method reads as a Go interface method, so its rename head gets a Go receiver quarry cannot name",
			},
			{
				name:      "a class renames to the canonical handle",
				cards:     []string{renameCard("shapes.circle#Circle", "plan:shapes.geo.square#Ring")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:shapes.circle#Ring",
			},
			{
				name:  "a deleted nested class passes its done-check once removed",
				cards: []string{deleteCard("shapes.circle#Circle.Style")},
				build: []codeEdit{replaceText(circleFile, "\n    class Style:\n        pass\n", "")},
			},
			{
				name:       "a nested class still declared is delete-not-done",
				cards:      []string{deleteCard("shapes.circle#Circle.Style")},
				doneChecks: []findingKey{{"delete-not-done", "1-card1", SeverityBlocking}},
			},
			{
				name:  "a module function re-signed with an arrow validates clean",
				cards: []string{resignCard(resignLeg{"shapes.circle#area", "def area(radius, scale):"})},
			},
			{
				name:         "a method re-signed with an arrow is resign-head-mismatch, and resign-interface-method at the plan gate",
				cards:        []string{resignCard(resignLeg{"shapes.circle#Circle.scale", "def scale(self, by, about):"})},
				planFindings: []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}, {"resign-interface-method", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}},
				gap:          "a Python re-sign head is named with no owner, and a Python method reads as a Go interface method",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if tt.gap != "" {
					t.Logf("known gap: %s", tt.gap)
				}
				root := copyPythonChainFixture(t)
				writeFixtureFiles(t, root, tt.files)
				dir, plan := writeLanguagePlan(t, "python", tt.cards, tt.sections...)
				assertPlanGate(t, plan, root, tt.planFindings)
				assertDispatch(t, plan, root, tt.dispatch)
				if tt.canonical != "" {
					if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "`"+tt.canonical+"`") {
						t.Errorf("card 1 lacks the canonical handle %q: %s", tt.canonical, got)
					}
				}
				if tt.build == nil && tt.doneChecks == nil {
					return
				}
				applyEdits(t, root, tt.build)
				canonical, err := planparser.ParsePlan(dir)
				if err != nil {
					t.Fatalf("ParsePlan(%q) after canonicalization returned error: %v", dir, err)
				}
				findings, err := DoneChecks(canonical, canonical.Cards, root)
				if err != nil {
					t.Fatalf("DoneChecks(...) returned error: %v", err)
				}
				want := tt.doneChecks
				if want == nil {
					want = []findingKey{}
				}
				if got := sortedKeys(findings); !slices.Equal(got, want) {
					t.Errorf("DoneChecks findings = %+v; want %+v", got, want)
				}
			})
		}
	})

	t.Run("drift", func(t *testing.T) {
		t.Parallel()
		symbol := func(id string) quarry.Symbol { return quarry.Symbol{ID: id, File: circleFile} }
		tests := []struct {
			name  string
			cards []string
			// build is the code change the delta reports, applied to the fixture copy before DetectDrift revalidates.
			build    []codeEdit
			delta    quarry.DeltaAnswer
			findings []findingKey
			// rewritten is the glyph card 1 must name in place of the delta's old glyph, when set.
			rewritten string
		}{
			{
				name:      "an exact rename of a method a card edits rewrites the card to the new method",
				cards:     []string{editCard("shapes.circle#Circle.scale")},
				build:     []codeEdit{replaceText(circleFile, "def scale(self, by):", "def resize(self, by):")},
				delta:     quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{{From: symbol("shapes.circle#Circle.scale"), To: symbol("shapes.circle#Circle.resize")}}},
				rewritten: "shapes.circle#Circle.resize",
			},
			{
				name:     "a deleted module function a card edits is plan-references-deleted-symbol",
				cards:    []string{editCard("shapes.circle#area")},
				build:    []codeEdit{replaceText(circleFile, "def area(radius):\n    return radius * radius\n", "")},
				delta:    quarry.DeltaAnswer{Deleted: []quarry.Symbol{symbol("shapes.circle#area")}},
				findings: []findingKey{{"plan-references-deleted-symbol", "1-card1", SeverityBlocking}},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				root := copyPythonChainFixture(t)
				applyEdits(t, root, tt.build)
				dir, plan := writeLanguagePlan(t, "python", tt.cards)
				findings, err := DetectDrift(plan, plan, dir, root, quarry.GitDeltaAnswer{DeltaAnswer: tt.delta}, nil, "deadbeef", driftTestTimestamp)
				if err != nil {
					t.Fatalf("DetectDrift(...) returned error: %v", err)
				}
				want := tt.findings
				if want == nil {
					want = []findingKey{}
				}
				if got := sortedKeys(findings); !slices.Equal(got, want) {
					t.Errorf("DetectDrift findings = %+v; want %+v", got, want)
				}
				if tt.rewritten != "" {
					if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "`"+tt.rewritten+"`") {
						t.Errorf("card 1 = %q; want it rewritten to `%s`", got, tt.rewritten)
					}
				}
			})
		}
	})

	t.Run("scope guard", func(t *testing.T) {
		t.Parallel()
		created := quarry.GitDeltaAnswer{DeltaAnswer: quarry.DeltaAnswer{Created: []quarry.Symbol{{ID: "shapes.circle#Circle.perimeter", File: circleFile}}}}
		tests := []struct {
			name    string
			targets []string
			// want is the files of the scope-outside-plan findings, nil when the targets cover the created method.
			want []string
			// gap names a known defect the row's assertions record rather than fix.
			gap string
		}{
			{name: "the method's own glyph covers it", targets: []string{"shapes.circle#Circle.perimeter"}},
			{name: "the method's handle covers it", targets: []string{"plan:shapes.circle#Circle.perimeter"}},
			{name: "its file path covers it", targets: []string{circleFile}},
			{name: "its file self glyph covers it", targets: []string{circleFile + "#"}},
			{
				name:    "its module self glyph does not cover it",
				targets: []string{"shapes.circle#"},
				want:    []string{circleFile},
				gap:     "a Python unit is no path, so a module self glyph has no scope and covers not even its own file",
			},
			{
				name:    "its package self glyph does not cover it",
				targets: []string{"shapes#"},
				want:    []string{circleFile},
				gap:     "a Python unit is no path, so a package self glyph has no scope and covers no file of its package",
			},
			{name: "another function of its module does not cover it", targets: []string{"shapes.circle#area"}, want: []string{circleFile}},
			{name: "another module does not cover it", targets: []string{"shapes.geo.square#"}, want: []string{circleFile}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if tt.gap != "" {
					t.Logf("known gap: %s", tt.gap)
				}
				cards := []planparser.Card{{Number: 1, Slug: "one", Targets: tt.targets}}
				var got []string
				for _, f := range ScopeGuard(&planparser.Plan{Language: "python"}, cards, created) {
					if f.Check != "scope-outside-plan" || f.Severity != SeverityInformational {
						t.Errorf("finding = %+v; want an informational scope-outside-plan", f)
					}
					got = append(got, f.File)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("ScopeGuard files = %v; want %v", got, tt.want)
				}
			})
		}
	})
}

// copyPythonChainFixture copies the committed Python fixture into a fresh temporary directory and returns it.
func copyPythonChainFixture(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("testdata", "pythonchain"))); err != nil {
		t.Fatalf("CopyFS(pythonchain fixture) failed: %v", err)
	}
	return dst
}
