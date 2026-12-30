// join.go implements JoinParts,
// the plan format's write path for a plan joined from the plans of the parts of a split task,
// and ExportMet, the test of whether a part's plan delivers an export.

package planparser

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lazyregexp"
)

// ErrJoinRefused is wrapped by every error JoinParts returns for a defect in the parts,
// raised before any file is written.
var ErrJoinRefused = errors.New("planparser: join refused")

// JoinPart is one part of a split task:
// its name, the directory holding its plan, and its exports as the parts file spells them.
type JoinPart struct {
	Name    string
	Dir     string
	Exports []string
}

// JoinedCard says where one card of a part landed in the joined plan.
type JoinedCard struct {
	Part string
	From int
	To   int
	File string
}

// JoinResult lists the joined plan's cards in their new order.
// ProseMentions holds the lines of the joined plan left with a card reference, or a possible one, for a reader to judge.
type JoinResult struct {
	Cards         []JoinedCard
	ProseMentions []ProseMention
}

// canonicalRenameMechanic is the `## Rename mechanic` section body every plan with a Rename card carries.
const canonicalRenameMechanic = `1. For a file pair (both sides file self glyphs or paths), run ` + "`git mv <old> <new>`" + ` FIRST, before any other change to the moved file.
2. Then make ONLY surgical edits (package declaration, imports, identifier
   retargeting) — no unrelated rewrites.
3. A genuinely new file with no predecessor belongs in a separate ` + "`Create`" + ` card, never folded
   into the ` + "`Rename`" + ` pair.
4. Never write the relocated file from scratch and delete the original — that loses
   git history exactly as an unstructured create+delete pair would.
5. For a symbol pair, run the hub's structure-aware rename tool the implementer prompt names (` + "`language.rename_tools`" + `), never a text or regex replace, then grep for zero remaining old-name references and confirm the symbol's doc comment opening names the new name.`

// topLevelCardFileRe matches the name of a card file directly under a plan directory.
var topLevelCardFileRe = lazyregexp.New(`^\d+-.+\.md$`)

// refuseJoin returns an error for a defect in the parts:
// it wraps ErrJoinRefused and carries the message format and args give.
func refuseJoin(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrJoinRefused}, args...)...)
}

// JoinParts joins the plans of parts into the one plan under planDir, titled title, and returns where every card landed.
// The order of parts is the parts file's order.
// The parts' cards are numbered into one sequence from 1 in part order,
// and each card's heading and `Commit:` prefix follow the new numbers.
// So do the card ids and bare card references in a part's text that name one of its own cards.
// A part's text is its card files, Card Index lines and shared decisions.
// A bare reference or table cell with no sure rewrite stays and its line is reported.
// One to a number its part has no card of is such a reference.
// Outside a table, a card id with no `card` word before it that names no card of its part stays and is not reported.
// The joined plan replaces every top-level card file and the overview that planDir held,
// and subdirectories stay in place.
// The overview carries a framing paragraph naming the parts for the chair to rewrite, the Card Index,
// each part's shared decisions under `### Part <name>`, and the canonical rename mechanic when any part has one.
// The overview is written last, so a partly written plan has none.
// An error for a defect in the parts wraps ErrJoinRefused, and no file has been written.
// A read or write failure is returned without wrapping ErrJoinRefused;
// running the join again rewrites the whole plan directory from the parts.
// planDefault says which language a part's plan that names none is of, and the joined plan names its language.
func JoinParts(planDefault langtable.PlanDefault, planDir, title string, parts []JoinPart) (*JoinResult, error) {
	plans := make([]*Plan, len(parts))
	for i, part := range parts {
		plan, err := ParsePlan(planDefault, part.Dir)
		if err != nil {
			return nil, refuseJoin("part %q: its plan in %s does not parse: %w; way forward: fix part %q's plan, then run lym loom join-parts again", part.Name, part.Dir, err, part.Name)
		}
		plans[i] = plan
	}
	if err := checkJoinable(parts, plans); err != nil {
		return nil, err
	}

	result := &JoinResult{}
	cardFiles := map[string][]byte{}
	edits := make([]referenceEdit, len(parts))
	next := 1
	for i, part := range parts {
		plan := plans[i]
		edits[i] = partReferenceEdit(plan, next)
		for j, card := range plan.Cards {
			to := next + j
			data, err := os.ReadFile(filepath.Join(part.Dir, cardFileName(card.Number, card.Slug)))
			if err != nil {
				return nil, fmt.Errorf("planparser: join: read part %q's card %d: %w; way forward: run lym loom join-parts again once the file is readable", part.Name, card.Number, err)
			}
			file := cardFileName(to, card.Slug)
			text, kept := renumberPartCard(string(moveCardBytes(data, card.Number, to)), file, edits[i])
			cardFiles[file] = []byte(text)
			result.ProseMentions = append(result.ProseMentions, kept...)
			result.Cards = append(result.Cards, JoinedCard{Part: part.Name, From: card.Number, To: to, File: file})
		}
		next += len(plan.Cards)
	}

	overview, kept := joinedOverview(title, parts, plans, edits)
	result.ProseMentions = append(result.ProseMentions, kept...)
	sortMentions(result.ProseMentions)
	if err := writeJoinedPlan(planDir, cardFiles, overview); err != nil {
		return nil, fmt.Errorf("planparser: join: %w; way forward: run lym loom join-parts again, which rewrites the whole plan directory from the parts, since a join that failed wrote no complete plan", err)
	}
	return result, nil
}

