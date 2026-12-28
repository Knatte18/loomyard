// seams.go finds the top-level tests marked `//lym:seam` in the `_test.go` files of each package.

package impactset

import (
	"fmt"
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
	// Structs holds each marker's glyph, in comment order.
	Structs []string
}

// FindSeamTests returns, per package directory, the tests with a `//lym:seam <unit>#<Type>` line in their doc comment.
// Each directory's tests are sorted by name.
// The caller passes the package directories, worktree-relative and slash-separated.
// Whether a glyph names a struct is not checked.
func FindSeamTests(worktree string, dirs []string) (map[string][]SeamTest, error) {
	return findMarkedTests(worktree, dirs, func(test SeamTest) string { return test.Name }, func(file testFile) ([]SeamTest, error) {
		unit := file.dir
		if strings.HasSuffix(file.syntax.Name.Name, "_test") {
			unit += "_test"
		}
		var tests []SeamTest
		err := file.eachMarkedTest(seamLine, func(test string, placed []placedMarker) error {
			var structs []string
			for _, line := range placed {
				glyph, ok := seamGlyph(line.arguments)
				if !ok {
					return file.scanError(SeamMalformed, line.line,
						fmt.Sprintf("%q is not one %s <unit>#<Type> token; way forward: write the marker as `%s <unit>#<Type>`, one struct per line", line.text, seamLine.text, seamLine.text))
				}
				structs = append(structs, glyph)
			}
			tests = append(tests, SeamTest{Name: test, Unit: unit, File: file.rel, Structs: structs})
			return nil
		})
		return tests, err
	})
}

// seamGlyph returns the marker's argument when it is exactly one token holding one `#` with a non-empty unit and member.
func seamGlyph(arguments []string) (string, bool) {
	if len(arguments) != 1 || strings.Count(arguments[0], "#") != 1 {
		return "", false
	}
	unit, member, _ := strings.Cut(arguments[0], "#")
	return arguments[0], unit != "" && member != ""
}
