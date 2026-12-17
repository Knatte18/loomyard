// language_test.go covers that the hub side's kind registries hold an entry for every kind a farm language may name.

package farmcaller

import (
	"testing"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestKindRegistries_CoverEveryDeclaredKind(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	for _, kind := range farmlang.ToolchainKinds() {
		if _, ok := hubToolchains[kind]; !ok {
			t.Errorf("hubToolchains has no entry for the toolchain kind %s; want one for each declared kind", kind)
		}
	}
	for _, kind := range farmlang.DependencyKinds() {
		if _, ok := hubDependencyKinds[kind]; !ok {
			t.Errorf("hubDependencyKinds has no entry for the dependency kind %s; want one for each declared kind", kind)
		}
	}
}
