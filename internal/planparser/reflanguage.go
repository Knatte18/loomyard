// reflanguage.go decides which language each ref of a plan belongs to, so a plan may change code of several languages.
// The source files a plan names say which languages it holds beside its own.

package planparser

import (
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/quarry/glyph"
)

// refLanguages is what a plan's refs show about the languages of the code it changes.
// The zero value shows no language beside the plan's own.
type refLanguages struct {
	// named are the rows of the source files the plan's cards name, first named first.
	named []langtable.Row
	// beside maps each ref, a handle by its body, to the rows of the source files named on a card that holds it.
	beside map[string][]langtable.Row
	// goToolchain reports that some ref names code of a row of the go plan kind.
	goToolchain bool
}

// readRefLanguages returns what the Targets and Uses of plan's cards show about their languages.
// Only a row with a glyph alphabet counts.
func readRefLanguages(plan *Plan) refLanguages {
	read := refLanguages{beside: map[string][]langtable.Row{}}
	for _, card := range plan.Cards {
		bodies := refBodies(card)
		var onCard []langtable.Row
		for _, body := range bodies {
			if row, ok := sourceFileRow(plan, body); ok {
				onCard = appendRow(onCard, row)
			}
		}
		for _, row := range onCard {
			read.named = appendRow(read.named, row)
			for _, body := range bodies {
				read.beside[body] = appendRow(read.beside[body], row)
			}
		}
	}

	judged := *plan
	judged.refs = read
	read.goToolchain = slices.ContainsFunc(read.named, isGoRow)
	for _, card := range plan.Cards {
		for _, body := range refBodies(card) {
			if g, err := ParseRef(&judged, body); err == nil && judged.namesGoCode(g) {
				read.goToolchain = true
			}
		}
	}
	return read
}

// refBodies returns card's Targets and Uses, each `plan:` handle as its body.
func refBodies(card Card) []string {
	refs := slices.Concat(card.Targets, card.Uses)
	for i, ref := range refs {
		if body, isHandle := HandleBody(ref); isHandle {
			refs[i] = body
		}
	}
	return refs
}

// appendRow appends row to rows unless a row of its name is there.
func appendRow(rows []langtable.Row, row langtable.Row) []langtable.Row {
	if slices.ContainsFunc(rows, func(other langtable.Row) bool { return other.Name == row.Name }) {
		return rows
	}
	return append(rows, row)
}

// ownRowIsGo reports whether the plan's own language names a row of the go plan kind.
func (p *Plan) ownRowIsGo() bool {
	row, ok := p.Row()
	return ok && isGoRow(row)
}

// sourceFileRow returns the row of the source file that body, a ref or a handle's body, names as a path or as its unit.
// It reports false when that is no source file of a row with a glyph alphabet.
// A member of a dotted unit, one the plan's own language spells as a name, names no source file either.
func sourceFileRow(plan *Plan, body string) (langtable.Row, bool) {
	unit, member, _ := strings.Cut(body, "#")
	row, ok := plan.Languages().RowOfSourceExtension(path.Ext(unit))
	if !ok || row.Plan.GlyphAlphabet == "" || member != "" && namesDottedUnit(plan, unit, body) {
		return langtable.Row{}, false
	}
	return row, true
}

// namesDottedUnit reports whether body, a member ref of unit, is a member of a dotted name in plan's own language.
// It is not one when a card names unit itself as a file.
func namesDottedUnit(plan *Plan, unit, body string) bool {
	own, ok := plan.Row()
	if !ok || !isDottedName(unit) || spellsUnitsAsPaths(own) {
		return false
	}
	if _, err := glyph.Parse(glyph.Language(own.Plan.GlyphAlphabet), body); err != nil {
		return false
	}
	return !plan.namesFile(unit)
}

// isDottedName reports whether unit holds a dot and no slash, so it may be a name as well as a file.
func isDottedName(unit string) bool {
	return strings.Contains(unit, ".") && !strings.Contains(unit, "/")
}

// namesFile reports whether some card's Targets or Uses name file, as a path or as its self glyph.
func (p *Plan) namesFile(file string) bool {
	return slices.ContainsFunc(p.Cards, func(card Card) bool {
		bodies := refBodies(card)
		return slices.Contains(bodies, file) || slices.Contains(bodies, file+"#")
	})
}

