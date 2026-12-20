// glyphchain_fileonly_test.go drives plans with no glyph alphabet over the Python fixture through the glyph chain:
// both plan gates, the done-checks, drift detection and the scope guard.

package planglyph

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
)

// TestGlyphChain_FileOnly runs plans of the none language over a copy of the Python fixture.
// Their cards name whole files by path.
// No step reads a target as a glyph:
// the plan gates run their file-level checks alone, the done-checks and drift detection report nothing,
// and the scope guard covers a changed symbol by the file or directory a card names.
func TestGlyphChain_FileOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const newFile = "src/shapes/hexagon.py"

	t.Run("gates and done-checks", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			cards []string
			// files are written into the fixture copy before the plan is checked.
			files map[string]string
			// findings is the exact finding set of both plan gates.
			findings []findingKey
			// build is written into the fixture copy after both gates, before DoneChecks runs.
			build map[string]string
		}{
			{
				name:  "an Edit of a source file and a non-source file passes both gates",
				cards: []string{editCard(circleFile, "README.md")},
				files: map[string]string{"README.md": "# fixture\n"},
			},
			{
				name:     "an Edit of a file not on disk is path-missing at both gates",
				cards:    []string{editCard(newFile)},
				findings: []findingKey{{"path-missing", "1-card1", SeverityBlocking}},
			},
			{
				name:  "a Create of a new file passes both gates and runs no done-check",
				cards: []string{"**Create:**\n- `" + newFile + "`\n\n**Intent:** create\n"},
				build: map[string]string{newFile: "def side(radius):\n    return radius\n"},
			},
			{
				name:  "a glyph-shaped ref is never resolved, so a member no alphabet finds passes both gates",
				cards: []string{editCard("shapes.circle#Circle.missing")},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				root := copyChainFixture(t, "pythonchain")
				applyEdits(t, root, wholeFiles(tt.files))
				dir, plan := writeLanguagePlan(t, "none", tt.cards)
				assertPlanGate(t, plan, root, tt.findings)
				assertDispatch(t, plan, root, tt.findings)
				applyEdits(t, root, wholeFiles(tt.build))
				reparsed, err := planparser.ParsePlan(dir)
				if err != nil {
					t.Fatalf("ParsePlan(%q) returned error: %v", dir, err)
				}
				findings, err := DoneChecks(reparsed, reparsed.Cards, root)
				if err != nil {
					t.Fatalf("DoneChecks(...) returned error: %v", err)
				}
				if len(findings) != 0 {
					t.Errorf("DoneChecks findings = %+v; want none", sortedKeys(findings))
				}
			})
		}
	})

	t.Run("drift", func(t *testing.T) {
		t.Parallel()
		root := copyChainFixture(t, "pythonchain")
		applyEdits(t, root, []codeEdit{replaceText(circleFile, "def area(radius):\n    return radius * radius\n", "")})
		dir, plan := writeLanguagePlan(t, "none", []string{editCard(circleFile)})
		delta := quarry.DeltaAnswer{Deleted: []quarry.Symbol{{ID: "shapes.circle#area", File: circleFile}}}
		findings, err := DetectDrift(plan, plan, dir, root, quarry.GitDeltaAnswer{DeltaAnswer: delta}, nil, "deadbeef", driftTestTimestamp)
		if err != nil {
			t.Fatalf("DetectDrift(...) returned error: %v", err)
		}
		if len(findings) != 0 {
			t.Errorf("DetectDrift findings = %+v; want none", sortedKeys(findings))
		}
		if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "`"+circleFile+"`") {
			t.Errorf("card 1 = %q; want it to still name `%s`", got, circleFile)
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
		}{
			{name: "its file covers it", targets: []string{circleFile}},
			{name: "its directory covers it", targets: []string{"src/shapes"}},
			{name: "another file of its directory does not cover it", targets: []string{"src/shapes/__init__.py"}, want: []string{circleFile}},
			{name: "a subdirectory does not cover it", targets: []string{"src/shapes/geo"}, want: []string{circleFile}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				cards := []planparser.Card{{Number: 1, Slug: "one", Targets: tt.targets}}
				var got []string
				for _, f := range ScopeGuard(&planparser.Plan{Language: "none"}, cards, created) {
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
