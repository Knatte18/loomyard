// classify.go classifies a card ref (a Targets/Uses entry, or one side of a Rename pair) by string shape alone,
// as a `plan:` handle, a glyph, a file path or a package-qualified symbol.
// It is the package's sole classifier and, per the Test Tier Purity Invariant, never stats the disk or spawns a process.

package planparser

import "strings"

// refKind is the shape of one card ref.
type refKind int

const (
	// refKindPath marks a ref classified as a file path.
	refKindPath refKind = iota
	// refKindSymbol marks a ref classified as a bare package-qualified symbol.
	refKindSymbol
	// refKindGlyph marks a ref classified as a glyph (contains "#").
	refKindGlyph
	// refKindHandle marks a ref classified as a "plan:"-prefixed handle.
	refKindHandle
)

// classifyRef returns the shape of raw by five rules, of which the first that matches decides:
//  1. raw begins with the literal prefix "plan:" -> refKindHandle.
//  2. raw contains "#" -> refKindGlyph.
//     This rule must precede the path rules below, because every Go glyph contains a "/" in its unit half,
//     so a "/"-based path rule reached first would send every Go glyph to refKindPath.
//  3. raw contains a "/", or raw contains a "." and the segment after the final "." is non-empty
//     and consists entirely of lowercase ASCII letters and ASCII digits -> refKindPath
//     (a nested path, or a bare filename with a lowercase extension, e.g. "list.go").
//  4. raw contains no "." and no "/" -> refKindPath as well:
//     an extensionless repository-root filename such as "Makefile", "LICENSE" or "Dockerfile".
//     This rule must stay: without it, such a filename would be a refKindSymbol with no legal spelling left,
//     since stripping a "//" worktree-root prefix hands back the identical bare token.
//  5. otherwise -> refKindSymbol, for an entry whose final dot-segment is not all-lowercase-alphanumeric
//     (e.g. "shedrecipe.Lookup").
//     "shedrecipe.lookup" is a known misclassification: its all-lowercase final segment makes it a refKindPath.
//
// A bare extensionless filename is a repository-root spelling only.
// Under a non-"." root:, the legal spelling for a root:-scoped extensionless file
// is its repository-root-relative file self glyph ("<root>/Makefile#"),
// because a lexical classifier cannot tell "<root>/Makefile" from a directory.
func classifyRef(raw string) refKind {
	if strings.HasPrefix(raw, HandlePrefix) {
		return refKindHandle
	}

	if strings.Contains(raw, "#") {
		return refKindGlyph
	}

	if strings.Contains(raw, "/") {
		return refKindPath
	}

	if dot := strings.LastIndex(raw, "."); dot != -1 {
		segment := raw[dot+1:]
		if segment != "" && isLowerAlphanumeric(segment) {
			return refKindPath
		}
	} else {
		// No "." and (per the rule above) no "/": an extensionless repository-root filename.
		return refKindPath
	}

	return refKindSymbol
}

// isLowerAlphanumeric reports whether s consists entirely of lowercase ASCII letters and ASCII digits.
// A non-ASCII rune never counts as lowercase.
func isLowerAlphanumeric(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
			continue
		}
		return false
	}
	return true
}
