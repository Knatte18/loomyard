// export_test.go exposes to the external tests whether a dependency kind has a layout.

package farmlang

// HasLayout reports whether the dependency kind kind has a layout.
func HasLayout(kind DependencyKind) bool {
	_, ok := dependencyLayouts[kind]
	return ok
}
