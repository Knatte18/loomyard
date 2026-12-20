// builderbudget_test.go caps the fixture builder call sites in this package's test files,
// so a new hub test extends a broad flow or goes to a lower tier instead of building hubs of its own.

package webstercli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most call sites into internal/hubforge and internal/gitkit that this package's test files hold.
const builderCallCap = 79

func TestWebsterCLITests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/webstercli", builderCallCap,
		"add the step to the family's broad flow over its rig, or add a row to internal/webstercore")
}
