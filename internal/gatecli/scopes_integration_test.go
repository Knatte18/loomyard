// scopes_integration_test.go drives `lym gate test` over a hub with a task pair.
// The task pair records the prime's branch as its parent.
// It covers what only a live rig shows.
// That is process starts, the real git diff and `go list`, the slots taken and freed and the run-record fields.
// It also covers the stand-in's invocation order and directory, and the refusals the live reads raise.
// It does not cover the scope decisions case by case.
// Each test is one flow over one hub: its steps run one after another, and each starts from the seed.
// A flow's steps share that hub, so they are not parallel with each other; the flows are parallel.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// scopesGuardInvocation is the guard step's call over the one guard test of the seed module.
var scopesGuardInvocation = []string{"./guardpkg", "-run", "^(TestGuard)$"}

// scopesLandingArgs is a landing's whole call over a change that leaves the watched test of the seed module alone.
var scopesLandingArgs = []string{"./...", "-skip", "^(TestWatched)$"}

// scopesCircleTestsArgs is the dotnet call over the test class that names the seed project's Circle.
var scopesCircleTestsArgs = []string{"cs/Lib.Tests/Lib.Tests.csproj", "--filter", "FullyQualifiedName~Lib.Tests.CircleTests"}

// scopesTier1File is a tier1-tagged test file of package lib calling the function the verb names.
const scopesTier1File = "//go:build tier1\n\npackage lib\n\nimport \"testing\"\n\nfunc TestUse(t *testing.T) { _ = %s() }\n"

// scopesReplacingGoMod is the seed module's go.mod with the nested module replaced, so the root module builds with it.
const scopesReplacingGoMod = "module example.com/scopes\n\ngo 1.21\n\nreplace example.com/scopes/nested => ./nested\n"

// scopesTreeDirs are the top-level directories of the seed module and the files a step adds.
// Resetting the tree removes untracked files under them.
var scopesTreeDirs = []string{"lib", "user", "other", "guardpkg", "watched", "nested", "docs", "cs", "consumer", "tool", "heldpkg", "samename", "deep"}

// vetSummary returns the summary line of tier1's vet run in output, which must hold one.
func vetSummary(t *testing.T, output string) string {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "gate test: tier1 vet ") {
			return line
		}
	}
	t.Fatalf("output %q holds no summary line of tier1's vet run", output)
	return ""
}

