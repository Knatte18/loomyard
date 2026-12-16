// registry_test.go checks that the remover registry covers every import remover kind the language table declares.

package unusedimports

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRemovers_CoverEveryDeclaredKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.ImportRemoverKinds() {
		if _, ok := removers[kind]; !ok {
			t.Errorf("removers has no entry for the import remover kind %s; want one per declared kind", kind)
		}
	}
}
