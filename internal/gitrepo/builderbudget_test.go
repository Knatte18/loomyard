// builderbudget_test.go caps the fixture builder calls in this package's test files,
// so a new git effect extends its family's flow instead of building repositories in a test of its own.

package gitrepo_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builderCallCap is the most fixture builder calls this package's test files may hold together.
const builderCallCap = 390

func TestGitrepoTests_StayWithinTheBuilderCallCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireFixtureBuilderCap(t, "internal/gitrepo", builderCallCap,
		"add a step to the flow of the operation's family in flows_integration_test.go")
}
