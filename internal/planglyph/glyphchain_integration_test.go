// glyphchain_integration_test.go holds the real-git flow over one repository and its builder.
// Its legs cover each shape row past the plan gate, Delta, EncloseAt, DetectDrift's gate one and typed caller coverage.

package planglyph

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
	"golang.org/x/tools/go/packages"
)

// newGlyphChainRepo returns a git repository over a copy of the committed fixture module.
// It also returns the SHA of the commit that adds the module.
// The identity and the branch name are fixed, so no machine's global git configuration changes the repository.
// It skips the test when this machine has no git binary.
func newGlyphChainRepo(t *testing.T) (*deltaFixtureRepo, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found on this machine")
	}

	f := &deltaFixtureRepo{t: t, root: copyChainFixture(t, "glyphchain")}
	f.git("init", "--quiet", "--initial-branch=main")
	f.git("config", "user.name", "planglyph-delta-fixture")
	f.git("config", "user.email", "planglyph-delta-fixture@example.com")
	f.git("add", "-A")
	f.git("commit", "--quiet", "-m", "base")
	return f, f.git("rev-parse", "HEAD")
}

// startLeg checks out a branch named after t's test at base and returns the repository bound to t.
func (f *deltaFixtureRepo) startLeg(t *testing.T, base string) *deltaFixtureRepo {
	t.Helper()
	leg := &deltaFixtureRepo{t: t, root: f.root}
	leg.git("checkout", "--quiet", "-B", t.Name(), base)
	return leg
}

// commitEdits applies edits to the fixture repository's files, commits them and returns the commit's SHA.
func (f *deltaFixtureRepo) commitEdits(edits []codeEdit) string {
	f.t.Helper()
	applyEdits(f.t, f.root, edits)
	f.git("add", "-A")
	f.git("commit", "--quiet", "-m", "edit")
	return f.git("rev-parse", "HEAD")
}