// renumberPartCard returns text, a part's card file that parses, with its references rewritten by edit.
// The references in its title are rewritten too.
// The `# Card N — ` opening of its heading is left as it is.
// kept holds the lines left with a reference for a reader to judge, located in file.
func renumberPartCard(text, file string, edit referenceEdit) (rewritten string, kept []ProseMention) {
	heading, _, _ := strings.Cut(text, "\n")
	trimmed := strings.TrimSpace(heading)
	title := strings.Index(heading, trimmed) + cardHeadingRe().FindStringSubmatchIndex(trimmed)[4]
	none := func(int, string) bool { return false }
	unreported := func(string) bool { return false }
	after, _, kept := renumberReferences(text[title:], file, edit, none, unreported)
	for i := range kept {
		if kept[i].Line == 1 {
			kept[i].Text = strings.TrimSpace(text[:title] + kept[i].Text)
		}
	}
	return text[:title] + after, kept
}

// partReferenceEdit returns the edit that numbers the references in plan's own text from first upward, in card order.
func partReferenceEdit(plan *Plan, first int) referenceEdit {
	edit := referenceEdit{moves: map[int]cardIDMove{}, slugs: make(map[int]string, len(plan.Cards)), ofPart: true}
	for i, card := range plan.Cards {
		edit.slugs[card.Number] = card.Slug
		if to := first + i; to != card.Number {
			edit.moves[card.Number] = cardIDMove{slug: card.Slug, to: to}
		}
	}
	return edit
}

// mayLeavePart reports whether the bare card reference at text[start:end] may name a card outside its part.
// It does when it holds a number no card of the part has.
// It also does when it opens a card id the part does not know, such as `card 1-other`.
// It is false for the text of a whole plan.
func (e referenceEdit) mayLeavePart(text string, start, end int) bool {
	if !e.ofPart {
		return false
	}
	if len(text) > end+1 && text[end] == '-' && isCardIDByte(text[end+1]) {
		return true
	}
	return slices.ContainsFunc(bareNumberRe().FindAllString(text[start:end], -1), func(digits string) bool {
		number, err := strconv.Atoi(digits)
		_, own := e.slugs[number]
		return err != nil || !own
	})
}

// sameLanguage reports whether two plans name one language row, whichever of the row's names each writes.
// Two plans that name no row are of one language only when they spell it alike.
func sameLanguage(a, b *Plan) bool {
	rowA, okA := a.Row()
	rowB, okB := b.Row()
	if okA && okB {
		return rowA.Name == rowB.Name
	}
	return !okA && !okB && a.Language == b.Language
}

