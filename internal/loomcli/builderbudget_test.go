// builderbudget_test.go caps the fixture builder call sites in this package's test files,
// so a new hub test extends a family's broad test or goes to a lower tier instead of building hubs of its own.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most call sites into internal/hubforge and internal/gitkit that this package's test files hold.
const builderCallCap = 324

func TestLoomcliTests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/loomcli", builderCallCap,
		"add the step to the family's broad test over its registered hub, or test the rule as a tier0 row in the package that owns it")
}
