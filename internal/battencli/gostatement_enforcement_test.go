// gostatement_enforcement_test.go refuses a go statement in this package's production files:
// a pass run inside its host's process must hand a goroutine's panic to the catcher its context carries.

package battencli_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNoBareGoStatement(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.RequireNoGoStatements(t, "internal/battencli", nil, "start the goroutine with gopanic.Go")
}
