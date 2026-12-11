// glyphref.go holds the glyph-side helpers classify.go and the rest of the package delegate to, so classify.go itself stays a shape-only file.
// Per the glyph-conversion-chokepoint Shared Decision, ParseRef is the one alphabet choice for a plan ref and delegates to glyph.Parse with no local grammar of its own:
// no strings.TrimSuffix(raw, "#"), no reading Glyph.Unit as a disk path, and no regex over a glyph string anywhere in this package.

package planparser

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/quarry/glyph"
)

// ParseRef parses a `#`-shaped plan ref, or a `plan:` handle's body the caller already stripped, against the alphabet plan's language selects.
// Under a language with no glyph alphabet, such as none, it returns an error and parses nothing.
// Under go it is the Go alphabet's parse.
// Under any other alphabet, such as csharp or python, a ref that alphabet accepts is its glyph.
// A ref only the Go alphabet accepts is returned only when it is a self glyph:
// quarry spells a path in the Go unit alphabet.
// Any other ref returns the plan alphabet's parse error.
func ParseRef(plan *Plan, ref string) (glyph.Glyph, error) {
	lang, ok := planLanguage(plan)
	if !ok {
		return glyph.Glyph{}, fmt.Errorf("plan language %q has no glyph alphabet to parse %q against", plan.Language, ref)
	}
	parsed, err := glyph.Parse(lang, ref)
	if err == nil || lang == glyph.Go {
		return parsed, err
	}
	if goGlyph, goErr := glyph.Parse(glyph.Go, ref); goErr == nil && goGlyph.IsSelf() {
		return goGlyph, nil
	}
	return glyph.Glyph{}, err
}

// UnparsedGlyph reports whether ref is a glyph-shaped ref that the plan's language cannot parse.
// A ref is glyph-shaped when it holds "#" and no `plan:` prefix.
// Under a language with no glyph alphabet, such as none, every glyph-shaped ref is one.
// Such a ref names neither a file nor a member a ref comparison can place,
// so a reader cannot tell which code it overlaps.
func UnparsedGlyph(plan *Plan, ref string) bool {
	if _, disp := lookup(gateUnparsedGlyph, ref); disp != dispKeep {
		return false
	}
	_, err := ParseRef(plan, ref)
	return err != nil
}

// PathEntryPath returns the worktree-relative path a canonicalized path entry names, and false when ref is not a self glyph.
// It reads ref in the Go alphabet whatever the plan's language, since quarry spells a path in the Go unit alphabet under every language.
// It is the one place a ref is read as a path regardless of language, so a caller that compares a ref's file extension never chooses an alphabet itself.
func PathEntryPath(ref string) (string, bool) {
	parsed, err := glyph.Parse(glyph.Go, ref)
	if err != nil || !parsed.IsSelf() {
		return "", false
	}
	return parsed.UnitPath()
}

// planLanguage returns the glyph alphabet of the row plan's language names, as the glyph package spells it.
// A row with no glyph alphabet, such as none, reports not-ok.
// So does a language that names no row, which checkLanguageRecognized reports.
// No glyph-side check may run against a plan that has opted out of the alphabet, or whose language: value names no row.
func planLanguage(plan *Plan) (glyph.Language, bool) {
	row, ok := plan.Row()
	if !ok || row.Plan.GlyphAlphabet == "" {
		return glyph.Language(""), false
	}
	return glyph.Language(row.Plan.GlyphAlphabet), true
}

