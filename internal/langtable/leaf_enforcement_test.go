// leaf_enforcement_test.go enforces internal/langtable's import cap from PATTERN-language-table:
// production code in internal/langtable imports the standard library and the YAML library alone.

package langtable

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLeafInvariant_StandardLibraryAndYAMLOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.AssertImportAllowlistNoStale(t, "internal/langtable", "gopkg.in/yaml.v3")
}
