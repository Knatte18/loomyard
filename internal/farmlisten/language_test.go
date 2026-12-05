// language_test.go covers that the hub side's kind registries hold an entry for every kind the language table declares.

package farmlisten

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestKindRegistries_CoverEveryDeclaredKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.ToolchainKinds() {
		if _, ok := hubToolchains[kind]; !ok {
			t.Errorf("hubToolchains has no entry for the toolchain kind %s; want one for each declared kind", kind)
		}
	}
	for _, kind := range langtable.DependencyKinds() {
		if _, ok := hubDependencyKinds[kind]; !ok {
			t.Errorf("hubDependencyKinds has no entry for the dependency kind %s; want one for each declared kind", kind)
		}
	}
}
