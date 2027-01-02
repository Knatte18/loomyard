// handle.go turns the draft plan: handles of Create sub-bullets and Rename pairs' computed to-sides
// into their canonical plan:<expected-glyph> form, and binds handles to the glyphs a batch's delta holds.
// quarry.Name is kept out of planning-loop callers and out of the CLI.

package planglyph

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// declSource pairs one quarry.Declaration with the draft handle it derives from, plus the card that declares it.
type declSource struct {
	handle string
	card   string
	decl   quarry.Declaration
	// renamed is the glyph of the symbol a Rename pair renames, and empty for a Create declaration.
	renamed string
}

// isIdentifierRune reports whether r can be part of an identifier: a letter, a digit, `_` or `$`.
func isIdentifierRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// indexIdentifier returns the offset of the first occurrence of name in text that is a whole identifier, or -1.
// An occurrence is whole when no identifier rune stands right before or after it.
func indexIdentifier(text, name string) int {
	for from := 0; ; {
		found := strings.Index(text[from:], name)
		if found == -1 {
			return -1
		}
		start := from + found
		// Decoding past either end of text yields utf8.RuneError, which is no identifier rune.
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[start+len(name):])
		if !isIdentifierRune(before) && !isIdentifierRune(after) {
			return start
		}
		from = start + 1
	}
}

// renameSignature returns signature with its own declared identifier changed from oldName to newName,
// and reports whether it found that identifier.
// The declared identifier is the first whole-identifier occurrence of oldName past a Go method's receiver clause.
// Do not replace the first textual occurrence instead: a method's signature carries its receiver clause verbatim,
// so that occurrence is frequently inside the receiver type rather than at the declared name.
func renameSignature(signature, oldName, newName string) (string, bool) {
	searchFrom := 0
	if strings.HasPrefix(signature, "func (") {
		// A Go receiver clause admits no nested parentheses — a type parameter list uses brackets —
		// so the first ")" closes it, and the declared name is the next identifier after it.
		if close := strings.Index(signature, ")"); close != -1 {
			searchFrom = close + 1
		}
	}

	found := indexIdentifier(signature[searchFrom:], oldName)
	if found == -1 {
		return "", false
	}
	start := searchFrom + found
	return signature[:start] + newName + signature[start+len(oldName):], true
}

// renameDeclSource derives a Rename pair's to-side declaration from the declaration its Old side names.
// The derived declaration's unit is Old's resolved unit, never the draft handle's unit half.
// A Rename keeps its symbol in its unit.
// Only the identifier comes from the draft handle, except that a C# owner may take the new name renamed gives its type.
func renameDeclSource(plan *planparser.Plan, renamed renamedRefs, card, oldRef, newHandle, worktreeRoot string, results map[string]quarry.ResolveResult) (declSource, Finding, bool) {
	sym, finding, ok := renameOldSymbol(plan, card, oldRef, worktreeRoot, results)
	if !ok {
		return declSource{}, finding, false
	}
	decl, finding, ok := codeOf(sym.Glyph.Lang).renameDeclaration(renamed, card, oldRef, newHandle, sym)
	if !ok {
		return declSource{}, finding, false
	}
	return declSource{handle: newHandle, decl: decl, renamed: sym.Glyph.String()}, Finding{}, true
}

// goRenameDeclaration derives a Go Rename pair's to-side declaration from sym, the old side's declaration.
// It takes sym's signature verbatim, with its declared identifier swapped for the new handle's.
// A var or const carries its whole spec as its signature, which can declare several names and is rejected for naming then;
// its declaration is instead a one-name spec of the kind and the new identifier alone,
// since the declaration only serves to predict the glyph.
// An interface method's signature is its bare method spec, with no "func" and no receiver, which is rejected for naming;
// its declaration is then a method on the symbol's owner, "func (Owner) Spec".
func goRenameDeclaration(_ renamedRefs, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
	identifier, finding, ok := renameIdentifier(card, newHandle)
	if !ok {
		return quarry.Declaration{}, finding, false
	}

	switch sym.Kind {
	case quarry.KindVar:
		return quarry.Declaration{Lang: sym.Glyph.Lang, Unit: sym.Glyph.Unit, Decl: "var " + identifier + " int"}, Finding{}, true
	case quarry.KindConst:
		return quarry.Declaration{Lang: sym.Glyph.Lang, Unit: sym.Glyph.Unit, Decl: "const " + identifier + " = 0"}, Finding{}, true
	}
	signature := sym.Signature
	if goInterfaceMethod(sym) {
		signature = "func (" + strings.Join(sym.Glyph.Owner, ".") + ") " + signature
	}
	decl, renamed := renameSignature(signature, sym.Glyph.Name, identifier)
	if !renamed {
		return quarry.Declaration{}, renameSignatureUnrenamed(card, oldRef, sym), false
	}
	return quarry.Declaration{Lang: sym.Glyph.Lang, Unit: sym.Glyph.Unit, Decl: decl}, Finding{}, true
}