func TestGateTest_ScopeFlows(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "a computed scope through a diff key runs the changed, untracked and dependent packages, then the guard step through its tier's slots", func(t *testing.T) {
		f.writeGates(t, "go", nil)
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		f.edit(t, "other/added.go", "package other\n\nvar Added = 1\n")
		g := f.gate(t, f.pair, nil, "--gate", "finalize", "--diff")
		f.wantArgs(t, g, []string{"./lib", "./other", "./user"}, scopesGuardInvocation)
		f.wantDerivation(t, g, f.mergeBase, "tier0")
		listed, _ := runRecordOf(t, g.stdout.String(), 0)
		guard, _ := guardRunRecordOf(t, g.stdout.String(), 0)
		if listed.ScopeForm != "computed" || listed.GateKey != "finalize" || listed.Slug != hubforge.TemplatePairSlug || !slices.Equal(listed.TierList, []int{0}) {
			t.Errorf("tier0 run record = %+v; want the computed scope of the finalize key, the pair's slug and the tier list [0]", listed)
		}
		if !guard.GuardStep || guard.Tier != 0 || guard.Slots != 1 || guard.ScopeForm != "guard" {
			t.Errorf("guard step run record = %+v; want the guard group of tier0, whose guard test sits in an untagged file, holding tier0's one slot", guard)
		}
		if strings.Contains(g.stdout.String(), notRunSuffix) {
			t.Errorf("stdout = %q; want no line naming the tiers a pass did not run, which only the card scope form prints", g.stdout.String())
		}
		f.requireFree(t)
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "pr-review", "--diff"), `--gate "pr-review" has scope diff`, "way forward")

		// The named target leaves out the package whose test checks a struct of the changed one.
		plankit.WriteTree(t, f.pair, map[string]string{
			"user/seam_test.go": "package user\n\nimport \"testing\"\n\n//lym:seam lib#Deps\nfunc TestFilled(t *testing.T) {}\n",
		})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--guards", "./lib"), []string{"./lib"},
			[]string{"vet", "-tags", "tier0", "./other", "./user"}, []string{"./guardpkg", "./user", "-run", "^(TestFilled|TestGuard)$"})
	})

	f.step(t, "a gate key's scope decides which scope flags a call keeps, and an unknown key or a card key with no card is refused", func(t *testing.T) {
		f.writeGates(t, "go", nil)
		g := f.gate(t, f.pair, nil, "--gate", "adopt", "--card", "1")
		f.wantArgs(t, g, []string{"./..."})
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "all" || run.GateKey != "adopt" {
			t.Errorf("tier0 run record = %+v; want the all scope form and gate key adopt", run)
		}

		// The whole pass above is on this tree, so the next call needs a record of its own to run.
		f.removeGreen(t)
		targets := f.gate(t, f.pair, nil, "--gate", "card", "./other")
		f.wantArgs(t, targets, []string{"./other"})
		if run, _ := runRecordOf(t, targets.stdout.String(), 0); run.ScopeForm != "targets" || run.GateKey != "card" {
			t.Errorf("tier0 run record = %+v; want the targets scope form and gate key card", run)
		}
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "nosuch"), `"nosuch"`, "lym config gate")
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "card"), `"card"`, "--card <id>", "way forward")
	})

	f.step(t, "a change to a nested module's file falls back to whole, naming the reason", func(t *testing.T) {
		f.edit(t, "nested/n.go", "package nested\n\nvar Changed = true\n")
		g := f.gate(t, f.pair, nil)
		f.wantArgs(t, g, []string{"./..."})
		if !strings.Contains(g.stdout.String(), "falls back to whole: nested/n.go is neither a Markdown file nor under a Go package directory") {
			t.Errorf("stdout = %q; want the fallback and its reason", g.stdout.String())
		}
	})

	f.step(t, "a Markdown-only change runs no tier command, logs zero and runs only the guard step", func(t *testing.T) {
		f.edit(t, "docs/note.md", "changed note\n")
		g := f.gate(t, f.pair, nil)
		f.wantArgs(t, g, scopesGuardInvocation)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.Discovered != 0 || run.ExitCode != 0 || !strings.Contains(g.stdout.String(), "the scope is empty, so tier0 runs no command") {
			t.Errorf("tier0 run record = %+v, stdout %q; want an empty-scope pass with nothing discovered", run, g.stdout.String())
		}
		if trimpath := trimpathLine("tier0", []string{"GOFLAGS=-trimpath -p=3"}); strings.Count(g.stdout.String(), trimpath) != 1 {
			t.Errorf("stdout = %q; want the -trimpath line once, for the guard group alone, since the listed tier runs no command", g.stdout.String())
		}
		f.requireFree(t)

		// A file of another kind beside the document would widen a computed scope to the whole tree.
		f.edit(t, "docs/figures.json", "{}\n")
		f.writeGates(t, "go", func(cfg map[string]any) {
			cfg["tiers"].(map[string]any)["tier0"].(map[string]any)["carry"] = false
		})
		f.removeGreen(t)
		alone := f.gate(t, f.pair, nil, "--gate", "finalize", "--guards-only", "--tier0-base", f.mergeBase)
		f.wantArgs(t, alone, scopesGuardInvocation)
		if run, _ := guardRunRecordOf(t, alone.stdout.String(), 0); run.GateKey != "finalize" {
			t.Errorf("guard step run record = %+v; want the finalize key", run)
		}
		f.writeGates(t, "python", nil)
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize", "--guards-only"))
	})

	f.step(t, "a run agent's one-test call of a tier3 that is not billed runs it over an empty diff", func(t *testing.T) {
		f.writeConfig(t, "go", func(cfg map[string]any) {
			tier3 := cfg["tiers"].(map[string]any)["tier3"].(map[string]any)
			tier3["command"], tier3["billed"] = "'"+os.Args[0]+"' {args}", false
			delete(tier3, "prebuilt_lym")
		})
		g := f.gate(t, f.pair, []string{agentname.StrandNameEnv + "=lym:implementer"}, "--tier", "3", "--", "-run", "^TestOne$")
		f.wantArgs(t, g, []string{"-run", "^TestOne$"})
	})

	f.step(t, "a key of scope all runs no command in a repository with no code, and runs whole over the removal of the last package, a first package and a named target", func(t *testing.T) {
		f.writeGates(t, "go", nil)
		gitkit.Git(t, f.pair, "rm", "-r", "-q", "lib", "user", "other", "guardpkg", "watched", "nested")
		gitkit.Git(t, f.pair, "commit", "-q", "-m", "remove every package")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize"), []string{"./..."})

		// Once the parent branch holds no package either, the change removes none.
		f.primeChanged = true
		gitkit.Git(t, f.prime, "merge", "--ff-only", "-q", gitkit.RevParse(t, f.pair, "HEAD"))
		f.edit(t, "docs/note.md", "a note in a repository with no package\n")
		for scoper, want := range map[string]string{
			"go":     "gate test: the repository holds no go code (.go), so tier0 has nothing to run\n",
			"python": "gate test: the repository holds no python code (.py), so tier0 has nothing to run\n",
		} {
			f.writeGates(t, scoper, nil)
			g := f.gate(t, f.pair, nil, "--gate", "finalize")
			f.wantArgs(t, g)
			if run, _ := runRecordOf(t, g.stdout.String(), 0); run.Discovered != 0 || run.ExitCode != 0 || !strings.Contains(g.stdout.String(), want) {
				t.Errorf("tier0 run record = %+v, stdout %q; want an empty pass and the line %q", run, g.stdout.String(), want)
			}
			if strings.Contains(g.stdout.String(), "the scope is empty") {
				t.Errorf("stdout = %q; want no empty-scope line beside the no-code line", g.stdout.String())
			}
		}

		// The repository still holds C# code, so a dotnet tier beside the go tier runs.
		f.writeGates(t, "go", func(cfg map[string]any) {
			tier1 := cfg["tiers"].(map[string]any)["tier1"].(map[string]any)
			delete(tier1, "covers")
			tier1["scoper"] = "dotnet"
			cfg["gates"].(map[string]any)["finalize"].(map[string]any)["tiers"] = []int{0, 1}
		})
		mixed := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, mixed, []string{"./..."})
		if out := mixed.stdout.String(); !strings.Contains(out, "holds no go code (.go), so tier0 has nothing to run") || strings.Contains(out, "so tier1 has nothing to run") {
			t.Errorf("stdout = %q; want tier0 alone named as having nothing to run", out)
		}

		f.writeGates(t, "go", nil)
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize", "./lib"), []string{"./lib"})
		// A card names packages that must exist, so its call runs them before they are written.
		f.removeGreen(t)
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "card", "--card", "1"), []string{"./lib", "./nested"})
		plankit.WriteTree(t, f.pair, map[string]string{"lib/lib.go": "package lib\n"})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize"), []string{"./..."})

		// The root module builds with a nested one, and the parent branch holds a package in each.
		plankit.WriteTree(t, f.pair, map[string]string{
			"go.mod":        scopesReplacingGoMod,
			"nested/go.mod": "module example.com/scopes/nested\n\ngo 1.21\n",
			"nested/n.go":   "package nested\n",
		})
		gitkit.Git(t, f.pair, "add", "go.mod", "lib", "nested")
		gitkit.Git(t, f.pair, "commit", "-q", "-m", "a package in the root and in a nested module")
		gitkit.Git(t, f.prime, "merge", "--ff-only", "-q", gitkit.RevParse(t, f.pair, "HEAD"))
		gitkit.Git(t, f.pair, "rm", "-r", "-q", "lib")
		gitkit.Git(t, f.pair, "commit", "-q", "-m", "remove the root's last package")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize"), []string{"./..."}, []string{"./..."})

		// The same tree, once the parent branch holds it too: the change removes nothing.
		gitkit.Git(t, f.prime, "merge", "--ff-only", "-q", gitkit.RevParse(t, f.pair, "HEAD"))
		f.edit(t, "docs/note.md", "a note beside a root module with no package\n")
		// A module file altered where the parent branch held no package takes none away.
		f.edit(t, "nested/go.mod", "module example.com/scopes/nested\n\ngo 1.21\n\n// altered\n")
		nestedOnly := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, nestedOnly, []string{"./..."})
		if records := nestedOnly.tierRecords(t); len(records) == 1 && records[0].Cwd != filepath.Join(f.pair, "nested") {
			t.Errorf("tier cwd = %q; want the nested module", records[0].Cwd)
		}
		if want := "gate test: ./... matches no package in ., so tier0 runs no command there\n"; !strings.Contains(nestedOnly.stdout.String(), want) {
			t.Errorf("stdout = %q; want the line %q", nestedOnly.stdout.String(), want)
		}

		// The listing runs under no tag of the call's own words, so such a call drops nothing.
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize", "--", "-tags=extra"), []string{"./...", "-tags=extra"}, []string{"./...", "-tags=extra"})

		// A pass on a clean tree records the root module whole, so it can serve as a diff base.
		gitkit.Git(t, f.pair, "add", "docs", "nested")
		gitkit.Git(t, f.pair, "commit", "-q", "-m", "a note and a module comment")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize"), []string{"./..."})
		head := gitkit.RevParse(t, f.pair, "HEAD")
		if !slices.ContainsFunc(readGreen(f.greenPath).Entries, func(entry greenEntry) bool {
			return entry.Commit == head && entry.ModuleDir == "." && entry.Whole
		}) {
			t.Errorf("green record = %+v; want a whole entry of the root module for %s", readGreen(f.greenPath).Entries, head)
		}
	})

	f.step(t, "a key of scope all runs whole and names why when the parent branch's merge base cannot be read", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		recorded, found, err := fabricengine.ReadOriginFor(f.hub.Location, hubforge.TemplatePairSlug)
		if err != nil || !found {
			t.Fatalf("read the pair's origin record = %v, found %v; want it present", err, found)
		}
		rewrite := func(origin fabriclayout.Origin) error {
			return fabricengine.WriteOrigin(new(fabricengine.Mutations), f.hub.Location, hubforge.TemplatePairSlug, origin)
		}
		vanished := recorded
		vanished.ParentBranch = "vanished-parent-branch"
		if err := rewrite(vanished); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rewrite(recorded) })
		f.edit(t, "docs/note.md", "inert note with a vanished parent\n")
		g := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./..."})
		if out := g.stdout.String(); !strings.Contains(out, `the scope of --gate "finalize" stays whole: cannot read the merge base`) || strings.Contains(out, "the scope is empty") {
			t.Errorf("stdout = %q; want the stays-whole line and no empty-scope line", out)
		}
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "all" || run.GateKey != "finalize" {
			t.Errorf("tier0 run record = %+v; want the all scope form and gate key finalize", run)
		}
	})

	f.step(t, "a corrupt go.mod fails `go list`: a call holds no test back, a marked key and a card with main packages are refused", func(t *testing.T) {
		f.edit(t, "go.mod", "this is not a go.mod\n")
		unlistable := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, unlistable, []string{"./..."})
		if want := "cannot list the //lym:only tests of"; !strings.Contains(unlistable.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", unlistable.stdout.String(), want)
		}
		refused := f.gate(t, f.pair, nil, "--gate", "upkeep")
		f.wantRefusal(t, refused, "cannot list the packages of", "way forward")
		if want := `"scope_refused":true`; !strings.Contains(refused.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", refused.stdout.String(), want)
		}
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--card", "1", "--main-packages"), "--main-packages", "module at .", "way forward")
	})

	f.step(t, "a --gate call skips a //lym:only test its marker does not name and says so, and a marked key runs only its marked tests, each under its file's tier and slots", func(t *testing.T) {
		f.writeHeldTests(t)
		finalize := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, finalize, []string{"./...", "-skip", "^(TestHeld|TestWatched)$"})
		if want := `tier0 skips TestHeld, since their //lym:only markers do not name --gate "finalize"`; !strings.Contains(finalize.stdout.String(), want) {
			t.Errorf("stdout = %q; want the held line %q", finalize.stdout.String(), want)
		}

		plankit.WriteTree(t, f.pair, map[string]string{
			"heldpkg/h1_test.go": "//go:build tier1\n\npackage heldpkg\n\nimport \"testing\"\n\n//lym:only upkeep\nfunc TestHeldTierOne(t *testing.T) {}\n",
		})
		upkeep := f.gate(t, f.pair, nil, "--gate", "upkeep")
		f.wantArgs(t, upkeep, []string{"./heldpkg", "-run", "^(TestHeld)$"}, []string{"./heldpkg", "-run", "^(TestHeldTierOne)$"})
		// The two tiers share one command, so the settings tell them apart:
		// tier1's slots: all records as 0, where tier0 records 1.
		if run, _ := guardRunRecordOf(t, upkeep.stdout.String(), 1); !run.GuardStep || run.Tier != 1 || run.Slots != 0 {
			t.Errorf("tier1 guard run record = %+v; want a guard step of tier1 under its slots: all", run)
		}

		plankit.WriteTree(t, f.pair, map[string]string{
			"samename/s_test.go": "package samename\n\nimport \"testing\"\n\nfunc TestHeld(t *testing.T) {}\n",
			// A nested module the root builds with runs in the same call, so its test shares a name too.
			"go.mod":           scopesReplacingGoMod,
			"nested/n_test.go": "package nested\n\nimport \"testing\"\n\nfunc TestHeldTierOne(t *testing.T) {}\n",
		})
		shared := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, shared, scopesLandingArgs, scopesLandingArgs)
		if want := `--gate "finalize" holds back no test named TestHeld or TestHeldTierOne`; !strings.Contains(shared.stdout.String(), want) {
			t.Errorf("stdout = %q; want the line %q for a name another package's test shares", shared.stdout.String(), want)
		}
	})

	f.step(t, "a landing skips a //lym:watch test its change leaves alone, carries that pass over inert commits, and runs the test once a watched file changes", func(t *testing.T) {
		f.writeInert(t, "go", func(cfg map[string]any) {
			whole := map[string]any{"tiers": []int{0}, "scope": "all"}
			cfg["gates"] = map[string]any{"finalize": whole, "adopt": whole}
		})
		f.commitChange(t, "other/other.go", "package other\n\nvar Changed = true\n")
		landing := f.real(t, "--gate", "finalize")
		f.wantArgs(t, landing, scopesLandingArgs)
		if want := "tier0 skips TestWatched, since no changed file matches their //lym:watch patterns"; !strings.Contains(landing.stdout.String(), want) {
			t.Errorf("stdout = %q; want the line %q", landing.stdout.String(), want)
		}
		// Only a pass that ran on its own tree carries a landing, so the second commit stands on the first call's entry too.
		for _, note := range []string{"one inert commit\n", "another inert commit\n"} {
			f.commitChange(t, "docs/note.md", note)
			f.wantCarried(t, f.real(t, "--gate", "finalize"))
		}
		f.wantArgs(t, f.real(t, "--gate", "adopt"), []string{"./..."})

		f.removeGreen(t)
		f.edit(t, "watched/w_linux.go", "package watched\n")
		f.wantArgs(t, f.real(t, "--gate", "finalize"), []string{"./..."})
	})

	f.step(t, "--card with an unknown id, or in a worktree with no plan, is refused before any slot", func(t *testing.T) {
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--card", "9"), "1-span", "way forward")
		f.wantRefusal(t, f.gate(t, f.prime, nil, "--card", "1"), "--all", "explicit targets")
	})

	f.step(t, "--card runs a card's packages and their importers once per module, then tier1 over a package whose tier1 test file the change edits, then vets the card's packages per module, before the guard step", func(t *testing.T) {
		f.edit(t, "lib/use_test.go", fmt.Sprintf(scopesTier1File, "One"))
		g := f.gate(t, f.pair, nil, "--card", "1")
		f.wantArgs(t, g, []string{"./lib", "./user"}, []string{"."}, []string{"./lib"}, []string{"vet", "-tags", "tier1", "./lib", "./user"}, []string{"vet", "-tags", "tier1", "."}, scopesGuardInvocation)
		var cwds []string
		for _, record := range g.tierRecords(t) {
			if record.Args[0] != "vet" {
				cwds = append(cwds, record.Cwd)
			}
		}
		if want := []string{f.pair, filepath.Join(f.pair, "nested"), f.pair, f.pair}; !slices.Equal(cwds, want) {
			t.Errorf("tier cwds = %q; want tier0 in the root and the nested module, then tier1 and the guard step in the root module: %q", cwds, want)
		}
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "card" {
			t.Errorf("tier0 run record scope form = %q; want card", run.ScopeForm)
		}
		if line := vetSummary(t, g.stdout.String()); !strings.Contains(line, " exit 0 ") {
			t.Errorf("vet summary line = %q; want exit 0", line)
		}
		for _, want := range []string{
			"gate test: the change edits test files in lib, so tier1 runs over those packages too\n",
			"gate test: tier2, tier3, tier5, tier6, tier7" + notRunSuffix + "\n",
		} {
			if !strings.Contains(g.stdout.String(), want) {
				t.Errorf("stdout = %q; want the line %q", g.stdout.String(), want)
			}
		}
		f.requireFree(t)

		// The pass above is on this tree, so the next call needs a record of its own to run.
		f.removeGreen(t)
		keyed := f.gate(t, f.pair, nil, "--gate", "card", "--card", "1")
		// The card key runs the card's packages alone, so a last vet run compiles the package that imports them.
		f.wantArgs(t, keyed, []string{"./lib"}, []string{"."}, []string{"./lib"}, []string{"vet", "-tags", "tier1", "./lib"}, []string{"vet", "-tags", "tier1", "."}, []string{"vet", "-tags", "tier0", "./user"}, scopesGuardInvocation)
		if run, _ := runRecordOf(t, keyed.stdout.String(), 0); run.ScopeForm != "card" || run.GateKey != "card" {
			t.Errorf("tier0 run record = %+v; want the card scope form and gate key card", run)
		}
	})

	f.step(t, "a key of scope own runs tier1 over a changed package whose tier1 test file the change edits and names a changed test no run of it reaches, explicit targets included", func(t *testing.T) {
		f.writeGates(t, "go", nil)
		f.edit(t, "lib/use_test.go", fmt.Sprintf(scopesTier1File, "One"))
		f.edit(t, "lib/late_test.go", "//go:build tier3\n\npackage lib\n\nimport \"testing\"\n\nfunc TestLate(t *testing.T) {}\n")
		g := f.gate(t, f.pair, nil, "--gate", "darn-write")
		if got := g.tierArgs(t); len(got) < 2 || !slices.Equal(got[0], []string{"./lib"}) || !slices.Equal(got[1], []string{"./lib"}) {
			t.Errorf("tier invocations = %q; want tier0 and then tier1 over the changed package ./lib first", got)
		}
		for _, want := range []string{
			"gate test: the change edits test files in lib, so tier1 runs over those packages too\n",
			"gate test: the change adds or edits tier3 tests in lib that this call does not run: TestLate; way forward: lym gate test --tier 3 ./lib -- -run '^(TestLate)$'\n",
		} {
			if !strings.Contains(g.stdout.String(), want) {
				t.Errorf("stdout = %q; want the line %q", g.stdout.String(), want)
			}
		}

		// The pass above is on this tree, so the next call needs a record of its own to run.
		// The tree-scoped command is the key's call followed by targets, which run alone and still leave the changed tests unrun.
		// It carries --guards when a touched tree has no target.
		f.removeGreen(t)
		targeted := f.gate(t, f.pair, nil, "--gate", "darn-write", "./other")
		f.wantArgs(t, targeted, []string{"./other"})
		want := "gate test: the change adds or edits tier3 tests in lib that this call does not run: TestLate; way forward: lym gate test --tier 3 ./lib -- -run '^(TestLate)$'\n"
		if !strings.Contains(targeted.stdout.String(), want) {
			t.Errorf("explicit-targets stdout = %q; want the line %q", targeted.stdout.String(), want)
		}
		f.removeGreen(t)
		guarded := f.gate(t, f.pair, nil, "--gate", "darn-write", "--guards", "./other")
		if !strings.Contains(guarded.stdout.String(), want) {
			t.Errorf("guarded explicit-targets stdout = %q; want the line %q", guarded.stdout.String(), want)
		}
	})

	f.step(t, "under dotnet a computed scope, and --card with a member glyph target, run the project of the selected test class once with its filter", func(t *testing.T) {
		f.writeDotnet(t, nil)
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		g := f.gate(t, f.pair, nil)
		f.wantArgs(t, g, scopesCircleTestsArgs)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "computed" {
			t.Errorf("tier0 run record scope form = %q; want computed", run.ScopeForm)
		}

		// The diff is empty again, so only the card's target can select the class.
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { }\n")
		f.writeCardPlan(t, "csharp", "Lib#Circle.Area")
		card := f.gate(t, f.pair, nil, "--card", "1")
		f.wantArgs(t, card, scopesCircleTestsArgs)
		if run, _ := runRecordOf(t, card.stdout.String(), 0); run.ScopeForm != "card" {
			t.Errorf("tier0 run record scope form = %q; want card", run.ScopeForm)
		}
	})

	f.step(t, "in a go hub with a dotnet tier each change and card runs the tier of its own language, and a declared input runs its tier whole", func(t *testing.T) {
		writeMixed := func(inputs map[string]string) {
			f.writeInert(t, "go", func(cfg map[string]any) {
				tiers := cfg["tiers"].(map[string]any)
				tier1 := tiers["tier1"].(map[string]any)
				delete(tier1, "covers")
				tier1["scoper"], tier1["command"] = "dotnet", "'"+os.Args[0]+"' {targets} {filter}"
				for name, pattern := range inputs {
					tiers[name].(map[string]any)["input_paths"] = []string{pattern}
				}
			})
		}
		writeMixed(nil)

		// A bare directory is a path and no import path, and each target runs the tiers of its own language alone.
		bare := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1", "lib")
		f.wantArgs(t, bare, []string{"./lib"})
		if want := "gate test: tier1 is skipped: it tests dotnet code"; !strings.Contains(bare.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", bare.stdout.String(), want)
		}
		f.wantArgs(t, f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1", "./cs/Lib"), []string{"./cs/Lib"})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1", "./gone"), []string{"./gone"}, []string{"./gone"})
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--tier", "1", "./lib"), "hold go code", "name with --tier a tier that does (tier0")
		f.removeGreen(t)

		// A tier of a language the worktree holds no code of is skipped, also under targets that hold no code.
		f.writeInert(t, "go", func(cfg map[string]any) {
			tier6 := cfg["tiers"].(map[string]any)["tier6"].(map[string]any)
			tier6["scoper"], tier6["all_targets"] = "python", "./..."
		})
		absent := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "6", "./docs")
		f.wantArgs(t, absent, []string{"./docs"})
		if want := "gate test: tier6 is skipped: it tests python code, and the worktree holds no code of that language"; !strings.Contains(absent.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", absent.stdout.String(), want)
		}
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--tier", "6", "./docs"), "the worktree holds no code", "way forward")
		writeMixed(nil)
		f.removeGreen(t)

		const circle = "namespace Lib;\n\npublic class Circle { }\n"
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1"), scopesCircleTestsArgs, scopesGuardInvocation)

		writeMixed(map[string]string{"tier0": "cs/*/*.cs"})
		input := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
		f.wantArgs(t, input, []string{"./..."}, scopesCircleTestsArgs)
		if want := "tier0 runs whole, since the change touches cs/Lib/Circle.cs, which gate.tiers.tier0.input_paths matches"; !strings.Contains(input.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", input.stdout.String(), want)
		}

		writeMixed(nil)
		f.edit(t, "cs/Lib/Circle.cs", circle)
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1"), []string{"./lib", "./user"}, scopesGuardInvocation)

		// A pass over the targets of one language names the changed file of the other, and one that ran its tier does not.
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		const untested = "no test ran for cs/Lib/Circle.cs"
		named := f.gate(t, f.pair, nil, "--guards", "./lib")
		if out := named.stdout.String(); named.exit != 0 || !strings.Contains(out, untested) || !strings.Contains(out, `run "lym gate test --tier 1"`) {
			t.Errorf("gate --guards ./lib = exit %d, stdout %q; want exit 0, %q and the call that runs tier1", named.exit, out, untested)
		}
		computed := f.gate(t, f.pair, nil, "--guards")
		f.wantArgs(t, computed, []string{"./lib", "./user"}, scopesCircleTestsArgs, scopesGuardInvocation)
		if strings.Contains(computed.stdout.String(), untested) {
			t.Errorf("stdout = %q; want it not to hold %q, since tier1 ran", computed.stdout.String(), untested)
		}
		f.edit(t, "cs/Lib/Circle.cs", circle)

		// The pass above is on this tree, so the next call needs a record of its own to run.
		f.removeGreen(t)
		writeMixed(map[string]string{"tier1": "lib/*.go"})
		f.writeCardPlan(t, "go", "lib#One")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1", "--card", "1"), []string{"./lib", "./user"}, []string{"./..."}, scopesGuardInvocation)

		writeMixed(nil)
		f.writeCardPlan(t, "csharp", "Lib#Circle.Area")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1", "--card", "1"), scopesCircleTestsArgs, scopesGuardInvocation)
	})
}

