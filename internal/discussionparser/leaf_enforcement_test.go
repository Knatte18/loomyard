// leaf_enforcement_test.go enforces the import cap of PATTERN-sole-parsers on internal/discussionparser:
// its production code imports the standard library and the packages of allowedImports, nothing else.

package discussionparser

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports is the allowlist of non-stdlib imports: the fence scanner and the atomic file write.
var allowedImports = []string{
	"github.com/Knatte18/loomyard/internal/codefence",
	"github.com/Knatte18/loomyard/internal/fsx",
}

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/discussionparser", allowedImports...)
}