// headRenameDeclaration derives a Rename pair's to-side declaration from sym, the old side's declaration.
// It serves an alphabet whose head never states its owner, such as Python's def or class line.
// It takes sym's head verbatim, with its declared identifier swapped for the new handle's.
// The declaration sits under sym's own unit and the declarations sym sits in.
func headRenameDeclaration(_ renamedRefs, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
	return renameHeadFrom(card, oldRef, newHandle, sym, 0, "")
}

// typeScriptRenameDeclaration derives the to-side declaration of a TypeScript Rename pair from sym, its old side.
// It takes sym's head verbatim, with its declared identifier swapped for the new handle's.
// A head opens at its first decorator, and an identifier inside the leading decorators stays as it is.
func typeScriptRenameDeclaration(_ renamedRefs, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
	return renameHeadFrom(card, oldRef, newHandle, sym, typeScriptDecoratorsEnd(sym.Signature), "")
}

// rustMacroNameSuffix ends the glyph name of a Rust macro, which its `macro_rules!` head does not write after the name.
const rustMacroNameSuffix = "!"

// rustRenameDeclaration derives the to-side declaration of a Rust Rename pair from sym, its old side.
// It takes sym's head verbatim, with its declared identifier swapped for the new handle's.
// A head opens at its first outer attribute,
// and an identifier inside the leading attributes or a restricted visibility stays as it is.
// A macro's head holds its name without the glyph's trailing `!`.
func rustRenameDeclaration(_ renamedRefs, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
	searchFrom := rustVisibilityEnd(sym.Signature, rustAttributesEnd(sym.Signature))
	return renameHeadFrom(card, oldRef, newHandle, sym, searchFrom, rustMacroNameSuffix)
}

// renameHeadFrom derives a Rename pair's to-side declaration by swapping sym's identifier in sym's head.
// The identifier is searched from the offset searchFrom, and the head before it is kept as it is.
// nameSuffix is cut from the end of both names before the swap.
// It serves a glyph name that carries a suffix its head does not write.
// The declaration sits under sym's own unit and the declarations sym sits in.
func renameHeadFrom(card, oldRef, newHandle string, sym quarry.Symbol, searchFrom int, nameSuffix string) (quarry.Declaration, Finding, bool) {
	identifier, finding, ok := renameIdentifier(card, newHandle)
	if !ok {
		return quarry.Declaration{}, finding, false
	}
	oldName, newName := strings.TrimSuffix(sym.Glyph.Name, nameSuffix), strings.TrimSuffix(identifier, nameSuffix)
	tail, renamed := renameSignature(sym.Signature[searchFrom:], oldName, newName)
	if !renamed {
		return quarry.Declaration{}, renameSignatureUnrenamed(card, oldRef, sym), false
	}
	decl := sym.Signature[:searchFrom] + tail
	return quarry.Declaration{Lang: sym.Glyph.Lang, Unit: sym.Glyph.Unit, Owner: dottedOwner(sym.Glyph, decl), Decl: decl}, Finding{}, true
}

