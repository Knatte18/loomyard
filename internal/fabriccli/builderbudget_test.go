// builderbudget_test.go caps the fixture builder calls in this package's test files,
// so a new rule test goes to internal/fabriccore instead of building repositories here.

package fabriccli_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most fixture builder calls this package's test files may hold together.
// A rule is tested as a table row in internal/fabriccore, which builds no repository,
// so a new test of a rule over a hub raises the count and fails the cap.
const builderCallCap = 292

func TestFabricCLITests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/fabriccli", builderCallCap,
		"test a rule as a table row in internal/fabriccore, or add a step to one of the verb flows")
}
