// scopes_integration_test.go drives `lym gate test` over a hubforge hub with a task pair.
// The task pair's fabric origin record names the prime's branch as its parent.
// It covers what only a live rig shows.
// That is process starts, the real git diff and `go list`, the slots taken and freed and the run-record fields.
// It also covers the stand-in's invocation order and directory, and the refusals the live reads raise.
// The scope decisions themselves are tier0 rows of gatecore.
// Each test is one flow over one hub: its steps run one after another, and each starts from the seed with reset.
// A flow's steps share a hub, so they are not parallel with each other; the flows are parallel.

package gatecli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// scopesGuardInvocation is the guard step's call over the one guard test of the seed module.
var scopesGuardInvocation = []string{"./guardpkg", "-run", "^(TestGuard)$"}

// scopesCircleTestsArgs is the dotnet call over the test class that names the seed project's Circle.
var scopesCircleTestsArgs = []string{"cs/Lib.Tests/Lib.Tests.csproj", "--filter", "FullyQualifiedName~Lib.Tests.CircleTests"}

// scopesTier1File is a tier1-tagged test file of package lib calling the function the verb names.
const scopesTier1File = "//go:build tier1\n\npackage lib\n\nimport \"testing\"\n\nfunc TestUse(t *testing.T) { _ = %s() }\n"

// scopesReplacingGoMod is the seed module's go.mod with the nested module replaced, so the root module builds with it.
const scopesReplacingGoMod = "module example.com/scopes\n\ngo 1.21\n\nreplace example.com/scopes/nested => ./nested\n"

// scopesTreeDirs are the top-level directories of the seed module and the files a step adds.
// reset removes untracked files under them.
var scopesTreeDirs = []string{"lib", "user", "other", "guardpkg", "watched", "nested", "docs", "cs", "consumer", "tool", "heldpkg", "samename", "deep"}

// scopesConfig returns the gate.yaml of the scopes hub: tier0 over ./..., tier1 covering it, and the given scoper.
func scopesConfig(t *testing.T, scoper string) []byte {
	t.Helper()

	return scopesConfigWith(t, scoper, nil)
}

// scopesConfigWith returns the gate.yaml of the scopes hub with the given scoper, then lets mutate change the config.
func scopesConfigWith(t *testing.T, scoper string, mutate func(cfg map[string]any)) []byte {
	t.Helper()

	return scenarioConfig(t, func(cfg map[string]any) {
		cfg["scoper"] = scoper
		tiers := cfg["tiers"].(map[string]any)
		for _, name := range []string{"tier0", "tier1"} {
			tiers[name].(map[string]any)["all_targets"] = "./..."
		}
		tiers["tier1"].(map[string]any)["covers"] = []int{0}
		if mutate != nil {
			mutate(cfg)
		}
	})
}

// scopesHub is one hubforge hub seeded with the scopes module and a card plan, shared by the steps of one flow.
// The module lives on the prime's branch and the pair is fast-forwarded onto it,
// so the merge base the pair diffs from holds the module,
// and a computed scope sees only the edits a step makes.
type scopesHub struct {
	hub        *hubforge.Hub
	prime      string
	pair       string
	configPath string
	pool       *gateslot.Pool
	// plan is the one-card plan written under the pair's plan directory, which its code repository excludes.
	plan plankit.Plan
	// greenPath is the pair's green record.
	greenPath string
	// seed is the commit the prime and the pair stood on once the module was seeded.
	seed string
	// mergeBase is the commit the prime stands on, since the pair was fast-forwarded onto it.
	mergeBase string
}