// csharpRenameDeclaration derives a C# Rename pair's to-side declaration from sym, the old side's declaration:
// a declaration head, under sym's unit and owner chain.
// A type of that chain that renamed names takes its new name when newHandle writes it.
func csharpRenameDeclaration(renamed renamedRefs, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
	head, owner, finding, ok := renameCSharpHead(renamed, card, oldRef, newHandle, sym)
	if !ok {
		return quarry.Declaration{}, finding, false
	}
	// The head's explicit-interface qualifier is read against the old chain, which a changed owner keeps in length.
	ownerGlyph := sym.Glyph
	ownerGlyph.Owner = owner
	return quarry.Declaration{Lang: sym.Glyph.Lang, Unit: sym.Glyph.Unit, Owner: csharpOwner(ownerGlyph, head), Decl: head}, Finding{}, true
}

// renamedRefs maps the glyph of each old side of a plan's Rename pairs to the name its pair's new side gives it.
type renamedRefs map[string]string

// renamedNames returns the renames of every Rename pair of plan whose two sides are member glyphs of one alphabet.
func renamedNames(plan *planparser.Plan) renamedRefs {
	renamed := make(renamedRefs)
	for _, c := range plan.Cards {
		for _, p := range c.Pairs {
			old, err := planparser.ParseRef(plan, p.Old)
			if err != nil || old.IsSelf() {
				continue
			}
			body, isHandle := planparser.HandleBody(p.New)
			if !isHandle {
				body = p.New
			}
			// A new side that is no glyph is reported where its declaration is derived.
			if g, err := planparser.ParseRefIn(old.Lang, body); err == nil && !g.IsSelf() {
				renamed[old.String()] = g.Name
			}
		}
	}
	return renamed
}

// csharpRenamedOwner returns written, the owner chain of a C# Rename pair's new side newHandle on card.
// Each of its components must be the one the old side's glyph old has there,
// or the name renamed gives that enclosing type.
func csharpRenamedOwner(renamed renamedRefs, card, oldRef, newHandle string, old glyph.Glyph, written []string) ([]string, Finding, bool) {
	moved := notARename(card, fmt.Sprintf("Rename pair's new side %q stands under another owner than its old side %q, and no pair of the plan renames a type to that owner; "+
		"write the old side's owner, or, to move the member, delete it and create the new one", newHandle, oldRef))
	if len(written) != len(old.Owner) {
		return nil, moved, false
	}
	for i, name := range written {
		was := old.Owner[i]
		if name == was {
			continue
		}
		if csharpSameOwner(written[i:i+1], old.Owner[i:i+1]) {
			return nil, notARename(card, fmt.Sprintf("Rename pair's new side %q writes its owner with other type parameters than its old side %q, and a rename changes the name alone; "+
				"write the owner as the old side does, or, to change them, %s", newHandle, oldRef, csharpArityWay)), false
		}
		enclosing := old
		enclosing.Owner, enclosing.Name, enclosing.Params = old.Owner[:i], was, nil
		if renamed[enclosing.String()] != name {
			return nil, moved, false
		}
	}
	return written, Finding{}, true
}

// renameIdentifier returns the bare member name of a Rename pair's new side newHandle on card.
func renameIdentifier(card, newHandle string) (string, Finding, bool) {
	identifier, ok := planparser.HandleIdentifier(newHandle)
	if !ok {
		return "", Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   fmt.Sprintf("Rename pair's new side %q carries no member name to derive a declaration from", newHandle),
			Severity: SeverityBlocking,
		}, false
	}
	return identifier, Finding{}, true
}

// renameSignatureUnrenamed returns the rename-old-unresolved Finding for a Rename pair whose old side oldRef declares sym.
// sym's signature does not hold sym's own identifier.
func renameSignatureUnrenamed(card, oldRef string, sym quarry.Symbol) Finding {
	return Finding{
		Check:    "rename-old-unresolved",
		Card:     card,
		Detail:   fmt.Sprintf("Rename pair's old side %q declares %q, which does not appear in its own signature %q; no declaration can be derived", oldRef, sym.Glyph.Name, sym.Signature),
		Severity: SeverityBlocking,
	}
}

