// export_test.go exposes to the external tests whether a dependency kind has a layout.

package farmwire

import "github.com/Knatte18/loomyard/internal/langtable"

// HasLayout reports whether the dependency kind kind has an entry among the layouts.
func HasLayout(kind langtable.DependencyKind) bool {
	_, ok := dependencyLayouts[kind]
	return ok
}
