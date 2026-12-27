// unfinishedtests.go renders the line naming the tests a tier run left unfinished when it was ended from outside.

package gatecli

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// unfinishedTestsShown caps the tests the line of unfinished tests names per package.
const unfinishedTestsShown = 10

// The clauses that open the line of unfinished tests, one per cause that ends a run.
const (
	openingAfterMemoryKill = "the tests running when the memory kill ended their test binary, which never reported a result"
	openingAfterTimeout    = "the tests that started and never reported a result before the tier's timeout ended the run"
)

// unfinishedTestsLine returns the line naming the tests an ended run left unfinished, or "" when there are none.
// unfinished maps a package to the tests that started in it and never reported a result.
// opening is the clause that says which tests these are and what ended the run.
// Each package names at most the first unfinishedTestsShown of its tests.
func unfinishedTestsLine(unfinished map[string][]string, opening string) string {
	if len(unfinished) == 0 {
		return ""
	}
	var packages []string
	for _, pkg := range slices.Sorted(maps.Keys(unfinished)) {
		tests := unfinished[pkg]
		shown := tests[:min(len(tests), unfinishedTestsShown)]
		named := pkg + ": " + strings.Join(shown, ", ")
		if more := len(tests) - len(shown); more > 0 {
			named += fmt.Sprintf(" and %d more", more)
		}
		packages = append(packages, named)
	}
	return "gate test: " + opening + ": " + strings.Join(packages, "; ")
}
