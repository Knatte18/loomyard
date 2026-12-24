// `buildercap_test.go` caps the fixture builder call sites in this package's test files,
// so a new rule test goes to a rule table or a flow instead of building its own hub or repository.

package boardengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most fixture builder call sites this package's test files may hold together.
const builderCallCap = 194

func TestBoardEngineTests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/boardengine", builderCallCap,
		"test a rule as a row of the writer, sync or replay rule tables, or extend one of the four tier1 flows")
}
