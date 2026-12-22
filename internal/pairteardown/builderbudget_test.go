//go:build !windows

// builderbudget_test.go caps the fixture builder calls in this package's test files,
// so a new rule test becomes a table row instead of building repositories.

package pairteardown_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most fixture builder calls this package's test files may hold together.
// A rule is tested as a row of TestTeardownRules, which builds no repository,
// so a new test of a rule over a hub raises the count and fails the cap.
const builderCallCap = 128

func TestPairteardownTests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/pairteardown", builderCallCap,
		"test a rule as a row of TestTeardownRules, or add a step to the ended-pair flow")
}