// renameOldSymbol returns the one declaration a Rename pair's Old side names.
// A member a dependency's snapshot plan creates is not in the tree yet.
// When plan's ahead scope holds a Create declaration for oldRef, the symbol is built from that declaration.
// Its signature is the declaration's head and its kind stays unset.
// Otherwise the symbol is the resolved answer's own.
// Old must then resolve found with a symbol declaration, not a self glyph's file or unit.
// A multipart answer whose parts are one symbol, such as a property's accessors, gives its first part.
// The parts share the name and the glyph, which are all the new declaration serves to predict.
func renameOldSymbol(plan *planparser.Plan, card, oldRef, worktreeRoot string, results map[string]quarry.ResolveResult) (quarry.Symbol, Finding, bool) {
	if head, ok := plan.Ahead.Declaration(oldRef); ok {
		if g, err := planparser.ParseRef(plan, oldRef); err == nil && !g.IsSelf() {
			return quarry.Symbol{Glyph: g, Signature: head}, Finding{}, true
		}
	}

	r, resolved := results[oldRef]
	multipart := resolved && r.Status == quarry.StatusMultipart && len(r.Symbols) > 0
	if multipart && codeOf(r.Symbols[0].Glyph.Lang).renamesParts {
		return r.Symbols[0], Finding{}, true
	}
	if !resolved || r.Status != quarry.StatusFound {
		detail := fmt.Sprintf("Rename pair's old side %q did not resolve found; nothing to derive the new declaration from", oldRef)
		if multipart {
			detail = fmt.Sprintf("Rename pair's old side %q has several declarations (%s), and a rename derives its new declaration from exactly one; "+
				"name their files under Edit instead", oldRef, declarationList(r.Symbols, r.Symbols[0].Glyph.Unit))
		} else if resolved && r.Status == quarry.StatusAmbiguous {
			if classified := classifyAmbiguity(worktreeRoot, r.Candidates); classified.Partitioned {
				detail = partitionedRenameOldDetail(oldRef, classified.Candidates)
			}
		} else if plan.Ahead.Creates(oldRef) {
			detail = fmt.Sprintf("Rename pair's old side %q is created by a dependency's snapshot plan with no declaration head to derive the new declaration from; "+
				"rename it once that dependency merges", oldRef)
		} else if len(r.Incomplete) > 0 {
			detail += fmt.Sprintf("; quarry could not read %s whole, so the member may be declared there — if it is, name the file under Edit instead", incompleteFileList(r.Incomplete))
		}
		return quarry.Symbol{}, Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   detail,
			Severity: SeverityBlocking,
		}, false
	}
	if len(r.Symbols) == 0 {
		// A found answer with no Symbols is a SELF glyph's answer (a found self glyph carries a Listing instead):
		// a shape mistake in the pair, not a resolution failure.
		return quarry.Symbol{}, Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   fmt.Sprintf("Rename pair's old side %q resolved found but names a file or unit, not a symbol; a symbol rename's old side must be a member glyph", oldRef),
			Severity: SeverityBlocking,
		}, false
	}
	return r.Symbols[0], Finding{}, true
}

