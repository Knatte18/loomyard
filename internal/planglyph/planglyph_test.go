// planglyph_test.go covers ValidateFormat and Validate over planparser's own checks.
// It also covers resolvePass under language: none and the deduplication in collectGlyphTargets.

package planglyph

import (
	"cmp"
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// ValidateFormat returns the findings of the whole-plan gate over plan:
// the plan-format findings, then the resolve-backed and plan-gate findings.
// Its second return is a non-nil ErrQuarryUnavailable-wrapped error exactly when quarry could not answer,
// and the findings already collected come back alongside it.
func ValidateFormat(plan *planparser.Plan, worktreeRoot string) ([]Finding, error) {
	return validateFormat(plan, worktreeRoot, defaultTypesLoader)
}

// ValidateRework returns the findings of the rework gate over plan:
// those of the whole-plan gate, then a rework-first-card finding when plan's first_card differs from told.
func ValidateRework(plan *planparser.Plan, worktreeRoot string, told int) ([]Finding, error) {
	return validateRework(plan, worktreeRoot, told, defaultTypesLoader)
}

// Validate returns the findings of the whole-plan gate over plan and those of the plan-unapproved approval gate.
func Validate(plan *planparser.Plan, worktreeRoot string) ([]Finding, error) {
	return validate(plan, worktreeRoot, defaultTypesLoader)
}

// minimalPlan returns a hand-built, unapproved plan in dir with Format 5, language none and no cards.
// Under language none no repository is opened, and with no cards every card-scoped check reports clean.
func minimalPlan(t *testing.T, dir string) *planparser.Plan {
	t.Helper()
	return &planparser.Plan{
		Dir:      dir,
		Format:   5,
		Language: "none",
		Approved: false,
	}
}

func TestValidateFormat_ConvertsFindingsUnchanged(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	plan := minimalPlan(t, dir)
	// Deliberately wrong, to force a format-unrecognized finding.
	plan.Format = 4

	want := planparser.ValidateFormat(plan, dir)
	got, err := ValidateFormat(plan, dir)
	if err != nil {
		t.Fatalf("ValidateFormat(...) returned error: %v", err)
	}

	if len(got) != len(want) {
		t.Fatalf("len(ValidateFormat(...)) = %d; want %d (matching planparser.ValidateFormat)", len(got), len(want))
	}
	for i, w := range want {
		if got[i].Check != w.Check || got[i].Card != w.Card || got[i].Detail != w.Detail {
			t.Errorf("finding %d = %+v; want Check/Card/Detail matching %+v", i, got[i], w)
		}
		if got[i].Severity != SeverityBlocking {
			t.Errorf("finding %d Severity = %q; want %q", i, got[i].Severity, SeverityBlocking)
		}
	}
}

func TestValidate_AddsPlanUnapproved(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	plan := minimalPlan(t, dir)

	formatFindings, err := ValidateFormat(plan, dir)
	if err != nil {
		t.Fatalf("ValidateFormat(...) returned error: %v", err)
	}
	validateFindings, err := Validate(plan, dir)
	if err != nil {
		t.Fatalf("Validate(...) returned error: %v", err)
	}

	if len(validateFindings) != len(formatFindings)+1 {
		t.Fatalf("len(Validate(...)) = %d; want len(ValidateFormat(...))+1 = %d", len(validateFindings), len(formatFindings)+1)
	}

	foundUnapproved := false
	for _, f := range validateFindings {
		if f.Check == "plan-unapproved" {
			foundUnapproved = true
		}
	}
	if !foundUnapproved {
		t.Errorf("Validate(...) = %+v; want a plan-unapproved finding", validateFindings)
	}
}

func TestResolvePass_LanguageNoneOpensNoRepository(t *testing.T) {
	tiergate.Require(t, 0)
	plan := minimalPlan(t, t.TempDir())
	// Not a quarry repository, so a clean result proves that no quarry call is made.
	nonRepo := t.TempDir() + "/does-not-exist"

	got, err := resolvePass(plan, nonRepo, nil, nil)
	if got != nil {
		t.Errorf("resolvePass(...) findings = %+v; want nil under language: none", got)
	}
	if err != nil {
		t.Errorf("resolvePass(...) error = %v; want nil under language: none", err)
	}
}

func TestValidate_QuarryUnavailableReturnsPureFindingsAlongsideTheError(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	// Format 4 forces a pure finding too.
	plan := &planparser.Plan{Dir: dir, Format: 4, Language: "go", Approved: false}
	nonRepo := filepath.Join(t.TempDir(), "does-not-exist")

	got, err := Validate(plan, nonRepo)
	if !errors.Is(err, ErrQuarryUnavailable) {
		t.Fatalf("Validate(...) error = %v; want errors.Is(err, ErrQuarryUnavailable)", err)
	}
	if len(got) == 0 {
		t.Errorf("Validate(...) findings = %+v; want the pure findings collected before the quarry failure", got)
	}
}

// TestCanonicalizeHandles_ReportsWhetherItRewrote pins the signal that resolvePass hangs its reload on.
// resolvePass must re-read the plan exactly when canonicalization changed it on disk.
// It must treat a failed re-read as an infrastructure error, not fall back silently to the stale in-memory copy:
// that would run the resolve-backed passes against bytes not on disk, and report a clean verdict over them.
// Both halves depend on the second return value being truthful.
//
//testtiming:keep pins the rewrote return value, which TestCanonicalizeHandles_Rewrites ignores
func TestCanonicalizeHandles_ReportsWhetherItRewrote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("a plan carrying no handle rewrites nothing", func(t *testing.T) {
		_, plan := writeLanguagePlan(t, "go", []string{
			"**Edit:**\n- `sub/other.go`\n\n**Intent:** one\n\n**ImpactSummary:** none\n"})

		_, rewrote, err := CanonicalizeHandles(plan, "", nil)
		if err != nil {
			t.Fatalf("CanonicalizeHandles(...) returned error: %v", err)
		}
		if rewrote {
			t.Error("CanonicalizeHandles reported a rewrite for a plan carrying no handle")
		}
	})

	t.Run("a plan carrying a handle rewrites", func(t *testing.T) {
		dir, plan := writeLanguagePlan(t, "go", []string{
			"**Create:**\n- `plan:sub#Draft` -> `func Actual() {}`\n\n**Intent:** one\n",
			"**Uses:**\n- `plan:sub#Draft`\n\n**Edit:**\n- `sub/other.go`\n\n**Intent:** two\n\n**ImpactSummary:** none\n"})

		_, rewrote, err := CanonicalizeHandles(plan, "", nil)
		if err != nil {
			t.Fatalf("CanonicalizeHandles(...) returned error: %v", err)
		}
		if !rewrote {
			t.Fatal("CanonicalizeHandles reported no rewrite despite canonicalizing a draft handle")
		}
		if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "plan:sub#Actual") {
			t.Errorf("card 1 = %q; want the canonical handle plan:sub#Actual", got)
		}
	})

	// Canonicalization is idempotent, so a plan whose handles are already canonical must report rewrote=false:
	// it must leave every card file's bytes untouched.
	// Reporting rewrote=true for identical bytes would force a full plan re-parse on every validation pass.
	t.Run("an already-canonical plan rewrites nothing", func(t *testing.T) {
		dir, plan := writeLanguagePlan(t, "go", []string{
			"**Create:**\n- `plan:sub#Actual` -> `func Actual() {}`\n\n**Intent:** one\n",
			"**Uses:**\n- `plan:sub#Actual`\n\n**Edit:**\n- `sub/other.go`\n\n**Intent:** two\n\n**ImpactSummary:** none\n"})

		before := readCardFile(t, dir, 1, "card1")

		_, rewrote, err := CanonicalizeHandles(plan, "", nil)
		if err != nil {
			t.Fatalf("CanonicalizeHandles(...) returned error: %v", err)
		}
		if rewrote {
			t.Error("CanonicalizeHandles reported a rewrite for an already-canonical plan")
		}
		if got := readCardFile(t, dir, 1, "card1"); got != before {
			t.Errorf("card 1 bytes changed across an identity canonicalization:\nbefore: %q\nafter:  %q", before, got)
		}
	})

	t.Run("an overlaid plan is rewritten in memory and the plan directory stays byte-identical", func(t *testing.T) {
		dir, onDisk := writeLanguagePlan(t, "go", []string{
			"**Edit:**\n- `sub/other.go`\n\n**Intent:** one\n\n**ImpactSummary:** none\n"})

		before := readCardFile(t, dir, 1, "card1")
		overlay, err := planparser.NewOverlay(langtable.HubWithLanguages, dir, map[string]string{
			"01-card1.md": "# Card 1 — card1\n\n**Create:**\n- `plan:sub#Draft` -> `func Actual() {}`\n\n**Intent:** one\n",
		})
		if err != nil {
			t.Fatalf("NewOverlay(...) returned error: %v", err)
		}
		plan, err := overlay.Parse()
		if err != nil {
			t.Fatalf("Overlay.Parse() returned error: %v", err)
		}
		if plan.Dir != onDisk.Dir {
			t.Fatalf("overlaid plan Dir = %q; want %q", plan.Dir, onDisk.Dir)
		}

		_, rewrote, err := CanonicalizeHandles(plan, "", nil)
		if err != nil {
			t.Fatalf("CanonicalizeHandles(...) returned error: %v", err)
		}
		if !rewrote {
			t.Error("CanonicalizeHandles reported no rewrite for an overlaid draft handle")
		}
		if got := readCardFile(t, dir, 1, "card1"); got != before {
			t.Errorf("card 1 on disk = %q; want it byte-identical to %q", got, before)
		}
		reparsed, err := plan.Reparse()
		if err != nil {
			t.Fatalf("Reparse() returned error: %v", err)
		}
		if got := reparsed.Cards[0].Declarations; len(got) != 1 || got[0].Handle != "plan:sub#Actual" {
			t.Errorf("reparsed card 1 declarations = %+v; want the canonical handle plan:sub#Actual", got)
		}
	})
}

