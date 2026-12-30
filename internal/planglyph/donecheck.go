// donecheck.go implements DoneChecks, the mechanical verdict on a card's Create, Delete and Rename targets.
// The Delete verdict does not check callers, so a target renamed rather than removed passes it.

package planglyph

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/quarry"
)

// scratchDirPrefix marks a Create target under the worktree root's git-ignored scratch directory.
// Such a target is a transient draft that never lands, which its card may remove once read, so no done-check judges it.
const scratchDirPrefix = ".scratch/"

// doneCheckEntry pairs one Create/Delete group ref with the card it belongs to, the check ID its
// group type calls for, and the resolve key actually looked up: a plan: handle's own resolve key
// is its member-glyph half — the string after HandlePrefix, which by canonicalization time is the
// card's own expected glyph — never the literal "plan:"-prefixed token quarry cannot parse.
// onDisk marks a key no glyph spells, which is judged by whether its worktree-relative path exists rather than resolved.
type doneCheckEntry struct {
	card    planparser.Card
	checkID string
	key     string
	display string
	onDisk  bool
}

// resolveKeyFor maps a Create/Delete group's own ref to the string DoneChecks actually resolves:
// a plan: handle strips to its expected-glyph half, and every other ref (a plain glyph, or a path
// naming a whole new/removed file) resolves as-is. planparser.HandleBody is the handle grammar's
// owner; this is a thin wrapper over it.
func resolveKeyFor(ref string) string {
	if body, ok := planparser.HandleBody(ref); ok {
		return body
	}
	return ref
}

// DoneChecks returns the findings on cards' own Create, Delete, and Rename group targets
// against worktreeRoot's current tree.
// All are blocking because none is a judgment call:
// a Create target that still does not resolve found or multipart is check ID create-not-done;
// a Delete target whose answer is anything but not_found — found, multipart, or
// ambiguous, whose candidates are still-present declarations of that name — is check ID delete-not-done;
// and a Rename pair whose old side is still anything but not_found,
// or whose new side still does not resolve found or multipart, is check ID rename-not-done in either direction.
// A not_found Delete target or Rename old side fails too in two cases:
// it is the former spelling of a declared member that is no operator,
// or a file read only in part may declare it and holds its name.
// A Create target under the worktree root's .scratch/ is a transient draft and is neither resolved nor judged.
// A target still path-shaped, such as one whose directory holds a space, is a path no glyph spells:
// its worktree-relative path is checked on disk,
// existing for the Create direction and absent for the Delete direction.
// A Create target or Rename new side of Go code answered not_found is done
// when its member is declared in its directory's other package, `<dir>_test` for `<dir>` and the reverse,
// since a plan cannot tell which package a new test file declares.
// A Create target or Rename new side answered not_found also names, in its detail,
// how many files declare the looked-up unit and the nearest few declarations elsewhere carrying the looked-up name,
// so a missing declaration reads apart from one written somewhere the card did not say.
// One whose unit declares its member under the same name with only other parameter lists
// is the blocking finding signature-mismatch instead, which leads with each declared signature and its file.
// An answer outside the four-value status vocabulary — a pre-resolution rejection,
// or a status this policy has not been taught — is the blocking finding glyph-rejected for that entry,
// failing closed.
//
// An error wrapping ErrQuarryUnavailable means the done-checks were not judged.
// Never treat it as a pass:
// a Create done-check that could not resolve is indistinguishable from a Create that never happened.
func DoneChecks(plan *planparser.Plan, cards []planparser.Card, worktreeRoot string) ([]Finding, error) {
	if !plan.GlyphLanguage() {
		return nil, nil
	}

	var entries []doneCheckEntry
	seen := make(map[string]bool)
	var targets []string
	addEntry := func(c planparser.Card, checkID, key, display string) {
		onDisk := planparser.IsDiskCheckedTarget(key)
		entries = append(entries, doneCheckEntry{card: c, checkID: checkID, key: key, display: display, onDisk: onDisk})
		if !onDisk && !seen[key] {
			seen[key] = true
			targets = append(targets, key)
		}
	}

	for _, c := range cards {
		for _, g := range c.TargetGroups {
			switch g.Type {
			case planparser.CardTypeCreate:
				for _, ref := range g.Refs {
					key := resolveKeyFor(ref)
					if strings.HasPrefix(key, scratchDirPrefix) {
						continue
					}
					addEntry(c, "create-not-done", key, ref)
				}
			case planparser.CardTypeDelete:
				for _, ref := range g.Refs {
					addEntry(c, "delete-not-done", resolveKeyFor(ref), ref)
				}
			case planparser.CardTypeRename:
				// A Rename is judged as a Delete of its Old side and a Create of its New side:
				// without this a batch that skipped its Rename card entirely would be recorded clean.
				for _, p := range g.Pairs {
					addEntry(c, "rename-not-done-old", resolveKeyFor(p.Old), p.Old)
					addEntry(c, "rename-not-done-new", resolveKeyFor(p.New), p.New)
				}
			}
		}
	}

	if len(entries) == 0 {
		return nil, nil
	}
	if len(targets) == 0 {
		return doneCheckVerdicts(plan, worktreeRoot, entries, nil, nil)
	}
	sort.Strings(targets)

	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return nil, err
	}
	results, err := resolveTargets(repo, targets)
	if err != nil {
		return nil, err
	}
	index := resultByTarget(results)

	finder := newIncompleteFinder(repo, worktreeRoot, plan)
	var declarations []quarry.Symbol
	if anyMemberMissing(entries, index) {
		answer, err := finder.tree.glyphs()
		if err != nil {
			return nil, err
		}
		declarations = answer.Symbols
	}

	findings, err := doneCheckVerdicts(plan, worktreeRoot, entries, index, declarations)
	if err != nil {
		return findings, err
	}
	unread, err := unreadDeletionFindings(entries, index, finder)
	return append(findings, unread...), err
}