// otherAlphabetsHint returns the way forward for entry, a ref the plan's own alphabet own rejects:
// the `language:` value of every other row whose glyph alphabet parses entry, read from the plan's table.
// It returns "" when no other alphabet parses entry.
func otherAlphabetsHint(plan *Plan, own glyph.Language, entry string) string {
	var values []string
	for _, row := range plan.Languages().Rows() {
		alphabet := glyph.Language(row.Plan.GlyphAlphabet)
		value := "`language: " + row.Plan.GlyphAlphabet + "`"
		if alphabet == "" || alphabet == own || slices.Contains(values, value) {
			continue
		}
		if _, err := glyph.Parse(alphabet, entry); err == nil {
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		return ""
	}
	return fmt.Sprintf("; it parses as a glyph under %s, so set the plan's language to match", strings.Join(values, " or "))
}

// Languages returns the language table the plan's language resolves against:
// the one its parse was handed, or the shipped table for a plan built without a parse.
func (p *Plan) Languages() langtable.Table {
	if p.languages == nil {
		return langtable.Shipped()
	}
	return *p.languages
}

// Row returns the language row the plan's language names, and whether it names one.
// The language names a row by the row's name or its glyph alphabet's name.
// An absent language names the table's absent plan language.
func (p *Plan) Row() (langtable.Row, bool) {
	return p.Languages().PlanRow(p.Language)
}

// kind returns the plan-language code of the plan's row; a language that names no row turns on none.
func (p *Plan) kind() planKind {
	row, ok := p.Row()
	if !ok {
		return planKinds[langtable.PlanNone]
	}
	return planKinds[row.Plan.Kind]
}

// SymbolRenamePairs returns, in card order and pair order, every pair of every cards entry's Pairs that is a symbol pair: every pair but a file pair.
// Under a language planLanguage accepts, a file pair is one isFileRenamePair reports;
// under a language it rejects, such as none, a file pair is one whose two sides both classify as file paths.
// It returns nil when no card holds a symbol pair and never reads the disk.
// plan supplies only the language, so a caller passes the cards it checks: the whole plan's for the plan gate, a batch's for webster.
func SymbolRenamePairs(plan *Plan, cards []Card) []MovePair {
	_, typed := planLanguage(plan)
	var symbolPairs []MovePair
	for _, card := range cards {
		for _, pair := range card.Pairs {
			if typed && isFileRenamePair(plan, pair) {
				continue
			}
			if !typed && isUntypedFileRenamePair(pair) {
				continue
			}
			symbolPairs = append(symbolPairs, pair)
		}
	}
	return symbolPairs
}

// isUntypedFileRenamePair reports whether both sides of p classify as file paths, the only file-pair test a plan with no glyph alphabet has.
func isUntypedFileRenamePair(p MovePair) bool {
	if _, disp := lookup(gateUntypedFileRenamePair, p.Old); disp != dispKeep {
		return false
	}
	_, disp := lookup(gateUntypedFileRenamePair, p.New)
	return disp == dispKeep
}

// GoToolchain reports whether the plan's row has the go plan kind.
// Then the checks that read Go source or Go toolchain semantics run.
// It is true under go or an absent language, and false under csharp, none and an unrecognized language.
func (p *Plan) GoToolchain() bool {
	return p.kind().goToolchain
}

// GoToolchainAlphabet reports whether alphabet names a row of the go plan kind in the shipped language table.
// alphabet is a glyph alphabet's name, such as a quarry answer carries.
// An empty alphabet names no row.
// A reader of an answer that no plan carries asks it before it reads a declaration's file as Go source.
func GoToolchainAlphabet(alphabet string) bool {
	return alphabet != "" && (&Plan{Language: alphabet}).GoToolchain()
}

// ResignsMembers reports whether the plan's row has the csharp plan kind, whose re-sign arrows change a member's glyph.
// Such a plan rebinds a recorded re-sign to its minted glyph.
// A later card naming the member waits for the batch that re-signs it.
func (p *Plan) ResignsMembers() bool {
	return p.kind().resignsMembers
}

// GlyphLanguage reports whether the plan's language selects a glyph alphabet, so glyph-side checks run.
// It is false under none and under an unrecognized language.
// The alphabet itself is never returned: a caller parses a ref through ParseRef.
func (p *Plan) GlyphLanguage() bool {
	_, ok := planLanguage(p)
	return ok
}

// IsDiskCheckedTarget reports whether key, a canonicalized card target with any plan: handle already stripped, is still path-shaped.
// Canonicalization spells every path it can as a self glyph, so such a key is one no glyph spells, such as a path whose directory holds a space;
// quarry rejects it before resolution, and a done-check judges it by whether the path exists on disk.
func IsDiskCheckedTarget(key string) bool {
	_, disp := lookup(gateDiskCheckedTarget, key)
	return disp == dispKeep
}