// renameCSharpHead derives the declaration head of a C# Rename pair's to-side from its resolved old symbol.
// The new identifier is the name of the new handle's body parsed in sym's alphabet,
// without its generic arity suffix, never a last-dot split, since a parameter type may hold dots.
// A new handle with another arity than sym's is refused.
// So is one that writes another namespace, another parameter list,
// or an owner that is neither sym's own nor one renamed gives its types.
// A new handle may leave the parameter list out.
// The second return is the owner chain the new handle writes.
func renameCSharpHead(renamed renamedRefs, card, oldRef, newHandle string, sym quarry.Symbol) (string, []string, Finding, bool) {
	body, _ := planparser.HandleBody(newHandle)
	newGlyph, err := planparser.ParseRefIn(sym.Glyph.Lang, body)
	if err != nil || newGlyph.IsSelf() {
		return "", nil, Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   fmt.Sprintf("Rename pair's new side %q is no C# member glyph; spell the new handle `plan:<namespace>#<owner.member>` in the C# alphabet with canonical parameter types", newHandle),
			Severity: SeverityBlocking,
		}, false
	}
	identifier, newArity, _ := strings.Cut(newGlyph.Name, "<")

	head, ok := renameCSharpDecl(sym, identifier)
	if !ok {
		return "", nil, Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   fmt.Sprintf("Rename pair's old side %q has no declared name an identifier spells, as an operator, an indexer, a finalizer or a constructor has none; drop the pair, since such a member is renamed with its type or not at all", oldRef),
			Severity: SeverityBlocking,
		}, false
	}

	if _, oldArity, _ := strings.Cut(sym.Glyph.Name, "<"); newArity != oldArity {
		return "", nil, notARename(card, fmt.Sprintf("Rename pair's new side %q has other type parameters than its old side %q, and a rename changes the name alone; "+
			"write the old side's type parameters after the new name, as in `Name<>`, or, to change them, %s", newHandle, oldRef, csharpArityWay)), false
	}
	if newGlyph.Unit != sym.Glyph.Unit {
		return "", nil, notARename(card, fmt.Sprintf("Rename pair's new side %q names another namespace than its old side %q, and a rename changes the name alone; "+
			"keep the old side's namespace, or, to move the symbol, delete the old one and create the new one", newHandle, oldRef)), false
	}
	owner, finding, ok := csharpRenamedOwner(renamed, card, oldRef, newHandle, sym.Glyph, newGlyph.Owner)
	if !ok {
		return "", nil, finding, false
	}
	if newGlyph.Params != nil && (sym.Glyph.Params == nil || !slices.Equal(newGlyph.Params, sym.Glyph.Params)) {
		return "", nil, notARename(card, fmt.Sprintf("Rename pair's new side %q has another parameter list than its old side %q, and a rename changes the name alone; "+
			"write the old side's parameter list after the new name, or, to change it, delete the old member and create the new one", newHandle, oldRef)), false
	}
	return head, owner, Finding{}, true
}

// glyphRewrite is one member's glyph before and after the plan is rewritten to follow the code.
type glyphRewrite struct {
	from, to glyph.Glyph
}

// carriedHandleSubs takes a C# old side rewritten as old says.
// It returns the substitutions that keep the new-side handles of its Rename pairs on cards in step with it.
// A handle takes over the new owner chain, type parameters and parameter list wherever it wrote the old ones.
// A handle without a parameter list stays without one.
func carriedHandleSubs(cards []planparser.Card, old glyphRewrite) map[string]string {
	subs := make(map[string]string)
	oldRef := old.from.String()
	for _, c := range cards {
		for _, p := range c.Pairs {
			body, isHandle := planparser.HandleBody(p.New)
			if p.Old != oldRef || !isHandle {
				continue
			}
			g, err := planparser.ParseRefIn(old.from.Lang, body)
			if err != nil {
				continue // canonicalization reports a handle that is no glyph.
			}
			if slices.Equal(g.Owner, old.from.Owner) {
				g.Owner = old.to.Owner
			}
			if arity := typeParameters(g.Name); arity == typeParameters(old.from.Name) {
				g.Name = strings.TrimSuffix(g.Name, arity) + typeParameters(old.to.Name)
			}
			if g.Params != nil && old.from.Params != nil && slices.Equal(g.Params, old.from.Params) {
				g.Params = old.to.Params
			}
			if carried := planparser.NewHandle(g.String()); carried != p.New {
				subs[p.New] = carried
			}
		}
	}
	return subs
}

// typeParameters returns the generic arity suffix of a C# glyph name, such as "<>", or "" when it has none.
// An operator's name has none, since its angle brackets are its token.
func typeParameters(name string) string {
	open := strings.IndexByte(name, '<')
	if open == -1 || strings.Contains(name, "operator ") {
		return ""
	}
	return name[open:]
}

// csharpArityWay is the way forward for a card that changes how many type parameters a C# symbol has.
const csharpArityWay = "delete the old symbol and create the new one, or name the file by its path under Edit"

// notARename returns the blocking rename-not-a-rename finding with detail for a Rename pair on card.
func notARename(card, detail string) Finding {
	return Finding{Check: "rename-not-a-rename", Card: card, Detail: detail, Severity: SeverityBlocking}
}