// checkJoinable refuses parts whose plans cannot be joined:
// a language or root that differs, an export no card delivers, or a handle or new path two parts create.
// It also refuses shared decisions that leave a code fence open.
func checkJoinable(parts []JoinPart, plans []*Plan) error {
	for i := 1; i < len(parts); i++ {
		if !sameLanguage(plans[0], plans[i]) {
			return refuseJoin("parts %q and %q differ in language: %q and %q; way forward: set part %q's overview to `language: %s`, then run lym loom join-parts again", parts[0].Name, parts[i].Name, plans[0].Language, plans[i].Language, parts[i].Name, plans[0].Language)
		}
		if plans[i].Root != plans[0].Root {
			return refuseJoin("parts %q and %q differ in root: %q and %q; way forward: set part %q's overview to `root: %s`, then run lym loom join-parts again", parts[0].Name, parts[i].Name, plans[0].Root, plans[i].Root, parts[i].Name, plans[0].Root)
		}
	}
	for i, part := range parts {
		// The joined overview goes on after this section, so an open fence would hide what follows.
		if codefence.Unclosed(strings.Split(plans[i].SharedDecisions, "\n")) >= 0 {
			return refuseJoin("part %q: its `## Shared Decisions` opens a code fence it never closes; way forward: close the fence in part %q's overview, then run lym loom join-parts again", part.Name, part.Name)
		}
		for _, export := range part.Exports {
			if !ExportMet(plans[i], export) {
				return refuseJoin("part %q: no card creates its export %q; way forward: add the card to part %q's plan, then run lym loom join-parts again", part.Name, export, part.Name)
			}
		}
	}
	creator := map[string]string{}
	for i, part := range parts {
		for _, ref := range createdRefs(plans[i]) {
			if first, claimed := creator[ref]; claimed && first != part.Name {
				return refuseJoin("parts %q and %q both create %q; way forward: keep the creating card in one part and have the other use it, then run lym loom join-parts again", first, part.Name, ref)
			}
			creator[ref] = part.Name
		}
	}
	return nil
}

// createdRefs returns the plan's Create targets and Rename New sides that name something new:
// a `plan:` handle as written, and any other as its disk path.
func createdRefs(plan *Plan) []string {
	var refs []string
	add := func(ref string) {
		if IsHandleRef(ref) {
			refs = append(refs, ref)
		} else if diskPath, ok := diskPathForRef(plan, ref); ok {
			refs = append(refs, diskPath)
		}
	}
	for _, card := range plan.Cards {
		for _, group := range card.TargetGroups {
			switch group.Type {
			case CardTypeCreate:
				for _, ref := range group.Refs {
					add(ref)
				}
			case CardTypeRename:
				for _, pair := range group.Pairs {
					add(pair.New)
				}
			}
		}
	}
	return refs
}

// ExportMet reports whether a card of the plan creates the export: a Create target or a Rename New side.
// An existing member a card re-signs or deletes is never an export, since an export must not already exist.
// A path export is met by its disk path, a glyph exactly,
// and a `plan:` handle exactly or by the declaration it names:
// a handle whose body reads with the same unit and name as the export's.
// A handle in its canonical spelling on disk, with its owner chain, therefore still meets an export written as drafted.
func ExportMet(plan *Plan, export string) bool {
	for _, card := range plan.Cards {
		for _, group := range card.TargetGroups {
			switch group.Type {
			case CardTypeCreate:
				for _, ref := range group.Refs {
					if refsMatch(plan, ref, export) {
						return true
					}
				}
			case CardTypeRename:
				for _, pair := range group.Pairs {
					if refsMatch(plan, pair.New, export) {
						return true
					}
				}
			}
		}
	}
	return false
}

