// glyphchain_helper_test.go holds the shape table and the fixture and plan builders
// for the glyph-chain legs of both test tiers.

package planglyph

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
)

// findingKey is the part of a finding that says which check fired on which card at what severity.
type findingKey struct {
	check    string
	card     string
	severity Severity
}

// createLeg is a Create leg: a draft handle declared by head, and the canonical handle derived from head.
type createLeg struct {
	draft     string
	head      string
	canonical string
}

// renameLeg is a Rename leg: the draft to-side handle, spelled in the wrong unit.
// The canonical handle is in the Old glyph's unit.
type renameLeg struct {
	draft     string
	canonical string
}

// codeEdit is one textual change to a fixture file: old is replaced by new,
// and an empty old appends new to the file.
// With whole set, new is the file's whole content,
// and the file and its directories need not exist.
type codeEdit struct {
	path  string
	old   string
	new   string
	whole bool
}

// appendText returns an edit that appends text to the file at the fixture-relative path.
func appendText(path, text string) codeEdit { return codeEdit{path: path, new: text} }

// applyEdits applies edits to the files of the fixture copy at root.
// Each non-empty old must occur exactly once in its file.
func applyEdits(t *testing.T, root string, edits []codeEdit) {
	t.Helper()
	for _, e := range edits {
		full := filepath.Join(root, filepath.FromSlash(e.path))
		text := e.new
		if e.whole {
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatalf("MkdirAll(%q) failed: %v", filepath.Dir(full), err)
			}
		} else {
			data, err := os.ReadFile(full)
			if err != nil {
				t.Fatalf("read %q: %v", full, err)
			}
			if e.old == "" {
				text = string(data) + e.new
			} else {
				if n := strings.Count(string(data), e.old); n != 1 {
					t.Fatalf("edit of %s: %q occurs %d times; want exactly once", e.path, e.old, n)
				}
				text = strings.Replace(string(data), e.old, e.new, 1)
			}
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatalf("write %q: %v", full, err)
		}
	}
}

// replaceText returns an edit that replaces old with new in the file at the fixture-relative path.
// A non-empty old must occur exactly once in that file.
func replaceText(path, old, new string) codeEdit { return codeEdit{path: path, old: old, new: new} }

// shapeRow is one member shape class and the legs the chain runs on it; a nil leg is not run for the row.
type shapeRow struct {
	name  string
	glyph string
	// editFindings is the exact finding set of a card editing the glyph.
	editFindings []findingKey
	create       *createLeg
	rename       *renameLeg
	// deleteGlyphs are the targets of the Delete leg's one card.
	deleteGlyphs []string
	// createEdits, renameEdits and deleteEdits are the code change each leg's card describes.
	createEdits []codeEdit
	renameEdits []codeEdit
	deleteEdits []codeEdit
	// gap names a known defect the row's assertions record rather than fix.
	gap string
	// resignHead is the declaration head that re-signs glyph on the Edit arrow leg;
	// resigns lists the arrows the leg writes, defaulting to glyph with resignHead.
	resignHead string
	resigns    []resignLeg
	// resignFindings is the exact finding set the plan gate reports for the arrow leg, empty when it validates clean.
	resignFindings []findingKey
}

// resignLeg is one Edit arrow: a member glyph and the declaration head written for it.
type resignLeg struct {
	glyph string
	head  string
}

// newRenameLeg returns the Rename leg of glyph: a to-side handle carrying member name plus "Renamed" in wrongUnit.
// The canonical handle is in glyph's own unit.
func newRenameLeg(glyph, wrongUnit string) *renameLeg {
	unit, member, _ := strings.Cut(glyph, "#")
	return &renameLeg{
		draft:     fmt.Sprintf("plan:%s#%sRenamed", wrongUnit, member),
		canonical: fmt.Sprintf("plan:%s#%sRenamed", unit, member),
	}
}

const (
	shapesFile       = "shapes/shapes.go"
	shapesTestFile   = "shapes/shapes_test.go"
	externalTestFile = "shapes/external_test.go"
	taggedFile       = "shapes/tagged.go"
	clauseFile       = "dirname/clause.go"
	mainFile         = "cmd/tool/main.go"
)