// newScopesHub forges a hub with a task pair and writes the go-scoper config.
// It commits the seed module on the prime, fast-forwards the pair onto it and writes the card plan into the pair.
func newScopesHub(t *testing.T) *scopesHub {
	t.Helper()

	// The flow's steps start gate calls one after another, so the flow holds their units throughout.
	holdHeavyTree(t, gateTreeUnits)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	f := &scopesHub{
		hub:        h,
		prime:      h.PrimeWorktree(),
		pair:       h.PairCodeWorktree(hubforge.TemplatePairSlug),
		configPath: configengine.ConfigFile(h.BoardDir(), "gate"),
		pool:       hubgeom.GateSlots(h.Location),
		plan: plankit.Plan{Approved: true, Cards: []plankit.Card{{
			Number: 1,
			Slug:   "span",
			Groups: []plankit.Group{{Label: "Edit", Targets: []string{"lib/lib.go", "nested/n.go"}}},
		}}},
	}
	f.writeScoper(t, "go")

	files := map[string]string{
		"go.mod":             "module example.com/scopes\n\ngo 1.21\n",
		"lib/lib.go":         "package lib\n\nfunc One() int { return 1 }\n",
		"user/user.go":       "package user\n\nimport \"example.com/scopes/lib\"\n\nfunc Two() int { return lib.One() + 1 }\n",
		"other/other.go":     "package other\n",
		"guardpkg/g.go":      "package guardpkg\n",
		"guardpkg/g_test.go": "package guardpkg\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuard(t *testing.T) {}\n",
		"watched/w.go":       "package watched\n",
		"watched/w_test.go":  "package watched\n\nimport \"testing\"\n\n//lym:watch *_linux.go\nfunc TestWatched(t *testing.T) {}\n",
		"nested/go.mod":      "module example.com/scopes/nested\n\ngo 1.21\n",
		"nested/n.go":        "package nested\n",
		"docs/note.md":       "note\n",

		"cs/Lib/Lib.csproj":             "<Project />\n",
		"cs/Lib/Circle.cs":              "namespace Lib;\n\npublic class Circle { }\n",
		"cs/Lib/Unused.cs":              "namespace Lib;\n\npublic class Unused { }\n",
		"cs/Lib.Tests/Lib.Tests.csproj": "<Project />\n",
		"cs/Lib.Tests/CircleTests.cs":   "namespace Lib.Tests;\n\n[TestFixture]\npublic class CircleTests\n{\n    [Test]\n    public void Area() { var circle = new Circle(); }\n}\n",
		"cs/Lib.Tests/OtherTests.cs":    "namespace Lib.Tests;\n\n[TestFixture]\npublic class OtherTests\n{\n    [Test]\n    public void Run() { }\n}\n",
	}
	plankit.WriteTree(t, f.prime, files)
	gitkit.Git(t, f.prime, "add", "go.mod", "lib", "user", "other", "guardpkg", "watched", "nested", "docs", "cs")
	gitkit.Git(t, f.prime, "commit", "-q", "-m", "seed the scopes module")
	gitkit.Git(t, f.pair, "merge", "--ff-only", "-q", "main")
	f.seed = gitkit.RevParse(t, f.prime, "HEAD")
	f.mergeBase = f.seed
	f.greenPath = filepath.Join(gateslot.WaitDir(f.pair), greenFileName)
	plankit.Write(t, planparser.PlanDir(f.pair), f.plan)
	return f
}

// step runs body as a step of the flow, from the seed state reset restores.
func (f *scopesHub) step(t *testing.T, name string, body func(t *testing.T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		f.reset(t)
		body(t)
	})
}

// reset returns the hub to its seed state.
// Both worktrees are at the seed commit and clean, with no green record and the go-scoper config.
// The card plan is in the pair and none is in the prime.
func (f *scopesHub) reset(t *testing.T) {
	t.Helper()
	for _, tree := range []string{f.pair, f.prime} {
		gitkit.Git(t, tree, "reset", "-q", "--hard", f.seed)
		gitkit.Git(t, tree, append([]string{"clean", "-fdq", "--"}, scopesTreeDirs...)...)
	}
	f.mergeBase = f.seed
	f.removeGreen(t)
	f.writeScoper(t, "go")
	if err := os.RemoveAll(planparser.PlanDir(f.prime)); err != nil {
		t.Fatal(err)
	}
	plankit.Write(t, planparser.PlanDir(f.pair), f.plan)
}