// bindCardOne binds card 1's handles of the plan in dir from the delta between base and head.
// It fails the test on any finding and returns the plan re-read from disk.
func bindCardOne(t *testing.T, f *deltaFixtureRepo, dir, base, head string) *planparser.Plan {
	t.Helper()
	plan, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
	if err != nil {
		t.Fatalf("ParsePlan(%q) returned error: %v", dir, err)
	}
	delta, err := Delta(f.root, base, head)
	if err != nil {
		t.Fatalf("Delta(%q, %q, %q) returned error: %v", f.root, base, head, err)
	}
	findings, err := BindHandles(plan, dir, delta, plan.Cards[:1])
	if err != nil {
		t.Fatalf("BindHandles(...) returned error: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("BindHandles(...) findings = %+v; want none", findings)
	}
	bound, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
	if err != nil {
		t.Fatalf("ParsePlan(%q) after binding returned error: %v", dir, err)
	}
	return bound
}

// requireDoneChecksClean fails unless DoneChecks over cards reports nothing.
// It checks against the fixture repository's current tree.
func requireDoneChecksClean(t *testing.T, plan *planparser.Plan, cards []planparser.Card, root string) {
	t.Helper()
	findings, err := DoneChecks(plan, cards, root)
	if err != nil {
		t.Fatalf("DoneChecks(...) returned error: %v", err)
	}
	if len(findings) != 0 {
		t.Errorf("DoneChecks(...) findings = %+v; want none", findings)
	}
}

// Each leg that commits starts a branch of its own at the base commit, so no leg reads another's commits.
// Those legs share one work tree, so they run one after another.
func TestGlyphChain_OverOneRealRepository(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	repo, base := newGlyphChainRepo(t)
	checkShapeRowLegs(t, repo, base)
	t.Run("a handle no other card references is bound", func(t *testing.T) {
		checkUnreferencedHandle(t, repo.startLeg(t, base), base)
	})
	t.Run("rework generations", func(t *testing.T) {
		checkReworkGenerations(t, repo.startLeg(t, base), base)
	})
	checkRedundantPackage(t, repo, base)
	t.Run("delta and drift over real commits", func(t *testing.T) {
		checkDeltaAndDrift(t, repo.startLeg(t, base))
	})
	t.Run("enclose at a commit", func(t *testing.T) {
		checkEncloseAt(t, repo.startLeg(t, base))
	})
	t.Run("typed caller coverage", checkTypedCallerCoverage)
	checkTentedTypeLoad(t)
}

// checkTentedTypeLoad pins that a load listed through a tent answers as the load outside,
// and that a tent that does not start leaves the scan to judge, never a load outside.
func checkTentedTypeLoad(t *testing.T) {
	t.Helper()
	root := copyGlyphChainFixture(t)
	_, plan := writeLanguagePlan(t, "go", []string{deleteCard("callees#Target")})
	// startIn stands in for a tent: it runs the program here, or fails with refuse.
	startIn := func(refuse error) func() (*tentrun.Tent, error) {
		tent := &tentrun.Tent{
			Env: os.Environ(),
			Dir: t.TempDir(),
			Command: func(_ context.Context, program []string) ([]string, error) {
				if refuse != nil {
					return nil, refuse
				}
				shell, err := exec.LookPath(program[0])
				return append([]string{shell}, program[1:]...), err
			},
		}
		return func() (*tentrun.Tent, error) { return tent, nil }
	}
	judge := func(tent func() (*tentrun.Tent, error)) []Finding {
		findings, err := validate(plan, root, goListLoader{timeout: time.Minute, tent: tent})
		if err != nil {
			t.Fatalf("validate(...) returned error: %v", err)
		}
		return findings
	}

	want := judge(nil)
	if got := judge(startIn(nil)); !reflect.DeepEqual(got, want) {
		t.Errorf("findings through a tent = %+v; want those outside, %+v", got, want)
	}
	// A package that does not compile leaves its importers their types, as outside.
	broken := copyGlyphChainFixture(t)
	applyEdits(t, broken, wholeFiles(map[string]string{"callees/broken.go": "package callees\n\nvar broken int = \"text\"\n"}))
	subjects := []coverageSubject{{name: "Target", dir: "callees", importPath: "example.com/glyphchain/callees"}}
	load := func(tent func() (*tentrun.Tent, error)) []any {
		loader := goListLoader{timeout: time.Minute, tent: tent}
		checked, typed, unresolved, err := loadTypedReferences(plan, broken, subjects, []string{"callers/callers.go"}, loader)
		if err != nil {
			t.Fatalf("loadTypedReferences(...) returned error: %v", err)
		}
		return []any{checked, typed, unresolved}
	}
	if got, outside := load(startIn(nil)), load(nil); !reflect.DeepEqual(got, outside) {
		t.Errorf("references through a tent over a broken package = %v; want those outside, %v", got, outside)
	}

	refused := judge(startIn(errors.New("the camp is down")))
	if !slices.ContainsFunc(refused, func(f Finding) bool {
		return f.Check == scanOnlyCheck && strings.Contains(f.Detail, "the camp is down")
	}) {
		t.Errorf("findings with no tent = %+v; want a %s finding naming why none started", refused, scanOnlyCheck)
	}
}

// checkShapeRowLegs runs each shape row's Create, Rename and Delete legs.
// A leg passes the plan gate.
// A committed code change then goes through the delta, handle binding and the done-checks.
func checkShapeRowLegs(t *testing.T, repo *deltaFixtureRepo, base string) {
	t.Helper()
	for _, row := range shapeRows() {
		t.Run(row.name, func(t *testing.T) {
			if row.create != nil {
				t.Run("create", func(t *testing.T) {
					f := repo.startLeg(t, base)
					dir, plan := writeLanguagePlan(t, "go", []string{createCard(row.create), editCard(row.create.draft)})
					assertPlanGate(t, plan, f.root, nil)

					bound := bindCardOne(t, f, dir, base, f.commitEdits(row.createEdits))

					glyph := strings.TrimPrefix(row.create.canonical, "plan:")
					if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "- `"+glyph+"`\n") || strings.Contains(got, "->") {
						t.Errorf("card 1 = %q; want its declaration bullet collapsed to `%s`", got, glyph)
					}
					if got := readCardFile(t, dir, 2, "card2"); !strings.Contains(got, "`"+glyph+"`") || strings.Contains(got, planparser.HandlePrefix) {
						t.Errorf("card 2 = %q; want the bound glyph %q and no handle", got, glyph)
					}
					requireDoneChecksClean(t, bound, bound.Cards[:1], f.root)
				})
			}

			if row.rename != "" {
				t.Run("rename", func(t *testing.T) {
					f := repo.startLeg(t, base)
					dir, plan := writeLanguagePlan(t, "go", []string{renameCard(row.glyph, row.rename)}, renameMechanic)
					assertPlanGate(t, plan, f.root, nil)

					bound := bindCardOne(t, f, dir, base, f.commitEdits(row.renameEdits))

					want := fmt.Sprintf("`%s` -> `%s`", row.glyph, strings.TrimPrefix(row.rename, "plan:"))
					if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, want) {
						t.Errorf("card 1 = %q; want the pair bound to %s", got, want)
					}
					requireDoneChecksClean(t, bound, bound.Cards[:1], f.root)
				})
			}

			if row.deleteGlyphs != nil {
				t.Run("delete", func(t *testing.T) {
					f := repo.startLeg(t, base)
					_, plan := writeLanguagePlan(t, "go", []string{deleteCard(row.deleteGlyphs...)})

					f.commitEdits(row.deleteEdits)

					requireDoneChecksClean(t, plan, plan.Cards, f.root)
				})
			}
		})
	}
}

// checkUnreferencedHandle pins that a Create handle no other card references is bound when its batch is recorded.
// The bound handle also passes its done-check.
func checkUnreferencedHandle(t *testing.T, f *deltaFixtureRepo, base string) {
	t.Helper()
	dir, plan := writeLanguagePlan(t, "go", []string{createCard(&createLeg{"plan:shapes#draft", "func NewFunc() int", ""})})
	// The call is here only to canonicalize the draft handle the bind matches.
	if _, err := ValidateFormat(plan, f.root); err != nil {
		t.Fatalf("ValidateFormat(...) returned error: %v", err)
	}

	bound := bindCardOne(t, f, dir, base, f.commitEdits([]codeEdit{appendText(shapesFile, "\nfunc NewFunc() int { return 1 }\n")}))

	if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "- `shapes#NewFunc`\n") {
		t.Errorf("card 1 = %q; want its declaration bullet collapsed to `shapes#NewFunc`", got)
	}
	requireDoneChecksClean(t, bound, bound.Cards[:1], f.root)
}