// refsMatch reports whether ref names what export names:
// the same string, the same disk path, or two handles that read to one unit and name.
func refsMatch(plan *Plan, ref, export string) bool {
	if ref == export {
		return true
	}
	if IsHandleRef(ref) || IsHandleRef(export) {
		refBody, refOK := HandleBody(ref)
		exportBody, exportOK := HandleBody(export)
		if !refOK || !exportOK {
			return false
		}
		refGlyph, refErr := ParseRef(plan, refBody)
		exportGlyph, exportErr := ParseRef(plan, exportBody)
		return refErr == nil && exportErr == nil && refGlyph.Unit == exportGlyph.Unit && refGlyph.Name == exportGlyph.Name
	}
	refPath, refOK := diskPathForRef(plan, ref)
	exportPath, exportOK := diskPathForRef(plan, export)
	return refOK && exportOK && refPath == exportPath
}

// joinedOverview renders the joined plan's 00-overview.md, the references in each part's text renumbered by its edit.
// parts, plans and edits run in the same order.
// kept holds the lines left with a reference for a reader to judge.
func joinedOverview(title string, parts []JoinPart, plans []*Plan, edits []referenceEdit) (overview string, kept []ProseMention) {
	var b strings.Builder
	none := func(int, string) bool { return false }
	unreported := func(string) bool { return false }
	writeRenumbered := func(text string, edit referenceEdit) {
		above := strings.Count(b.String(), "\n")
		after, _, mentions := renumberReferences(text, overviewFileName, edit, none, unreported)
		for _, mention := range mentions {
			mention.Line += above
			kept = append(kept, mention)
		}
		b.WriteString(after)
	}

	b.WriteString("---\n")
	fmt.Fprintf(&b, "format: %d\napproved: false\n", RecognizedFormat)
	if plans[0].Root != "" {
		fmt.Fprintf(&b, "root: %s\n", plans[0].Root)
	}
	fmt.Fprintf(&b, "language: %s\n", plans[0].Language)
	fmt.Fprintf(&b, "---\n\n# Plan: %s\n\n", title)

	names := make([]string, len(parts))
	for i, part := range parts {
		names[i] = "`" + part.Name + "`"
	}
	fmt.Fprintf(&b, "This plan joins the plans of the parts %s, in that order.\n\n", strings.Join(names, ", "))

	b.WriteString(cardIndexHeading + "\n\n")
	number := 1
	for i, plan := range plans {
		for _, card := range plan.Cards {
			fmt.Fprintf(&b, "%d — %s — ", number, card.Slug)
			writeRenumbered(card.Summary, edits[i])
			b.WriteString("\n")
			number++
		}
	}

	decisions, renameMechanic := false, false
	for i, plan := range plans {
		renameMechanic = renameMechanic || plan.RenameMechanic != ""
		if plan.SharedDecisions == "" {
			continue
		}
		if !decisions {
			decisions = true
			fmt.Fprintf(&b, "\n%s\n", sharedDecisionsHeading)
		}
		fmt.Fprintf(&b, "\n### Part %s\n\n", parts[i].Name)
		writeRenumbered(plan.SharedDecisions, edits[i])
		b.WriteString("\n")
	}
	if renameMechanic {
		fmt.Fprintf(&b, "\n%s\n\n%s\n", renameMechanicHeading, canonicalRenameMechanic)
	}

	overview = b.String()
	lines := strings.Split(overview, "\n")
	for i := range kept {
		kept[i].Text = strings.TrimSpace(lines[kept[i].Line-1])
	}
	return overview, kept
}

// writeJoinedPlan replaces the top-level card files and overview of planDir with cards and overview,
// writing the overview last.
func writeJoinedPlan(planDir string, cards map[string][]byte, overview string) error {
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(planDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || (entry.Name() != overviewFileName && !topLevelCardFileRe().MatchString(entry.Name())) {
			continue
		}
		if err := os.Remove(filepath.Join(planDir, entry.Name())); err != nil {
			return err
		}
	}
	for name, data := range cards {
		if err := os.WriteFile(filepath.Join(planDir, name), data, 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(planDir, overviewFileName), []byte(overview), 0o644)
}