// TestValidate_UnparseablePlanDirectoryIsAnInfrastructureError asserts that an unreadable plan directory
// is reported as a gate or infrastructure failure, never as a plan finding:
// the gate could not read the artifact, and it found no defect in it.
// It must not be reported as a quarry outage either, since the failure lies with the plan,
// and such a report would send the operator to the wrong subsystem.
func TestValidate_UnparseablePlanDirectoryIsAnInfrastructureError(t *testing.T) {
	tiergate.Require(t, 0)
	root := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})
	planDir := filepath.Join(t.TempDir(), "never-created")
	plan := &planparser.Plan{
		Dir:      planDir,
		Format:   5,
		Language: "go",
		Approved: true,
		Cards: []planparser.Card{{
			Number:       1,
			Slug:         "one",
			Targets:      []string{"plan:sub#Draft"},
			Declarations: []planparser.CardDeclaration{{Handle: "plan:sub#Draft", Decl: "func Actual() {}"}},
		}},
	}

	got, err := ValidateFormat(plan, root)
	if err == nil {
		t.Fatal("ValidateFormat(...) error = nil; want an infrastructure failure for an unreadable plan directory")
	}
	if errors.Is(err, ErrQuarryUnavailable) {
		t.Errorf("ValidateFormat(...) error = %v; want it NOT wrapped in ErrQuarryUnavailable — the PLAN could not be read, quarry answered fine", err)
	}
	if !strings.Contains(err.Error(), planDir) {
		t.Errorf("ValidateFormat(...) error = %v; want it to name the plan directory %q an operator can act on", err, planDir)
	}
	// The pure findings collected so far are still returned alongside the error.
	// Resolve-backed findings must not appear: those passes would run against a plan the gate could not confirm.
	for _, f := range got {
		switch f.Check {
		case "glyph-not-found", "glyph-ambiguous", "glyph-rejected", "create-already-exists", "create-new-unit":
			t.Errorf("ValidateFormat(...) reported resolve-backed finding %+v; want none when the plan could not be read", f)
		}
	}
}