// shapeRows lists one row per member shape class real plans name.
func shapeRows() []shapeRow {
	rows := []shapeRow{
		{
			glyph:       "shapes#Func",
			resignHead:  `func Func(count int) int`,
			create:      &createLeg{"plan:shapes#draft", "func NewFunc() int", "plan:shapes#NewFunc"},
			createEdits: []codeEdit{appendText(shapesFile, "\nfunc NewFunc() int { return 1 }\n")},
			renameEdits: []codeEdit{replaceText(shapesFile, "func Func() int", "func FuncRenamed() int")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "func Func() int { return 0 }\n", "")},
		},
		{
			glyph:       "shapes#Plain",
			resignHead:  `type Plain struct{ Count int }`,
			create:      &createLeg{"plan:shapes#draft", "type NewPlain struct{}", "plan:shapes#NewPlain"},
			createEdits: []codeEdit{appendText(shapesFile, "\ntype NewPlain struct{}\n")},
			renameEdits: []codeEdit{replaceText(shapesFile, "type Plain struct{}", "type PlainRenamed struct{}")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "type Plain struct{}\n", "")},
		},
		{
			glyph:       "shapes#Var",
			resignHead:  `var Var = 2`,
			create:      &createLeg{"plan:shapes#draft", "var NewVar = 1", "plan:shapes#NewVar"},
			createEdits: []codeEdit{appendText(shapesFile, "\nvar NewVar = 1\n")},
			renameEdits: []codeEdit{replaceText(shapesFile, "var Var = 1", "var VarRenamed = 1")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "var Var = 1\n", "")},
		},
		{
			glyph:       "shapes#Const",
			resignHead:  `const Const = 3`,
			create:      &createLeg{"plan:shapes#draft", "const NewConst = 2", "plan:shapes#NewConst"},
			createEdits: []codeEdit{appendText(shapesFile, "\nconst NewConst = 2\n")},
			renameEdits: []codeEdit{replaceText(shapesFile, "const Const = 2", "const ConstRenamed = 2")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "const Const = 2\n", "")},
		},
		{
			glyph:       "shapes#Struct.ValueMethod",
			resignHead:  `func (s *Struct) ValueMethod() int`,
			create:      &createLeg{"plan:shapes#Struct.draft", "func (s Struct) NewValueMethod() int", "plan:shapes#Struct.NewValueMethod"},
			createEdits: []codeEdit{appendText(shapesFile, "\nfunc (s Struct) NewValueMethod() int { return 1 }\n")},
			renameEdits: []codeEdit{replaceText(shapesFile, "ValueMethod() int", "ValueMethodRenamed() int")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "func (s Struct) ValueMethod() int { return s.Field }\n", "")},
		},
		{
			glyph:       "shapes#Struct.PointerMethod",
			resignHead:  `func (s *Struct) PointerMethod(by int)`,
			create:      &createLeg{"plan:shapes#Struct.draft", "func (s *Struct) NewPointerMethod()", "plan:shapes#Struct.NewPointerMethod"},
			createEdits: []codeEdit{appendText(shapesFile, "\nfunc (s *Struct) NewPointerMethod() {}\n")},
			renameEdits: []codeEdit{replaceText(shapesFile, "PointerMethod() {", "PointerMethodRenamed() {")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "func (s *Struct) PointerMethod() { s.Field++ }\n", "")},
		},
		{
			glyph:          "shapes#Struct.Field",
			resignHead:     `Field int64`,
			resignFindings: []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}, {"resign-head-mismatch", "1-card1", SeverityBlocking}},
			// quarry indexes no struct fields, so a field glyph never resolves.
			editFindings: []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}},
			gap:          "quarry indexes no struct fields; shapes#Struct.Field resolves not_found",
		},
		{
			glyph:          "shapes#Iface.IfaceMethod",
			resignHead:     `func (Iface) IfaceMethod(count int) int`,
			resignFindings: []findingKey{{"resign-interface-method", "1-card1", SeverityBlocking}},
			create:         &createLeg{"plan:shapes#Iface.draft", "func (i Iface) NewIfaceMethod() int", "plan:shapes#Iface.NewIfaceMethod"},
			createEdits:    []codeEdit{replaceText(shapesFile, "IfaceMethod() int\n}", "IfaceMethod() int\n\tNewIfaceMethod() int\n}")},
			renameEdits:    []codeEdit{replaceText(shapesFile, "IfaceMethod() int\n}", "IfaceMethodRenamed() int\n}")},
			deleteEdits:    []codeEdit{replaceText(shapesFile, "\tIfaceMethod() int\n", "")},
		},
		{
			// The method cannot outlive its receiver type, so the Delete leg's card deletes both,
			// and the rename carries the method's receiver along.
			glyph:      "shapes#Generic",
			resignHead: `type Generic[E any] struct{ value, extra E }`,
			// The method names the type in its receiver, so it is a member that counts as a caller.
			resigns:     []resignLeg{{"shapes#Generic", "type Generic[E any] struct{ value, extra E }"}, {"shapes#Generic.GenericMethod", "func (g *Generic[E]) GenericMethod(count int) E"}},
			create:      &createLeg{"plan:shapes#draft", "type NewGeneric[E any] struct{}", "plan:shapes#NewGeneric"},
			createEdits: []codeEdit{appendText(shapesFile, "\ntype NewGeneric[E any] struct{}\n")},
			renameEdits: []codeEdit{
				replaceText(shapesFile, "type Generic[E any]", "type GenericRenamed[E any]"),
				replaceText(shapesFile, "func (g *Generic[E])", "func (g *GenericRenamed[E])"),
			},
			deleteGlyphs: []string{"shapes#Generic", "shapes#Generic.GenericMethod"},
			deleteEdits: []codeEdit{
				replaceText(shapesFile, "type Generic[E any] struct{ value E }\n", ""),
				replaceText(shapesFile, "func (g *Generic[E]) GenericMethod() E { return g.value }\n", ""),
			},
		},
		{
			glyph:       "shapes#Generic.GenericMethod",
			resignHead:  `func (g *Generic[E]) GenericMethod(count int) E`,
			create:      &createLeg{"plan:shapes#Generic.draft", "func (g *Generic[E]) NewGenericMethod() E", "plan:shapes#Generic.NewGenericMethod"},
			createEdits: []codeEdit{appendText(shapesFile, "\nfunc (g *Generic[E]) NewGenericMethod() E { return g.value }\n")},
			renameEdits: []codeEdit{replaceText(shapesFile, "GenericMethod() E", "GenericMethodRenamed() E")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "func (g *Generic[E]) GenericMethod() E { return g.value }\n", "")},
		},
		{
			glyph:       "shapes#testHelper",
			resignHead:  `func testHelper(count int) int`,
			create:      &createLeg{"plan:shapes#draft", "func newTestHelper() int", "plan:shapes#newTestHelper"},
			createEdits: []codeEdit{appendText(shapesTestFile, "\nfunc newTestHelper() int { return 0 }\n")},
			renameEdits: []codeEdit{replaceText(shapesTestFile, "func testHelper()", "func testHelperRenamed()")},
			deleteEdits: []codeEdit{replaceText(shapesTestFile, "func testHelper() int { return 0 }\n", "")},
		},
		{
			glyph:       "shapes_test#TestExternal",
			resignHead:  `func TestExternal(t *testing.T, count int)`,
			create:      &createLeg{"plan:shapes_test#draft", "func TestNewExternal(t *testing.T)", "plan:shapes_test#TestNewExternal"},
			createEdits: []codeEdit{appendText(externalTestFile, "\nfunc TestNewExternal(t *testing.T) {}\n")},
			renameEdits: []codeEdit{replaceText(externalTestFile, "func TestExternal(", "func TestExternalRenamed(")},
			deleteEdits: []codeEdit{replaceText(externalTestFile, "func TestExternal(t *testing.T) {}\n", "")},
		},
		{
			glyph:       "shapes#Tagged",
			resignHead:  `func Tagged(count int)`,
			create:      &createLeg{"plan:shapes#draft", "func NewTagged()", "plan:shapes#NewTagged"},
			createEdits: []codeEdit{appendText(taggedFile, "\nfunc NewTagged() {}\n")},
			renameEdits: []codeEdit{replaceText(taggedFile, "func Tagged()", "func TaggedRenamed()")},
			deleteEdits: []codeEdit{replaceText(taggedFile, "func Tagged() {}\n", "")},
		},
		{
			glyph:       "dirname#DirDiffers",
			resignHead:  `func DirDiffers(count int)`,
			create:      &createLeg{"plan:dirname#draft", "func NewDirDiffers()", "plan:dirname#NewDirDiffers"},
			createEdits: []codeEdit{appendText(clauseFile, "\nfunc NewDirDiffers() {}\n")},
			renameEdits: []codeEdit{replaceText(clauseFile, "func DirDiffers()", "func DirDiffersRenamed()")},
			deleteEdits: []codeEdit{replaceText(clauseFile, "func DirDiffers() {}\n", "")},
		},
		{
			glyph:       "cmd/tool#run",
			resignHead:  `func run(count int)`,
			create:      &createLeg{"plan:cmd/tool#draft", "func newRun()", "plan:cmd/tool#newRun"},
			createEdits: []codeEdit{appendText(mainFile, "\nfunc newRun() {}\n")},
			renameEdits: []codeEdit{replaceText(mainFile, "func run()", "func runRenamed()")},
			deleteEdits: []codeEdit{replaceText(mainFile, "func run() {}\n", "")},
		},
		{
			glyph:       "shapes#BlockVar",
			resignHead:  `var BlockVar = 7`,
			create:      &createLeg{"plan:shapes#draft", "var NewBlockVar = 6", "plan:shapes#NewBlockVar"},
			createEdits: []codeEdit{replaceText(shapesFile, "\tBlockVar     = 3\n", "\tBlockVar     = 3\n\tNewBlockVar  = 6\n")},
			renameEdits: []codeEdit{replaceText(shapesFile, "\tBlockVar     = 3\n", "\tBlockVarRenamed = 3\n")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "\tBlockVar     = 3\n", "")},
		},
		{
			glyph:       "shapes#NextConst",
			resignHead:  `const NextConst = 8`,
			create:      &createLeg{"plan:shapes#draft", "const NewNextConst = 7", "plan:shapes#NewNextConst"},
			createEdits: []codeEdit{replaceText(shapesFile, "\tNextConst\n)", "\tNextConst\n\tNewNextConst = 7\n)")},
			renameEdits: []codeEdit{replaceText(shapesFile, "\tNextConst\n)", "\tNextConstRenamed\n)")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "\tNextConst\n)", ")")},
		},
		{
			glyph:       "shapes#PairB",
			resignHead:  `var PairB = 9`,
			create:      &createLeg{"plan:shapes#draft", "var NewPairB int", "plan:shapes#NewPairB"},
			createEdits: []codeEdit{replaceText(shapesFile, "PairA, PairB = 4, 5\n)", "PairA, PairB = 4, 5\n\tNewPairB int\n)")},
			rename:      &renameLeg{"plan:dirname#PairRenamed", "plan:shapes#PairRenamed"},
			renameEdits: []codeEdit{replaceText(shapesFile, "PairA, PairB = 4, 5", "PairA, PairRenamed = 4, 5")},
			deleteEdits: []codeEdit{replaceText(shapesFile, "PairA, PairB = 4, 5", "PairA = 4")},
		},
	}

	for i := range rows {
		r := &rows[i]
		r.name = r.glyph
		switch {
		case r.rename != nil:
		case r.glyph == "dirname#DirDiffers":
			r.rename = newRenameLeg(r.glyph, "shapes")
		case r.renameEdits != nil:
			r.rename = newRenameLeg(r.glyph, "dirname")
		}
		if r.deleteEdits != nil && r.deleteGlyphs == nil {
			r.deleteGlyphs = []string{r.glyph}
		}
		if r.resigns == nil && r.resignHead != "" {
			r.resigns = []resignLeg{{r.glyph, r.resignHead}}
		}
	}
	return rows
}

