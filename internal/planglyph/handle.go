// handle.go implements CanonicalizeHandles, the batched-Name boundary that turns every draft plan: handle a plan declares into its canonical plan:<expected-glyph> form.
// A handle comes from a Create sub-bullet or from a Rename pair's computed to-side.
// Every occurrence across the plan is rewritten on disk in one planparser.RewriteRefs pass.
// How a declaration is derived for each glyph alphabet sits behind that alphabet's code in alphabetCodes.
// quarry.Name is never called from a planning-loop caller and never exposed through the CLI:
// nameDeclarations is its one call site, and CanonicalizeHandles and nameResigns, which resolvePass calls once each, are its only callers.

package planglyph

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// declSource pairs one quarry.Declaration with the draft handle it derives from, plus the card that
// declares it, so quarry.Name's positional NameResult slice can be matched back to its originating
// handle by index after the batched call and any resulting finding can name the card an operator
// has to go and edit.
type declSource struct {
	handle string
	card   string
	decl   quarry.Declaration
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

// renameSignature rewrites signature's own declared identifier from oldName to newName, and reports
// whether it found one to rewrite.
//
// It is deliberately not a plain first-occurrence replace. A method's signature carries its receiver
// clause verbatim — quarry's Symbol.Signature runs from the declaration's first byte to its body —
// so the first textual occurrence of the identifier is frequently inside the receiver TYPE rather
// than at the declared name: "func (c *Counter) Count() int" renamed to Tally became
// "func (c *Counter.Tallyer) Count() int", which no method could survive. Two rules fix that: the
// search starts after the receiver clause when one is present, and it matches the identifier only
// as a whole identifier.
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

// renameDeclSource derives a Rename pair's to-side declaration from the Old side's declaration renameOldSymbol finds.
// The code of the alphabet that declaration is written in derives it.
// The derived Declaration's Unit is Old's resolved unit (Symbol.Glyph.Unit), never the draft handle's unit half.
// A Rename keeps its symbol in its unit, and a draft that misspells the unit is corrected by canonicalization.
// Only the identifier comes from the draft handle; quarry.Name computes the glyph spelling.
// It reports ok false with a rename-old-unresolved Finding when renameOldSymbol finds no declaration.
// It does the same when none can be derived from it.
func renameDeclSource(plan *planparser.Plan, card, oldRef, newHandle, worktreeRoot string, results map[string]quarry.ResolveResult) (declSource, Finding, bool) {
	sym, finding, ok := renameOldSymbol(plan, card, oldRef, worktreeRoot, results)
	if !ok {
		return declSource{}, finding, false
	}
	decl, finding, ok := codeOf(sym.Glyph.Lang).renameDeclaration(plan, card, oldRef, newHandle, sym)
	if !ok {
		return declSource{}, finding, false
	}
	return declSource{handle: newHandle, decl: decl}, Finding{}, true
}

// goRenameDeclaration derives a Go Rename pair's to-side declaration from sym, the old side's declaration.
// It takes sym's signature verbatim, with its declared identifier swapped for the new handle's.
// A var or const carries its whole spec as its signature, which can declare several names and which quarry.Name rejects then;
// its declaration is derived as a one-name spec from the kind and the new identifier alone, since the declaration only feeds quarry.Name's glyph prediction.
// An interface method's signature is its bare method spec, with no "func" and no receiver, which quarry.Name rejects;
// the declaration is then derived as a method on the symbol's owner, "func (Owner) Spec".
// It reports ok false with a rename-old-unresolved Finding when the new handle carries no member name.
// It does the same when sym's signature does not hold sym's identifier.
func goRenameDeclaration(_ *planparser.Plan, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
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
// It reports ok false with a rename-old-unresolved Finding when the new handle carries no member name.
// It does the same when sym's head does not hold sym's identifier.
func headRenameDeclaration(_ *planparser.Plan, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
	return renameHeadFrom(card, oldRef, newHandle, sym, 0, "")
}

// typeScriptRenameDeclaration derives the to-side declaration of a TypeScript Rename pair from sym, its old side.
// It takes sym's head verbatim, with its declared identifier swapped for the new handle's.
// A head opens at its first decorator, so the identifier is searched past the leading decorators, which may hold it too.
// It reports ok false with a rename-old-unresolved Finding when the new handle carries no member name.
// It does the same when sym's head does not hold sym's identifier past its decorators.
func typeScriptRenameDeclaration(_ *planparser.Plan, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
	return renameHeadFrom(card, oldRef, newHandle, sym, typeScriptDecoratorsEnd(sym.Signature), "")
}

// rustMacroNameSuffix ends the glyph name of a Rust macro, which its `macro_rules!` head does not write after the name.
const rustMacroNameSuffix = "!"

// rustRenameDeclaration derives the to-side declaration of a Rust Rename pair from sym, its old side.
// It takes sym's head verbatim, with its declared identifier swapped for the new handle's.
// A head opens at its first outer attribute,
// so the identifier is searched past the leading attributes and a restricted visibility, which may hold it too.
// A macro's head holds its name without the glyph's trailing `!`.
// It reports ok false with a rename-old-unresolved Finding when the new handle carries no member name.
// It does the same when sym's head does not hold sym's identifier past its attributes and visibility.
func rustRenameDeclaration(_ *planparser.Plan, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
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
// the head renameCSharpHead derives, under sym's unit and owner chain.
// It reports ok false with renameCSharpHead's rename-old-unresolved Finding when no head can be derived.
func csharpRenameDeclaration(plan *planparser.Plan, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool) {
	head, finding, ok := renameCSharpHead(plan, card, oldRef, newHandle, sym)
	if !ok {
		return quarry.Declaration{}, finding, false
	}
	return quarry.Declaration{Lang: sym.Glyph.Lang, Unit: sym.Glyph.Unit, Owner: csharpOwner(sym.Glyph, head), Decl: head}, Finding{}, true
}

// renameIdentifier returns the bare member name of a Rename pair's new side newHandle on card.
// It reports ok false with a rename-old-unresolved Finding when the handle carries none.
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

// renameSignatureUnrenamed is the rename-old-unresolved Finding for a Rename pair whose old side oldRef declares sym.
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
// It reports ok false, with a rename-old-unresolved Finding, when it names none.
// A member a dependency's snapshot plan creates is not in the tree yet.
// When plan's ahead scope holds a Create declaration for oldRef, the symbol is built from that declaration.
// Its signature is the declaration's head and its kind stays unset.
// Otherwise the symbol is the resolved answer's own.
// Old must then resolve found with a symbol declaration, not a self glyph's file or unit.
//
// The r.Status != quarry.StatusFound check below is Found-only by design, not an oversight left
// over from before the vocabulary was widened: StatusMultipart is deliberately excluded alongside
// StatusNotFound/StatusAmbiguous/the fail-closed default, because accepting a multipart answer would
// mean arbitrarily choosing r.Symbols[0] as "the" declaration to rename from, out of several
// declarations the language itself allows to differ from each other. A Rename pair's old side must
// name exactly one declaration for renameSignature to have anything unambiguous to derive from.
func renameOldSymbol(plan *planparser.Plan, card, oldRef, worktreeRoot string, results map[string]quarry.ResolveResult) (quarry.Symbol, Finding, bool) {
	if head, ok := plan.Ahead.Declaration(oldRef); ok {
		if g, err := planparser.ParseRef(plan, oldRef); err == nil && !g.IsSelf() {
			return quarry.Symbol{Glyph: g, Signature: head}, Finding{}, true
		}
	}

	r, resolved := results[oldRef]
	if !resolved || r.Status != quarry.StatusFound {
		detail := fmt.Sprintf("Rename pair's old side %q did not resolve found; nothing to derive the new declaration from", oldRef)
		if resolved && r.Status == quarry.StatusAmbiguous {
			if classified := classifyAmbiguity(plan.GoToolchain(), worktreeRoot, r.Candidates); classified.Partitioned {
				detail = partitionedRenameOldDetail(oldRef, classified.Candidates)
			}
		} else if plan.Ahead.Creates(oldRef) {
			detail = fmt.Sprintf("Rename pair's old side %q is created by a dependency's snapshot plan with no declaration head to derive the new declaration from; "+
				"rename it once that dependency merges", oldRef)
		}
		return quarry.Symbol{}, Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   detail,
			Severity: SeverityBlocking,
		}, false
	}
	if len(r.Symbols) == 0 {
		// A found answer with no Symbols is a SELF glyph's answer (a found self glyph carries a
		// Listing instead) — a shape mistake, not a resolution failure, and the old detail's "did
		// not resolve found" sent the operator at a resolution problem for what was a wrong-shaped
		// pair. checkRenamePairShape now refuses this pair up front; this arm stays as the resolve
		// pass's own accurate fail-closed answer (crucible round fable-high-r10, F5).
		return quarry.Symbol{}, Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   fmt.Sprintf("Rename pair's old side %q resolved found but names a file or unit, not a symbol; a symbol rename's old side must be a member glyph", oldRef),
			Severity: SeverityBlocking,
		}, false
	}
	return r.Symbols[0], Finding{}, true
}

// renameCSharpHead derives the declaration head of a C# Rename pair's to-side from its resolved old symbol, and reports ok false, with a rename-old-unresolved Finding, when no head can be derived.
// The new identifier is the name of the new handle's body parsed in the plan's alphabet, without its generic arity suffix, never a last-dot split, since a parameter type may hold dots.
func renameCSharpHead(plan *planparser.Plan, card, oldRef, newHandle string, sym quarry.Symbol) (string, Finding, bool) {
	body, _ := planparser.HandleBody(newHandle)
	newGlyph, err := planparser.ParseRef(plan, body)
	if err != nil || newGlyph.IsSelf() {
		return "", Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   fmt.Sprintf("Rename pair's new side %q is no C# member glyph; spell the new handle `plan:<namespace>#<owner.member>` in the C# alphabet with canonical parameter types", newHandle),
			Severity: SeverityBlocking,
		}, false
	}
	identifier, _, _ := strings.Cut(newGlyph.Name, "<")

	head, ok := renameCSharpDecl(sym, identifier)
	if !ok {
		return "", Finding{
			Check:    "rename-old-unresolved",
			Card:     card,
			Detail:   fmt.Sprintf("Rename pair's old side %q has no declared name an identifier spells, as an operator, an indexer, a finalizer or a constructor has none; drop the pair, since such a member is renamed with its type or not at all", oldRef),
			Severity: SeverityBlocking,
		}, false
	}
	return head, Finding{}, true
}