// unreadDeletionFindings returns the blocking findings on Delete targets and Rename old sides that may still stand.
// Such a target is one of entries that index answers not_found, in two cases:
// it is the former spelling of a declared member that is no operator,
// or a file read only in part may declare it.
// Each finding names those members or files, which finder finds.
func unreadDeletionFindings(entries []doneCheckEntry, index map[string]quarry.ResolveResult, finder *incompleteFinder) ([]Finding, error) {
	var findings []Finding
	for _, e := range entries {
		var check, subject string
		switch e.checkID {
		case "delete-not-done":
			check, subject = "delete-not-done", "Delete target"
		case "rename-not-done-old":
			check, subject = "rename-not-done", "Rename pair's old side"
		default:
			continue
		}
		answer := index[e.key]
		if e.onDisk || answer.Status != quarry.StatusNotFound {
			continue
		}
		respelled, err := respelledNonOperators(finder, e.key)
		if err != nil {
			return findings, err
		}
		if len(respelled) > 0 {
			findings = append(findings, Finding{
				Check: check,
				Card:  e.card.ID(),
				Detail: fmt.Sprintf("%s %q is the former spelling of a member that is still declared as %s — remove that declaration",
					subject, e.display, strings.Join(respelled, ", ")),
				Severity: SeverityBlocking,
			})
			continue
		}
		files, err := finder.filesNaming(answer)
		if err != nil {
			return findings, err
		}
		if len(files) == 0 {
			continue
		}
		findings = append(findings, Finding{
			Check: check,
			Card:  e.card.ID(),
			Detail: fmt.Sprintf("%s %q was not found, but quarry could not read %s whole, and the text there still holds the name — "+
				"remove the declaration if it still stands there; if it is gone, make the file readable: %s",
				subject, e.display, incompleteFileList(files), makeReadableWay),
			Severity: SeverityBlocking,
		})
	}
	return findings, nil
}