// copyChainFixture copies the committed fixture tree testdata/name into a fresh temporary directory and returns it,
// so changes there touch neither the committed tree nor another copy.
func copyChainFixture(t *testing.T, name string) string {
	t.Helper()
	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("testdata", name))); err != nil {
		t.Fatalf("CopyFS(%s fixture) failed: %v", name, err)
	}
	return dst
}

// copyGlyphChainFixture returns a fresh copy of the committed Go fixture module.
func copyGlyphChainFixture(t *testing.T) string {
	t.Helper()
	return copyChainFixture(t, "glyphchain")
}

// writeLanguagePlan writes a valid on-disk plan directory declaring language.
// Card N carries cards[N-1] as its body,
// and the sections are written after the overview's Card Index.
// It returns the directory with the parsed plan.
func writeLanguagePlan(t *testing.T, language string, cards []string, sections ...plankit.Section) (string, *planparser.Plan) {
	t.Helper()
	dir := t.TempDir()

	spec := plankit.Plan{Approved: true, Language: language, Framing: "framing", Sections: sections}
	for i := range cards {
		spec.Cards = append(spec.Cards, plankit.Card{Number: i + 1, Slug: fmt.Sprintf("card%d", i+1), Summary: "summary"})
	}
	files := plankit.Render(spec)
	for i, body := range cards {
		n := i + 1
		files[fmt.Sprintf("%02d-card%d.md", n, n)] = []byte(fmt.Sprintf("# Card %d — card%d\n\n%s\n", n, n, body))
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatalf("WriteFile(%q) failed: %v", name, err)
		}
	}

	plan, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
	if err != nil {
		t.Fatalf("ParsePlan(%q) returned error: %v", dir, err)
	}
	return dir, plan
}