func TestCollectGlyphTargets_DeduplicatesAcrossCards(t *testing.T) {
	tiergate.Require(t, 0)
	plan := &planparser.Plan{
		Cards: []planparser.Card{
			{Number: 1, Slug: "one", Targets: []string{"sub#Foo", "sub/a.go", "plan:sub#Bar"}},
			{Number: 2, Slug: "two", Targets: []string{"sub#Foo"}, Uses: []string{"sub#Foo"}},
		},
	}

	got := collectGlyphTargets(plan)
	if len(got) != 1 || got[0] != "sub#Foo" {
		t.Errorf("collectGlyphTargets(...) = %v; want exactly [%q]", got, "sub#Foo")
	}
}

func TestResolvePass_FileRenameNewSideIsNotAFinding(t *testing.T) {
	tiergate.Require(t, 0)
	root := writeFixtureRepo(t, map[string]string{"sub/a.go": resolveFixture})
	_, plan := writeLanguagePlan(t, "go", []string{
		"**Rename:**\n- `sub/a.go` -> `sub/b.go`\n\n**Intent:** rename the file\n"})

	// The New side canonicalizes to the self glyph of a file that exists only once the rename lands,
	// so it resolves not_found against the pre-rename tree.
	got, err := resolvePass(plan, root, nil, nil)
	if err != nil {
		t.Fatalf("resolvePass(...) returned error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("resolvePass(file-rename plan) = %+v; want no findings — the pair's New side names the post-rename destination", got)
	}
}

func TestValidateRework(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	plan := minimalPlan(t, dir)
	// Forces a format-unrecognized finding so the prefix is non-empty.
	plan.Format = 4
	plan.FirstCard = 3

	base, err := ValidateFormat(plan, dir)
	if err != nil {
		t.Fatalf("ValidateFormat(...) returned error: %v", err)
	}

	t.Run("Match", func(t *testing.T) {
		got, err := ValidateRework(plan, dir, 3)
		if err != nil {
			t.Fatalf("ValidateRework(...) returned error: %v", err)
		}
		if len(got) != len(base) {
			t.Fatalf("ValidateRework(...) = %v; want exactly ValidateFormat's %v", got, base)
		}
		for i := range base {
			if got[i] != base[i] {
				t.Errorf("finding %d = %+v; want %+v", i, got[i], base[i])
			}
		}
	})

	t.Run("Mismatch", func(t *testing.T) {
		got, err := ValidateRework(plan, dir, 7)
		if err != nil {
			t.Fatalf("ValidateRework(...) returned error: %v", err)
		}
		if len(got) != len(base)+1 {
			t.Fatalf("ValidateRework(...) = %v; want ValidateFormat's findings plus one", got)
		}
		for i := range base {
			if got[i] != base[i] {
				t.Errorf("finding %d = %+v; want %+v", i, got[i], base[i])
			}
		}
		last := got[len(got)-1]
		if last.Check != "rework-first-card" || last.Severity != SeverityBlocking {
			t.Errorf("last finding = %+v; want a blocking rework-first-card", last)
		}
	})
}

// forthcomingFindings returns the resolve findings of a two-card plan built from card1 and card2,
// in which card 1 is completed and card 2 is pending.
// Card 1 is marked forthcoming only when the forthcoming argument is true.
func forthcomingFindings(t *testing.T, card1, card2 string, forthcoming bool) []Finding {
	t.Helper()
	root := writeFixtureRepo(t, map[string]string{"sub/a.go": resolveFixture})
	_, plan := writeLanguagePlan(t, "go", []string{card1, card2})
	done := map[string]bool{plan.Cards[0].ID(): true}
	var fc map[string]bool
	if forthcoming {
		fc = done
	}
	got, err := resolvePass(plan, root, done, fc)
	if err != nil {
		t.Fatalf("resolvePass(...) returned error: %v", err)
	}
	return got
}

// hasCheck reports whether findings holds a finding whose Check is check.
func hasCheck(findings []Finding, check string) bool {
	for _, f := range findings {
		if f.Check == check {
			return true
		}
	}
	return false
}

func TestResolvePass_ForthcomingCreateTargetExcludedFromStatus(t *testing.T) {
	tiergate.Require(t, 0)
	card1 := "**Create:**\n- `sub#Gadget`\n\n**Intent:** add the gadget\n"
	card2 := "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub#Gadget`\n\n**Intent:** use the gadget\n"

	if got := forthcomingFindings(t, card1, card2, true); hasCheck(got, "glyph-not-found") {
		t.Errorf("forthcoming Create target: findings = %+v; want no glyph-not-found", got)
	}
	if got := forthcomingFindings(t, card1, card2, false); !hasCheck(got, "glyph-not-found") {
		t.Errorf("completed, not forthcoming: findings = %+v; want glyph-not-found for the Uses", got)
	}
}

func TestValidateFormat_MissingMemberFindings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const source = "package sub\n\nfunc Foo() {}\n\nfunc Bar() {}\n\ntype Thing struct{}\n\n" +
		"func (t Thing) Method() {}\n\nfunc (t Thing) Other() {}\n"
	const create = "**Create:**\n- `plan:sub#Thing.Fresh`\n\n**Intent:** add the method\n"
	const useFresh = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub#Thing.Fresh`\n\n**Intent:** use the method\n"
	const useMissingMember = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub#Thing.Missing`\n\n**Intent:** use it\n"
	const useMissingFunc = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub#Missing`\n\n**Intent:** use it\n"
	const noCreator = "**Edit:**\n- `sub#Bar`\n\n**Intent:** unrelated\n"
	const createAndEdit = "**Create:**\n- `plan:sub#Thing.Fresh`\n\n**Edit:**\n- `sub#Thing.Fresh`\n\n**Intent:** add and wire the method\n"
	const useExternalMissing = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub_test#Missing`\n\n**Intent:** use it\n"
	const useMemberOfFunc = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub#Foo.X`\n\n**Intent:** use it\n"
	const externalSource = "package sub_test\n\nfunc One() {}\n\nfunc Two() {}\n"
	const useLostFunc = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `half#After`\n\n**Intent:** use it\n"
	const createLostFunc = "**Create:**\n- `plan:half#After`\n\n**Intent:** add the function\n"
	const useLostClass = "**Edit:**\n- `cs/Half.cs`\n\n**Uses:**\n- `Acme.Shop#Lost`\n\n**Intent:** use it\n"
	const useLostTest = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `tst#After`\n\n**Intent:** use it\n"
	const useLostExternal = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `ext_test#After`\n\n**Intent:** use it\n"
	const useUnitUnderAFile = "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub/a.go/x#Foo`\n\n**Intent:** use it\n"
	const useLostModuleMember = "**Edit:**\n- `shop.py`\n\n**Uses:**\n- `shop#Lost`\n\n**Intent:** use it\n"
	const useLostSecondNamespace = "**Edit:**\n- `cs/Half.cs`\n\n**Uses:**\n- `Acme.Depot#Lost`\n\n**Intent:** use it\n"
	const useLostNamespace = "**Edit:**\n- `cs/Half.cs`\n\n**Uses:**\n- `Acme.Solo#Lost`\n\n**Intent:** use it\n"
	const createInLostNamespace = "**Create:**\n- `plan:Acme.Solo#Lost`\n\n**Intent:** add the class\n"
	const useMissingModuleMember = "**Edit:**\n- `pkg/cart.py`\n\n**Uses:**\n- `pkg.cart#plane`\n\n**Intent:** use it\n"
	const useMissingClassMember = "**Edit:**\n- `cs/Half.cs`\n\n**Uses:**\n- `pkg.cart#Basket.totl`\n\n**Intent:** use it\n"
	const editModule = "**Edit:**\n- `pkg/cart.py`\n\n**Intent:** unrelated\n"
	const useTypeWithoutArity = "**Edit:**\n- `cs/Draw.cs`\n\n**Uses:**\n- `Acme.Draw#Renderer`\n- `Acme.Draw#Renderer.Title`\n\n**Intent:** use it\n"
	const testFileWay = " (a _test.go file the card changes goes under Custom on a card of its own, since edit-test-file refuses it under Edit;" +
		" Uses still takes it when the card only reads it)"
	files := map[string]string{
		"tst/a.go": "package tst\n\nfunc Foo() {}\n",
		// The parser loses After behind the broken line, here and in ext.
		"tst/a_test.go": "package tst\n\nfunc Before() {}\n\nfunc Half( {\n\nfunc After() {}\n",
		"ext/a.go":      "package ext\n",
		"ext/a_test.go": "package ext_test\n\nfunc Half( {\n\nfunc After() {}\n",
		// No test file, so it declares nothing of ext_test.
		"ext/z.go":           "package ext\n\nfunc Half( {\n",
		"ext_test/b.go":      "package ext_test\n\nfunc Present() {}\n",
		"shop.py":            "def before():\n    pass\n\ndef broken(:\n",
		"scripts/run-all.py": "def run():\n    pass\n",
		"pkg/__init__.py":    "",
		"pkg/cart.py":        "def plain():\n    pass\n\nclass Basket:\n    def total(self):\n        pass\n",
		"cs/Draw.cs":         "namespace Acme.Draw;\n\npublic class Canvas { }\n\npublic class Renderer<T>\n{\n    public string Title { get; set; }\n}\n",
		// Its readable symbols are all of another namespace, while a namespace line of its text spells Depot.
		"cs/Two.cs": "namespace Acme.Pay;\n\n// namespace Acme.Depot\npublic class Two\n{\n    public void Broken( { }\n}\n",
		// It only uses Depot.
		"cs/User.cs":    "using Acme.Depot;\n\nnamespace Acme.Web;\n\npublic class User\n{\n    public void Broken( { }\n}\n",
		"cs/Depot.cs":   "namespace Acme.Depot;\n\npublic class Store { }\n",
		"sub/a.go":      source,
		"sub/a_test.go": externalSource,
		// The parser loses After behind the broken line.
		"half/a.go":  "package half\n\nfunc Before() {}\n\nfunc Half( {\n\nfunc After() {}\n",
		"half/b.py":  "def broken(:\n",
		"cs/Half.cs": "namespace Acme.Shop;\n\npublic class Half\n{\n    public void Broken( { }\n}\n",
		// Not valid UTF-8, so its namespace is unknown.
		"cs/Latin.cs": "namespace Acme.Shop;\n\n// \xe9\npublic class Lost { }\n",
		"cs/Other.cs": "namespace Acme.Other;\n\npublic class Other\n{\n    public void Broken( { }\n}\n",
	}

	tests := []struct {
		name string
		// language is the plan's language, go when empty.
		language string
		cards    []string
		// forthcoming is the number of a begun card whose work has not landed; 0 runs the whole-plan gate.
		forthcoming int
		// want holds the details of the glyph-not-found and create-unverified findings.
		want []string
	}{
		{
			name:  "MemberLostInAnIncompleteFileNamesTheFile",
			cards: []string{useLostFunc},
			want: []string{`target "half#After"'s unit exists but the member was not found, and quarry could not read half/a.go whole, so the member may be declared there` +
				` — if it is, name the file under Edit or Uses in place of the member; if not, check for a misspelled member; no card of the plan creates it; members beside it: Before, Half`},
		},
		{
			name:  "CreateOfAMemberLostInAnIncompleteFileNamesTheFile",
			cards: []string{createLostFunc},
			want: []string{`Create target "plan:half#After" was not found, but quarry could not read half/a.go whole, so it may already be declared there` +
				` — search the text of the file for the name before creating it`},
		},
		{
			name:     "NamespaceNamesItsIncompleteFilesAndThoseOfNoKnownNamespace",
			language: "csharp",
			cards:    []string{useLostClass},
			want: []string{`target "Acme.Shop#Lost"'s unit exists but the member was not found, and quarry could not read cs/Half.cs, cs/Latin.cs whole, so the member may be declared there` +
				` — if it is, name the file under Edit or Uses in place of the member; if not, check for a misspelled member; no card of the plan creates it; members beside it: Half`},
		},
		{
			name:     "NamespaceNamesAFileWhoseTextSpellsIt",
			language: "csharp",
			cards:    []string{useLostSecondNamespace},
			want: []string{`target "Acme.Depot#Lost"'s unit exists but the member was not found, and quarry could not read cs/Latin.cs, cs/Two.cs whole, so the member may be declared there` +
				` — if it is, name the file under Edit or Uses in place of the member; if not, check for a misspelled member; no card of the plan creates it; members beside it: Store`},
		},
		{
			name:     "NamespaceDeclaredOnlyInAnUnreadFileNamesTheFile",
			language: "csharp",
			cards:    []string{useLostNamespace},
			want: []string{`target "Acme.Solo#Lost"'s unit was not found, and quarry could not read cs/Latin.cs whole, so the member may be declared there` +
				` — if it is, name the file under Edit or Uses in place of the member; if not, check for a misspelled unit; no card of the plan creates it`},
		},
		{
			name:     "CreateInANamespaceThatWasNotFoundNamesTheUnreadFile",
			language: "csharp",
			cards:    []string{createInLostNamespace},
			want: []string{`Create target "plan:Acme.Solo#Lost" was not found, but quarry could not read cs/Latin.cs whole, so it may already be declared there` +
				` — search the text of the file for the name before creating it`},
		},
		{
			name:     "ModuleNamesOnlyTheFilesWhosePathSpellsIt",
			language: "python",
			cards:    []string{useLostModuleMember},
			want: []string{`target "shop#Lost"'s unit exists but the member was not found, and quarry could not read shop.py whole, so the member may be declared there` +
				` — if it is, name the file under Edit or Uses in place of the member; if not, check for a misspelled member; no card of the plan creates it; members beside it: before, broken`},
		},
		{
			name:     "MissingMemberOfModuleListsItsOwnerlessMembers",
			language: "python",
			cards:    []string{useMissingModuleMember},
			want: []string{`target "pkg.cart#plane"'s unit exists but the member is missing — check for a misspelled member; ` +
				`no card of the plan creates it; members beside it: Basket, plain`},
		},
		{
			name:     "MissingMemberReadAsAnotherLanguageFirstListsTheClassMembers",
			language: "csharp",
			cards:    []string{useMissingClassMember, editModule},
			want: []string{`target "pkg.cart#Basket.totl"'s unit exists but the member was not found, and quarry could not read cs/Latin.cs whole, so the member may be declared there` +
				` — if it is, name the file under Edit or Uses in place of the member; if not, check for a misspelled member; no card of the plan creates it; members beside it: Basket.total`},
		},
		{
			name:     "TypeWithoutItsArityListsTheNamespaceAndTheMembersOfTheGenericType",
			language: "csharp",
			cards:    []string{useTypeWithoutArity},
			want: []string{
				`target "Acme.Draw#Renderer"'s unit exists but the member was not found, and quarry could not read cs/Latin.cs whole, so the member may be declared there` +
					` — if it is, name the file under Edit or Uses in place of the member; if not, check for a misspelled member; no card of the plan creates it; members beside it: Canvas, Renderer<>`,
				`target "Acme.Draw#Renderer.Title"'s unit exists but the member was not found, and quarry could not read cs/Latin.cs whole, so the member may be declared there` +
					` — if it is, name the file under Edit or Uses in place of the member; if not, check for a misspelled member; no card of the plan creates it; members beside it: Renderer<>.Title`,
			},
		},
		{
			name:  "HalfReadTestFileNamesTheGroupThatTakesIt",
			cards: []string{useLostTest},
			want: []string{`target "tst#After"'s unit exists but the member was not found, and quarry could not read tst/a_test.go whole, so the member may be declared there` +
				` — if it is, name the file under Edit or Uses in place of the member` + testFileWay +
				`; if not, check for a misspelled member; no card of the plan creates it; members beside it: Before, Foo, Half`},
		},
		{
			name:  "ExternalTestUnitSearchesThePackageDirectoryBesideItsOwn",
			cards: []string{useLostExternal},
			want: []string{`target "ext_test#After"'s unit exists but the member was not found, and quarry could not read ext/a_test.go whole, so the member may be declared there` +
				` — if it is, name the file under Edit or Uses in place of the member` + testFileWay +
				`; if not, check for a misspelled member; no card of the plan creates it; members beside it: Half, Present`},
		},
		{
			name:  "UnitSpelledUnderAFileIsAMissingUnit",
			cards: []string{useUnitUnderAFile},
			want:  []string{`target "sub/a.go/x#Foo"'s unit does not exist — check for a misspelled unit`},
		},
		{name: "UseAfterCreateResolves", cards: []string{create, useFresh}},
		{name: "CardCitingTheMemberItCreatesResolves", cards: []string{createAndEdit}},
		{name: "ForthcomingCreatorPrecedesEveryPendingCard", cards: []string{useFresh, create}, forthcoming: 2},
		{
			name:  "UseBeforeCreateNamesCreator",
			cards: []string{useFresh, create},
			want:  []string{`target "sub#Thing.Fresh" is created by card 2, which comes after this card — move the use to card 2 or later`},
		},
		{
			name:  "MissingMemberOfTypeListsItsMembers",
			cards: []string{useMissingMember, noCreator},
			want: []string{`target "sub#Thing.Missing"'s unit exists but the member is missing — check for a misspelled member; ` +
				`no card of the plan creates it; members beside it: Thing.Method, Thing.Other`},
		},
		{
			name:  "MissingFuncOfPackageListsOwnerlessMembers",
			cards: []string{useMissingFunc, noCreator},
			want: []string{`target "sub#Missing"'s unit exists but the member is missing — check for a misspelled member; ` +
				`no card of the plan creates it; members beside it: Bar, Foo, Thing`},
		},
		{
			name:  "MissingMemberOfExternalTestUnitListsFromThePackageDirectory",
			cards: []string{useExternalMissing, noCreator},
			want: []string{`target "sub_test#Missing"'s unit exists but the member is missing — check for a misspelled member; ` +
				`no card of the plan creates it; members beside it: One, Two`},
		},
		{
			name:  "OwnerThatIsNoTypeListsNoMembers",
			cards: []string{useMemberOfFunc, noCreator},
			want: []string{`target "sub#Foo.X"'s unit exists but the member is missing — check for a misspelled member; ` +
				`no card of the plan creates it`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := writeFixtureRepo(t, files)
			_, plan := writeLanguagePlan(t, cmp.Or(tt.language, "go"), tt.cards)

			var findings []Finding
			var err error
			if tt.forthcoming == 0 {
				findings, err = ValidateFormat(plan, root)
			} else {
				begun := []planparser.Card{plan.Cards[tt.forthcoming-1]}
				findings, err = ValidateDispatch(plan, root, begun, begun)
			}
			if err != nil {
				t.Fatalf("validating the plan returned error: %v", err)
			}
			var got []string
			for _, f := range findings {
				if f.Check == "glyph-not-found" || f.Check == "create-unverified" {
					got = append(got, f.Detail)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("missing-member details = %q; want %q (all findings: %+v)", got, tt.want, findings)
			}
		})
	}
}

func TestValidateFormat_PartScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := writeFixtureRepo(t, map[string]string{"sub/a.go": resolveFixture})
	card := "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub/gadget.go#`\n\n**Intent:** use the file another part creates\n"

	for _, tt := range []struct {
		name string
		part *planparser.PartScope
		want bool
	}{
		{"scope holds the file", &planparser.PartScope{Name: "p", Paths: []string{"sub/gadget.go"}}, false},
		{"no scope", nil, true},
	} {
		_, plan := writeLanguagePlan(t, "go", []string{card})
		plan.Part = tt.part
		got, err := ValidateFormat(plan, root)
		if err != nil {
			t.Fatalf("%s: ValidateFormat(...) returned error: %v", tt.name, err)
		}
		if hasCheck(got, "glyph-not-found") != tt.want {
			t.Errorf("%s: findings = %+v; want glyph-not-found = %v", tt.name, got, tt.want)
		}
	}
}