// partitionedRenameOldDetail is the rename-old-unresolved detail for an old side declared once per build-constraint set: it names each candidate's file and constraint, and the two ways forward.
// One declaration head serves every file, since the head only computes the new glyph and partitioned declarations share one glyph, so a Create per file is never the way forward.
func partitionedRenameOldDetail(oldRef string, candidates []constrainedCandidate) string {
	return fmt.Sprintf(
		"Rename pair's old side %q is declared once per build-constraint set (%s), and a rename derives its new declaration from exactly one; "+
			"delete the old member and create the new member's handle once, with one declaration head, on a card that edits each of the old member's files, or edit each file's body instead; "+
			"a Create per file is no way forward, since a second claim on the handle is handle-collision",
		oldRef, candidateList(candidates),
	)
}

// CanonicalizeHandles turns every draft plan: handle plan declares into its canonical
// plan:<expected-glyph> form, mechanically, via one batched quarry.Name call, and rewrites every
// occurrence across the plan's card files.
// The rewrite goes through the plan's own source: in memory for a plan parsed through a planparser.Overlay, on disk otherwise.
// results is the same single batched Resolve answer
// resolvePass already collected over the plan's full glyph target set — including every Rename
// pair's Old side, which is glyph-shaped like any other target — so this function issues no
// Resolve call of its own, preserving the one-batched-Resolve invariant.
//
// Declarations are collected from two sources, covered by the one batched Name call.
// One is every planparser.CardDeclaration across every card:
// its unit and owner come from the handle's body as createHandleGlyph parses it; Decl is the head verbatim.
// The other is every Rename pair whose New side is a handle:
// its declaration is computed via renameDeclSource, never trusted from the planner's draft spelling.
//
// Under plan.Language "none" this function returns nil findings and performs no call and no
// rewrite.
//
// Its second return reports whether the plan's source was actually handed a substitution.
// resolvePass uses it to know whether re-reading the plan from that source can tell it anything new.
// When it is true, a failure to re-read the plan is a real infrastructure failure, never merely an in-memory plan that was never on disk to begin with.
func CanonicalizeHandles(plan *planparser.Plan, worktreeRoot string, results []quarry.ResolveResult) ([]Finding, bool, error) {
	if !plan.GlyphLanguage() {
		return nil, false, nil
	}

	resultIndex := resultByTarget(results)

	var findings []Finding
	var sources []declSource

	for _, c := range plan.Cards {
		card := c.ID()
		for _, d := range c.Declarations {
			if _, ok := planparser.HandleUnit(d.Handle); !ok {
				continue // handle-malformed already reports this; nothing to derive.
			}
			g, finding, ok := createHandleGlyph(plan, card, d.Handle)
			if !ok {
				findings = append(findings, finding)
				continue
			}
			declaration := quarry.Declaration{Lang: g.Lang, Unit: g.Unit, Owner: codeOf(g.Lang).declarationOwner(g, d.Decl), Decl: d.Decl}
			sources = append(sources, declSource{handle: d.Handle, card: card, decl: declaration})
		}
		for _, p := range c.Pairs {
			if !planparser.IsHandleRef(p.New) {
				continue
			}
			src, finding, ok := renameDeclSource(plan, card, p.Old, p.New, worktreeRoot, resultIndex)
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
	nameResults, err := nameDeclarations(decls)
	if err != nil {
		return findings, false, err
	}

	canonicalOwners := make(map[string][]string) // canonical form -> every draft handle claiming it
	for i, res := range nameResults {
		src := sources[i]
		if res.Unit != src.decl.Unit || res.Target != src.decl.Decl {
			findings = append(findings, Finding{
				Check:    "handle-name-failed",
				Card:     src.card,
				Detail:   fmt.Sprintf("Name result for handle %q did not echo its own input", src.handle),
				Severity: SeverityBlocking,
			})
			continue
		}
		if res.Error != "" {
			detail := fmt.Sprintf("handle %q failed naming its declaration %q: %s (%s)", src.handle, src.decl.Decl, res.Error, res.Reason)
			detail += codeOf(src.decl.Lang).nameFailureWay(plan, src.handle, src.decl.Decl, res)
			findings = append(findings, Finding{
				Check:    "handle-name-failed",
				Card:     src.card,
				Detail:   detail,
				Severity: SeverityBlocking,
			})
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

	// The inverse of handle-canonical-collision below: ONE draft handle owning MORE than one
	// canonical, which arises when the same handle spelling is claimed by two declaring sources
	// deriving different declarations (a Create declaration and a Rename to-side, or two Rename
	// to-sides). Every such plan already carries the blocking pure handle-collision finding
	// (handleClaims counts both sources since crucible round opus-high-r9, R9-3), so the refusal is
	// owned there — but without this guard the subs loop below assigned subs[draft] once per
	// canonical, last-wins over sort order, and RewriteRefs then mutated the plan ON DISK with an
	// arbitrarily chosen canonical before that finding was ever rendered (crucible round
	// fable-high-r10, F6). A draft in this set contributes no substitution at all.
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
		// An already-canonical handle produces an identity pair here — every validation pass after
		// the first, since canonicalization is idempotent. Substituting it anyway rewrote every
		// declaring card file with identical bytes and reported rewrote=true, forcing resolvePass
		// into a pointless full re-parse every time a batch begins, for the plan's whole life.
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

// csharpNameFailureWay is the way forward a handle-name-failed finding adds for a C# head res failed to name:
// the canonical spelling of an explicit-interface qualifier quarry rejected as no valid container, or nothing.
func csharpNameFailureWay(plan *planparser.Plan, handle, head string, res quarry.NameResult) string {
	if res.Reason != quarry.NameReasonInvalidContainer {
		return ""
	}
	return canonicalQualifierWay(plan, handle, head)
}

// createHandleGlyph returns the member glyph a Create declaration's handle on card names:
// the handle's body as ParseRef parses it in the plan's alphabet.
// The declaration is named under that glyph's language, unit and owner.
// A body the alphabet rejects is still named when the alphabet's code names rejected bodies:
// the glyph is then the handle's unit alone under the parse error's language, and quarry.Name answers the draft.
// Under any other alphabet it comes back as the blocking handle-name-failed finding with ok false.
// Such a body names no declaration quarry could be asked about.
func createHandleGlyph(plan *planparser.Plan, card, handle string) (glyph.Glyph, Finding, bool) {
	body, _ := planparser.HandleBody(handle)
	g, err := planparser.ParseRef(plan, body)
	if err == nil {
		return g, Finding{}, true
	}
	var parseErr *glyph.ParseError
	if !errors.As(err, &parseErr) {
		panic(fmt.Sprintf("planglyph: ParseRef(%q) under a glyph alphabet failed with no glyph parse error: %v", body, err))
	}
	code := codeOf(parseErr.Lang)
	if code.namesRejectedBodies {
		unit, _ := planparser.HandleUnit(handle)
		return glyph.Glyph{Lang: parseErr.Lang, Unit: unit}, Finding{}, true
	}
	return glyph.Glyph{}, Finding{
		Check:    "handle-name-failed",
		Card:     card,
		Detail:   fmt.Sprintf("handle %q is not a %s glyph: %s; %s", handle, code.displayName, err, code.rejectedBodyWay),
		Severity: SeverityBlocking,
	}, false
}

// nameDeclarations names decls in one batched quarry.Name call and returns its results, one per declaration in order.
// It is the package's one quarry.Name call site, and owns the length guard:
// the callers' per-result echo checks catch a misaligned answer, but only after indexing a result, so a longer answer would panic before reaching them.
// A length mismatch is reported as an ErrQuarryUnavailable-wrapped error rather than a plan finding, since no plan defect makes quarry answer a different number of declarations.
func nameDeclarations(decls []quarry.Declaration) ([]quarry.NameResult, error) {
	results := quarry.Name(decls)
	if len(results) != len(decls) {
		return nil, fmt.Errorf("%w: quarry.Name returned %d result(s) for %d declaration(s)", ErrQuarryUnavailable, len(results), len(decls))
	}
	return results, nil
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
// Next to the findings it returns one planindex.BindOutcome per handle of each card in cards, in card then handle order:
// a handle of a card that bound cleanly carries its glyph, a handle that matched no unclaimed delta symbol carries planindex.BindNoDeltaMatch,
// and a matched handle of a card that did not bind carries planindex.BindSiblingUnmatched.
// A RewriteRefs error comes back beside the findings and outcomes computed so far.
//
// Under plan.Language "none" this function returns nil findings and outcomes and performs no call and no
// rewrite, mirroring CanonicalizeHandles.
func BindHandles(plan *planparser.Plan, planDir string, delta quarry.GitDeltaAnswer, cards []planparser.Card) ([]Finding, []planindex.BindOutcome, error) {
	if !plan.GlyphLanguage() {
		return nil, nil, nil
	}

	created := make(map[string]bool, len(delta.Created))
	for _, s := range delta.Created {
		created[s.ID] = true
	}
	renamedTo := make(map[string]bool, len(delta.Renamed))
	for _, rp := range delta.Renamed {
		renamedTo[rp.To.ID] = true
	}
	// A handle matches if EITHER delta source produced its expected glyph: a Create declaration's
	// own expected ID is checked against created, a Rename pair's own expected ID against
	// renamedTo, but a handle read from planparser.OwnedHandles carries no tag saying which source declared
	// it, so either match is accepted here rather than routed by source. The same handle spelling
	// appearing in both a Declarations entry and a Rename pair is the blocking pure finding
	// handle-collision (planparser's checkHandleConsistency, which counts BOTH declaring sources
	// since crucible round opus-high-r9's R9-3), so such a plan never reaches this function and the
	// two-source acceptance here can never mask a real mismatch.
	bound := func(expected string) bool {
		return created[expected] || renamedTo[expected]
	}
	// A Go test written into its directory's other package, the external test package or the reverse, binds to the glyph the card created there.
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
	var outcomes []planindex.BindOutcome
	subs := make(map[string]string)

	for _, c := range cards {
		handles := planparser.OwnedHandles(c)
		if len(handles) == 0 {
			continue
		}

		cardSubs := make(map[string]string, len(handles))
		matched := 0
		// A delta symbol binds one handle of the card: a second handle reaching the same glyph, through the other package's spelling, counts as unmatched.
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
			for _, h := range handles {
				reason := planindex.BindNoDeltaMatch
				if _, ok := cardSubs[h]; ok {
					reason = planindex.BindSiblingUnmatched
				}
				outcomes = append(outcomes, planindex.BindOutcome{Card: c.Number, Handle: h, Reason: reason})
			}
			continue // Suppress the rewrite for this card entirely; never half-bound.
		}

		for _, h := range handles {
			outcomes = append(outcomes, planindex.BindOutcome{Card: c.Number, Handle: h, Glyph: cardSubs[h]})
		}
		for h, id := range cardSubs {
			subs[h] = id
		}
	}

	if len(subs) == 0 {
		return findings, outcomes, nil
	}

	if err := planparser.RewriteRefs(planDir, subs); err != nil {
		return findings, outcomes, err
	}

	return findings, outcomes, nil
}