// checkReworkGenerations pins that three cards sharing a file validate clean at the plan gate.
// Once card 1's code is bound, a dispatch with card 1 completed reports no blocking finding.
// It also reports no redundant-file-target for card 2's file and for the handle built in that file.
func checkReworkGenerations(t *testing.T, f *deltaFixtureRepo, base string) {
	t.Helper()
	dir, plan := writeLanguagePlan(t, "go", []string{
		"**Create:**\n- `plan:shapes#Told` -> `type Told struct{}`\n\n**Edit:**\n- `shapes/shapes.go`\n\n**Intent:** one\n\n**ImpactSummary:** none\n",
		editCard("shapes/shapes.go", "plan:shapes#Told"),
		editCard("shapes/shapes.go"),
	})
	assertPlanGate(t, plan, f.root, nil)

	bound := bindCardOne(t, f, dir, base, f.commitEdits([]codeEdit{appendText(shapesFile, "\ntype Told struct{}\n")}))

	findings, err := ValidateDispatch(bound, f.root, bound.Cards[:1], nil)
	if err != nil {
		t.Fatalf("ValidateDispatch(...) returned error: %v", err)
	}
	for _, finding := range findings {
		if finding.Check == "redundant-file-target" {
			t.Errorf("ValidateDispatch reported %+v; want the plan-gate pass skipped", finding)
		}
		if finding.Severity == SeverityBlocking {
			t.Errorf("ValidateDispatch reported blocking finding %+v; want none", finding)
		}
	}
}

// checkRedundantPackage pins redundant-package-target across the plan gate and dispatch.
// A package self glyph beside a handle of that package is flagged both before and after card 1's handle is bound.
func checkRedundantPackage(t *testing.T, repo *deltaFixtureRepo, base string) {
	t.Helper()
	redundant := []findingKey{{"redundant-package-target", "2-card2", SeverityBlocking}}

	tests := []struct {
		name      string
		cards     []string
		sections  []plankit.Section
		edits     []codeEdit
		wantGate  []findingKey
		wantBound []findingKey
	}{
		{
			name:      "create handle beside its package self glyph",
			cards:     []string{createCard(&createLeg{"plan:shapes#Fresh", "type Fresh struct{}", ""}), editCard("shapes#", "plan:shapes#Fresh")},
			edits:     []codeEdit{appendText(shapesFile, "\ntype Fresh struct{}\n")},
			wantGate:  redundant,
			wantBound: redundant,
		},
		{
			name:     "rename to-side handle beside another package's self glyph",
			cards:    []string{renameCard("shapes#Func", "plan:shapes#FuncMoved"), editCard("dirname#", "plan:shapes#FuncMoved")},
			sections: []plankit.Section{renameMechanic},
			edits:    []codeEdit{replaceText(shapesFile, "func Func() int", "func FuncMoved() int")},
		},
		{
			name:      "rename to-side handle beside its package self glyph",
			cards:     []string{renameCard("shapes#Func", "plan:shapes#FuncMoved"), editCard("shapes#", "plan:shapes#FuncMoved")},
			sections:  []plankit.Section{renameMechanic},
			edits:     []codeEdit{replaceText(shapesFile, "func Func() int", "func FuncMoved() int")},
			wantGate:  redundant,
			wantBound: redundant,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := repo.startLeg(t, base)
			dir, plan := writeLanguagePlan(t, "go", tc.cards, tc.sections...)
			assertPlanGate(t, plan, f.root, tc.wantGate)

			bound := bindCardOne(t, f, dir, base, f.commitEdits(tc.edits))

			findings, err := ValidateDispatch(bound, f.root, bound.Cards[:1], nil)
			if err != nil {
				t.Fatalf("ValidateDispatch(...) returned error: %v", err)
			}
			var got []findingKey
			for _, finding := range findings {
				if finding.Severity == SeverityBlocking {
					got = append(got, findingKey{finding.Check, finding.Card, finding.Severity})
				}
			}
			if !slices.Equal(got, tc.wantBound) {
				t.Errorf("ValidateDispatch blocking findings = %+v; want %+v", got, tc.wantBound)
			}
		})
	}
}

// fatalTypesLoader fails the test on any load.
type fatalTypesLoader struct{ t *testing.T }

// load fails the test and returns an error.
func (l fatalTypesLoader) load(string, []string) ([]*packages.Package, error) {
	l.t.Error("typesLoader called; want the load skipped")
	return nil, errors.New("unexpected load")
}

// countingTypesLoader forwards every load to next and counts the calls.
type countingTypesLoader struct {
	next  typesLoader
	calls int
}

// load counts the call and returns what next loads.
func (l *countingTypesLoader) load(root string, dirs []string) ([]*packages.Package, error) {
	l.calls++
	return l.next.load(root, dirs)
}

// runnerDecl declares callees.Runner, whose Run and Call share their names with methods of types in the standard library.
const runnerDecl = "package callees\n\n// Runner has two methods another package calls.\ntype Runner struct{}\n\n// Run is called from another package.\nfunc (Runner) Run() int { return 1 }\n\n// Call is called from another package.\nfunc (Runner) Call() int { return 2 }\n"

// unrelatedCalls calls Run and Call on receivers other than callees.Runner: Run on line 14 and 15, Call on line 16.
const unrelatedCalls = "package callers\n\nimport (\n\t\"os/exec\"\n\t\"reflect\"\n)\n\ntype local struct{}\n\n// Run and Call are only named in this comment and on the receivers below.\nfunc (local) Run() int { return 0 }\n\nfunc unrelated(c *exec.Cmd, l local, v reflect.Value) {\n\t_ = c.Run()\n\t_ = l.Run()\n\t_ = v.Call(nil)\n}\n"