func TestValidateFormat_AheadScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := writeFixtureRepo(t, map[string]string{"sub/a.go": resolveFixture})
	card := "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub#Gadget`\n- `sub/gadget.go#`\n\n**Intent:** use what a dependency creates\n"
	scope := &planparser.AheadScope{Refs: []string{"sub#Gadget", "sub/gadget.go#"}, Paths: []string{"sub", "sub/gadget.go"}}

	for _, tt := range []struct {
		name  string
		ahead *planparser.AheadScope
		want  bool
	}{
		{"scope creates the refs", scope, false},
		{"no scope", nil, true},
	} {
		_, plan := writeLanguagePlan(t, "go", []string{card})
		plan.Ahead = tt.ahead
		got, err := ValidateFormat(plan, root)
		if err != nil {
			t.Fatalf("%s: ValidateFormat(...) returned error: %v", tt.name, err)
		}
		for _, check := range []string{"glyph-not-found", "path-missing"} {
			if hasCheck(got, check) != tt.want {
				t.Errorf("%s: findings = %+v; want %s = %v", tt.name, got, check, tt.want)
			}
		}
	}
}

func TestResolvePass_ForthcomingRenameNewSideExcludedFromStatus(t *testing.T) {
	tiergate.Require(t, 0)
	card1 := "**Rename:**\n- `sub#Thing` -> `sub#Widget`\n\n**Intent:** rename the type\n"
	card2 := "**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub#Widget`\n\n**Intent:** use the renamed type\n"

	if got := forthcomingFindings(t, card1, card2, true); hasCheck(got, "glyph-not-found") {
		t.Errorf("forthcoming Rename New side: findings = %+v; want no glyph-not-found", got)
	}
	if got := forthcomingFindings(t, card1, card2, false); !hasCheck(got, "glyph-not-found") {
		t.Errorf("completed, not forthcoming: findings = %+v; want glyph-not-found for the Uses", got)
	}
}