// renameMechanic is the overview section a plan carrying a Rename group must have.
var renameMechanic = plankit.Section{Heading: "Rename mechanic", Body: "Rename through the glyph chain."}

// editCard returns an Edit card listing targets.
func editCard(targets ...string) string {
	return "**Edit:**\n" + bullets(targets) + "\n**Intent:** edit\n\n**ImpactSummary:** none\n"
}

// deleteCard returns a Delete card listing targets.
func deleteCard(targets ...string) string {
	return "**Delete:**\n" + bullets(targets) + "\n**Intent:** delete\n\n**ImpactSummary:** none\n"
}

// createCard returns a Create card that maps the draft handle of leg to its head with an arrow.
func createCard(leg *createLeg) string {
	return fmt.Sprintf("**Create:**\n- `%s` -> `%s`\n\n**Intent:** create\n", leg.draft, leg.head)
}

// renameCard returns a Rename card that maps old to draft with an arrow.
func renameCard(old, draft string) string {
	return fmt.Sprintf("**Rename:**\n- `%s` -> `%s`\n\n**Intent:** rename\n", old, draft)
}

// resignCard returns an Edit card that maps the glyph of each leg to its head with an arrow.
func resignCard(legs ...resignLeg) string {
	var b strings.Builder
	b.WriteString("**Edit:**\n")
	for _, leg := range legs {
		fmt.Fprintf(&b, "- `%s` -> `%s`\n", leg.glyph, leg.head)
	}
	b.WriteString("\n**Intent:** resign\n\n**ImpactSummary:** none\n")
	return b.String()
}

