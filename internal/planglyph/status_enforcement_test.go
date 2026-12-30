// status_enforcement_test.go fails on a non-allowlisted resolve-status read in the production files directly in planglyph.
// A new read must fail closed before it ships:
// unguarded, it fails open on a widened vocabulary or a pre-resolution rejection.
// It does not verify that the allowlisted consumers handle the vocabulary correctly; their own tests do.

package planglyph

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// planglyphScanMinFiles is the plausible floor for how many production .go files internal/planglyph holds;
// below it a scan has read the wrong directory.
const planglyphScanMinFiles = 5

// statusVocabularySelectors is the closed set of selector names that read quarry's resolve-status vocabulary.
//
// "Status" is the field itself.
// "Known" is the predicate quarry.Status.Known, and "Rejected" is the predicate quarry.ResolveResult.Rejected.
//
// "Rejected" is true only when Status is empty.
// It reports false for an out-of-vocabulary status, where !Known() reports true.
// A consumer written as `if r.Rejected() { ... } else { treat as resolved }` fails open on a vocabulary widening,
// and it names no Status selector, so a scan keyed on Status alone would miss it.
// "Known" is matched too: it is the fail-closed spelling, and its consumers belong in the same allowlist.
//
// "Unit" is the last spelling: ResolveResult.Unit is a Status-typed field,
// so a consumer that branches on it alone names no other selector in this set.
// The match is by name alone, so a Unit selector on a non-status type trips it too.
// Such a consumer needs an allowlist row, like any status reader.
var statusVocabularySelectors = map[string]bool{
	"Status":   true,
	"Known":    true,
	"Rejected": true,
	"Unit":     true,
}

// statusHit records one selector that reads the resolve-status vocabulary.
// Its `fn` field holds the enclosing function's name, or the empty string when the selector sits at package scope.
// A hit at package scope can never be allowlisted.
type statusHit struct {
	fn string
}

// statusConsumerKey returns the allowlist key of one (file, function) pair:
// the file's module-relative path and the enclosing function, joined by a colon.
func statusConsumerKey(rel, fn string) string {
	return rel + ":" + fn
}

// allowedStatusConsumers is the tripwire's allowlist of functions that read the vocabulary.
// Each key names a (file, function) pair that handles the vocabulary fail-closed.
// Each readable status is handled explicitly.
// Every other value, the zero value included, goes through a default or else arm.
// A new vocabulary read must fail closed, then be added here; until it is, the tripwire fails.
var allowedStatusConsumers = []scankit.Entry{
	{Key: "internal/planglyph/resolve.go:missingFinding", Why: "words a finding already decided as missing, never a verdict; any unit answer but found reads as a unit not found"},
	{Key: "internal/planglyph/planglyph.go:missingMembers", Why: "gathers what is known about not_found answers only; any other answer gets nothing, and any unit answer but found lists no siblings"},
	{Key: "internal/planglyph/create.go:unverifiedCreateFindings", Why: "adds findings to not_found answers only; createFindings judges every other answer fail-closed"},
	{Key: "internal/planglyph/create_owner.go:ownedCreates", Why: "picks the not_found Create targets for a further finding; createFindings judges every other answer fail-closed"},
	{Key: "internal/planglyph/create_owner.go:createsOwnerElsewhere", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/create_owner.go:memberWithoutGlyph", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/incomplete.go:namedUnitFiles", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/alphabet.go:pythonModuleHolds", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/repo.go:siblingMembers", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/repo.go:implementsMissing", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/scope.go:typesAround", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/resolve.go:resolveVerdict", Why: "fail-closed status reader: an unreadable answer is missing"},
	{Key: "internal/planglyph/resolve.go:unreadableStatusDetail", Why: "fail-closed status reader"},
	{Key: "internal/planglyph/create.go:createFindings", Why: "fail-closed status reader"},
	{Key: "internal/planglyph/donecheck.go:doneCheckVerdicts", Why: "fail-closed status reader"},
	{Key: "internal/planglyph/donecheck.go:anyMemberMissing", Why: "decides only whether to list declarations for a finding's detail, never a verdict; any answer but not_found lists nothing"},
	{Key: "internal/planglyph/donecheck.go:unreadDeletionFindings", Why: "adds findings to not_found answers only; doneCheckVerdicts judges every other answer fail-closed"},
	{Key: "internal/planglyph/donecheck.go:searchedDescription", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/donecheck.go:signatureMismatches", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/donecheck.go:signatureMismatchFinding", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/donecheck.go:declarationList", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/deleteorder.go:answerSymbols", Why: "fail-closed status reader"},
	{Key: "internal/planglyph/handle.go:renameOldSymbol", Why: "fail-closed status reader"},
	{Key: "internal/planglyph/handle.go:goRenameDeclaration", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/handle.go:renameHeadFrom", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/handle.go:csharpRenameDeclaration", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/handle.go:renameCSharpHead", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/handle.go:carriedHandleSubs", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/renameowner.go:newOwnerName", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/renameowner.go:renamedOwner", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/renameowner.go:retypedNames", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/renameowner.go:ownUnitGlyph", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/renameowner.go:ownUnitTypeTargets", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/renameowner.go:namesTypeFor", Why: "only narrows a bare-name match: a found, multipart or ambiguous answer narrows it, and every other answer leaves it as wide as with no answer"},
	{Key: "internal/planglyph/handle.go:declarationNamed", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/resign.go:RebindResigns", Why: "fail-closed status reader: only found and a partitioned ambiguous answer pass, every other answer is resign-not-done"},
	{Key: "internal/planglyph/resign.go:unverifiedResignFindings", Why: "adds only an informational finding, to not_found answers only; resignCollisionFindings judges the declarations of every other answer"},
	{Key: "internal/planglyph/resign.go:nameResigns", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
	{Key: "internal/planglyph/resign.go:sameMemberIgnoringParams", Why: "reads glyph.Glyph.Unit, a name-shape match for the status vocabulary's Unit selector that is no resolve status"},
}

// statusHitsIn returns one statusHit for each selector in astFile that reads the vocabulary.
// A selector inside a top-level function body is tagged with that function's name.
// A selector in any other top-level declaration, such as a var or const, is tagged with the empty string.
func statusHitsIn(astFile *ast.File) []statusHit {
	var hits []statusHit
	find := func(node ast.Node, fn string) {
		ast.Inspect(node, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if ok && sel.Sel != nil && statusVocabularySelectors[sel.Sel.Name] {
				hits = append(hits, statusHit{fn: fn})
			}
			return true
		})
	}
	for _, decl := range astFile.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok {
			find(decl, "")
			continue
		}
		// An external or assembly declaration has no body.
		if fd.Body == nil {
			continue
		}
		find(fd.Body, fd.Name.Name)
	}
	return hits
}

func TestStatusEnforcement_NoOutOfAllowlistConsumer(t *testing.T) {
	tiergate.Require(t, 0)
	allow := scankit.NewAllowlist(allowedStatusConsumers)

	var failures []string
	// Test files are skipped: a test's own assertions against a synthetic status are not a consumer.
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/planglyph"}, Shallow: true}, func(f *scankit.File) {
		for _, hit := range statusHitsIn(f.AST(t, parser.ParseComments)) {
			if allow.Allowed(statusConsumerKey(f.Rel, hit.fn)) {
				continue
			}
			label := hit.fn
			if label == "" {
				label = "<package scope>"
			}
			failures = append(failures, f.Rel+": "+label)
		}
	})

	scankit.RequireFloor(t, scanned, planglyphScanMinFiles, "planglyph status scan")
	allow.RequireNoStale(t)

	if len(failures) > 0 {
		t.Errorf(".Status tripwire fired for consumer(s) not in the allowlist: %v -- a new .Status "+
			"consumer must handle the vocabulary fail-closed (quarry.Status.Known(), or a boolean "+
			"derived only after a vocabulary guard) and then be added to allowedStatusConsumers in "+
			"status_enforcement_test.go; see that file's own doc comment",
			failures)
	}
}