func TestResolvePass_ForthcomingCardIsNotResolved(t *testing.T) {
	tiergate.Require(t, 0)
	card1 := "**Create:**\n- `sub#Foo`\n\n**Intent:** already landed\n"
	card2 := "**Edit:**\n- `sub#Thing`\n\n**Intent:** unrelated\n"

	// A forthcoming card is not resolved, so its own Create target, which already exists, draws no finding.
	if got := forthcomingFindings(t, card1, card2, true); hasCheck(got, "create-already-exists") {
		t.Errorf("forthcoming card: findings = %+v; want no create-already-exists", got)
	}
}

func TestValidateDispatch_DeleteTargetGone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const done = "**Edit:**\n- `sub#Foo`\n\n**Intent:** already landed\n"
	deleteGone := func(ref string) string {
		return "**Delete:**\n- `" + ref + "`\n\n**Intent:** remove it\n"
	}

	cases := []struct {
		name      string
		cards     []string
		completed int
		want      []string
	}{
		{
			name:      "an absent member glyph is already deleted",
			cards:     []string{done, deleteGone("sub#Gone")},
			completed: 1,
			want:      []string{"delete-target-gone|2-card2|informational|sub#Gone"},
		},
		{
			name:      "an absent file path is already deleted",
			cards:     []string{done, deleteGone("sub/gone.go")},
			completed: 1,
			want:      []string{"delete-target-gone|2-card2|informational|sub/gone.go#"},
		},
		{
			name: "a Uses of the same target in another card keeps its blocking finding",
			cards: []string{
				done,
				deleteGone("sub#Gone"),
				"**Edit:**\n- `sub#Foo`\n\n**Uses:**\n- `sub#Gone`\n\n**Intent:** read it\n"},
			completed: 1,
			want: []string{
				"delete-target-gone|2-card2|informational|sub#Gone",
				"glyph-not-found|3-card3|blocking|sub#Gone",
			},
		},
		{
			name: "an Edit of the same target in the deleting card keeps its blocking finding",
			cards: []string{
				done,
				"**Edit:**\n- `sub#Gone`\n\n**Delete:**\n- `sub#Gone`\n\n**Intent:** both\n"},
			completed: 1,
			want:      []string{"glyph-not-found|2-card2|blocking|sub#Gone"},
		},
		{
			name:      "no completed card keeps the blocking finding",
			cards:     []string{done, deleteGone("sub#Gone")},
			completed: 0,
			want:      []string{"glyph-not-found|2-card2|blocking|sub#Gone"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := writeFixtureRepo(t, map[string]string{"sub/a.go": resolveFixture})
			_, plan := writeLanguagePlan(t, "go", tc.cards)

			got, err := ValidateDispatch(plan, root, plan.Cards[:tc.completed], nil)
			if err != nil {
				t.Fatalf("ValidateDispatch(...) returned error: %v", err)
			}

			var gotKeys []string
			for _, f := range got {
				switch f.Check {
				case "delete-target-gone", "glyph-not-found", "path-missing":
					gotKeys = append(gotKeys, f.Check+"|"+f.Card+"|"+string(f.Severity)+"|"+f.Ref)
				}
			}
			sort.Strings(gotKeys)
			sort.Strings(tc.want)
			if !slices.Equal(gotKeys, tc.want) {
				t.Errorf("ValidateDispatch(...) findings = %v; want %v (all findings: %+v)", gotKeys, tc.want, got)
			}
		})
	}
}
