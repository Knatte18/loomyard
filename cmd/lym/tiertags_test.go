// tiertags_test.go enforces the tier half of `PATTERN-test-speed` over every test file of the repository.
// Each test function opens with `tiergate.Require` naming its tier, and the test functions of one file name one tier.
// No test file carries a tier build tag or a retired tier spelling.

package main

import (
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/tierlint"
)

// TestTierTags_OneTierPerTestFile fails for a test function that does not open with `tiergate.Require`.
// It also fails for a test file whose functions name two tiers.
// It also fails for a test file whose constraint names a tier tag or a retired tier spelling.
//
//lym:guard
//lym:only darn-guards parent-align finalize
func TestTierTags_OneTierPerTestFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var failures []string
	scanned := scankit.Walk(t, scankit.Options{Filter: scankit.Test}, func(f *scankit.File) {
		if failure := tierlint.FileFailure(f.Rel, f.Data); failure != "" {
			failures = append(failures, failure)
		}
	})
	scankit.RequireFloor(t, scanned, 1000, "tier guard")
	sort.Strings(failures)
	if len(failures) > 0 {
		t.Errorf("`PATTERN-test-speed` violated:\n%s", strings.Join(failures, "\n"))
	}
}