// wholeScopeSteps runs the steps of a key of scope all and those of the green record.
func (f *scopesHub) wholeScopeSteps(t *testing.T) {
	t.Helper()
	f.step(t, "a hub of three languages selects, carries and reports the same before its gate.yaml lists them and in either order of the list", func(t *testing.T) {
		f.writeInert(t, "go", func(cfg map[string]any) {
			tiers := cfg["tiers"].(map[string]any)
			tier1, tier6 := tiers["tier1"].(map[string]any), tiers["tier6"].(map[string]any)
			delete(tier1, "covers")
			tier1["scoper"], tier1["command"] = "dotnet", "'"+os.Args[0]+"' {targets} {filter}"
			tier6["scoper"], tier6["all_targets"] = "python", "./..."
		})
		old, err := os.ReadFile(f.configPath)
		if err != nil {
			t.Fatal(err)
		}
		listed, _, err := gateslot.ListLanguages(old)
		if err != nil {
			t.Fatal(err)
		}
		// The python tier needs code of its own on the merge base, or it has nothing to run at all.
		f.commitOnPrime(t, "py/calc.py", "calc = 1\n", "seed python code")
		f.commitChange(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		f.commitChange(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		configs := [][]byte{old, listed, withLanguagesReversed(t, listed)}
		write := func(config []byte) {
			t.Helper()
			if err := os.WriteFile(f.configPath, config, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		tiers := []string{"--tier", "0", "--tier", "1", "--tier", "6"}
		for _, config := range configs {
			f.removeGreen(t)
			write(config)
			g := f.gate(t, f.pair, nil, tiers...)
			f.wantArgs(t, g, []string{"./lib", "./user"}, scopesCircleTestsArgs, scopesGuardInvocation)
			if want := "the scope is empty, so tier6 runs no command"; !strings.Contains(g.stdout.String(), want) {
				t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), want)
			}

			f.removeGreen(t)
			bare := f.gate(t, f.pair, nil)
			f.wantArgs(t, bare, []string{"./lib", "./user"}, scopesCircleTestsArgs, scopesGuardInvocation)
			if want := "the change touches files of tier1, so the call runs"; !strings.Contains(bare.stdout.String(), want) {
				t.Errorf("stdout = %q; want a call that names no tier to add tier1 alone, with the line %q", bare.stdout.String(), want)
			}
		}

		// The passes recorded under the first config carry over to the others, whose tiers are the same.
		f.removeGreen(t)
		wants := [][][]string{{{"./..."}, {"./..."}, {"./..."}}, nil, nil}
		for i, config := range configs {
			write(config)
			f.wantArgs(t, f.real(t, append(slices.Clone(tiers), "--all")...), wants[i]...)
		}
	})

	f.step(t, "a pytest tier that names no scoper runs whole beside the narrowed tier of a go and of a dotnet hub", func(t *testing.T) {
		unnamed := func(cfg map[string]any) {
			tier1 := cfg["tiers"].(map[string]any)["tier1"].(map[string]any)
			delete(tier1, "covers")
			delete(tier1, "scoper")
			tier1["command"], tier1["counter"], tier1["results"] = "'"+os.Args[0]+"' {targets} {args}", "pytest", "junit"
		}
		// The stand-in writes no JUnit file, so only what each tier was handed is judged and never the exit code.
		wantWholeBeside := func(scoper string, narrowed []string) {
			t.Helper()
			g := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
			if got := g.tierArgs(t); len(got) < 2 || !slices.Equal(got[0], narrowed) || len(got[1]) == 0 || got[1][0] != "./..." {
				t.Errorf("under %s the tier invocations = %q; want tier0 over %q, then tier1 over ./...", scoper, got, narrowed)
			}
			if want := "tier1 takes no targets of the " + scoper + " row, since its counter pytest reads tests of the python row"; !strings.Contains(g.stdout.String(), want) {
				t.Errorf("under %s stdout = %q; want it to hold %q", scoper, g.stdout.String(), want)
			}
		}
		f.writeConfig(t, "go", unnamed)
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		wantWholeBeside("go", []string{"./lib", "./user"})

		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 1 }\n")
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		f.writeDotnet(t, unnamed)
		wantWholeBeside("dotnet", scopesCircleTestsArgs)
	})

	f.step(t, "a gate key's comments and pattern lints read the branch's commits from the parent merge base and name that base", func(t *testing.T) {
		f.writeGates(t, "go", func(cfg map[string]any) {
			cfg["gates"].(map[string]any)["linted"] = map[string]any{"tiers": []int{0}, "scope": "all", "lints": []string{"comments", "pattern"}}
		})
		f.commitChange(t, "PATTERN.md", strings.Repeat("x", pattern.HeadroomBytes+50))
		merged := f.commitChange(t, "lib/wrapped.go", "package lib\n\n// Wrapped comment that breaks in the\n// middle of a sentence.\nfunc Wrapped() {}\n")
		g := f.gate(t, f.pair, nil, "--gate", "linted")
		for _, want := range []string{"lib/wrapped.go:3: wrapped break", "`lym loom lint-comments --base " + f.mergeBase + "`", "cut 50 bytes", "`lym loom lint-pattern --base " + f.mergeBase + "`"} {
			if g.exit != 1 || !strings.Contains(g.stdout.String(), want) {
				t.Errorf("exit = %d, stdout %q; want exit 1 and %q", g.exit, g.stdout.String(), want)
			}
		}
		unlinted := f.gate(t, f.pair, nil, "--gate", "pr-review")
		want := "--gate \"pr-review\" lints no comments, so this call checked none; check them with `lym loom lint-comments --base " + f.mergeBase + "`"
		if unlinted.exit != 0 || !strings.Contains(unlinted.stdout.String(), want) {
			t.Errorf("exit = %d, stdout %q; want exit 0 and %q", unlinted.exit, unlinted.stdout.String(), want)
		}

		// A merge record naming a tip ahead of the local parent branch moves the base to that tip.
		location, err := lymcwd.ResolveWorktree(f.pair)
		if err != nil {
			t.Fatal(err)
		}
		recordPath := landingshed.MergeRecordPath(loomengine.LoomScratchDir(location))
		if err := landingshed.WriteMergeRecord(recordPath, landingshed.MergeRecord{MergedTip: merged}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(recordPath); err != nil {
				t.Error(err)
			}
		})
		f.commitChange(t, "lib/after.go", "package lib\n\n// Later comment that breaks in the\n// middle of a sentence.\nfunc After() {}\n")
		afterMerge := f.gate(t, f.pair, nil, "--gate", "linted")
		output := afterMerge.stdout.String()
		for _, want := range []string{"lib/after.go:3: wrapped break", "`lym loom lint-comments --base " + merged + "`"} {
			if afterMerge.exit != 1 || !strings.Contains(output, want) {
				t.Errorf("exit = %d, stdout %q; want exit 1 and %q", afterMerge.exit, output, want)
			}
		}
		if strings.Contains(output, "lib/wrapped.go:3") || strings.Contains(output, "lint pattern") {
			t.Errorf("stdout = %q; want no finding in the merged tip's own comments and overview", output)
		}
	})

	f.step(t, "in a hub of go and dotnet a key of scope all narrows each diff_only tier through its own language, and runs it whole over a source file of the other", func(t *testing.T) {
		f.writeInert(t, "go", func(cfg map[string]any) {
			tiers := cfg["tiers"].(map[string]any)
			tier1 := tiers["tier1"].(map[string]any)
			delete(tier1, "covers")
			tier1["scoper"], tier1["command"] = "dotnet", "'"+os.Args[0]+"' {targets} {filter}"
			for _, name := range []string{"tier0", "tier1"} {
				tiers[name].(map[string]any)["diff_only"] = true
			}
			cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0, 1}, "scope": "all"}}
		})
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize"), scopesLandingArgs, scopesCircleTestsArgs)

		// The pass above is on this tree, so the next call needs a record of its own to run.
		f.removeGreen(t)
		based := f.gate(t, f.pair, nil, "--gate", "finalize", "--tier0-base", f.mergeBase)
		f.wantArgs(t, based, scopesLandingArgs, scopesCircleTestsArgs)

		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { }\n")
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize"), []string{"./lib", "./user"}, []string{"./..."}, scopesGuardInvocation)
	})

	f.step(t, "a diff_only tier of a key of scope all runs over the diff from the merge base, and --tier0-base narrows tier0 beside it", func(t *testing.T) {
		f.writeConfig(t, "go", func(cfg map[string]any) {
			tier1 := cfg["tiers"].(map[string]any)["tier1"].(map[string]any)
			delete(tier1, "covers")
			tier1["diff_only"] = true
			cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0, 1}, "scope": "all"}}
		})
		// The guard step leaves out TestWatchedGuard, since no change below touches a file it watches.
		f.commitOnPrime(t, "guardpkg/g1_test.go", "//go:build tier1\n\npackage guardpkg\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuardOne(t *testing.T) {}\n\n"+
			"//lym:guard\n//lym:watch *_linux.go\nfunc TestWatchedGuard(t *testing.T) {}\n", "seed two tier1 guard tests")
		tier1Guard := []string{"./guardpkg", "-run", "^(TestGuardOne)$"}
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		g := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./...", "-skip", "^(TestWatched|TestWatchedGuard)$"}, []string{"./lib", "./user"}, tier1Guard)
		f.wantDerivation(t, g, f.mergeBase, "tier1")
		if run, _ := runRecordOf(t, g.stdout.String(), 1); run.ScopeForm != "base" {
			t.Errorf("tier1 run record scope form = %q; want base", run.ScopeForm)
		}

		base := f.commitChange(t, "other/other.go", "package other\n\nvar Changed = true\n")
		g = f.gate(t, f.pair, nil, "--gate", "finalize", "--tier0-base", base)
		f.wantArgs(t, g, []string{"./lib", "./user"}, []string{"./lib", "./other", "./user"}, scopesGuardInvocation, tier1Guard)
		f.wantDerivation(t, g, f.mergeBase, "tier1")
		f.wantDerivation(t, g, base, "tier0")
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "base" || run.GateKey != "finalize" {
			t.Errorf("tier0 run record = %+v; want the base scope of the finalize key", run)
		}
	})

	f.step(t, "under dotnet a diff_only tier of a key of scope all runs the selected test class, a high-risk change runs it whole and a low-risk one narrows every tier", func(t *testing.T) {
		// writeFinalize gives both tiers {args}, and tier1 the filter tier1Filter when it is not empty.
		writeFinalize := func(risk map[string]any, tier1Filter string) {
			f.writeDotnet(t, func(cfg map[string]any) {
				tiers := cfg["tiers"].(map[string]any)
				for _, name := range []string{"tier0", "tier1"} {
					tiers[name].(map[string]any)["command"] = "'" + os.Args[0] + "' {targets} {filter} {args}"
				}
				tier1 := tiers["tier1"].(map[string]any)
				delete(tier1, "covers")
				tier1["diff_only"] = true
				if tier1Filter != "" {
					tier1["filter"] = tier1Filter
				}
				cfg["gates"] = map[string]any{
					"finalize": map[string]any{"tiers": []int{0, 1}, "scope": "all"},
					"weave":    map[string]any{"tiers": []int{0}, "scope": "all"},
				}
				cfg["risk"] = risk
			})
		}
		writeFinalize(map[string]any{}, "")
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		g := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./..."}, scopesCircleTestsArgs)
		f.wantDerivation(t, g, f.mergeBase, "tier1")
		if run, _ := runRecordOf(t, g.stdout.String(), 1); run.ScopeForm != "base" {
			t.Errorf("tier1 run record scope form = %q; want base", run.ScopeForm)
		}

		// A tier1 filter that the one selected class, which carries no category, fails leaves tier1 nothing to run.
		skipped := "selects none of the test classes the change reaches, so tier1 runs no test"
		writeFinalize(map[string]any{}, "TestCategory=Slow")
		g = f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./..."})
		if !strings.Contains(g.stdout.String(), skipped) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), skipped)
		}

		// The call's own filter replaces tier1's in that judgement, so one selecting the class runs tier1 over it.
		g = f.gate(t, f.pair, nil, "--gate", "finalize", "--", "--filter", "FullyQualifiedName~CircleTests")
		f.wantArgs(t, g,
			[]string{"./...", "--filter", "FullyQualifiedName~CircleTests"},
			[]string{"cs/Lib.Tests/Lib.Tests.csproj", "--filter", "(FullyQualifiedName~CircleTests)&(FullyQualifiedName~Lib.Tests.CircleTests)"})
		if strings.Contains(g.stdout.String(), skipped) {
			t.Errorf("stdout = %q; want it not to hold %q", g.stdout.String(), skipped)
		}

		writeFinalize(map[string]any{"high_paths": []string{"cs/Lib/*"}}, "")
		g = f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./..."}, []string{"./..."})
		if want := "runs tier1 whole although it sets gate.tiers.<tier>.diff_only"; !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), want)
		}

		writeFinalize(map[string]any{"low_paths": []string{"cs/*/*.cs"}}, "")
		g = f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, scopesCircleTestsArgs, scopesCircleTestsArgs)
		f.wantDerivation(t, g, f.mergeBase, "tier0, tier1")

		// The low-risk move is the finalize key's alone.
		g = f.gate(t, f.pair, nil, "--gate", "weave")
		f.wantArgs(t, g, []string{"./..."})

		// A second test project naming Circle makes the same edit a shared-type change.
		// Its files sit on the merge base, since a project file in the diff would fall back to whole by itself.
		f.commitOnPrime(t, "cs/Other.Tests/Other.Tests.csproj", "<Project />\n", "seed a second test project")
		f.commitOnPrime(t, "cs/Other.Tests/ShapeTests.cs", "namespace Other.Tests;\n\n[TestFixture]\npublic class ShapeTests\n{\n    [Test]\n    public void Draw() { var circle = new Circle(); }\n}\n", "seed its test class")
		// tier1's filter selects neither project's class, so tier1 runs whole only when the shared-type rule is read first.
		writeFinalize(map[string]any{}, "TestCategory=Slow")
		g = f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./..."}, []string{"./...", "--filter", "TestCategory=Slow"})
		if want := "counts as a shared-type change"; !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), want)
		}
	})

	f.step(t, "a module the root go.mod replaces runs on a whole run of the prime, which has no parent, on a computed scope and on an explicit target, and the none scoper names it as not run", func(t *testing.T) {
		f.commitOnPrime(t, "go.mod", scopesReplacingGoMod, "replace the nested module")
		nested := filepath.Join(f.prime, "nested")
		wantCwds := func(g *runningGate, want ...string) {
			t.Helper()
			var cwds []string
			for _, record := range g.tierRecords(t) {
				cwds = append(cwds, record.Cwd)
			}
			if !slices.Equal(cwds, want) {
				t.Errorf("tier cwds = %q; want %q", cwds, want)
			}
		}

		// A dirty tree records no pass, so the stand-in go command sees the tier's invocations alone.
		f.editPrime(t, "docs/note.md", "uncommitted note\n")
		whole := f.gate(t, f.prime, nil)
		f.wantArgs(t, whole, []string{"./..."}, []string{"./..."})
		wantCwds(whole, f.prime, nested)
		if strings.Contains(whole.stdout.String(), "falls back") || strings.Contains(whole.stdout.String(), "diff scope from") {
			t.Errorf("stdout = %q; want no fallback or derivation notice, since there is no parent to diff from", whole.stdout.String())
		}

		f.edit(t, "nested/n.go", "package nested\n\nvar Changed = true\n")
		computed := f.gate(t, f.pair, nil)
		f.wantArgs(t, computed, []string{"."}, scopesGuardInvocation)
		wantCwds(computed, filepath.Join(f.pair, "nested"), f.pair)

		targets := f.gate(t, f.pair, nil, "./lib", "./nested")
		f.wantArgs(t, targets, []string{"./lib"}, []string{"."})
		wantCwds(targets, f.pair, filepath.Join(f.pair, "nested"))

		f.writeScoper(t, "none")
		unscoped := f.gate(t, f.prime, nil)
		f.wantArgs(t, unscoped, []string{"./..."})
		if want := "so they stay untested: nested;"; !strings.Contains(unscoped.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", unscoped.stdout.String(), want)
		}
	})

	f.greenCarrySteps(t)
}

