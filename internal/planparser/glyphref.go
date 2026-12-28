// glyphref.go answers what a plan's language means for its refs; `ParseRef` is the one alphabet choice for a plan ref.
// This package keeps no glyph grammar of its own, so never trim "#" with `strings.TrimSuffix`,
// read `Glyph.Unit` as a disk path, or run a regex over a glyph string anywhere in it.

package planparser

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/quarry/glyph"
)

// ParseRef parses a `#`-shaped plan ref in the glyph alphabet of the language it is written in.
// A `plan:` handle is passed as its body, without the prefix.
// The language is the plan's own, unless the source files the plan names show another.
// It is the likeliest of the ref's [RefReadings].
func ParseRef(plan *Plan, ref string) (glyph.Glyph, error) {
	readings, err := RefReadings(plan, ref)
	if err != nil {
		return glyph.Glyph{}, err
	}
	return readings[0], nil
}

// ParseRefIn parses ref in the glyph alphabet lang.
// It serves a ref whose language is known from the code it belongs to, such as an id minted for a member.
func ParseRefIn(lang glyph.Language, ref string) (glyph.Glyph, error) {
	return glyph.Parse(lang, ref)
}

// noAlphabetError returns the error of reading ref in a plan whose language has no glyph alphabet.
func noAlphabetError(plan *Plan, ref string) error {
	return fmt.Errorf("plan language %q has no glyph alphabet to parse %q against", plan.Language, ref)
}

// UnparsedGlyph reports whether ref is a glyph-shaped ref that no language of the plan can parse.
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
// It reads ref in the Go alphabet whatever the plan's language, since a path is spelled in the Go unit alphabet under every language.
func PathEntryPath(ref string) (string, bool) {
	parsed, err := glyph.Parse(glyph.Go, ref)
	if err != nil || !parsed.IsSelf() {
		return "", false
	}
	return parsed.UnitPath()
}

// planLanguage returns the glyph alphabet of the row plan's language names.
// A row with no glyph alphabet, such as none, reports not-ok.
// So does a language that names no row.
// No glyph-side check may run against a plan that has opted out of the alphabet, or whose language: value names no row.
func planLanguage(plan *Plan) (glyph.Language, bool) {
	row, ok := plan.Row()
	if !ok || row.Plan.GlyphAlphabet == "" {
		return glyph.Language(""), false
	}
	return glyph.Language(row.Plan.GlyphAlphabet), true
}

// otherAlphabetsHint returns the way forward for entry, a ref no language of the plan can parse:
// the `language:` value of every row of the plan's table whose glyph alphabet parses entry.
// It returns "" when no alphabet parses entry, and when entry's unit is a source file, which fixes its language.
func otherAlphabetsHint(plan *Plan, entry string) string {
	if _, fixed := sourceFileRow(plan, entry); fixed {
		return ""
	}
	var values []string
	for _, row := range plan.Languages().Rows() {
		alphabet := glyph.Language(row.Plan.GlyphAlphabet)
		value := "`language: " + row.Plan.GlyphAlphabet + "`"
		if alphabet == "" || slices.Contains(values, value) {
			continue
		}
		if _, err := glyph.Parse(alphabet, entry); err == nil {
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		return ""
	}
	return fmt.Sprintf("; it parses as a glyph under %s, so name the source file that holds it on the card, under **Uses:** when the card does not change it, or set the plan's language to match when the plan changes no other", strings.Join(values, " or "))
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
// An empty language, the zero value of a plan built without a parse, names the table's absent plan language.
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
// Under a language with a glyph alphabet, a file pair is one whose two sides are both self glyphs;
// under a language without one, such as none, a file pair is one whose two sides both classify as file paths.
// It returns nil when no card holds a symbol pair and never reads the disk.
// plan supplies only the language.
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

// GoToolchain reports whether the plan changes or uses code under which Go source and toolchain semantics apply.
// It is true under a language of the go plan kind, an empty language included.
// Under another language with a glyph alphabet it is true when some ref of a parsed plan names code of that kind.
// It is false under none and an unrecognized language.
func (p *Plan) GoToolchain() bool {
	return p.ownRowIsGo() || p.refs.goToolchain
}

// GoToolchainAlphabet reports whether alphabet names a row of the go plan kind in the shipped language table.
// alphabet is a glyph alphabet's name, for use where no plan carries one.
// An empty alphabet names no row.
func GoToolchainAlphabet(alphabet string) bool {
	return alphabet != "" && (&Plan{Language: alphabet}).GoToolchain()
}

// GlyphLanguage reports whether the plan's language selects a glyph alphabet, which glyph-side checks need.
// It is false under none and under an unrecognized language.
// The alphabet itself is never returned: a caller parses a ref through ParseRef.
func (p *Plan) GlyphLanguage() bool {
	_, ok := planLanguage(p)
	return ok
}

// IsDiskCheckedTarget reports whether key, a canonicalized card target with any plan: handle already stripped, is still path-shaped.
// Such a key is one no glyph spells, such as a path whose directory holds a space,
// so it is judged by whether the path exists on disk.
func IsDiskCheckedTarget(key string) bool {
	_, disp := lookup(gateDiskCheckedTarget, key)
	return disp == dispKeep
}
