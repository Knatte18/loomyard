// websterretiredsteps_test.go pins that no webster way forward names `git reset --keep`;
// it also pins that no such way forward names a `lym webster reset` followed by `lym webster run --fresh`.
// The scan reads files only, so it stays in the untagged tier, and reuses the token matcher of `norecoverydeny_test.go`.

package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var (
	// retiredKeepForm is the git form a way forward never names, since a reset target performs it.
	retiredKeepForm = []string{"git", "reset", "--keep"}
	// retiredResetStep and retiredRunFreshStep are the pair a way forward never offers in that order on one line.
	retiredResetStep    = []string{"lym", "webster", "reset"}
	retiredRunFreshStep = []string{"lym", "webster", "run", "--fresh"}
)

// retiredStepsTextSurfaces are the module-root-relative directories whose files are scanned as plain text.
var retiredStepsTextSurfaces = []string{"contracts/specs", "contracts/stencils/webster"}

// retiredStepsGoModulePrefixes are directory-name prefixes under internal/.
// Their non-test Go string literals are scanned.
var retiredStepsGoModulePrefixes = []string{"webster"}

// scanRetiredSteps returns a hit for each retired step a line of text names:
// `git reset --keep`, or `lym webster reset` before `lym webster run --fresh`.
// Line numbers are 1-based and offset by firstLine-1.
func scanRetiredSteps(file, text string, firstLine int) []deniedRecoveryHit {
	var hits []deniedRecoveryHit
	for i, line := range strings.Split(text, "\n") {
		spans := deniedRecoveryTokenPattern.FindAllStringIndex(line, -1)
		resetAt := -1
		for j := range spans {
			switch {
			case tokensMatch(line, spans[j:], retiredKeepForm):
				hits = append(hits, deniedRecoveryHit{file: file, line: firstLine + i, form: strings.Join(retiredKeepForm, " ")})
			case resetAt < 0 && tokensMatch(line, spans[j:], retiredResetStep):
				resetAt = j
			case resetAt >= 0 && tokensMatch(line, spans[j:], retiredRunFreshStep):
				hits = append(hits, deniedRecoveryHit{file: file, line: firstLine + i, form: strings.Join(retiredResetStep, " ") + " ... " + strings.Join(retiredRunFreshStep, " ")})
			}
		}
	}
	return hits
}

// scanRetiredStepsGoFile scans the string literals of one Go source file.
func scanRetiredStepsGoFile(t *testing.T, f *scankit.File) []deniedRecoveryHit {
	t.Helper()
	fset := f.FileSet()
	var hits []deniedRecoveryHit
	ast.Inspect(f.AST(t, scankit.SharedMode), func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		hits = append(hits, scanRetiredSteps(f.Rel, text, fset.Position(lit.Pos()).Line)...)
		return true
	})
	return hits
}

// TestWebsterRetiredSteps_ScannedSurfaceHasNone fails for every retired step the scanned surface names.
// The failure names the file and line of each hit.
// A narrowed gate runs it only when a scanned file, the shared token matcher or scankit changes;
// a whole gate always runs it.
//
//testtiming:keep pins that no webster refusal, stencil or spec names git reset --keep or a reset followed by run --fresh, the retirement of both routes
//lym:guard
//lym:watch contracts/specs/* contracts/specs/*/* contracts/stencils/webster/* contracts/stencils/webster/*/*
//lym:watch internal/webster*/*.go internal/webster*/*/*.go cmd/lym/norecoverydeny_test.go
//lym:watch internal/testkit/scankit/*.go
func TestWebsterRetiredSteps_ScannedSurfaceHasNone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var hits []deniedRecoveryHit

	// The empty suffix in Exts selects every file but a test file.
	textScanned := scankit.Walk(t, scankit.Options{Roots: retiredStepsTextSurfaces, Exts: []string{""}}, func(f *scankit.File) {
		hits = append(hits, scanRetiredSteps(f.Rel, string(f.Data), 1)...)
	})
	scankit.RequireFloor(t, textScanned, 10, "webster retired-steps text surfaces")
	scanned := textScanned + scankit.Walk(t, scankit.Options{Roots: moduleDirsWithPrefix(t, retiredStepsGoModulePrefixes)}, func(f *scankit.File) {
		hits = append(hits, scanRetiredStepsGoFile(t, f)...)
	})

	scankit.RequireFloor(t, scanned, 20, "webster retired-steps scan")

	if len(hits) > 0 {
		lines := make([]string, len(hits))
		for i, h := range hits {
			lines[i] = fmt.Sprintf("%s:%d: names retired step %q; name a `lym webster reset` target and then a plain `lym webster run`", h.file, h.line, h.form)
		}
		t.Errorf("retired webster steps named:\n%s", strings.Join(lines, "\n"))
	}
}

// TestWebsterRetiredSteps_ScanSelfCheck plants each shape in an in-memory file and asserts the scan's verdict on it.
//
//testtiming:keep proves the TestWebsterRetiredSteps_ScannedSurfaceHasNone scan fires on each planted retired shape and stays quiet on a lone run --fresh
func TestWebsterRetiredSteps_ScanSelfCheck(t *testing.T) {
	tiergate.Require(t, 0)
	cases := []struct {
		name string
		text string
		want int
	}{
		{"reset keep", "way forward: run `git reset --keep abc123`", 1},
		{"reset then run fresh", "way forward: 1) lym webster reset --to start; 2) lym webster run --fresh", 1},
		{"reset then plain run", "way forward: 1) lym webster reset --to start; 2) lym webster run", 0},
		{"lone run fresh", "way forward: rm outcome.yaml, then `lym webster run --fresh`", 0},
		{"run fresh then reset", "`lym webster run --fresh`, or `lym webster reset --to start`", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := scanRetiredSteps("planted.md", tc.text, 1)
			if len(hits) != tc.want {
				t.Fatalf("scan(%q) = %d hit(s) %+v; want %d", tc.text, len(hits), hits, tc.want)
			}
		})
	}
}