// dotnetBuildSteps runs the steps of a dotnet scope's shared build.
func (f *scopesHub) dotnetBuildSteps(t *testing.T) {
	t.Helper()
	f.step(t, "a dotnet scope that selected no test class runs the build once in tier0's slots, runs no tier0 command and runs tier1 whole", func(t *testing.T) {
		f.writeDotnet(t, scopesSharedBuild)
		f.edit(t, "cs/Lib/Unused.cs", "namespace Lib;\n\npublic class Unused { public int Edge; }\n")
		g := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
		f.wantArgs(t, g, []string{"./..."})
		if got := buildRecords(t, g); len(got) != 1 || filepath.Dir(got[0].Slot) != f.pool.Dir {
			t.Errorf("build invocations = %+v; want the one build, inside a slot of %s", got, f.pool.Dir)
		}
		if !strings.Contains(g.stdout.String(), "gate test: the scope selected no test class, so tier1 runs whole") {
			t.Errorf("stdout = %q; want tier1 named as run whole", g.stdout.String())
		}
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.Discovered != 0 || run.ExitCode != 0 {
			t.Errorf("tier0 run record = %+v; want an empty pass", run)
		}
		f.requireFree(t)

		failing := startGate(t, gateRun{cwd: f.pair, args: []string{"test", "--tier", "0", "--tier", "1"}, env: []string{helperBuildExitEnv + "=3"}})
		if code := failing.wait(t); code != 3 {
			t.Errorf("exit code with a build exiting 3 = %d, stdout %q; want 3", code, failing.stdout.String())
		}
	})

	f.step(t, "an inert-only dotnet diff and an empty one run no build", func(t *testing.T) {
		f.writeDotnet(t, scopesSharedBuild)
		wantNothingRun := func(name string) {
			t.Helper()
			g := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
			if got := g.records(t); g.exit != 0 || len(got) != 0 {
				t.Errorf("%s diff: exit %d, stand-in records %+v; want no build and no tier command", name, g.exit, got)
			}
		}
		wantNothingRun("empty")
		f.edit(t, "docs/note.md", "inert note\n")
		wantNothingRun("inert-only")
	})

	f.step(t, "an empty dotnet diff with a carry: false tier that opts into the build runs the build before that tier's whole command", func(t *testing.T) {
		f.writeDotnet(t, func(cfg map[string]any) {
			scopesSharedBuild(cfg)
			cfg["tiers"].(map[string]any)["tier0"].(map[string]any)["carry"] = false
		})
		g := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
		records := g.records(t)
		if g.exit != 0 || len(records) != 2 || !records[0].Build || records[1].Build || !slices.Equal(records[1].Args, []string{"./..."}) {
			t.Errorf("gate = exit %d, stand-in records %+v; want the build, then tier0's whole command", g.exit, records)
		}
	})
}