func TestStatusHitsIn_CatchesOutOfAllowlistConsumer(t *testing.T) {
	tiergate.Require(t, 0)
	const src = `package fakeplanglyph

func newUnguardedConsumer(r quarry.ResolveResult) bool {
	return r.Status == "found"
}
`
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "fakeplanglyph.go", src, 0)
	if err != nil {
		t.Fatalf("parse fixture source: %v", err)
	}

	got := statusHitsIn(astFile)
	if len(got) != 1 || got[0].fn != "newUnguardedConsumer" {
		t.Errorf("statusHitsIn(...) = %+v; want exactly one hit tagged \"newUnguardedConsumer\"", got)
	}
}

func TestStatusHitsIn_CatchesRejectedConsumer(t *testing.T) {
	tiergate.Require(t, 0)
	const src = `package fakeplanglyph

func newRejectedConsumer(r quarry.ResolveResult) bool {
	if r.Rejected() {
		return false
	}
	return true
}
`
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "fakeplanglyph.go", src, 0)
	if err != nil {
		t.Fatalf("parse fixture source: %v", err)
	}

	got := statusHitsIn(astFile)
	if len(got) != 1 || got[0].fn != "newRejectedConsumer" {
		t.Errorf("statusHitsIn(...) = %+v; want exactly one hit tagged \"newRejectedConsumer\" -- a Rejected() read is a status-vocabulary consumer and must trip the tripwire", got)
	}
}

func TestStatusHitsIn_CatchesUnitConsumer(t *testing.T) {
	tiergate.Require(t, 0)
	const src = `package fakeplanglyph

func newUnitConsumer(r quarry.ResolveResult) bool {
	return r.Unit == "found"
}
`
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "fakeplanglyph.go", src, 0)
	if err != nil {
		t.Fatalf("parse fixture source: %v", err)
	}

	got := statusHitsIn(astFile)
	if len(got) != 1 || got[0].fn != "newUnitConsumer" {
		t.Errorf("statusHitsIn(...) = %+v; want exactly one hit tagged \"newUnitConsumer\" -- a Unit read is a status-vocabulary consumer and must trip the tripwire", got)
	}
}

func TestStatusHitsIn_CatchesKnownConsumer(t *testing.T) {
	tiergate.Require(t, 0)
	const src = `package fakeplanglyph

func newKnownConsumer(s quarry.Status) bool {
	return s.Known()
}
`
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "fakeplanglyph.go", src, 0)
	if err != nil {
		t.Fatalf("parse fixture source: %v", err)
	}

	got := statusHitsIn(astFile)
	if len(got) != 1 || got[0].fn != "newKnownConsumer" {
		t.Errorf("statusHitsIn(...) = %+v; want exactly one hit tagged \"newKnownConsumer\"", got)
	}
}

func TestStatusHitsIn_UnrelatedSelectorNotCaught(t *testing.T) {
	tiergate.Require(t, 0)
	const src = `package fakeplanglyph

func readsSomethingElse(r quarry.ResolveResult) string {
	return r.Target
}
`
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, "fakeplanglyph.go", src, 0)
	if err != nil {
		t.Fatalf("parse fixture source: %v", err)
	}

	if got := statusHitsIn(astFile); len(got) != 0 {
		t.Errorf("statusHitsIn(...) = %+v; want empty -- reading an unrelated field is not a Status consumer", got)
	}
}
