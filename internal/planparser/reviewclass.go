// reviewclass.go holds ReviewExempt, which decides if a plan may skip Plan-Review.
// It also holds the plan's source and test classifiers.
// It reads card type labels and target paths alone, never a label the plan writer chooses for itself,
// so a risky card cannot talk its way out of review.

package planparser

import "path"

// ReviewExempt reports whether plan is exempt from Plan-Review:
// it has at least one card, every card's every TargetGroups entry is Prosa,
// and no Prosa target is a source file.
// Anything that fails to parse counts as a source file, so the function over-covers rather than under-covers.
func ReviewExempt(plan *Plan) bool {
	if len(plan.Cards) == 0 {
		return false
	}
	for _, c := range plan.Cards {
		for _, g := range c.TargetGroups {
			if g.Type != CardTypeProsa {
				return false
			}
			for _, t := range g.Refs {
				if isSourceTarget(plan, t) {
					return false
				}
			}
		}
	}
	return true
}

// isSourceTarget reports whether a Prosa target is a source file of a language row.
// It also reports true for a whole package or directory, and for a target it cannot tell apart from a source file.
func isSourceTarget(plan *Plan, target string) bool {
	if _, ok := planLanguage(plan); !ok {
		return !hasFileExtension(target)
	}
	gl, err := ParseRef(plan, target)
	if err != nil || !gl.IsSelf() {
		return true
	}
	unitPath, ok := gl.UnitPath()
	if !ok || !hasFileExtension(unitPath) {
		return true
	}
	_, isSource := plan.Languages().RowOfSourceExtension(path.Ext(unitPath))
	return isSource
}

// IsTestFile reports whether file, a slash-separated repository-relative path, is a test file of its language row.
// That is the row whose source file it is, and the plan's own for any other file or a plan with no glyph alphabet.
// A row that names no test-file pattern, and a language that names no row, read every path as a test file,
// so the answer over-covers rather than lets a test edit through.
func (p *Plan) IsTestFile(file string) bool {
	if row, ok := sourceFileRow(p, file); ok && p.GlyphLanguage() {
		return row.IsTestFile(file)
	}
	row, ok := p.Row()
	return !ok || row.IsTestFile(file)
}