// greenCarrySteps runs the steps of the green record that only a live rig shows, with the real go command.
func (f *scopesHub) greenCarrySteps(t *testing.T) {
	f.step(t, "a narrowed pass, an --all that runs the remainder and names both runs, and a third --all carried whole, until a new tree breaks the carry", func(t *testing.T) {
		gitkit.CommitFile(t, f.pair, "lib/lib.go", "package lib\n\nfunc One() int { return 7 }\n", "change lib")
		base := gitkit.RevParse(t, f.pair, "HEAD~1")

		diff := f.real(t, "--base", base)
		f.wantArgs(t, diff, []string{"./lib", "./user"}, scopesGuardInvocation)
		firstLog := summaryLogPath(t, diff.stdout.String(), 0)

		second := f.real(t, "--all")
		f.wantArgs(t, second, []string{"./guardpkg", "./other", "./watched"})
		if run, _ := runRecordOf(t, second.stdout.String(), 0); run.Carried || !slices.Contains(run.ReusedFrom, firstLog) {
			t.Errorf("--all record carried %v, reused_from %q; want a run of the rest that names %q", run.Carried, run.ReusedFrom, firstLog)
		}

		f.wantCarried(t, f.real(t, "--all"))

		gitkit.CommitFile(t, f.pair, "docs/note.md", "a committed note\n", "change the tree")
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
	})

	f.step(t, "a tier whose command leaves a tracked file edited records nothing, and neither does the next one, which commits the edit", func(t *testing.T) {
		f.writeConfig(t, "go", func(cfg map[string]any) {
			tiers := cfg["tiers"].(map[string]any)
			delete(tiers["tier1"].(map[string]any), "covers")
			// After tier0 only the dirty paths tell the tree from the call's start, and after tier1 only HEAD does.
			for name, change := range map[string]string{"tier0": "echo more >> docs/note.md", "tier1": "git commit -q -am more"} {
				tier := tiers[name].(map[string]any)
				tier["command"] = tier["command"].(string) + " && " + change
			}
		})
		g := f.real(t, "--tier", "0", "--tier", "1", "--all")
		f.wantArgs(t, g, []string{"./..."}, []string{"./..."})
		if entries := readGreen(f.greenPath).Entries; len(entries) != 0 {
			t.Errorf("green record = %+v; want nothing recorded for tiers that changed the worktree", entries)
		}
	})

	f.step(t, "an --all run carries over a committed inert-only change from a whole ancestor and writes the current tree's entry", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		first := f.real(t, "--all")
		f.wantArgs(t, first, []string{"./..."})
		firstLog := summaryLogPath(t, first.stdout.String(), 0)

		current := f.commitChange(t, "docs/note.md", "an inert commit\n")
		second := f.real(t, "--all")
		f.wantCarried(t, second)
		if run, _ := runRecordOf(t, second.stdout.String(), 0); !slices.Equal(run.ReusedFrom, []string{firstLog}) {
			t.Errorf("inert-carried record reused_from = %q; want the ancestor's run %q", run.ReusedFrom, firstLog)
		}
		if !slices.ContainsFunc(readGreen(f.greenPath).Entries, func(entry greenEntry) bool {
			return entry.Commit == current && entry.Whole && slices.Equal(entry.Runs, []string{firstLog})
		}) {
			t.Errorf("green record = %+v; want a whole entry for the current commit %s naming the run %s", readGreen(f.greenPath).Entries, current, firstLog)
		}

		// The entry written for the current tree carries the next call directly: removing the ancestor's leaves it alone.
		record := readGreen(f.greenPath)
		record.Entries = slices.DeleteFunc(record.Entries, func(entry greenEntry) bool { return entry.Commit != current })
		f.removeGreen(t)
		for _, entry := range record.Entries {
			if err := recordGreen(f.greenPath, entry, entry.Written); err != nil {
				t.Fatal(err)
			}
		}
		f.wantCarried(t, f.real(t, "--all"))
	})

	f.step(t, "with a replaced nested module, a nested pass carried and run is whole and serves the next diff base", func(t *testing.T) {
		f.commitChange(t, "go.mod", scopesReplacingGoMod)
		// The recorded commits lie above the merge base, so a derivation from one of them is told apart from it.
		first := f.commitChange(t, "nested/second/s.go", "package second\n")
		f.commitChange(t, "nested/n.go", "package nested\n\nvar Changed = true\n")

		narrowed := f.real(t, "--base", first)
		f.wantArgs(t, narrowed, []string{"."}, scopesGuardInvocation)

		all := f.real(t, "--all")
		f.wantArgs(t, all, []string{"./..."}, []string{"./second"})
		allCommit := gitkit.RevParse(t, f.pair, "HEAD")

		f.commitChange(t, "lib/lib.go", "package lib\n\nfunc One() int { return 9 }\n")
		computed := f.real(t)
		f.wantArgs(t, computed, []string{"./lib", "./user"}, scopesGuardInvocation)
		f.wantDerivation(t, computed, allCommit, "tier0")
	})
}