// writeConfig writes the hub config with the given scoper, then lets mutate change the config.
func (f *scopesHub) writeConfig(t *testing.T, scoper string, mutate func(cfg map[string]any)) {
	t.Helper()
	if err := os.WriteFile(f.configPath, scopesConfigWith(t, scoper, mutate), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeScoper writes the hub config with the given scoper.
func (f *scopesHub) writeScoper(t *testing.T, scoper string) {
	t.Helper()
	if err := os.WriteFile(f.configPath, scopesConfig(t, scoper), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeGates writes the hub config with the given scoper and one gate key of each scope form over tier0.
// It then lets mutate change the config.
func (f *scopesHub) writeGates(t *testing.T, scoper string, mutate func(cfg map[string]any)) {
	t.Helper()
	f.writeConfig(t, scoper, func(cfg map[string]any) {
		cfg["gates"] = map[string]any{
			"finalize":   map[string]any{"tiers": []int{0}, "scope": "all"},
			"adopt":      map[string]any{"tiers": []int{0}, "scope": "all"},
			"pr-review":  map[string]any{"tiers": []int{0}, "scope": "diff"},
			"darn-write": map[string]any{"tiers": []int{0}, "scope": "own"},
			"card":       map[string]any{"tiers": []int{0}, "scope": "card"},
		}
		if mutate != nil {
			mutate(cfg)
		}
	})
}

// writeDotnet writes the hub config with the dotnet scoper and Markdown files inert.
// The stand-in command `{targets} {filter}` runs on both tiers, and mutate, when not nil, changes the config last.
func (f *scopesHub) writeDotnet(t *testing.T, mutate func(cfg map[string]any)) {
	t.Helper()
	f.writeConfig(t, "dotnet", func(cfg map[string]any) {
		cfg["inert_paths"] = []string{"*.md"}
		tiers := cfg["tiers"].(map[string]any)
		for _, name := range []string{"tier0", "tier1"} {
			tiers[name].(map[string]any)["command"] = "'" + os.Args[0] + "' {targets} {filter}"
		}
		if mutate != nil {
			mutate(cfg)
		}
	})
}

// writeInert writes the hub config with scoper and Markdown files inert, then lets mutate change the config.
func (f *scopesHub) writeInert(t *testing.T, scoper string, mutate func(cfg map[string]any)) {
	t.Helper()
	f.writeConfig(t, scoper, func(cfg map[string]any) {
		cfg["inert_paths"] = []string{"*.md"}
		if mutate != nil {
			mutate(cfg)
		}
	})
}

// writeCardPlan replaces the pair's plan with one of language whose one card targets the member Lib#Circle.Area.
func (f *scopesHub) writeCardPlan(t *testing.T, language string) {
	t.Helper()
	plan := f.plan
	plan.Language = language
	plan.Cards = []plankit.Card{{Number: 1, Slug: "span", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"Lib#Circle.Area"}}}}}
	plankit.Write(t, planparser.PlanDir(f.pair), plan)
}

// edit replaces the pair's file rel with content.
func (f *scopesHub) edit(t *testing.T, rel, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.pair, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commitOnPrime commits content to rel on the prime and fast-forwards the pair onto it,
// so the merge base the pair diffs from holds the file.
func (f *scopesHub) commitOnPrime(t *testing.T, rel, content, message string) {
	t.Helper()
	gitkit.CommitFile(t, f.prime, rel, content, message)
	gitkit.Git(t, f.pair, "merge", "--ff-only", "-q", "main")
	f.mergeBase = gitkit.RevParse(t, f.prime, "HEAD")
}

// gate runs `lym gate test args...` from cwd and returns the finished gate.
func (f *scopesHub) gate(t *testing.T, cwd string, env []string, args ...string) *runningGate {
	t.Helper()
	g := startGate(t, gateRun{cwd: cwd, args: append([]string{"test"}, args...), env: env})
	g.exit = g.wait(t)
	return g
}

// requireFree waits until no gate slot of the hub has a holder.
func (f *scopesHub) requireFree(t *testing.T) {
	t.Helper()
	eventually(t, "the slots to be free", func() bool {
		holders, err := f.pool.Holders()
		return err == nil && len(holders) == 0
	})
}

// wantArgs checks that g exited 0 and that the tier command ran with exactly the invocations in want.
func (f *scopesHub) wantArgs(t *testing.T, g *runningGate, want ...[]string) {
	t.Helper()
	if g.exit != 0 {
		t.Errorf("exit code = %d, stdout %q; want 0", g.exit, g.stdout.String())
	}
	if got := g.tierArgs(t); !reflect.DeepEqual(got, want) {
		t.Errorf("tier invocations = %q; want %q", got, want)
	}
}

// wantRefusal checks that the gate refused before any slot or tier command with text holding each of wants.
func (f *scopesHub) wantRefusal(t *testing.T, g *runningGate, wants ...string) {
	t.Helper()
	var envelope struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(g.stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("stdout %q is not a JSON envelope: %v", g.stdout.String(), err)
	}
	if g.exit != 1 || envelope.OK {
		t.Errorf("gate = exit %d, %+v; want exit 1 and ok false", g.exit, envelope)
	}
	for _, want := range wants {
		if !strings.Contains(envelope.Error, want) {
			t.Errorf("gate error = %q; want it to hold %q", envelope.Error, want)
		}
	}
	if _, err := os.Stat(g.record); err == nil {
		t.Error("a tier command ran although the gate refused")
	}
	f.requireFree(t)
}

// real runs `lym gate test args...` from the pair with the real go command, which the green record lists packages with.
func (f *scopesHub) real(t *testing.T, args ...string) *runningGate {
	t.Helper()
	g := startGate(t, gateRun{cwd: f.pair, realGo: true, args: append([]string{"test"}, args...)})
	g.exit = g.wait(t)
	return g
}

// wantCarried checks that g passed with every tier carried and ran no tier command.
// Its output must name --no-carry, so a caller learns how to run the tests again.
func (f *scopesHub) wantCarried(t *testing.T, g *runningGate) {
	t.Helper()
	out := g.stdout.String()
	if g.exit != 0 || len(g.tierArgs(t)) != 0 || !strings.Contains(out, " all carried ") || !strings.Contains(out, "--no-carry") {
		t.Errorf("gate = exit %d, tier invocations %q, stdout %q; want every tier carried and --no-carry named", g.exit, g.tierArgs(t), out)
	}
}

// commitChange commits content to rel on the pair and returns the new commit.
func (f *scopesHub) commitChange(t *testing.T, rel, content string) string {
	t.Helper()
	gitkit.CommitFile(t, f.pair, rel, content, "change "+rel)
	return gitkit.RevParse(t, f.pair, "HEAD")
}

// removeGreen deletes the pair's green record and the hub's green record when there are any.
// The hub record is shared by every worktree, so a step that left it would carry its passes into the next step.
func (f *scopesHub) removeGreen(t *testing.T) {
	t.Helper()
	hubGreenPath := filepath.Join(hubgeom.GateDir(f.hub.Location), hubGreenFileName)
	for _, path := range []string{f.greenPath, hubGreenPath} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

// wantDerivation checks that g printed the diff scope derivation line for base and tiers.
func (f *scopesHub) wantDerivation(t *testing.T, g *runningGate, base, tiers string) {
	t.Helper()
	if line := "gate test: diff scope from " + base + " for " + tiers; !strings.Contains(g.stdout.String(), line) {
		t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), line)
	}
}

// scopesSharedBuild declares the hub's build step over the stand-in and sets shared_build on tier0.
// It also clears the covers of tier1.
func scopesSharedBuild(cfg map[string]any) {
	cfg["build"] = map[string]any{"command": "'" + os.Args[0] + "' sharedbuild", "timeout_min": 1}
	tiers := cfg["tiers"].(map[string]any)
	tiers["tier0"].(map[string]any)["shared_build"] = true
	delete(tiers["tier1"].(map[string]any), "covers")
}

// vetSummary returns the summary line of tier1's vet run in output, failing the test when there is none.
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

// writeHeldTests writes the //lym:only tests of the held package and the nested module into the pair.
func (f *scopesHub) writeHeldTests(t *testing.T) {
	t.Helper()
	plankit.WriteTree(t, f.pair, map[string]string{
		"heldpkg/h.go": "package heldpkg\n",
		"heldpkg/h_test.go": "package heldpkg\n\nimport \"testing\"\n\n//lym:only upkeep\nfunc TestHeld(t *testing.T) {}\n\n" +
			"//lym:guard\n//lym:only finalize\nfunc TestLandingGuard(t *testing.T) {}\n",
		"nested/n_test.go": "package nested\n\nimport \"testing\"\n\n//lym:only upkeep\nfunc TestNestedHeld(t *testing.T) {}\n",
	})
}

// TestGateTest_ScopeFlows runs the scope forms of a gate call over the live rig, one step per family of effects.
// Each step takes a live read the scope decisions rest on: a real diff, `go list`, a plan, a parent branch or a module.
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
	})

	f.step(t, "the prime with no parent runs whole", func(t *testing.T) {
		g := f.gate(t, f.prime, nil)
		f.wantArgs(t, g, []string{"./..."})
		if strings.Contains(g.stdout.String(), "falls back") || strings.Contains(g.stdout.String(), "diff scope from") {
			t.Errorf("stdout = %q; want no fallback or derivation notice, since there is no parent to diff from", g.stdout.String())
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

	f.step(t, "a --tier0-base that is no ancestor of HEAD runs every tier whole and says so", func(t *testing.T) {
		f.writeConfig(t, "go", func(cfg map[string]any) {
			cfg["inert_paths"] = []string{"*.md"}
			delete(cfg["tiers"].(map[string]any)["tier1"].(map[string]any), "covers")
			cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0, 1}, "scope": "all"}}
		})
		unrelated := gitkit.Git(t, f.pair, "commit-tree", "HEAD^{tree}", "-m", "unrelated")
		g := f.gate(t, f.pair, nil, "--gate", "finalize", "--tier0-base", unrelated)
		f.wantArgs(t, g, []string{"./..."}, []string{"./..."})
		if line := fmt.Sprintf("the scope falls back to whole: base %s is not an ancestor of HEAD", unrelated); !strings.Contains(g.stdout.String(), line) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), line)
		}
	})

	f.step(t, "a corrupt go.mod fails `go list`: a call holds no test back, a marked key and a card with main packages are refused", func(t *testing.T) {
		f.edit(t, "go.mod", "this is not a go.mod\n")
		unlistable := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, unlistable, []string{"./..."})
		if want := "cannot list the //lym:only tests of"; !strings.Contains(unlistable.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", unlistable.stdout.String(), want)
		}
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), "cannot list the packages of", "way forward")
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--card", "1", "--main-packages"), "--main-packages", "module at .", "way forward")
	})

	f.step(t, "a --gate call skips a //lym:only test its marker does not name and says so", func(t *testing.T) {
		f.writeHeldTests(t)
		finalize := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, finalize, []string{"./...", "-skip", "^(TestHeld)$"})
		if want := `tier0 skips TestHeld, since their //lym:only markers do not name --gate "finalize"`; !strings.Contains(finalize.stdout.String(), want) {
			t.Errorf("stdout = %q; want the held line %q", finalize.stdout.String(), want)
		}
	})

	f.step(t, "a marked key runs only its marked tests, each under its file's tier and slots", func(t *testing.T) {
		f.writeHeldTests(t)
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
	})

	f.step(t, "explicit targets narrow a marked key's call, which names what it keeps and drops and says it replaces the caller's -run", func(t *testing.T) {
		f.writeHeldTests(t)
		oneTest := "lym gate test --tier <its tier> <its package> -- -run '^<its name>$'"
		narrowed := `gate test: --gate "upkeep" has scope marked, so these targets narrow it to TestHeld; no package that ./lib names holds a test marked //lym:only upkeep`
		running := f.gate(t, f.pair, nil, "--gate", "upkeep", "./heldpkg", "./lib", "--", "-run", "TestOther")
		f.wantArgs(t, running, []string{"./heldpkg", "-run", "TestOther", "-run", "^(TestHeld)$"})
		if want := narrowed + "; the guard step's -run over those names replaces the caller's -run; way forward for any other test: " + oneTest + "\n"; !strings.Contains(running.stdout.String(), want) {
			t.Errorf("stdout = %q; want the line %q", running.stdout.String(), want)
		}
	})

	f.step(t, "--card runs a card's packages and the packages that import them once per module, then the guard step in the root module", func(t *testing.T) {
		g := f.gate(t, f.pair, nil, "--card", "1")
		f.wantArgs(t, g, []string{"./lib", "./user"}, []string{"."}, scopesGuardInvocation)
		var cwds []string
		for _, record := range g.tierRecords(t) {
			cwds = append(cwds, record.Cwd)
		}
		if want := []string{f.pair, filepath.Join(f.pair, "nested"), f.pair}; !slices.Equal(cwds, want) {
			t.Errorf("tier cwds = %q; want the root module, the nested module, then the guard step in the root module: %q", cwds, want)
		}
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "card" {
			t.Errorf("tier0 run record scope form = %q; want card", run.ScopeForm)
		}
	})

	f.step(t, "--card with an unknown id, or in a worktree with no plan, is refused before any slot", func(t *testing.T) {
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--card", "9"), "1-span", "way forward")
		f.wantRefusal(t, f.gate(t, f.prime, nil, "--card", "1"), "--all", "explicit targets")
	})

	f.step(t, "--card runs tier1 over a card's package whose tier1 test file the change edits, then vets the card's packages per module, before the guard step", func(t *testing.T) {
		f.edit(t, "lib/use_test.go", fmt.Sprintf(scopesTier1File, "One"))
		g := f.gate(t, f.pair, nil, "--card", "1")
		f.wantArgs(t, g, []string{"./lib", "./user"}, []string{"."}, []string{"./lib"}, []string{"vet", "-tags", "tier1", "./lib", "./user"}, []string{"vet", "-tags", "tier1", "."}, scopesGuardInvocation)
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
		f.removeGreen(t)
		targeted := f.gate(t, f.pair, nil, "--gate", "darn-write", "./other")
		f.wantArgs(t, targeted, []string{"./other"})
		want := "gate test: the change adds or edits tier3 tests in lib that this call does not run: TestLate; way forward: lym gate test --tier 3 ./lib -- -run '^(TestLate)$'\n"
		if !strings.Contains(targeted.stdout.String(), want) {
			t.Errorf("explicit-targets stdout = %q; want the line %q", targeted.stdout.String(), want)
		}
	})

	f.step(t, "a computed scope under dotnet runs the selected test project once with its class filter", func(t *testing.T) {
		f.writeDotnet(t, nil)
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		g := f.gate(t, f.pair, nil)
		f.wantArgs(t, g, scopesCircleTestsArgs)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "computed" {
			t.Errorf("tier0 run record scope form = %q; want computed", run.ScopeForm)
		}
	})

	f.step(t, "--card under dotnet runs the project of the test class naming a card's member glyph target", func(t *testing.T) {
		f.writeDotnet(t, nil)
		f.writeCardPlan(t, "csharp")
		g := f.gate(t, f.pair, nil, "--card", "1")
		f.wantArgs(t, g, scopesCircleTestsArgs)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "card" {
			t.Errorf("tier0 run record scope form = %q; want card", run.ScopeForm)
		}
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

	f.step(t, "a diff_only tier of a key of scope all runs over the diff from the merge base, and --tier0-base narrows tier0 beside it", func(t *testing.T) {
		f.writeConfig(t, "go", func(cfg map[string]any) {
			tier1 := cfg["tiers"].(map[string]any)["tier1"].(map[string]any)
			delete(tier1, "covers")
			tier1["diff_only"] = true
			cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0, 1}, "scope": "all"}}
		})
		f.commitOnPrime(t, "guardpkg/g1_test.go", "//go:build tier1\n\npackage guardpkg\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuardOne(t *testing.T) {}\n", "seed a tier1 guard test")
		tier1Guard := []string{"./guardpkg", "-run", "^(TestGuardOne)$"}
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		g := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./..."}, []string{"./lib", "./user"}, tier1Guard)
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
					"webster":  map[string]any{"tiers": []int{0}, "scope": "all"},
				}
				cfg["risk"] = risk
			})
		}
		// No test class names Unused, so the gate.tiers.<tier>.diff_only tier1 has nothing to run.
		f.edit(t, "cs/Lib/Unused.cs", "namespace Lib;\n\npublic class Unused { public int Edge; }\n")
		writeFinalize(map[string]any{}, "")
		g := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./..."})

		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		g = f.gate(t, f.pair, nil, "--gate", "finalize")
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
		g = f.gate(t, f.pair, nil, "--gate", "webster")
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

	f.step(t, "a module the root go.mod replaces runs on a whole run, a computed scope and an explicit target", func(t *testing.T) {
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
		if err := os.WriteFile(filepath.Join(f.prime, "docs", "note.md"), []byte("uncommitted note\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		whole := f.gate(t, f.prime, nil)
		f.wantArgs(t, whole, []string{"./..."}, []string{"./..."})
		wantCwds(whole, f.prime, nested)

		f.edit(t, "nested/n.go", "package nested\n\nvar Changed = true\n")
		computed := f.gate(t, f.pair, nil)
		f.wantArgs(t, computed, []string{"."}, scopesGuardInvocation)
		wantCwds(computed, filepath.Join(f.pair, "nested"), f.pair)

		targets := f.gate(t, f.pair, nil, "./lib", "./nested")
		f.wantArgs(t, targets, []string{"./lib"}, []string{"."})
		wantCwds(targets, f.pair, filepath.Join(f.pair, "nested"))
	})

	f.step(t, "under the none scoper a whole run names the replaced nested module it does not run", func(t *testing.T) {
		f.commitOnPrime(t, "go.mod", scopesReplacingGoMod, "replace the nested module")
		f.writeScoper(t, "none")
		// A dirty tree records no pass, so the run is not carried.
		if err := os.WriteFile(filepath.Join(f.prime, "docs", "note.md"), []byte("uncommitted note\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g := f.gate(t, f.prime, nil)
		f.wantArgs(t, g, []string{"./..."})
		if want := "so they stay untested: nested;"; !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), want)
		}
	})

	f.greenCarrySteps(t)
}