// RefReadings returns every glyph that ref may stand for in plan, the likeliest first.
// ref is a `#`-shaped plan ref or a handle's body.
// A self glyph is read in the plan's own alphabet, else as a path in the Go unit alphabet.
// A dotted, slash-free self glyph of no source file is also read in each dotted-unit language its card names.
// A member whose unit is a source file is read in that file's language alone.
// A dotted unit with no slash that the plan's own language spells as a name is a source file only when a card names it.
// Any other member is read in each alphabet of the plan's languages that parses it:
// the languages of the source files on a card holding ref, the plan's own, then those of its other source files.
// A dotted unit with no slash is read first in the languages whose units are no paths.
// It returns an error when ref has no reading, a [glyph.ParseError] unless plan's language has no glyph alphabet.
// The error is the plan's own alphabet's.
// A dotted, slash-free unit on cards naming only other languages' source files gets the first tried alphabet's.
func RefReadings(plan *Plan, ref string) ([]glyph.Glyph, error) {
	own, ok := planLanguage(plan)
	if !ok {
		return nil, noAlphabetError(plan, ref)
	}
	unit, member, _ := strings.Cut(ref, "#")
	if member == "" {
		return selfReadings(plan, own, unit, ref)
	}
	if row, ok := sourceFileRow(plan, ref); ok {
		return readIn([]glyph.Language{glyph.Language(row.Plan.GlyphAlphabet)}, ref)
	}
	readings, err := readIn(memberAlphabets(plan, unit, ref), ref)
	// A slashed or undotted unit is most likely a mistyped ref of the plan's own language, even beside another's file.
	if err != nil && !(isDottedName(unit) && namesOtherRowsOnly(plan, ref)) {
		// The plan's own alphabet words the error, whichever others were tried before it.
		_, err = glyph.Parse(own, ref)
	}
	return readings, err
}

// namesOtherRowsOnly reports whether the cards holding ref name source files, none of the plan's own language.
func namesOtherRowsOnly(plan *Plan, ref string) bool {
	own, _ := plan.Row()
	beside := plan.refs.beside[ref]
	return len(beside) > 0 && !slices.ContainsFunc(beside, func(row langtable.Row) bool { return row.Name == own.Name })
}

// readsAsDottedName reports whether some reading of ref in plan has a unit that is no path.
func readsAsDottedName(plan *Plan, ref string) bool {
	readings, err := RefReadings(plan, ref)
	return err == nil && slices.ContainsFunc(readings, func(g glyph.Glyph) bool {
		_, isPath := g.UnitPath()
		return !isPath
	})
}

// selfReadings returns the readings of ref, the self glyph of unit, in a plan whose alphabet is own, own's first.
func selfReadings(plan *Plan, own glyph.Language, unit, ref string) ([]glyph.Glyph, error) {
	readings, err := ownSelfReading(own, ref)
	if _, isSource := sourceFileRow(plan, ref); isSource || !isDottedName(unit) {
		return readings, err
	}
	var others []glyph.Language
	for _, row := range plan.refs.beside[ref] {
		alphabet := glyph.Language(row.Plan.GlyphAlphabet)
		if !spellsUnitsAsPaths(row) && alphabet != own && !slices.Contains(others, alphabet) {
			others = append(others, alphabet)
		}
	}
	dotted, _ := readIn(others, ref)
	if len(dotted) == 0 {
		return readings, err
	}
	return append(readings, dotted...), nil
}

// ownSelfReading returns the reading of ref, a self glyph, in the alphabet own, else as a path.
func ownSelfReading(own glyph.Language, ref string) ([]glyph.Glyph, error) {
	parsed, err := glyph.Parse(own, ref)
	if err == nil {
		return []glyph.Glyph{parsed}, nil
	}
	if asPath, pathErr := glyph.Parse(glyph.Go, ref); pathErr == nil && asPath.IsSelf() {
		return []glyph.Glyph{asPath}, nil
	}
	return nil, err
}