// bullets returns targets as a markdown list, one code span per line, each line ending in a newline.
func bullets(targets []string) string {
	var b strings.Builder
	for _, target := range targets {
		fmt.Fprintf(&b, "- `%s`\n", target)
	}
	return b.String()
}

// planGateKeys returns the plan gate's findings for plan against the fixture copy at root, as sorted keys.
func planGateKeys(t *testing.T, plan *planparser.Plan, root string) []findingKey {
	t.Helper()
	findings, err := ValidateFormat(plan, root)
	if err != nil {
		t.Fatalf("ValidateFormat(...) returned error: %v", err)
	}
	return sortedKeys(findings)
}

// sortedKeys returns findings as sorted keys.
func sortedKeys(findings []Finding) []findingKey {
	keys := make([]findingKey, 0, len(findings))
	for _, f := range findings {
		keys = append(keys, findingKey{f.Check, f.Card, f.Severity})
	}
	slices.SortFunc(keys, func(a, b findingKey) int {
		return strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
	})
	return keys
}

// assertDispatch fails unless dispatch validation of plan with no completed card reports exactly want.
func assertDispatch(t *testing.T, plan *planparser.Plan, root string, want []findingKey) {
	t.Helper()
	findings, err := ValidateDispatch(plan, root, nil, nil)
	if err != nil {
		t.Fatalf("ValidateDispatch(...) returned error: %v", err)
	}
	if want == nil {
		want = []findingKey{}
	}
	if got := sortedKeys(findings); !slices.Equal(got, want) {
		t.Errorf("ValidateDispatch findings = %+v; want %+v", got, want)
	}
}

