// languagemismatch.go implements languageMismatchFindings, the resolve-backed half of plan-language-mismatch.
// It refuses a plan whose targets resolve only into another row's files.

package planglyph

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/quarry"
)

// languageEvidence gathers the language rows of the files a plan's targets name or resolve into.
// A file counts toward the row whose source extensions hold its extension, when that row has a glyph alphabet.
type languageEvidence struct {
	languages langtable.Table
	// own is the name of the plan's own row.
	own string
	// ownSeen reports a file of the plan's own row, named or resolved into.
	ownSeen bool
	// resolved are the other rows a target resolves into, first seen first.
	resolved []langtable.Row
	// named are the other rows a path target names, first seen first.
	named []langtable.Row
}

// note counts file toward its row;
// named marks a file a path target names rather than one a target resolves into.
func (e *languageEvidence) note(file string, named bool) {
	row, ok := e.languages.RowOfSourceExtension(path.Ext(file))
	if !ok || row.Plan.GlyphAlphabet == "" {
		return
	}
	if row.Name == e.own {
		e.ownSeen = true
		return
	}
	rows := &e.resolved
	if named {
		rows = &e.named
	}
	if !slices.ContainsFunc(*rows, func(other langtable.Row) bool { return other.Name == row.Name }) {
		*rows = append(*rows, row)
	}
}

// noteListing notes every file of listing and of its subdirectories as resolved into.
func (e *languageEvidence) noteListing(listing quarry.DirAnswer) {
	for _, file := range listing.Files {
		e.note(file.Name, false)
	}
	for _, dir := range listing.Dirs {
		e.noteListing(dir)
	}
}

// languageMismatchFindings reports plan-language-mismatch over results, the batched resolve answers.
// It fires for a plan whose targets name files of another language row and none of its own.
// The finding is blocking and attributed to no card.
// Evidence of a row is a path target naming one of its files, or a found or multipart answer with a symbol in one.
// A found self glyph whose listing holds such a file is evidence too.
// A path target naming another row's file counts only beside a target that is not a file path.
// A plan of file paths alone is the pure half's to judge.
// It never fires when a non-path target other than a Create target has no found or multipart answer, since that glyph's own finding stands.
// It never fires when a card creates a declaration whose head begins with a Go keyword, since the batched resolve never sees a handle and such a handle names new Go code.
// It never fires for a plan whose own language is not of the go plan kind.
// A file path of the plan's own row that a card creates is evidence of its language.
// plan holds every card, none of them done, so the finding judges the whole plan.
func languageMismatchFindings(plan *planparser.Plan, results []quarry.ResolveResult) []Finding {
	own, _ := plan.Row()
	if own.Plan.Kind != langtable.PlanGo {
		return nil
	}
	for _, c := range plan.Cards {
		for _, declaration := range c.Declarations {
			if opensGoDeclaration(declaration.Decl) {
				return nil
			}
		}
	}

	evidence := languageEvidence{languages: plan.Languages(), own: own.Name}
	var nonPathTarget bool
	nonPathGlyphs := map[string]bool{}
	createTargets := createTargetSet(plan)
	for _, c := range plan.Cards {
		for _, target := range c.Targets {
			file, isPath := planparser.PathEntryPath(target)
			if planparser.IsHandleRef(target) || createTargets[target] {
				// A created file of another row is left unnoted: the check that reads the disk paths alone judges it.
				if row, ok := evidence.languages.RowOfSourceExtension(path.Ext(file)); isPath && ok && row.Name == own.Name {
					evidence.ownSeen = true
				}
				nonPathTarget = true
				continue
			}
			if !isPath || path.Ext(file) == "" {
				nonPathGlyphs[target] = true
				continue
			}
			evidence.note(file, true)
		}
	}

	// Symbols and Listing are set only on a found or multipart answer.
	// A non-path target with any other answer is that glyph's own finding,
	// and it hides what language the target belongs to, so no mismatch is judged.
	for _, r := range results {
		if nonPathGlyphs[r.Target] {
			if len(r.Symbols) == 0 && r.Listing == nil && r.Listings == nil {
				return nil
			}
			nonPathTarget = true
		}
		for _, s := range r.Symbols {
			evidence.note(s.File, false)
		}
		if r.Listing != nil {
			evidence.noteListing(*r.Listing)
		}
	}

	foreign := evidence.resolved
	if nonPathTarget {
		foreign = append(foreign, evidence.named...)
	}
	if evidence.ownSeen || len(foreign) == 0 {
		return nil
	}
	files, way := planparser.DescribeForeignRows(foreign)
	return []Finding{{
		Check:    "plan-language-mismatch",
		Detail:   fmt.Sprintf("the plan's language is %q but its targets resolve into %s; %s", plan.Language, files, way),
		Severity: SeverityBlocking,
	}}
}

// opensGoDeclaration reports whether head begins with the Go keyword func, type, var or const.
func opensGoDeclaration(head string) bool {
	fields := strings.Fields(head)
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "func", "type", "var", "const":
		return true
	}
	return false
}
