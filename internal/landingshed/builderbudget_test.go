// builderbudget_test.go caps the fixture builder calls in this package's test files,
// so a new rule test goes to internal/landingcore instead of building repositories here.

package landingshed_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most fixture builder calls this package's test files may hold together.
// A rule is tested as a table row in internal/landingcore, which builds no repository,
// so a new test of a rule over a hub raises the count and fails the cap.
const builderCallCap = 44

func TestLandingshedTests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/landingshed", builderCallCap,
		"test a rule as a table row in internal/landingcore, or add a step to the local-landing flow")
}
