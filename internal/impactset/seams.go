// seams.go finds the top-level tests marked `//lym:seam` in the `_test.go` files of each package.
// It also picks those of them that a change concerns.

package impactset

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// seamLine is the `//lym:seam` marker.
var seamLine = argumentMarker("//lym:seam", "that reflects")

// SeamMalformed is a `//lym:seam` line whose argument is not one `<unit>#<Type>` token.
const SeamMalformed GuardScanKind = "seam-malformed"

// SeamTest is a test marked `//lym:seam`: the struct types its reflection walks, named by glyph.
type SeamTest struct {
	// Name is the top-level test function's name.
	Name string
	// Unit is the test's glyph unit: the package directory, or `<dir>_test` for a file whose package clause ends `_test`.
	Unit string
	// File is the worktree-relative, slash-separated path of the test file declaring the test.
	File string
	// Tier is the tier of that file.
	Tier int
	// Structs holds each marker's glyph, in comment order.
	Structs []string
}

// WithSeamGuards returns guards with the `//lym:seam` tests that changedPaths concern added to their directories.
// A change concerns such a test when it edits a Go file in the package of a struct the test marks.
// Only tests of a tier up to GuardTierCap are added, and a test guards already holds is not added twice.
// The directories searched are the keys of guards, and guards itself is left unchanged.
// The keys of guards and changedPaths are slash-separated.
// The keys are relative to worktree, and changedPaths are relative to the root the markers' units are written from.
func WithSeamGuards(worktree string, guards map[string][]GuardTest, changedPaths []string) (map[string][]GuardTest, error) {
	seams, err := FindSeamTests(worktree, slices.Sorted(maps.Keys(guards)))
	if err != nil {
		return nil, err
	}
	edited := map[string]bool{}
	for _, changed := range changedPaths {
		if path.Ext(changed) == ".go" {
			edited[path.Dir(changed)] = true
		}
	}
	joined := maps.Clone(guards)
	for dir, tests := range seams {
		for _, test := range tests {
			guard := GuardTest{Name: test.Name, Tier: test.Tier}
			if test.Tier <= GuardTierCap && test.marksStructIn(edited) && !slices.Contains(joined[dir], guard) {
				joined[dir] = append(slices.Clone(joined[dir]), guard)
			}
		}
	}
	return joined, nil
}

// marksStructIn reports whether the test marks a struct of a package in dirs.
func (s SeamTest) marksStructIn(dirs map[string]bool) bool {
	return slices.ContainsFunc(s.Structs, func(glyph string) bool {
		unit, _, _ := strings.Cut(glyph, "#")
		return dirs[strings.TrimSuffix(unit, "_test")]
	})
}

// FindSeamTests returns, per package directory, the tests with a `//lym:seam <unit>#<Type>` line in their doc comment.
// Each directory's tests are sorted by name.
// The caller passes the package directories, worktree-relative and slash-separated.
// Whether a glyph names a struct is not checked.
func FindSeamTests(worktree string, dirs []string) (map[string][]SeamTest, error) {
	return findMarkedTests(worktree, dirs, func(test SeamTest) string { return test.Name },
		func(markers fileMarkers) markedTests[SeamTest] { return markers.seams })
}

// seamTests returns the tests of the file marked `//lym:seam`, in file order.
func (f testFile) seamTests() ([]SeamTest, error) {
	unit := f.dir
	if strings.HasSuffix(f.syntax.Name.Name, "_test") {
		unit += "_test"
	}
	tier := FileTier(f.syntax)
	var tests []SeamTest
	err := f.eachMarkedTest(seamLine, func(test string, placed []placedMarker) error {
		var structs []string
		for _, line := range placed {
			glyph, ok := seamGlyph(line.arguments)
			if !ok {
				return f.scanError(SeamMalformed, line.line,
					fmt.Sprintf("%q is not one %s <unit>#<Type> token; way forward: write the marker as `%s <unit>#<Type>`, one struct per line", line.text, seamLine.text, seamLine.text))
			}
			structs = append(structs, glyph)
		}
		tests = append(tests, SeamTest{Name: test, Unit: unit, File: f.rel, Tier: tier, Structs: structs})
		return nil
	})
	return tests, err
}

// seamGlyph returns the marker's argument when it is exactly one token holding one `#` with a non-empty unit and member.
func seamGlyph(arguments []string) (string, bool) {
	if len(arguments) != 1 || strings.Count(arguments[0], "#") != 1 {
		return "", false
	}
	unit, member, _ := strings.Cut(arguments[0], "#")
	return arguments[0], unit != "" && member != ""
}
