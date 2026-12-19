// buildercap_test.go caps the fixture builder call sites in this package's test files,
// so a new rule test goes to a rule table or a flow instead of building its own hub or repository.

package creelcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most fixture builder call sites this package's test files may hold together.
const builderCallCap = 98

func TestCreelCLITests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/creelcli", builderCallCap,
		"add a TestCreelCLI step on the shared hub, or a row of an internal/creelengine table")
}
