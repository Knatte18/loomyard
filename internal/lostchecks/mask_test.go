// mask_test.go pins that the syntax registry covers the language table's test reader kinds.

package lostchecks

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSyntaxes_HoldEveryTestReaderKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.TestReaderKinds() {
		if syntaxes[kind].literalAt == nil {
			t.Errorf("syntaxes[%s] has no literal reader; want one", kind)
		}
	}
}