// partitionedRenameOldDetail returns the rename-old-unresolved detail
// for an old side declared once per build-constraint set or branch:
// it names each candidate's file and constraint, and the two ways forward.
// One declaration head serves every file,
// since the head only computes the new glyph and partitioned declarations share one glyph,
// so a Create per file is never the way forward.
func partitionedRenameOldDetail(oldRef string, candidates []constrainedCandidate) string {
	return fmt.Sprintf(
		"Rename pair's old side %q is declared once per build-constraint set or branch (%s), and a rename derives its new declaration from exactly one; "+
			"delete the old member and create the new member's handle once, with one declaration head, on a card that edits each of the old member's files, or edit each file's body instead; "+
			"a Create per file is no way forward, since a second claim on the handle is handle-collision",
		oldRef, candidateList(candidates),
	)
}

// CanonicalizeHandles turns every draft plan: handle plan declares into its canonical
// plan:<expected-glyph> form, and rewrites every occurrence across the plan's card files.
// The rewrite goes through the plan's own source: in memory for a plan parsed through an overlay, on disk otherwise.
// results must be the plan's one batched Resolve answer over its full glyph target set,
// including every Rename pair's Old side; no further Resolve call is made.
//
// The handles are those of every card's Create declarations and of every Rename pair whose New side is a handle.
// A Create declaration's unit and owner come from its handle's body, and its head is taken verbatim.
// A Rename pair's declaration is derived from its Old side, never trusted from the planner's draft spelling.
//
// Under plan.Language "none" it returns nil findings and performs no call and no rewrite.
//
// Its second return reports whether the plan's source was handed a substitution.
// When it is true, a failure to re-read the plan from that source is a real infrastructure failure,
// never merely an in-memory plan that was never on disk to begin with.
func CanonicalizeHandles(plan *planparser.Plan, worktreeRoot string, results []quarry.ResolveResult) ([]Finding, bool, error) {
	return canonicalizeHandles(plan, plan, worktreeRoot, results)
}

// canonicalizeHandles is CanonicalizeHandles over the cards of plan.
// The Rename pairs of every card of whole tell which types are renamed.
func canonicalizeHandles(plan, whole *planparser.Plan, worktreeRoot string, results []quarry.ResolveResult) ([]Finding, bool, error) {
	if !plan.GlyphLanguage() {
		return nil, false, nil
	}

	resultIndex := resultByTarget(results)
	renamed := renamedNames(whole)

	var findings []Finding
	var sources []declSource

	for _, c := range plan.Cards {
		card := c.ID()
		for _, d := range c.Declarations {
			if _, ok := planparser.HandleUnit(d.Handle); !ok {
				// handle-malformed already reports this; nothing to derive.
				continue
			}
			readings, finding, ok := createHandleReadings(plan, card, d.Handle)
			if !ok {
				findings = append(findings, finding)
				continue
			}
			sources = append(sources, declSource{handle: d.Handle, card: card, decl: declarationNamed(readings, d.Decl)})
		}
		for _, p := range c.Pairs {
			if !planparser.IsHandleRef(p.New) {
				continue
			}
			src, finding, ok := renameDeclSource(plan, renamed, card, p.Old, p.New, worktreeRoot, resultIndex)
			if !ok {
				findings = append(findings, finding)
				continue
			}
			src.card = card
			sources = append(sources, src)
		}
	}

	if len(sources) == 0 {
		return findings, false, nil
	}

	decls := make([]quarry.Declaration, len(sources))
	for i, s := range sources {
		decls[i] = s.decl
	}

	// canonical form -> every draft handle claiming it
	canonicalOwners := make(map[string][]string)
	for i, res := range quarry.Name(decls) {
		src := sources[i]
		if res.Error != "" {
			findings = append(findings, Finding{
				Check:    "handle-name-failed",
				Card:     src.card,
				Detail:   fmt.Sprintf("handle %q failed naming its declaration %q: %s (%s)", src.handle, src.decl.Decl, res.Error, res.Reason),
				Severity: SeverityBlocking,
			})
			continue
		}
		if res.ID == src.renamed {
			findings = append(findings, notARename(src.card, fmt.Sprintf(
				"Rename pair's new side %q stands for its old side %q itself, since a rename changes the name alone and keeps the symbol in its unit; "+
					"give the new side a new name, or, to change anything else, delete the old symbol and create the new one", src.handle, src.renamed)))
			continue
		}
		canonical := planparser.NewHandle(res.ID)
		canonicalOwners[canonical] = append(canonicalOwners[canonical], src.handle)
	}

	canonicals := make([]string, 0, len(canonicalOwners))
	for c := range canonicalOwners {
		canonicals = append(canonicals, c)
	}
	sort.Strings(canonicals)

	// The inverse of handle-canonical-collision below: one draft handle owning more than one canonical,
	// which arises when two declaring sources claim the same spelling and derive different declarations,
	// such as a Create declaration and a Rename to-side, or two Rename to-sides.
	// The blocking finding for that is handle-collision, so none is raised here.
	// Such a draft must get no substitution:
	// an arbitrarily chosen canonical, the last in sort order, would be written into the plan.
	canonicalCountOfDraft := make(map[string]int)
	for _, owners := range canonicalOwners {
		for _, o := range owners {
			canonicalCountOfDraft[o]++
		}
	}

	subs := make(map[string]string, len(canonicalOwners))
	for _, canonical := range canonicals {
		owners := canonicalOwners[canonical]
		if len(owners) > 1 {
			sort.Strings(owners)
			findings = append(findings, Finding{
				Check:    "handle-canonical-collision",
				Detail:   fmt.Sprintf("handles %s all canonicalize to %q", strings.Join(owners, ", "), canonical),
				Severity: SeverityBlocking,
			})
			continue
		}
		if canonicalCountOfDraft[owners[0]] > 1 {
			continue
		}
		// An already-canonical handle produces an identity pair here, on every validation pass after the first,
		// since canonicalization is idempotent.
		// Substituting it would rewrite every declaring card file with identical bytes and report rewrote=true,
		// forcing a pointless full re-parse.
		if owners[0] == canonical {
			continue
		}
		subs[owners[0]] = canonical
	}

	if len(subs) == 0 {
		return findings, false, nil
	}

	if err := plan.RewriteRefs(subs); err != nil {
		return findings, false, err
	}

	return findings, true, nil
}

