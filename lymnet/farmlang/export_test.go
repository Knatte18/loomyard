// export_test.go exposes to the external tests whether a dependency kind has a layout.

package farmlang

// HasLayout reports whether the dependency kind kind has an entry among the layouts.
func HasLayout(kind DependencyKind) bool {
	_, ok := dependencyLayouts[kind]
	return ok
}
