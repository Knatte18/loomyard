// builderbudget_test.go caps the fixture builder calls in this package's test files,
// so a new rule test goes to internal/fabriccore instead of building repositories here.

package fabricengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most fixture builder calls this package's test files may hold together.
// A rule is tested as a table row in internal/fabriccore, which builds no repository,
// so a new engine test of a rule raises the count and fails the cap.
// TestBoltSquash_FoldsOriginAndRealignsBothClones is why the cap holds its hub and second-clone builders:
// the squash's flow runs on both layouts of a hub, and its outcomes are table rows in internal/fabriccore.
const builderCallCap = 66

func TestEngineTests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/fabricengine", builderCallCap,
		"test a rule as a table row in internal/fabriccore, or extend the engine's existing test of the action kind or flow shape")
}