// respelledNonOperators returns the ids of the declared members that key, in any of its readings, formerly spelled.
// It leaves out operators.
// A key with no reading has none.
func respelledNonOperators(finder *incompleteFinder, key string) ([]string, error) {
	readings, err := planparser.RefReadings(finder.plan, key)
	if err != nil {
		return nil, nil
	}
	var ids []string
	for _, g := range readings {
		if isOperatorName(g.Name) {
			continue
		}
		current, err := respelledMembers(finder.tree, g)
		if err != nil {
			return nil, err
		}
		ids = append(ids, current...)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// anyMemberMissing reports whether a Create target or Rename new side among entries was answered not_found in index,
// the one answer whose finding names the worktree's declarations.
func anyMemberMissing(entries []doneCheckEntry, index map[string]quarry.ResolveResult) bool {
	for _, e := range entries {
		if e.onDisk || (e.checkID != "create-not-done" && e.checkID != "rename-not-done-new") {
			continue
		}
		if r, ok := index[e.key]; ok && r.Status == quarry.StatusNotFound {
			return true
		}
	}
	return false
}

// declaredInCounterpartPackage reports whether declarations hold key's member in the other Go package of key's directory,
// `<dir>_test` for `<dir>` and the reverse.
func declaredInCounterpartPackage(plan *planparser.Plan, key string, declarations []quarry.Symbol) bool {
	counterpart, ok := planparser.GoPackageCounterpart(plan, key)
	if !ok {
		return false
	}
	return slices.ContainsFunc(declarations, func(s quarry.Symbol) bool { return s.ID == counterpart })
}

// maxListedDeclarations caps how many declarations one finding detail names, so a common name cannot bury the finding.
const maxListedDeclarations = 3

// signatureMismatches returns the declarations of key's member under key's own unit, owner chain and name
// whose parameter list differs from key's.
// It returns none for a key that names no parameter list or is no member glyph of any of the plan's languages.
func signatureMismatches(plan *planparser.Plan, key string, declarations []quarry.Symbol) []quarry.Symbol {
	wanted, err := planparser.ParseRef(plan, key)
	if err != nil || wanted.IsSelf() || wanted.Params == nil {
		return nil
	}
	var mismatched []quarry.Symbol
	for _, s := range declarations {
		if s.Glyph.Unit == wanted.Unit && s.Glyph.Name == wanted.Name && slices.Equal(s.Glyph.Owner, wanted.Owner) && !slices.Equal(s.Glyph.Params, wanted.Params) {
			mismatched = append(mismatched, s)
		}
	}
	return mismatched
}

// signatureMismatchFinding returns the blocking signature-mismatch finding for e,
// a Create target or Rename new side whose unit declares its member only with the parameter lists of mismatched.
// Its detail leads with each declared signature and its file.
func signatureMismatchFinding(e doneCheckEntry, mismatched []quarry.Symbol) Finding {
	subject := "Create target"
	if e.checkID == "rename-not-done-new" {
		subject = "Rename pair's new side"
	}
	return Finding{
		Check:    "signature-mismatch",
		Card:     e.card.ID(),
		Detail:   fmt.Sprintf("declared as %s, not with the parameter list %s %q names", declarationList(mismatched, mismatched[0].Glyph.Unit), subject, e.display),
		Severity: SeverityBlocking,
	}
}

// searchedDescription renders, for a key answered not_found, how many files among declarations declare the key's unit
// and the nearest declarations elsewhere whose own name is the key's member name.
// It returns "" for a key that is no member glyph of any of the plan's languages, which has no name to look for.
func searchedDescription(plan *planparser.Plan, key string, declarations []quarry.Symbol) string {
	wanted, err := planparser.ParseRef(plan, key)
	if err != nil || wanted.IsSelf() {
		return ""
	}

	unitFiles := map[string]bool{}
	var elsewhere []quarry.Symbol
	for _, s := range declarations {
		if s.Glyph.Unit == wanted.Unit {
			unitFiles[s.File] = true
		}
		if s.Glyph.Name == wanted.Name && s.ID != key {
			elsewhere = append(elsewhere, s)
		}
	}

	var parts []string
	switch n := len(unitFiles); n {
	case 0:
	case 1:
		parts = append(parts, "quarry searched 1 file of unit "+wanted.Unit)
	default:
		parts = append(parts, fmt.Sprintf("quarry searched %d files of unit %s", n, wanted.Unit))
	}
	if len(elsewhere) > 0 {
		parts = append(parts, fmt.Sprintf("%s is declared as %s", wanted.Name, declarationList(elsewhere, wanted.Unit)))
	} else {
		parts = append(parts, fmt.Sprintf("no declaration named %s exists anywhere in the worktree", wanted.Name))
	}
	return strings.Join(parts, "; ")
}

// declarationList renders declarations as "<glyph> in <file>", nearest to unit first,
// naming a capped number of them and counting the rest.
// Nearness is how many leading unit segments, split at "/" and ".", a declaration's unit shares with unit;
// glyph order breaks a tie.
func declarationList(declarations []quarry.Symbol, unit string) string {
	sorted := slices.Clone(declarations)
	slices.SortStableFunc(sorted, func(a, b quarry.Symbol) int {
		if nearer := sharedUnitSegments(b.Glyph.Unit, unit) - sharedUnitSegments(a.Glyph.Unit, unit); nearer != 0 {
			return nearer
		}
		return strings.Compare(a.ID, b.ID)
	})
	named := make([]string, 0, maxListedDeclarations)
	for _, s := range sorted[:min(len(sorted), maxListedDeclarations)] {
		named = append(named, fmt.Sprintf("%s in %s", s.ID, s.File))
	}
	list := strings.Join(named, ", ")
	if rest := len(sorted) - len(named); rest > 0 {
		list += fmt.Sprintf(" and %d more", rest)
	}
	return list
}

// sharedUnitSegments counts the leading segments, split at "/" and ".", that units a and b share.
func sharedUnitSegments(a, b string) int {
	split := func(unit string) []string {
		return strings.FieldsFunc(unit, func(r rune) bool { return r == '/' || r == '.' })
	}
	as, bs := split(a), split(b)
	shared := 0
	for shared < len(as) && shared < len(bs) && as[shared] == bs[shared] {
		shared++
	}
	return shared
}

// diskLookup checks key, a worktree-relative path, on disk under worktreeRoot
// and reports whether anything exists there together with the lookup description a finding detail carries.
// A path whose parent component is a regular file reads as not existing.
func diskLookup(worktreeRoot, key string) (bool, string, error) {
	_, err := os.Lstat(filepath.Join(worktreeRoot, filepath.FromSlash(key)))
	switch {
	case err == nil:
		return true, fmt.Sprintf("checked %q on disk, since no glyph spells it, and it exists", key), nil
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return false, fmt.Sprintf("checked %q on disk, since no glyph spells it, and nothing exists there", key), nil
	default:
		return false, "", fmt.Errorf("done-check: stat %q: %w", key, err)
	}
}

// lookupDescription renders what a done-check looked up and the answer it got, for a finding detail.
// It names the resolve key and the answered status, for not_found whether the unit exists,
// and for ambiguous each candidate's file and constraint or branch.
func lookupDescription(key string, status quarry.Status, unitFound bool, candidates []constrainedCandidate) string {
	description := fmt.Sprintf("looked up %q, quarry answered %s", key, status)
	switch status {
	case quarry.StatusNotFound:
		if unitFound {
			description += " (the unit exists and the member is missing)"
		} else {
			description += " (the unit is missing)"
		}
	case quarry.StatusAmbiguous:
		description += " among " + candidateList(candidates)
	}
	return description
}

// doneCheckVerdicts returns the findings of the three done rules for entries,
// given index, the batched resolve's answers keyed by target.
// Ambiguous candidates' files and onDisk entries' paths are read under worktreeRoot.
// Each finding's detail names the lookup: the resolve key, quarry's status, the unit status of a
// missing member, and each candidate's file and constraint or branch for an ambiguous answer.
// A Create or Rename new side answered not_found also names how many files declare its unit
// and the nearest declarations of its name, read from declarations, the worktree's listed declarations.
// It names the files of the unit that could not be read whole too, since the declaration may stand there.
// It is a signature-mismatch finding instead when its unit declares its member only with other parameter lists.
func doneCheckVerdicts(plan *planparser.Plan, worktreeRoot string, entries []doneCheckEntry, index map[string]quarry.ResolveResult, declarations []quarry.Symbol) ([]Finding, error) {
	var findings []Finding
	for _, e := range entries {
		if e.onDisk {
			exists, lookup, err := diskLookup(worktreeRoot, e.key)
			if err != nil {
				return findings, err
			}
			if finding, failed := doneCheckFinding(e, exists, exists, lookup); failed {
				findings = append(findings, finding)
			}
			continue
		}

		r := index[e.key]
		// Fail closed on an answer outside quarry's status vocabulary, BEFORE reading it into either boolean below.
		// A pre-resolution rejection (Status "", Error/Reason set) or any future unrecognized status,
		// read as "the target is gone", fails OPEN for delete-not-done and rename-not-done-old:
		// an unreadable answer counts as a successful deletion.
		// The vocabulary can only ever widen deliberately.
		if !r.Status.Known() {
			findings = append(findings, Finding{
				Check:    "glyph-rejected",
				Card:     e.card.ID(),
				Detail:   unreadableStatusDetail("done-check target", e.display, r),
				Severity: SeverityBlocking,
			})
			continue
		}

		// The two directions read different questions off the four readable statuses. resolved is
		// the Create direction's bar: the work landed only when the target resolves cleanly (found
		// or multipart). stillExists is the Delete direction's bar: anything but not_found means a
		// declaration with that name is still present — INCLUDING ambiguous, whose candidates are
		// exactly such declarations, so an ambiguous answer must block a deletion verdict rather
		// than pass it.
		//
		// A partitioned ambiguous answer is one member declared once per constraint set or branch, so it counts as resolved.
		// The Delete direction still blocks on it, since each of those declarations is still present.
		var classified ambiguity
		if r.Status == quarry.StatusAmbiguous {
			classified = classifyAmbiguity(worktreeRoot, r.Candidates)
		}
		resolved := r.Status == quarry.StatusFound || r.Status == quarry.StatusMultipart || classified.Partitioned
		stillExists := r.Status != quarry.StatusNotFound
		lookup := lookupDescription(e.key, r.Status, r.Unit == quarry.StatusFound, classified.Candidates)
		if crossDetail, crossAlphabet := crossAlphabetDetail(r); crossAlphabet {
			lookup = fmt.Sprintf("looked up %q, quarry answered ambiguous: %s", e.key, crossDetail)
		}
		if r.Status == quarry.StatusNotFound && (e.checkID == "create-not-done" || e.checkID == "rename-not-done-new") {
			// A Go test written into the external test package, or the reverse,
			// is the card's work done in its directory's other package.
			if declaredInCounterpartPackage(plan, e.key, declarations) {
				continue
			}
			if mismatched := signatureMismatches(plan, e.key, declarations); len(mismatched) > 0 {
				finding := signatureMismatchFinding(e, mismatched)
				finding.Detail += unseenDeclarationNote(r.Incomplete)
				findings = append(findings, finding)
				continue
			}
			if searched := searchedDescription(plan, e.key, declarations); searched != "" {
				lookup += "; " + searched
			}
			lookup += unseenDeclarationNote(r.Incomplete)
		}

		if finding, failed := doneCheckFinding(e, resolved, stillExists, lookup); failed {
			findings = append(findings, finding)
		}
	}

	return findings, nil
}

// doneCheckFinding applies e's done rule:
// the Create direction fails when the target is not resolved, the Delete direction when it still exists.
// It returns the blocking finding, its detail ending in lookup, and whether the rule failed.
func doneCheckFinding(e doneCheckEntry, resolved, stillExists bool, lookup string) (Finding, bool) {
	var check, detail string
	switch e.checkID {
	case "create-not-done":
		if resolved {
			return Finding{}, false
		}
		check, detail = "create-not-done", fmt.Sprintf("Create target %q still does not resolve: %s", e.display, lookup)
	case "delete-not-done":
		if !stillExists {
			return Finding{}, false
		}
		check, detail = "delete-not-done", fmt.Sprintf("Delete target %q still resolves: %s", e.display, lookup)
	case "rename-not-done-old":
		if !stillExists {
			return Finding{}, false
		}
		check, detail = "rename-not-done", fmt.Sprintf("Rename pair's old side %q still resolves — the rename did not happen: %s", e.display, lookup)
	case "rename-not-done-new":
		if resolved {
			return Finding{}, false
		}
		check, detail = "rename-not-done", fmt.Sprintf("Rename pair's new side %q still does not resolve — the rename did not happen: %s", e.display, lookup)
	default:
		panic(fmt.Sprintf("planglyph: done-check entry with unknown check ID %q", e.checkID))
	}
	return Finding{Check: check, Card: e.card.ID(), Detail: detail, Severity: SeverityBlocking}, true
}