func TestGateTest_WholeScopeFailureAndObserverFlows(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "a card tier that times out stops its own invocations but not the guard step after it", func(t *testing.T) {
		g := f.gate(t, f.pair, []string{helperHoldEnv + "=1", helperUnitEnv + "=1s"}, "--card", "1")
		records := g.tierRecords(t)
		t.Cleanup(func() {
			for _, record := range records {
				_ = (&os.Process{Pid: record.Grandchild}).Kill()
			}
		})
		if got, want := g.tierArgs(t), [][]string{{"./lib", "./user"}, scopesGuardInvocation}; !reflect.DeepEqual(got, want) {
			t.Errorf("tier invocations = %q; want the first module's run alone, killed before the second starts, then the guard step: %q", got, want)
		}
		if tier, ok := gateslot.FindTierTimeout(g.stdout.String()); g.exit != 1 || !ok || tier != "tier0" {
			t.Errorf("gate = exit %d, FindTierTimeout = (%q, %v), stdout %q; want exit 1 and the tier0 timeout line", g.exit, tier, ok, g.stdout.String())
		}
		f.requireFree(t)
	})

	f.step(t, "a failing vet run is named in the failed runs and does not stop the guard step", func(t *testing.T) {
		f.edit(t, "lib/helper_test.go", "//go:build tier0\n\npackage lib\n\nfunc helper() int { return One() }\n")
		f.edit(t, "lib/use_test.go", fmt.Sprintf(scopesTier1File, "helper"))
		g := startGate(t, gateRun{cwd: f.pair, args: []string{"test", "--card", "1"}, realGo: true})
		g.exit = g.wait(t)
		output := g.stdout.String()
		if g.exit == 0 {
			t.Errorf("exit code = 0, stdout %q; want the vet run's failure", output)
		}
		if line := vetSummary(t, output); strings.Contains(line, " exit 0 ") {
			t.Errorf("vet summary line = %q; want a non-zero exit", line)
		}
		for _, want := range []string{"undefined: helper", "failed runs: vet tier1"} {
			if !strings.Contains(output, want) {
				t.Errorf("stdout = %q; want it to hold %q", output, want)
			}
		}
		if strings.Contains(output, notRunSuffix) {
			t.Errorf("stdout = %q; want no line naming the tiers a pass did not run, since the call failed", output)
		}
		_, logPath, _ := strings.Cut(vetSummary(t, output), " log ")
		if vet, _ := runRecordAt(t, logPath, 1); !slices.Equal(vet.TierList, []int{0, 1}) {
			t.Errorf("vet run record tier list = %v; want [0 1], the listed tier0 and the tier1 the edited test file brings in, without the vet run", vet.TierList)
		}
		if guard, _ := guardRunRecordOf(t, output, 0); !guard.GuardStep {
			t.Errorf("guard run record = %+v; want the guard step to have run after the failed vet", guard)
		}
		f.requireFree(t)
	})

	f.step(t, "an in-process gate tells its observer each tier it starts and ends, carried or failed", func(t *testing.T) {
		holdHeavyTree(t, gateTreeUnits)
		recordPath := filepath.Join(t.TempDir(), "standin.json")
		standInEnv := map[string]string{helperEnv: helperRoleStandIn, helperRecordEnv: recordPath}
		// writeGate declares the finalize key over gateTiers, with tier1 exiting tier1Exit.
		// With sharedBuild, tier0 opts into a build that exits buildExit.
		// Neither tier covers the other.
		writeGate := func(t *testing.T, gateTiers []int, tier1Exit string, sharedBuild bool, buildExit string) {
			t.Helper()
			f.writeConfig(t, "go", func(cfg map[string]any) {
				cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": gateTiers, "scope": "all"}}
				tiers := cfg["tiers"].(map[string]any)
				delete(tiers["tier1"].(map[string]any), "covers")
				for name, exit := range map[string]string{"tier0": "0", "tier1": tier1Exit} {
					tier := tiers[name].(map[string]any)
					env := map[string]string{helperExitEnv: exit}
					if existing, ok := tier["env"].(map[string]string); ok {
						for key, value := range existing {
							env[key] = value
						}
					}
					for key, value := range standInEnv {
						env[key] = value
					}
					tier["env"] = env
				}
				if sharedBuild {
					cfg["build"] = map[string]any{
						"command": "'" + os.Args[0] + "' sharedbuild", "timeout_min": 1,
						"env": map[string]string{helperEnv: helperRoleStandIn, helperRecordEnv: recordPath, helperBuildExitEnv: buildExit},
					}
					tiers["tier0"].(map[string]any)["shared_build"] = true
				}
			})
		}
		dirty := func(t *testing.T, content string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(f.pair, "docs", "note.md"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// runGate calls RunGate over the pair with finalize
		// and returns its exit code, the observer's calls in order and the ended records.
		runGate := func(t *testing.T) (int, []string, []gateslot.RunRecord) {
			t.Helper()
			var calls []string
			var ended []gateslot.RunRecord
			observer := TierObserver{
				Started: func(tier int) { calls = append(calls, fmt.Sprintf("start tier%d", tier)) },
				Ended: func(record gateslot.RunRecord) {
					calls = append(calls, fmt.Sprintf("end tier%d", record.Tier))
					ended = append(ended, record)
				},
			}
			var out, stderr bytes.Buffer
			code := RunGate(context.Background(), f.pair, "finalize", &out, &stderr, observer)
			f.requireFree(t)
			return code, calls, ended
		}

		writeGate(t, []int{0, 1}, "3", false, "")
		dirty(t, "an observed note\n")
		code, calls, ended := runGate(t)
		if want := []string{"start tier0", "end tier0", "start tier1", "end tier1"}; !slices.Equal(calls, want) {
			t.Errorf("observer calls = %q; want %q", calls, want)
		}
		if len(ended) != 2 || ended[0].ExitCode != 0 || ended[1].ExitCode != 3 || ended[1].Outcome != "failed" {
			t.Errorf("ended records = %+v; want tier0's exit 0 and tier1's failed exit 3", ended)
		}
		if cli := f.gate(t, f.pair, nil, "--wait", "--gate", "finalize"); code != 3 || cli.exit != code {
			t.Errorf("RunGate exit code = %d, CLI exit code = %d; want both 3, the first failing tier's", code, cli.exit)
		}

		writeGate(t, []int{0, 1}, "0", false, "")
		gitkit.CommitFile(t, f.pair, "docs/note.md", "a committed observed note\n", "commit the observed note")
		if code, _, _ := runGate(t); code != 0 {
			t.Fatalf("RunGate exit code over a clean tree = %d; want 0, which records both tiers green", code)
		}
		code, calls, ended = runGate(t)
		if want := []string{"end tier0", "end tier1"}; code != 0 || !slices.Equal(calls, want) {
			t.Errorf("second RunGate = exit %d, observer calls %q; want exit 0 and %q, every tier carried with no start", code, calls, want)
		}
		for _, record := range ended {
			if !record.Carried {
				t.Errorf("ended record %+v; want it carried", record)
			}
		}

		writeGate(t, []int{0}, "0", true, "1")
		dirty(t, "a note under a failing build\n")
		code, calls, ended = runGate(t)
		if want := []string{"start tier0", "end tier0"}; code != 1 || !slices.Equal(calls, want) {
			t.Errorf("RunGate over a failing build = exit %d, observer calls %q; want exit 1 and %q", code, calls, want)
		}
		if len(ended) != 1 || ended[0].Outcome != "failed" || ended[0].ExitCode != 1 || ended[0].BlockedBy == "" {
			t.Errorf("ended records = %+v; want tier0's blocked record, failed with the build's exit 1", ended)
		}
	})

	f.dotnetBuildSteps(t)
	f.wholeScopeSteps(t)
}