// assertPlanGate fails unless the plan gate on plan reports exactly want.
func assertPlanGate(t *testing.T, plan *planparser.Plan, root string, want []findingKey) {
	t.Helper()
	got := planGateKeys(t, plan, root)
	if want == nil {
		want = []findingKey{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("ValidateFormat findings = %+v; want %+v", got, want)
	}
}

// coverageFiles are the fixture files the caller-coverage rows can report.
var coverageFiles = []string{
	"broken/broken.go",
	"callees/callees.go",
	"callees/callees_external_test.go",
	"callees/local.go",
	"callees/runner.go",
	"callers/aliased.go",
	"callers/callers.go",
	"callers/clause.go",
	"callers/nested.go",
	"callers/more.go",
	"callers/partuse_a.go",
	"callers/partuse_b.go",
	"callers/useparted.go",
	"callers/promoted.go",
	"callers/switch.go",
	"callers/unrelated.go",
	"callers/uses.go",
	"callers/usev2.go",
	"callers/value.go",
	"docs/notes.md",
	"dotted/dotted.go",
	"nested/use.go",
	"other/holder.go",
	"tagged/plan9.go",
}

// nestedModuleFile is the go.mod of a nested module that replaces the fixture module with the checkout above it.
const nestedModuleFile = "module example.com/nested\n\ngo 1.26\n\nrequire example.com/glyphchain v0.0.0\n\nreplace example.com/glyphchain => ../\n"

// aliasedImporter and dotImporter hold the source of Go files that call callees.Target.
// The first reaches it through an aliased import, the second through a dot import.
const (
	aliasedImporter = "package callers\n\nimport c \"example.com/glyphchain/callees\"\n\nfunc aliased() int { return c.Target() }\n"
	dotImporter     = "package dotted\n\nimport . \"example.com/glyphchain/callees\"\n\nfunc dotted() int { return Target() }\n"
)

// wholeFiles returns the edits that give each fixture-relative path of files its value as the file's content.
func wholeFiles(files map[string]string) []codeEdit {
	edits := make([]codeEdit, 0, len(files))
	for path, content := range files {
		edits = append(edits, codeEdit{path: path, new: content, whole: true})
	}
	return edits
}

// coveredTargetCard returns a card that deletes callees#Target, with covers and callers#UseTarget in its Edit group.
// Covers must hold every fixture caller of the target, so the files outside covers are the only references left.
func coveredTargetCard(covers []string) string {
	return deleteWithEdit([]string{"callees#Target"}, append(slices.Clone(covers), "callers#UseTarget"))
}

// editWithResign returns an Edit card whose first bullet maps glyphID to head with an arrow,
// followed by the plain targets.
func editWithResign(glyphID, head string, targets ...string) string {
	return fmt.Sprintf("**Edit:**\n- `%s` -> `%s`\n%s\n**Intent:** resign\n\n**ImpactSummary:** none\n", glyphID, head, bullets(targets))
}

// deleteWithEdit returns a card with a Delete group and an Edit group.
func deleteWithEdit(deleted, edited []string) string {
	return "**Delete:**\n" + bullets(deleted) + "\n**Edit:**\n" + bullets(edited) + "\n**Intent:** delete\n\n**ImpactSummary:** none\n"
}

// coverageFileOf returns every coverage fixture file that detail names, comma-separated in fixture-list order.
// It returns "" when detail names none.
func coverageFileOf(detail string) string {
	var named []string
	for _, file := range coverageFiles {
		if strings.Contains(detail, file) {
			named = append(named, file)
		}
	}
	return strings.Join(named, ", ")
}
