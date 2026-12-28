// testfile.go tells the test files of a plan's languages from its other files.

package planparser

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
