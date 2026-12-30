// discovered.go tells which types an app discovers by scanning its assemblies, such as controllers.
// No source file ties such a type to the app's `Program`.

package dotnetimpact

// discoveredBases are the framework classes whose derived classes an app discovers.
var discoveredBases = []string{"ControllerBase", "Controller", "Hub", "PageModel", "AbstractValidator", "Profile"}

// discoveredBaseNames is the set of the names of classes whose derived classes an app discovers.
type discoveredBaseNames map[string]bool

// newDiscoveredBaseNames returns the framework's classes of that kind and those sources derive from them.
// A class may derive from one directly or through others.
func newDiscoveredBaseNames(sources []sourceFile) discoveredBaseNames {
	names := discoveredBaseNames{}
	for _, base := range discoveredBases {
		names[base] = true
	}
	for changed := true; changed; {
		changed = false
		for _, source := range sources {
			for _, decl := range source.Types {
				if !names[decl.Name] && names.isDiscovered(decl) {
					names[decl.Name] = true
					changed = true
				}
			}
		}
	}
	return names
}

// isDiscovered reports whether an app discovers decl by its base or its attribute.
func (n discoveredBaseNames) isDiscovered(decl typeDecl) bool {
	return decl.APIController || n[decl.Base]
}
