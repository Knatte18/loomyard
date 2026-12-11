// registry_test.go checks that the formatter registry covers every formatter kind the language table declares.

package sourceformat

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFormatters_CoverEveryDeclaredKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.FormatterKinds() {
		if _, ok := formatters[kind]; !ok {
			t.Errorf("formatters has no entry for the formatter kind %s; want one per declared kind", kind)
		}
	}
}