// usesOfMethod calls callees.Thing.Method on a value (line 7) and on a pointer (line 9).
// It also calls it through a type embedding Thing (line 11) and as a method value (line 13).
const usesOfMethod = "package callers\n\nimport \"example.com/glyphchain/callees\"\n\ntype usesEmbeds struct{ callees.Thing }\n\nfunc usesValue(t callees.Thing) int { return t.Method() }\n\nfunc usesPointer(t *callees.Thing) int { return t.Method() }\n\nfunc usesPromoted(e usesEmbeds) int { return e.Method() }\n\nfunc usesMethodValue(t callees.Thing) func() int { return t.Method }\n"

// checkDeltaAndDrift commits an empty package, then Old and Kept, then the rename of Old to New.
// It covers the delta's revision echo, created symbols and bad-revision error.
// It also drives the repository's real rename answer into drift detection's gate one from both sides.
// A plan spells a symbol rename's new side as a plan: handle, while a real delta reports the bare glyph.
// A mismatch between them misreads every declared rename as drift and "repairs" work the plan asked for.
// A hand-built delta supplies both spellings itself, so only a real answer shows that they still match.
// The rename step must fail, not skip, when the answer carries no exact-tier pair: a skip would leave that unchecked.
func checkDeltaAndDrift(t *testing.T, f *deltaFixtureRepo) {
	t.Helper()
	empty := f.writeAndCommit("sub/a.go", "package sub\n", "first commit")
	added := f.writeAndCommit("sub/a.go", "package sub\n\nfunc Old() {}\n\nfunc Kept() {}\n", "add Old and Kept")
	renamed := f.writeAndCommit("sub/a.go", "package sub\n\nfunc New() {}\n\nfunc Kept() {}\n", "rename Old to New")

	if !t.Run("delta echoes the revisions and lists created symbols", func(t *testing.T) {
		answer, err := Delta(f.root, empty, added)
		if err != nil {
			t.Fatalf("Delta(%q, %q, %q) returned error: %v", f.root, empty, added, err)
		}
		if answer.From != empty {
			t.Errorf("Delta(...).From = %q; want %q", answer.From, empty)
		}
		if answer.To == nil || *answer.To != added {
			t.Errorf("Delta(...).To = %v; want a pointer to %q", answer.To, added)
		}

		found := false
		for _, s := range answer.Created {
			if s.ID == "sub#Old" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Delta(...).Created = %+v; want %q present", answer.Created, "sub#Old")
		}
	}) {
		return
	}

	if !t.Run("a bad revision is quarry unavailable", func(t *testing.T) {
		_, err := Delta(f.root, "does-not-exist-rev", empty)
		if !errors.Is(err, ErrQuarryUnavailable) {
			t.Errorf("Delta(%q, %q, %q) error = %v; want errors.Is(err, ErrQuarryUnavailable)", f.root, "does-not-exist-rev", empty, err)
		}
	}) {
		return
	}

	if !t.Run("Index.Delta on an unreadable range is quarry unavailable with a usable empty delta", func(t *testing.T) {
		got, err := index{matcher: fabricengine.NewReferenceRule(), loader: defaultTypesLoader}.Delta(f.root, "does-not-exist-rev", empty)
		if !errors.Is(err, ErrQuarryUnavailable) {
			t.Fatalf("Index.Delta error = %v; want errors.Is(err, ErrQuarryUnavailable)", err)
		}
		if got == nil {
			t.Fatal("Index.Delta returned a nil delta; want the empty delta")
		}
		findings, bindErr := got.BindHandles(&planparser.Plan{}, f.root, nil)
		if bindErr != nil || len(findings) != 0 {
			t.Errorf("BindHandles on the empty delta = (%+v, %v); want no findings and no error", findings, bindErr)
		}
	}) {
		return
	}

	var delta quarry.GitDeltaAnswer
	if !t.Run("rename delta carries the exact-tier pair", func(t *testing.T) {
		var err error
		delta, err = Delta(f.root, added, renamed)
		if err != nil {
			t.Fatalf("Delta(%q, %q, %q) returned error: %v", f.root, added, renamed, err)
		}

		var matched bool
		for _, pair := range delta.Renamed {
			if pair.From.ID == "sub#Old" && pair.To.ID == "sub#New" {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("real Delta answer carries no exact-tier rename sub#Old -> sub#New; Renamed = %+v. Either quarry no longer classifies this edit as an exact rename, or its Symbol.ID spelling has moved — both break gate one, which compares these IDs against resolveKeyFor's output", delta.Renamed)
		}
	}) {
		return
	}

	// Gate one must leave a declared rename alone: card 1's own Rename pair is the delta's outcome, not drift.
	// This step relies on the delta the previous step produced.
	if !t.Run("gate one recognizes a declared rename", func(t *testing.T) {
		dir, plan := writeLanguagePlan(t, "go", []string{
			"**Rename:**\n- `sub#Old` -> `plan:sub#New`\n\n**Intent:** one\n\n## Rename mechanic\n",
			"**Edit:**\n- `sub#Kept`\n\n**Uses:**\n- `plan:sub#New`\n\n**Intent:** two\n"})

		before := readCardFile(t, dir, 2, "card2")

		findings, err := DetectDrift(plan, plan, dir, f.root, delta, nil, "deadbeef", driftTestTimestamp)
		if err != nil {
			t.Fatalf("DetectDrift(...) returned error: %v", err)
		}
		if len(findings) != 0 {
			t.Errorf("findings = %+v; want none — the delta's rename is card 1's own declared outcome, not drift", findings)
		}

		if got := readCardFile(t, dir, 2, "card2"); got != before {
			t.Errorf("card 2 was rewritten:\n got %q\nwant %q (unchanged) — gate one must suppress the exact-tier repair for a declared rename", got, before)
		}
		if _, err := os.Stat(filepath.Join(dir, planparser.AmendmentsFileName)); !os.IsNotExist(err) {
			t.Errorf("an amendments file exists after a DECLARED rename; gate one must record no repair (stat err = %v)", err)
		}
	}) {
		return
	}

	// The same real answer against a plan declaring no Rename card must auto-repair.
	// With the step above it pins gate one from both sides,
	// so a change to quarry's Symbol.ID spelling or to resolveKeyFor breaks one of the two.
	t.Run("gate one repairs an undeclared rename", func(t *testing.T) {
		dir, plan := writeLanguagePlan(t, "go", []string{
			"**Edit:**\n- `sub#Kept`\n\n**Uses:**\n- `sub#Old`\n\n**Intent:** one\n"})

		findings, err := DetectDrift(plan, plan, dir, f.root, delta, nil, "deadbeef", driftTestTimestamp)
		if err != nil {
			t.Fatalf("DetectDrift(...) returned error: %v", err)
		}
		if len(findings) != 0 {
			t.Fatalf("findings = %+v; want none for an auto-repaired exact-tier rename", findings)
		}

		requireExactTierRepair(t, dir, []string{"1-card1", "sub#Old", "sub#New", "exact", "deadbeef"})
	})
}

// checkEncloseAt commits one Go file holding an import and a function, and a markdown file.
// It asserts how each kind of location answers at the Go file's commit.
func checkEncloseAt(t *testing.T, f *deltaFixtureRepo) {
	t.Helper()
	rev := f.writeAndCommit("sub/a.go", "package sub\n\nimport \"fmt\"\n\nfunc Foo() { fmt.Println() }\n", "add Foo")
	f.writeAndCommit("sub/notes.md", "# notes\n", "add notes")

	targets := []string{"sub/a.go:5", "sub/a.go:3", "sub/notes.md:1"}
	results, err := EncloseAt(f.root, rev, targets)
	if err != nil {
		t.Fatalf("EncloseAt(%q, %q, %q) returned error: %v", f.root, rev, targets, err)
	}
	if len(results) != len(targets) {
		t.Fatalf("EncloseAt(...) returned %d results; want %d", len(results), len(targets))
	}

	t.Run("a line inside a function answers found with its glyph", func(t *testing.T) {
		got := results[0]
		if got.Status != quarry.StatusFound || len(got.Symbols) != 1 || got.Symbols[0].ID != "sub#Foo" {
			t.Errorf("EncloseAt(...)[%q] = %+v; want found with symbol %q", targets[0], got, "sub#Foo")
		}
	})

	t.Run("an import line answers not_found with the file's self glyph", func(t *testing.T) {
		got := results[1]
		if got.Status != quarry.StatusNotFound || got.Unit != "sub/a.go#" {
			t.Errorf("EncloseAt(...)[%q] = %+v; want not_found with unit %q", targets[1], got, "sub/a.go#")
		}
	})

	t.Run("a markdown location is a rejection", func(t *testing.T) {
		got := results[2]
		if got.Status != "" || got.Reason == "" {
			t.Errorf("EncloseAt(...)[%q] = %+v; want a rejection with a reason and no status", targets[2], got)
		}
	})

	t.Run("an unknown revision is quarry unavailable", func(t *testing.T) {
		_, err := EncloseAt(f.root, "does-not-exist-rev", targets)
		if !errors.Is(err, ErrQuarryUnavailable) {
			t.Errorf("EncloseAt(%q, %q, ...) error = %v; want errors.Is(err, ErrQuarryUnavailable)", f.root, "does-not-exist-rev", err)
		}
	})
}

// checkTypedCallerCoverage pins caller-uncovered with a real go list load:
// type information tells receivers apart, and the import-path scan answers where the load has none.
// The same rows pin delete-before-reference over that load: one load serves both checks.
// A deleted method's calls inside a later card's code are blocking where the load types them.
// Dispatch, which loads nothing, reports a name match informationally.
func checkTypedCallerCoverage(t *testing.T) {
	const (
		methodDecl  = "package callers\n\ntype Other struct{}\n\nfunc (Other) Method() int { return 0 }\n\nfunc useOther(u Other) int { return u.Method() }\n"
		methodCover = "callers#UseMethod"
	)
	covers := []string{"callees/local.go", "callees/callees_external_test.go"}
	threeLines := "package broken\n\nimport \"example.com/glyphchain/callees\"\n\ntype other struct{}\n\nfunc (other) Method() int { return 0 }\n\n" +
		"func f(t callees.Thing, u other) {\n" +
		"\tundefined().Method()\n" +
		"\tundefined().Method(); _ = t.Method()\n" +
		"\tu.Method()\n" +
		"}\n"

	cases := []struct {
		name  string
		cards []string
		files map[string]string
		// dropRootModule removes the fixture's root go.mod, which skips the load.
		dropRootModule bool
		// done is the number of leading cards passed as done;
		// it runs the plan through validateFormatAfter instead of the plan gate.
		done int
		// want lists "<severity> <file>" for every caller-uncovered finding, sorted.
		want []string
		// wantDetails are substrings some caller-uncovered finding's detail holds.
		wantDetails []string
		// wantDeleteOrder lists "<severity> <location>" for every delete-before-reference finding of the plan gate, sorted:
		// "<file>:<line>" when blocking and "<file> at line <n>" when informational.
		wantDeleteOrder []string
		// wantDispatchDeleteOrder lists "<severity> <location>" for every delete-before-reference finding of ValidateDispatch,
		// sorted, with locations in the forms wantDeleteOrder documents.
		wantDispatchDeleteOrder []string
		// bothChecks marks a row whose plan reports caller-uncovered and delete-before-reference;
		// the two checks must share exactly one load.
		bothChecks bool
	}{
		{
			name:  "a same-named method on another type is not a reference",
			cards: []string{deleteCard("callees#Thing.Method")},
			files: map[string]string{"callers/other.go": methodDecl},
			want:  []string{"blocking callers/callers.go"},
		},
		{
			name:  "a package-qualified function of the same name is not a reference",
			cards: []string{deleteCard("callees#Thing.Method")},
			files: map[string]string{
				"other/method.go":     "package other\n\nfunc Method() int { return 0 }\n",
				"callers/useother.go": "package callers\n\nimport \"example.com/glyphchain/other\"\n\nfunc useOther() int { return other.Method() }\n",
			},
			want: []string{"blocking callers/callers.go"},
		},
		{
			name:  "a promoted call and a method value are blocking",
			cards: []string{deleteWithEdit([]string{"callees#Thing.Method"}, []string{methodCover})},
			files: map[string]string{
				"callers/promoted.go": "package callers\n\nimport \"example.com/glyphchain/callees\"\n\ntype Embeds struct{ callees.Thing }\n\nfunc promoted(e Embeds) int { return e.Method() }\n",
				"callers/value.go":    "package callers\n\nimport \"example.com/glyphchain/callees\"\n\nfunc value(t callees.Thing) func() int { return t.Method }\n",
			},
			want: []string{"blocking callers/promoted.go", "blocking callers/value.go"},
		},
		{
			name:  "a call through an interface holding the method is not a reference",
			cards: []string{deleteWithEdit([]string{"callees#Thing.Method"}, []string{methodCover})},
			files: map[string]string{
				"callers/iface.go": "package callers\n\ntype Methoder interface{ Method() int }\n\nfunc viaInterface(m Methoder) int { return m.Method() }\n",
			},
		},
		{
			name:  "an aliased importer is blocking through types",
			cards: []string{coveredTargetCard(covers)},
			files: map[string]string{"callers/aliased.go": aliasedImporter},
			want:  []string{"blocking callers/aliased.go"},
		},
		{
			name:  "a dot importer is blocking through types",
			cards: []string{coveredTargetCard(covers)},
			files: map[string]string{"dotted/dotted.go": dotImporter},
			want:  []string{"blocking dotted/dotted.go"},
		},
		{
			name:  "a file for another GOOS is answered by the scan",
			cards: []string{deleteWithEdit([]string{"callees#Target", "callees#Thing.Method"}, append(slices.Clone(covers), "callers#"))},
			files: map[string]string{
				"tagged/plan9.go": "//go:build plan9\n\npackage tagged\n\nimport \"example.com/glyphchain/callees\"\n\nfunc plan9(t callees.Thing) int { callees.Target(); return t.Method() }\n",
			},
			want:        []string{"blocking tagged/plan9.go", "informational tagged/plan9.go"},
			wantDetails: []string{"the receiver could not be resolved"},
		},
		{
			name:  "a nested module leaves the typed verdicts of the root files intact",
			cards: []string{deleteCard("callees#Thing.Method")},
			files: map[string]string{
				"callers/other.go": methodDecl,
				"nested/go.mod":    nestedModuleFile,
				"nested/use.go":    "package nested\n\nimport \"example.com/glyphchain/callees\"\n\nfunc use(t callees.Thing) int { return t.Method() }\n",
			},
			want: []string{"blocking callers/callers.go", "informational nested/use.go"},
		},
		{
			name:  "an identifier without type information goes to the scan on its own line",
			cards: []string{deleteWithEdit([]string{"callees#Thing.Method"}, []string{methodCover})},
			files: map[string]string{"broken/broken.go": threeLines},
			want:  []string{"blocking broken/broken.go", "informational broken/broken.go"},
			// Lines 10 and 11 hold the undefined receivers; line 11 also holds the typed call.
			wantDetails: []string{"broken/broken.go at line 10 ", "broken/broken.go references it at line 11 "},
		},
		{
			name:  "a file that does not parse is answered by the scan",
			cards: []string{deleteCard("callees#Target")},
			// The parser drops everything after the bad operand, so the call on line 7 is missing from the file's syntax.
			files: map[string]string{"broken/broken.go": "package broken\n\nimport \"example.com/glyphchain/callees\"\n\nfunc f() {\n\tx := )\n\tcallees.Target()\n}\n"},
			want:  []string{"blocking broken/broken.go", "blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:           "a root without go.mod skips the load and is answered by the scan",
			cards:          []string{deleteCard("callees#Target")},
			dropRootModule: true,
			want:           []string{"blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:  "method names on unrelated receivers in a later card's code report nothing",
			cards: []string{editCard("callers/switch.go#"), deleteCard("callees#Runner.Run", "callees#Runner.Call"), editCard("callers/unrelated.go#")},
			files: map[string]string{
				"callees/runner.go":    runnerDecl,
				"callers/switch.go":    "package callers\n\nimport \"example.com/glyphchain/callees\"\n\nfunc switchRunner(r callees.Runner) int { return r.Run() + r.Call() }\n",
				"callers/unrelated.go": unrelatedCalls,
			},
			// Dispatch runs no load, so each name after a dot in the later card's code is informational.
			wantDispatchDeleteOrder: []string{"informational callers/unrelated.go at line 14, 15", "informational callers/unrelated.go at line 16"},
		},
		{
			name:  "a method called on a value, a pointer, a promoting type and as a value is blocking per line",
			cards: []string{deleteCard("callees#Thing.Method"), editCard("callers/uses.go#")},
			files: map[string]string{"callers/uses.go": usesOfMethod},
			want:  []string{"blocking callers/callers.go"},
			wantDeleteOrder: []string{
				"blocking callers/uses.go:11", "blocking callers/uses.go:13", "blocking callers/uses.go:7", "blocking callers/uses.go:9",
			},
			wantDispatchDeleteOrder: []string{"informational callers/uses.go at line 7, 9, 11, 13"},
			bothChecks:              true,
		},
		{
			name:  "a call after a parse error in a later card's file is informational",
			cards: []string{deleteCard("callees#Thing.Method"), editCard("broken/broken.go#")},
			// The parser drops everything after the bad operand on line 6, so the call on line 7 is missing from the file's syntax.
			files:                   map[string]string{"broken/broken.go": "package broken\n\nimport \"example.com/glyphchain/callees\"\n\nfunc f(t callees.Thing) {\n\tx := )\n\tt.Method()\n}\n"},
			want:                    []string{"blocking callers/callers.go"},
			wantDeleteOrder:         []string{"informational broken/broken.go at line 7"},
			wantDispatchDeleteOrder: []string{"informational broken/broken.go at line 7"},
			bothChecks:              true,
		},
		{
			name:                    "a done card is not re-reported and the deleted method's later caller is reported once",
			cards:                   []string{editCard("callees/local.go"), deleteCard("callees#Thing.Method"), editCard("callers/callers.go")},
			done:                    1,
			wantDeleteOrder:         []string{"blocking callers/callers.go:9"},
			wantDispatchDeleteOrder: []string{"informational callers/callers.go at line 9"},
		},
		{
			name:                    "a deleted function's callers inside a later card's code are delete-before-reference's and the rest caller-uncovered's",
			cards:                   []string{deleteCard("callees#Target"), editCard("callers#UseTarget", "callees#CallsTarget")},
			want:                    []string{"blocking callees/callees_external_test.go"},
			wantDeleteOrder:         []string{"blocking callees/local.go:6", "blocking callers/callers.go:6"},
			wantDispatchDeleteOrder: []string{"blocking callees/local.go:6", "blocking callers/callers.go:6"},
			bothChecks:              true,
		},
	}

	// The go command does not share a compile between its running processes:
	// over an empty build cache, every parallel case would compile the standard library at once and hold gigabytes.
	// One load ahead of them leaves the compiled packages in the cache.
	if _, err := (goListLoader{timeout: typesLoadTimeout}).load(copyGlyphChainFixture(t), []string{"callees", "callers", "other"}); err != nil {
		t.Fatalf("load ahead of the parallel cases returned error: %v", err)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := copyGlyphChainFixture(t)
			applyEdits(t, root, wholeFiles(tc.files))
			var next typesLoader = goListLoader{timeout: time.Minute}
			if tc.dropRootModule {
				if err := os.Remove(filepath.Join(root, "go.mod")); err != nil {
					t.Fatalf("Remove(go.mod) failed: %v", err)
				}
				next = fatalTypesLoader{t}
			}
			loader := &countingTypesLoader{next: next}
			_, plan := writeLanguagePlan(t, "go", tc.cards)

			var findings []Finding
			var err error
			if tc.done > 0 {
				findings, err = validateFormatAfter(plan, root, plan.Cards[:tc.done], loader)
			} else {
				findings, err = planGatePass(plan, root, loader)
			}
			if err != nil {
				t.Fatalf("plan gate returned error: %v", err)
			}
			if loader.calls > 1 || (tc.bothChecks && loader.calls != 1) {
				t.Errorf("type loads = %d; want one shared by both checks when they both report, and at most one otherwise", loader.calls)
			}
			if sites := deleteOrderSites(findings); !slices.Equal(sites, tc.wantDeleteOrder) {
				t.Errorf("delete-before-reference sites = %q; want %q", sites, tc.wantDeleteOrder)
			}
			if len(tc.cards) > 1 {
				dispatch, err := ValidateDispatch(plan, root, plan.Cards[:tc.done], nil)
				if err != nil {
					t.Fatalf("ValidateDispatch(...) returned error: %v", err)
				}
				if sites := deleteOrderSites(dispatch); !slices.Equal(sites, tc.wantDispatchDeleteOrder) {
					t.Errorf("ValidateDispatch delete-before-reference sites = %q; want %q", sites, tc.wantDispatchDeleteOrder)
				}
			}
			var got, details []string
			for _, f := range findings {
				if f.Check == "caller-uncovered" {
					got = append(got, fmt.Sprintf("%s %s", f.Severity, coverageFileOf(f.Detail)))
					details = append(details, f.Detail)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("caller-uncovered findings = %q; want %q", got, tc.want)
			}
			for _, want := range tc.wantDetails {
				if !slices.ContainsFunc(details, func(detail string) bool { return strings.Contains(detail, want) }) {
					t.Errorf("no caller-uncovered detail holds %q; details = %q", want, details)
				}
			}
		})
	}

	slottedEntries := []struct {
		name      string
		unslotted func(plan *planparser.Plan, root string) ([]Finding, error)
		slotted   func(plan *planparser.Plan, root string, pool *gateslot.Pool, waitDir string) ([]Finding, error)
	}{
		{
			name: "the plan gate's ValidateFormat through a slotted index",
			unslotted: func(plan *planparser.Plan, root string) ([]Finding, error) {
				return index{matcher: fabricengine.NewReferenceRule(), loader: goListLoader{timeout: time.Minute}}.ValidateFormat(plan, root, nil)
			},
			slotted: func(plan *planparser.Plan, root string, pool *gateslot.Pool, waitDir string) ([]Finding, error) {
				return NewSlottedIndex(fabricengine.NewReferenceRule(), pool, waitDir, nil, nil).ValidateFormat(plan, root, nil)
			},
		},
		{
			name: "whole-plan Validate through a slotted index",
			unslotted: func(plan *planparser.Plan, root string) ([]Finding, error) {
				return validate(plan, root, goListLoader{timeout: time.Minute})
			},
			slotted: func(plan *planparser.Plan, root string, pool *gateslot.Pool, waitDir string) ([]Finding, error) {
				return NewSlottedIndex(nil, pool, waitDir, nil, nil).Validate(plan, root)
			},
		},
	}
	for _, entry := range slottedEntries {
		t.Run(entry.name+": a slotted load waits for its slot and answers as the unslotted load", func(t *testing.T) {
			t.Parallel()
			root := copyGlyphChainFixture(t)
			_, plan := writeLanguagePlan(t, "go", []string{deleteCard("callees#Target")})

			want, err := entry.unslotted(plan, root)
			if err != nil {
				t.Fatalf("unslotted load returned error: %v", err)
			}

			pool := &gateslot.Pool{
				Dir:    t.TempDir(),
				Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1, Tier0Parallel: 1}, nil },
				Poll:   5 * time.Millisecond,
			}
			held, err := pool.Acquire(context.Background(), gateslot.Holder{Worktree: root, Site: "test holder"})
			if err != nil {
				t.Fatalf("Acquire(...) returned error: %v", err)
			}
			releaseHeld := sync.OnceFunc(func() {
				if err := held.Release(); err != nil {
					t.Errorf("Release() returned error: %v", err)
				}
			})
			defer releaseHeld()

			waitDir := t.TempDir()
			// outcome holds what the slotted load returned.
			type outcome struct {
				findings []Finding
				err      error
			}
			done := make(chan outcome, 1)
			go func() {
				findings, err := entry.slotted(plan, root, pool, waitDir)
				done <- outcome{findings, err}
			}()

			var waits []gateslot.Wait
			for deadline := time.Now().Add(30 * time.Second); len(waits) == 0; {
				if time.Now().After(deadline) {
					t.Fatal("no wait record appeared while the slot was held")
				}
				if waits, err = gateslot.ReadWaits(waitDir); err != nil {
					t.Fatalf("ReadWaits(...) returned error: %v", err)
				}
				time.Sleep(5 * time.Millisecond)
			}
			if waits[0].Site != typesLoadSite {
				t.Errorf("wait record site = %q; want %q", waits[0].Site, typesLoadSite)
			}
			select {
			case got := <-done:
				t.Fatalf("the load returned %+v while the only slot was held", got)
			default:
			}

			releaseHeld()
			got := <-done
			if got.err != nil {
				t.Fatalf("slotted load returned error: %v", got.err)
			}
			if !reflect.DeepEqual(got.findings, want) {
				t.Errorf("slotted findings = %+v; want the unslotted %+v", got.findings, want)
			}
			if waits, err = gateslot.ReadWaits(waitDir); err != nil || len(waits) != 0 {
				t.Errorf("ReadWaits after the load = (%+v, %v); want no records", waits, err)
			}
		})
	}

	t.Run("loadEnv keeps -mod=readonly and appends the pool's tier0 parallel through HolderEnv", func(t *testing.T) {
		t.Parallel()
		pool := &gateslot.Pool{
			Dir:    t.TempDir(),
			Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1, Tier0Parallel: 3}, nil },
		}
		env, err := goListLoader{timeout: time.Minute, slots: pool}.loadEnv(os.Environ(), nil)
		if err != nil {
			t.Fatalf("loadEnv(...) returned error: %v", err)
		}
		if want := "GOFLAGS=-count=1 -mod=readonly -p=3 -trimpath"; !slices.Contains(env, want) {
			t.Errorf("loadEnv(...) holds no %q; want -mod=readonly between the cache-off flag and the appended flags", want)
		}
		if !slices.Contains(env, "GOPROXY=off") {
			t.Error("loadEnv(...) holds no GOPROXY=off; want the load offline")
		}
	})
}