// declarationNamed returns the declaration of head under the first of readings whose alphabet can name it.
// When none can, it is under the first reading.
// readings are the glyphs a Create handle may stand for, at least one.
func declarationNamed(readings []glyph.Glyph, head string) quarry.Declaration {
	decls := make([]quarry.Declaration, len(readings))
	for i, g := range readings {
		decls[i] = quarry.Declaration{Lang: g.Lang, Unit: g.Unit, Owner: codeOf(g.Lang).declarationOwner(g, head), Decl: head}
	}
	if len(decls) == 1 {
		return decls[0]
	}
	for i, res := range quarry.Name(decls) {
		if res.Error == "" {
			return decls[i]
		}
	}
	return decls[0]
}

// createHandleReadings returns the member glyphs a Create declaration's handle on card may stand for:
// the handle's body parsed in each alphabet the plan's languages give it, the likeliest first.
// The declaration is named under one such glyph's language, unit and owner.
// For a body every alphabet rejects, where the first still names rejected bodies,
// the one glyph is the handle's unit alone under the parse error's language, so that naming answers the draft.
func createHandleReadings(plan *planparser.Plan, card, handle string) ([]glyph.Glyph, Finding, bool) {
	body, _ := planparser.HandleBody(handle)
	readings, err := planparser.RefReadings(plan, body)
	if err == nil {
		return readings, Finding{}, true
	}
	var parseErr *glyph.ParseError
	if !errors.As(err, &parseErr) {
		panic(fmt.Sprintf("planglyph: RefReadings(%q) under a glyph alphabet failed with no glyph parse error: %v", body, err))
	}
	code := codeOf(parseErr.Lang)
	if code.namesRejectedBodies {
		unit, _ := planparser.HandleUnit(handle)
		return []glyph.Glyph{{Lang: parseErr.Lang, Unit: unit}}, Finding{}, true
	}
	return nil, Finding{
		Check:    "handle-name-failed",
		Card:     card,
		Detail:   fmt.Sprintf("handle %q is not a %s glyph: %s; %s", handle, code.displayName, err, code.rejectedBodyWay),
		Severity: SeverityBlocking,
	}, false
}