// dotnetBuildSteps runs the shared build of a dotnet scope in tier0's slots and fails the call with its exit.
// An inert or empty diff runs none, and a carry: false tier that opts into it runs it first.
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
// The tier0 rows of gatecore and the green record's own tests decide the rest.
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

	f.step(t, "a tier whose command edits a tracked file and commits it before passing records nothing", func(t *testing.T) {
		f.writeConfig(t, "go", func(cfg map[string]any) {
			tier0 := cfg["tiers"].(map[string]any)["tier0"].(map[string]any)
			tier0["command"] = tier0["command"].(string) + " && echo more >> docs/note.md && git commit -q -am more"
		})
		if g := f.real(t, "--all"); g.exit != 0 {
			t.Fatalf("committing tier = exit %d, stdout %q; want a pass", g.exit, g.stdout.String())
		}
		if entries := readGreen(f.greenPath).Entries; len(entries) != 0 {
			t.Errorf("green record = %+v; want nothing recorded for a tier that changed HEAD's tree", entries)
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

// TestGateTest_FailureAndObserverFlows runs a call's live failures, its shared build and the in-process gate.
// They share one hub: a card tier that times out, a vet run that fails, a dotnet scope's shared build,
// and the observer an in-process gate tells of each tier.
func TestGateTest_FailureAndObserverFlows(t *testing.T) {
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
		// The timed-out tier stops its own invocations, but not the guard step after it.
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
		// runGate calls RunGate over the pair with finalize and returns its exit code and the observer's calls in order.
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
}
