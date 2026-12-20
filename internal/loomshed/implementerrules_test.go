// implementerrules_test.go tables which recorded implementer keeps a row from running.

package loomshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// TestImplementerBlocks covers which recorded implementer keeps a row from running.
func TestImplementerBlocks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const this, other = weaverengine.ImplementerWeaver, weaverengine.ImplementerWebster
	for _, tt := range []struct {
		name         string
		active       weaverengine.Implementer
		begunBatches int
		want         bool
	}{
		{"this row's own implementer with begun batches", this, 2, false},
		{"the other implementer with begun batches", other, 1, true},
		{"the other implementer with none", other, 0, false},
	} {
		if got := implementerBlocks(this, tt.active, tt.begunBatches); got != tt.want {
			t.Errorf("%s: implementerBlocks() = %v; want %v", tt.name, got, tt.want)
		}
	}
}