// BindHandles turns a handle into the real glyph the card actually created or renamed to.
// It reads that glyph from the delta of the recorded batch rather than from anyone's spelling:
// for each completed card's own handles (its
// Create declarations, per planparser.OwnedHandles, and any Rename pair whose New side is still
// handle-shaped), the canonical handle's expected glyph — the substring after
// planparser.HandlePrefix, already canonicalized by CanonicalizeHandles before this call ever runs
// — is matched against delta's Created symbols by Symbol.ID for a Create declaration, or against
// delta's Renamed pairs' own To.ID for a Rename pair's New side; the two sources are checked
// against different delta fields because a rename is not a create.
// Under a go plan, an expected glyph matching neither binds to its member in the directory's other package, `<dir>_test` for `<dir>` and the reverse, when the delta holds that.
// A delta symbol binds at most one handle of a card; a further handle reaching it counts as unmatched.
//
// A card's whole set of handles binds together or not at all: a count mismatch — a card owning N
// handles whose delta matches fewer — is the blocking finding bind-count-mismatch, and suppresses
// the rewrite for every one of that card's handles, matched or not, so the plan is never half-bound.
// A handle whose expected glyph matches nothing at all is exactly the case that produces the
// mismatch; it degrades to card 37's candidate path rather than binding silently, and this
// function raises no separate finding for it beyond the card's own bind-count-mismatch.
//
// Every card that binds cleanly contributes its substitutions to one shared map, applied through
// exactly one planparser.RewriteRefs(planDir, subs) call across the whole plan — never one call per
// card — so the plan bytes are rewritten once and a handle's rewrite reaches every referencing
// card, not only its declaring one.
//
// A RewriteRefs error comes back beside the findings computed so far.
//
// Under plan.Language "none" this function returns nil findings and performs no call and no
// rewrite, mirroring CanonicalizeHandles.
func BindHandles(plan *planparser.Plan, planDir string, delta quarry.GitDeltaAnswer, cards []planparser.Card) ([]Finding, error) {
	if !plan.GlyphLanguage() {
		return nil, nil
	}

	created := make(map[string]bool, len(delta.Created))
	for _, s := range delta.Created {
		created[s.ID] = true
	}
	renamedTo := make(map[string]bool, len(delta.Renamed))
	for _, rp := range delta.Renamed {
		renamedTo[rp.To.ID] = true
	}
	// A handle matches if either delta source produced its expected glyph:
	// an owned handle carries no tag saying whether a Create declaration or a Rename pair declared it.
	// This can never mask a real mismatch:
	// one spelling declared by both is the blocking finding handle-collision, so such a plan never reaches this function.
	bound := func(expected string) bool {
		return created[expected] || renamedTo[expected]
	}
	// A Go test written into its directory's other package, the external test package or the reverse,
	// binds to the glyph the card created there.
	boundGlyph := func(expected string) (string, bool) {
		if bound(expected) {
			return expected, true
		}
		if counterpart, ok := planparser.GoPackageCounterpart(plan, expected); ok && bound(counterpart) {
			return counterpart, true
		}
		return "", false
	}

	var findings []Finding
	subs := make(map[string]string)

	for _, c := range cards {
		handles := planparser.OwnedHandles(c)
		if len(handles) == 0 {
			continue
		}

		cardSubs := make(map[string]string, len(handles))
		matched := 0
		// A delta symbol binds one handle of the card:
		// a second handle reaching the same glyph, through the other package's spelling, counts as unmatched.
		claimed := make(map[string]bool, len(handles))
		for _, h := range handles {
			if id, ok := boundGlyph(resolveKeyFor(h)); ok && !claimed[id] {
				claimed[id] = true
				matched++
				cardSubs[h] = id
			}
		}

		if matched < len(handles) {
			findings = append(findings, Finding{
				Check:    "bind-count-mismatch",
				Card:     c.ID(),
				Detail:   fmt.Sprintf("card %d owns %d handle(s) but the batch's delta matched only %d", c.Number, len(handles), matched),
				Severity: SeverityBlocking,
			})
			// A card is never half-bound.
			continue
		}

		for h, id := range cardSubs {
			subs[h] = id
		}
	}

	if len(subs) == 0 {
		return findings, nil
	}

	if err := planparser.RewriteRefs(plan.LanguageDefault, planDir, subs); err != nil {
		return findings, err
	}

	return findings, nil
}