// readIn returns ref parsed in each of alphabets that accepts it, and the first one's error when none does.
func readIn(alphabets []glyph.Language, ref string) ([]glyph.Glyph, error) {
	var readings []glyph.Glyph
	var firstErr error
	for _, alphabet := range alphabets {
		parsed, err := glyph.Parse(alphabet, ref)
		if err == nil {
			readings = append(readings, parsed)
		} else if firstErr == nil {
			firstErr = err
		}
	}
	if len(readings) > 0 {
		return readings, nil
	}
	return nil, firstErr
}

// memberAlphabets returns the alphabets a member ref of unit may be written in, the likeliest first.
func memberAlphabets(plan *Plan, unit, ref string) []glyph.Language {
	own, _ := plan.Row()
	beside := plan.refs.beside[ref]
	var rows []langtable.Row
	if slices.ContainsFunc(beside, func(row langtable.Row) bool { return row.Name == own.Name }) {
		rows = appendRow(rows, own)
	}
	for _, row := range slices.Concat(beside, []langtable.Row{own}, plan.refs.named) {
		rows = appendRow(rows, row)
	}
	if isDottedName(unit) {
		var pathless, paths []langtable.Row
		for _, row := range rows {
			if spellsUnitsAsPaths(row) {
				paths = append(paths, row)
			} else {
				pathless = append(pathless, row)
			}
		}
		rows = append(pathless, paths...)
	}
	var alphabets []glyph.Language
	for _, row := range rows {
		if alphabet := glyph.Language(row.Plan.GlyphAlphabet); !slices.Contains(alphabets, alphabet) {
			alphabets = append(alphabets, alphabet)
		}
	}
	return alphabets
}

// spellsUnitsAsPaths reports whether the units of row's glyph alphabet are repository paths.
// The units of any other alphabet are dotted names, such as a namespace.
func spellsUnitsAsPaths(row langtable.Row) bool {
	if len(row.Files.SourceExtensions) == 0 {
		return false
	}
	_, err := glyph.Parse(glyph.Language(row.Plan.GlyphAlphabet), "dir/file"+row.Files.SourceExtensions[0]+"#member")
	return err == nil
}

// namesGoFile reports whether body names a source file of a row of the go plan kind as a path or as its unit.
// body is a ref or a handle's body.
// It is false for every body under a plan with no glyph alphabet.
func (p *Plan) namesGoFile(body string) bool {
	row, ok := sourceFileRow(p, body)
	return ok && isGoRow(row) && p.GlyphLanguage()
}

// namesGoCode reports whether g, a ref of the plan, names code of a row of the go plan kind.
// A self glyph of a directory says nothing of its language, so it counts as the plan's own.
func (p *Plan) namesGoCode(g glyph.Glyph) bool {
	unit, isPath := g.UnitPath()
	if isPath {
		if row, ok := p.Languages().RowOfSourceExtension(path.Ext(unit)); ok {
			return isGoRow(row)
		}
	}
	if g.IsSelf() {
		return !(isPath && hasFileExtension(unit)) && p.ownRowIsGo()
	}
	row, ok := p.Languages().PlanRow(string(g.Lang))
	return ok && isGoRow(row)
}

// RefNamesGoCode reports whether ref, a glyph or a `plan:` handle, names code of a row of the go plan kind.
// A ref no language of the plan can read counts as the plan's own.
func (p *Plan) RefNamesGoCode(ref string) bool {
	body := ref
	if stripped, isHandle := HandleBody(ref); isHandle {
		body = stripped
	}
	g, err := ParseRef(p, body)
	if err != nil {
		return p.ownRowIsGo()
	}
	return p.namesGoCode(g)
}

// ResignsMember reports whether a re-sign arrow on target may change that member's glyph.
// It may when the plan can read target in a language whose member glyphs hold a parameter list.
func (p *Plan) ResignsMember(target string) bool {
	readings, err := RefReadings(p, target)
	return err == nil && slices.ContainsFunc(readings, func(g glyph.Glyph) bool {
		row, ok := p.Languages().PlanRow(string(g.Lang))
		return !g.IsSelf() && ok && planKinds[row.Plan.Kind].resignsMembers
	})
}
