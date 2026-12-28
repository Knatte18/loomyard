// shape.go answers what shape a plan ref has: the plain tests of its kind, its prose name and the disk path it names.
// Per PATTERN-sole-parsers, only this file and classify.go may compare refKind or call classifyRef outside _test.go.
// It never reads the disk.

package planparser

// isPathRef reports whether ref is shaped as a file path.
func isPathRef(ref string) bool {
	return classifyRef(ref) == refKindPath
}

// isSymbolRef reports whether ref is shaped as a bare package-qualified symbol.
func isSymbolRef(ref string) bool {
	return classifyRef(ref) == refKindSymbol
}

// isGlyphRef reports whether ref is shaped as a glyph; a `plan:` handle is not one.
func isGlyphRef(ref string) bool {
	return classifyRef(ref) == refKindGlyph
}

// refShapeName returns the prose name of the shape of ref, such as "a file path".
func refShapeName(ref string) string {
	return refKindName(classifyRef(ref))
}

// diskPathForRef maps raw to the disk-relative path it names, and reports false when raw names no path.
// A path-shaped raw maps to itself.
// A glyph-shaped raw maps to its unit's path only for a self glyph in a plan with a glyph alphabet.
// A member glyph names a symbol within its unit, not the unit itself.
// Checking the unit's directory would answer a different question.
// Every other glyph, and any plan: handle or bare symbol, reports false.
func diskPathForRef(plan *Plan, raw string) (string, bool) {
	switch classifyRef(raw) {
	case refKindPath:
		return raw, true
	case refKindGlyph:
		if _, ok := planLanguage(plan); !ok {
			return "", false
		}
		g, err := ParseRef(plan, raw)
		if err != nil || !g.IsSelf() {
			return "", false
		}
		return g.UnitPath()
	default:
		return "", false
	}
}

// refKindName returns the prose name of k, such as "a file path".
func refKindName(k refKind) string {
	switch k {
	case refKindPath:
		return "a file path"
	case refKindSymbol:
		return "a bare symbol"
	case refKindGlyph:
		return "a glyph"
	case refKindHandle:
		return "a plan: handle"
	}
	// Unreachable while classifyRef returns only the kinds named above.
	// It reports rather than panics: this package is lenient at card level,
	// and a shape it cannot name must still be reported, not crash the whole validation pass.
	return "an unrecognized shape"
}
