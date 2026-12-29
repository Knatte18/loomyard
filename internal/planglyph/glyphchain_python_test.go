// glyphchain_python_test.go drives python plans over a Python fixture through the glyph chain:
// resolve, both plan gates, the done-checks, drift detection and the scope guard.

package planglyph

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
)

// circleFile is the fixture module shapes.circle, under the src source root that holds no __init__.py.
const circleFile = "src/shapes/circle.py"

// pythonBranchPairs is a module that defines load once per clause of an if, and save once per clause of a try.
// Its class Config defines the property root, with a setter, once per clause of an if.
const pythonBranchPairs = "import sys\n\nif sys.version_info >= (3, 11):\n    def load(path):\n        return 1\nelif sys.version_info >= (3, 9):\n    def load(path):\n        return 2\nelse:\n    def load(path):\n        return 3\n\ntry:\n    import fast\n\n    def save(path):\n        return fast.save(path)\nexcept ImportError:\n    def save(path):\n        return None\n\n\nclass Config:\n    if sys.platform == \"win32\":\n        @property\n        def root(self):\n            return 1\n\n        @root.setter\n        def root(self, value):\n            pass\n    else:\n        @property\n        def root(self):\n            return 2\n\n        @root.setter\n        def root(self, value):\n            pass\n"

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
				name:      "a Create handle of a method canonicalizes to a method of its class and passes its done-check once built",
				cards:     []string{createCard(&createLeg{draft: "plan:shapes.circle#Circle.draft", head: "def perimeter(self):"})},
				canonical: "plan:shapes.circle#Circle.perimeter",
				build:     []codeEdit{replaceText(circleFile, "    class Style:", "    def perimeter(self):\n        return 2 * self._radius\n\n    class Style:")},
			},
			{
				name:         "a Create of a name the module already declares is create-already-exists",
				cards:        []string{createCard(&createLeg{draft: "plan:shapes.circle#area", head: "def area(radius):"})},
				planFindings: []findingKey{{"create-already-exists", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"create-already-exists", "1-card1", SeverityBlocking}},
			},
			{
				name:         "a Create handle body the Python alphabet rejects is handle-name-failed and resolves nothing",
				cards:        []string{createCard(&createLeg{draft: "plan:shapes.circle#Circle.draw(int)", head: "def draw(self, count):"})},
				planFindings: []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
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
				name:      "a method renames to the canonical handle in its class and passes its done-check once renamed",
				cards:     []string{renameCard("shapes.circle#Circle.scale", "plan:shapes.circle#resize")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:shapes.circle#Circle.resize",
				build:     []codeEdit{replaceText(circleFile, "def scale(self, by):", "def resize(self, by):")},
			},
			{
				name:      "a property with a setter renames from its getter and passes its done-check once both are renamed",
				cards:     []string{renameCard("shapes.circle#Circle.radius", "plan:shapes.circle#Circle.width")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:shapes.circle#Circle.width",
				build: []codeEdit{
					replaceText(circleFile, "@property\n    def radius(self):", "@property\n    def width(self):"),
					replaceText(circleFile, "@radius.setter\n    def radius(self, value):", "@width.setter\n    def width(self, value):"),
				},
			},
			{
				name:  "a function defined once per branch of an if or a try resolves as one declaration",
				cards: []string{editCard("compat#load", "compat#save", "compat#Config.root")},
				files: map[string]string{"src/compat.py": pythonBranchPairs},
			},
			{
				name:         "a function defined again in a branch, or in the else and body of a try, is glyph-ambiguous",
				cards:        []string{editCard("compat#load"), editCard("compat#save")},
				files:        map[string]string{"src/compat.py": "def load(path):\n    return 1\n\nif FAST:\n    def load(path):\n        return 2\n\ntry:\n    def save(path):\n        return 1\nexcept OSError:\n    pass\nelse:\n    def save(path):\n        return 2\n"},
				planFindings: []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}, {"glyph-ambiguous", "2-card2", SeverityBlocking}},
				dispatch:     []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}, {"glyph-ambiguous", "2-card2", SeverityBlocking}},
			},
			{
				name:      "a Create of a function written once per branch passes its done-check",
				cards:     []string{createCard(&createLeg{draft: "plan:shapes.circle#draft", head: "def perimeter(radius):"})},
				canonical: "plan:shapes.circle#perimeter",
				build:     []codeEdit{appendText(circleFile, "\n\ntry:\n    from math import tau\n\n    def perimeter(radius):\n        return tau * radius\nexcept ImportError:\n    def perimeter(radius):\n        return 6 * radius\n")},
			},
			{
				name:       "a function still defined in its branches is delete-not-done",
				cards:      []string{deleteCard("compat#load")},
				files:      map[string]string{"src/compat.py": pythonBranchPairs},
				doneChecks: []findingKey{{"delete-not-done", "1-card1", SeverityBlocking}},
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
				name:  "a method re-signed with an arrow validates clean",
				cards: []string{resignCard(resignLeg{"shapes.circle#Circle.scale", "def scale(self, by, about):"})},
			},
			{
				name:         "a method re-signed with a head that renames it is resign-head-mismatch at both gates",
				cards:        []string{resignCard(resignLeg{"shapes.circle#Circle.scale", "def resize(self, by):"})},
				planFindings: []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				root := copyChainFixture(t, "pythonchain")
				applyEdits(t, root, wholeFiles(tt.files))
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
				canonical, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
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
			// build is the code change the delta reports, applied to the fixture copy before DetectDrift runs.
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
				root := copyChainFixture(t, "pythonchain")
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
		perimeter := quarry.Symbol{ID: "shapes.circle#Circle.perimeter", File: circleFile}
		tests := []struct {
			name    string
			targets []string
			// created is the symbol the delta creates, the circle's perimeter method when zero.
			created quarry.Symbol
			// want is the files of the scope-outside-plan findings, nil when the targets cover the created symbol.
			want []string
		}{
			{name: "the method's own glyph covers it", targets: []string{"shapes.circle#Circle.perimeter"}},
			{name: "the method's handle covers it", targets: []string{"plan:shapes.circle#Circle.perimeter"}},
			{name: "its file path covers it", targets: []string{circleFile}},
			{name: "its file self glyph covers it", targets: []string{circleFile + "#"}},
			{name: "its module self glyph covers it", targets: []string{"shapes.circle#"}},
			{name: "its package self glyph covers it", targets: []string{"shapes#"}},
			{name: "another function of its module does not cover it", targets: []string{"shapes.circle#area"}, want: []string{circleFile}},
			{name: "another module does not cover it", targets: []string{"shapes.geo.square#"}, want: []string{circleFile}},
			{name: "a subpackage of its package does not cover it", targets: []string{"shapes.geo#"}, want: []string{circleFile}},
			{
				name:    "a package self glyph covers a direct subpackage's init",
				targets: []string{"shapes#"},
				created: quarry.Symbol{ID: "shapes.geo#tile", File: "src/shapes/geo/__init__.py"},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				created := tt.created
				if created.ID == "" {
					created = perimeter
				}
				delta := quarry.GitDeltaAnswer{DeltaAnswer: quarry.DeltaAnswer{Created: []quarry.Symbol{created}}}
				cards := []planparser.Card{{Number: 1, Slug: "one", Targets: tt.targets}}
				var got []string
				for _, f := range ScopeGuard(&planparser.Plan{Language: "python"}, cards, delta) {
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
