// normalize.go resolves a card's path refs by plan-format's root:/// rule
// (contracts/specs/loom-plan-spec.md, "Card path resolution: root: and //")
// and canonicalizes the eligible ones into glyph strings.

package planparser

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/quarry/glyph"
)

// normalizeCardPath resolves one card file-op path per the plan-format three-case rule:
// "//" paths are always worktree-root-relative;
// any other relative path is joined with root unless root is empty or ".";
// malformed paths (absolute, ".." escapes past the worktree root) keep what marks them malformed.
// An empty or single-"/"-prefixed raw must never be joined onto root:
// the join would turn "/etc/passwd" into a clean relative path and an empty entry into the root directory,
// and neither would then read as malformed.
func normalizeCardPath(root, raw string) string {
	if hasWorktreeRootEscape(raw) {
		return cleanPosixPath(raw[2:])
	}
	if raw == "" || strings.HasPrefix(raw, "/") {
		return cleanPosixPath(raw)
	}
	if root != "" && root != "." {
		return cleanPosixPath(root + "/" + raw)
	}
	return cleanPosixPath(raw)
}

// hasWorktreeRootEscape reports whether raw carries plan-format's "//"
// worktree-root-relative escape prefix.
func hasWorktreeRootEscape(raw string) bool {
	return len(raw) >= 2 && raw[0] == '/' && raw[1] == '/'
}

// cleanPosixPath returns p with forward slashes, lexically cleaned as by path.Clean, except that an empty p stays empty.
// It preserves the markers of a malformed path: a leading ".." and a leading "/".
func cleanPosixPath(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(filepath.ToSlash(p))
}

// normalizeCard rewrites card.Targets, card.Uses, both endpoints of every card.Pairs entry,
// and every card.TargetGroups[i].Refs/Pairs entry in place against root.
// Only path-shaped entries are resolved; any other, such as a symbol, passes through verbatim.
// RenameRaw is never normalized on either side: it holds unparsed sub-bullet text,
// captured verbatim so that it can be reported.
// A nil slice stays nil and an empty non-nil one stays non-nil.
// Card.Targets and Card.Pairs that equal the concatenation of TargetGroups[*].Refs and TargetGroups[*].Pairs
// in body order before the call still do after it.
func normalizeCard(card *Card, root string) {
	normalizeRefSlice(card.Targets, root)
	normalizeRefSlice(card.Uses, root)
	for i, p := range card.Pairs {
		card.Pairs[i] = MovePair{
			Old: normalizeRefIfPath(root, p.Old),
			New: normalizeRefIfPath(root, p.New),
		}
	}
	for i := range card.TargetGroups {
		normalizeRefSlice(card.TargetGroups[i].Refs, root)
		for j, p := range card.TargetGroups[i].Pairs {
			card.TargetGroups[i].Pairs[j] = MovePair{
				Old: normalizeRefIfPath(root, p.Old),
				New: normalizeRefIfPath(root, p.New),
			}
		}
	}
}

// normalizeRefSlice normalizes every path-shaped element of refs in place against root,
// preserving the nil vs empty-slice distinction.
func normalizeRefSlice(refs []string, root string) {
	for i, r := range refs {
		refs[i] = normalizeRefIfPath(root, r)
	}
}

// normalizeRefIfPath returns a path-shaped raw resolved against root, and a symbol-shaped raw unchanged.
// A symbol must never be joined to root:
// a non-empty root: would turn "shedrecipe.Lookup" into "internal/boardcli/shedrecipe.Lookup".
func normalizeRefIfPath(root, raw string) string {
	if _, disp := lookup(gateNormalizePath, raw); disp != dispKeep {
		return raw
	}
	return normalizeCardPath(root, raw)
}

// hasFileExtension reports whether raw's final path segment (its base name) carries a ".".
func hasFileExtension(raw string) bool {
	base := raw
	if idx := strings.LastIndex(raw, "/"); idx != -1 {
		base = raw[idx+1:]
	}
	return strings.Contains(base, ".")
}

// canonicalizablePath reports whether a path-shaped ref is eligible for glyph canonicalization:
// it carries a file extension, OR it carries no "/" at all.
//
// The extension half is load-bearing, not an optimization:
// a slashed extensionless path such as "internal/foo" is a bare directory,
// and canonicalizing it would give the valid unit self glyph "internal/foo#",
// hiding that the target is a directory.
//
// A slash-free extensionless name, such as the repository-root filename "LICENSE" or "Makefile", is eligible
// because the bare token is no valid glyph and never resolves, while "LICENSE#" does.
// One naming a repository-root DIRECTORY is eligible too:
// "docs" becomes its unit self glyph "docs#", the legal whole-package spelling.
func canonicalizablePath(raw string) bool {
	return hasFileExtension(raw) || !strings.Contains(raw, "/")
}

// canonicalizeCard rewrites in place every path-shaped ref on card
// that carries a file extension or no "/" at all into its canonical glyph string in lang,
// and records the pre-canonicalization surface lexeme into surface[cardKey][canonicalString].
// It covers Targets, Uses, both endpoints of every Pairs entry,
// and every TargetGroups[i].Refs entry and both endpoints of every TargetGroups[i].Pairs entry.
// card must already be normalized against the plan's root:.
//
// A glyph, a plan: handle or a symbol is left byte-identical:
// a glyph is already a complete repository-relative string, so converting it again would corrupt it.
// A SLASHED extensionless path, i.e. a directory, is left untouched too,
// as is a ref that has no glyph form.
func canonicalizeCard(card *Card, cardKey string, lang glyph.Language, surface map[string]map[string][]string) {
	canon := func(raw string) string {
		if _, disp := lookup(gateCanonicalizePath, raw); disp != dispKeep {
			return raw
		}
		if !canonicalizablePath(raw) {
			return raw
		}
		g, err := glyph.Self(lang, raw)
		if err != nil {
			return raw
		}
		canonical := g.String()
		if surface[cardKey] == nil {
			surface[cardKey] = make(map[string][]string)
		}
		// Never overwrite an earlier spelling: one card may spell one canonical ref two ways
		// across two of its own fields,
		// and keeping only the last would leave the other bullet un-rewritten.
		// A spelling the card repeats is kept once, so that no substitution is duplicated.
		if !slices.Contains(surface[cardKey][canonical], raw) {
			surface[cardKey][canonical] = append(surface[cardKey][canonical], raw)
		}
		return canonical
	}

	canonicalizeRefSlice(card.Targets, canon)
	canonicalizeRefSlice(card.Uses, canon)
	for i, p := range card.Pairs {
		card.Pairs[i] = MovePair{Old: canon(p.Old), New: canon(p.New)}
	}
	for i := range card.TargetGroups {
		canonicalizeRefSlice(card.TargetGroups[i].Refs, canon)
		for j, p := range card.TargetGroups[i].Pairs {
			card.TargetGroups[i].Pairs[j] = MovePair{Old: canon(p.Old), New: canon(p.New)}
		}
	}
}

// canonicalizeRefSlice applies canon to every element of refs in place,
// preserving the nil vs empty-slice distinction.
func canonicalizeRefSlice(refs []string, canon func(string) string) {
	for i, r := range refs {
		refs[i] = canon(r)
	}
}
