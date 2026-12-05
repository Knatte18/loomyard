// scopes_integration_test.go drives `lym gate test` over a hubforge hub with a task pair.
// The task pair's fabric origin record names the prime's branch as its parent.
// It reaches the computed, --base, --card, --gate, //lym:only and green-carry scope forms.
// Each test is one flow over one hub: its steps run one after another, and each starts from the seed with reset.
// A flow's steps share a hub, so they are not parallel with each other; the flows are parallel.
// The steps spawn git, `go list` and the stand-in tier command.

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
func (f *scopesHub) wantCarried(t *testing.T, g *runningGate) {
	t.Helper()
	if g.exit != 0 || len(g.tierArgs(t)) != 0 || !strings.Contains(g.stdout.String(), " all carried ") {
		t.Errorf("gate = exit %d, tier invocations %q, stdout %q; want every tier carried", g.exit, g.tierArgs(t), g.stdout.String())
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

// noCarryTier1 drops tier1's covers and sets its carry to false.
func noCarryTier1(cfg map[string]any) {
	tier1 := cfg["tiers"].(map[string]any)["tier1"].(map[string]any)
	delete(tier1, "covers")
	tier1["carry"] = false
}

// wantInertEmpty checks that the gate named the inert diff and ran no command of the tiers that carry.
func wantInertEmpty(t *testing.T, g *runningGate) {
	t.Helper()
	if !strings.Contains(g.stdout.String(), "every changed file is inert, so the scope is empty") {
		t.Errorf("stdout = %q; want the inert-only diff named", g.stdout.String())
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

func TestGateTest_ComputedGoScope(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "a computed scope runs the changed package and its importer, then the guard step's group through its tier's slots", func(t *testing.T) {
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		g := f.gate(t, f.pair, nil)
		f.wantArgs(t, g, []string{"./lib", "./user"}, scopesGuardInvocation)
		listed, _ := runRecordOf(t, g.stdout.String(), 0)
		guard, _ := guardRunRecordOf(t, g.stdout.String(), 0)
		if listed.ScopeForm != "computed" || listed.Slug != hubforge.TemplatePairSlug || !slices.Equal(listed.TierList, []int{0}) {
			t.Errorf("tier0 run record = %+v; want the computed scope of the pair's slug and the tier list [0]", listed)
		}
		if !guard.GuardStep || guard.Tier != 0 || guard.Slots != 1 || guard.ScopeForm != "guard" {
			t.Errorf("guard step run record = %+v; want the guard group of tier0, whose guard test sits in an untagged file, holding tier0's one slot", guard)
		}
		if strings.Contains(g.stdout.String(), notRunSuffix) {
			t.Errorf("stdout = %q; want no line naming the tiers a pass did not run, which only the card scope form prints", g.stdout.String())
		}
		f.requireFree(t)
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

	f.step(t, "a //lym:watch test of an impacted package is skipped when the diff touches no file its pattern names, and runs when the diff adds one", func(t *testing.T) {
		f.edit(t, "watched/w.go", "package watched\n\nvar Changed = true\n")
		f.wantArgs(t, f.gate(t, f.pair, nil), []string{"./watched", "-skip", "^(TestWatched)$"}, scopesGuardInvocation)

		f.edit(t, "watched/x_linux.go", "package watched\n")
		f.wantArgs(t, f.gate(t, f.pair, nil), []string{"./watched"}, scopesGuardInvocation)
	})

	f.step(t, "an impacted package's guard runs in the guard step unless a listed tier is or covers its tier", func(t *testing.T) {
		plankit.WriteTree(t, f.pair, map[string]string{
			"consumer/c.go":      "package consumer\n\nimport \"example.com/scopes/lib\"\n\nvar One = lib.One\n",
			"consumer/c_test.go": "//go:build tier1\n\npackage consumer\n\nimport \"testing\"\n\n//lym:guard\nfunc TestConsumerGuard(t *testing.T) {}\n",
		})
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 3 }\n")
		scoped := []string{"./consumer", "./lib", "./user"}

		f.wantArgs(t, f.gate(t, f.pair, nil), scoped, scopesGuardInvocation, []string{"./consumer", "-run", "^(TestConsumerGuard)$"})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--tier", "1"), scoped, scopesGuardInvocation)
	})

	f.step(t, "the prime with no parent runs whole", func(t *testing.T) {
		g := f.gate(t, f.prime, nil)
		f.wantArgs(t, g, []string{"./..."})
		if strings.Contains(g.stdout.String(), "falls back") || strings.Contains(g.stdout.String(), "diff scope from") {
			t.Errorf("stdout = %q; want no fallback or derivation notice, since there is no parent to diff from", g.stdout.String())
		}
	})

	f.step(t, "a misplaced guard marker refuses a computed call before any slot with its file and line", func(t *testing.T) {
		f.edit(t, "other/o_test.go", "package other\n\n//lym:guard\nfunc helper() {}\n")
		f.wantRefusal(t, f.gate(t, f.pair, nil), "other/o_test.go:3", "way forward")
	})

	f.step(t, "under the none scoper every scope form takes all_targets", func(t *testing.T) {
		f.writeScoper(t, "none")
		base := gitkit.RevParse(t, f.pair, "HEAD")

		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 3 }\n")
		f.wantArgs(t, f.gate(t, f.pair, nil), []string{"./..."})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--card", "1"), []string{"./..."})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--base", base), []string{"./..."})
	})
}

func TestGateTest_InertScopes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "an untracked non-inert file beside an inert change keeps the go scope as it is derived", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		f.edit(t, "docs/note.md", "inert note\n")
		f.edit(t, "other/added.go", "package other\n\nvar Added = 1\n")
		g := f.gate(t, f.pair, nil)
		f.wantArgs(t, g, []string{"./other"}, scopesGuardInvocation)
		if strings.Contains(g.stdout.String(), "every changed file is inert") {
			t.Errorf("stdout = %q; want the diff not held inert", g.stdout.String())
		}
	})

	f.step(t, "an inert-only diff under go runs no listed tier's command and still runs the guard step, and a carry: false tier beside it runs whole", func(t *testing.T) {
		f.writeInert(t, "go", noCarryTier1)
		f.edit(t, "docs/note.md", "inert note\n")
		g := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
		f.wantArgs(t, g, []string{"./..."}, scopesGuardInvocation)
		wantInertEmpty(t, g)
		if !strings.Contains(g.stdout.String(), "the scope is empty, so tier0 runs no command") {
			t.Errorf("stdout = %q; want tier0 to run no command", g.stdout.String())
		}
	})

	f.step(t, "an inert-only diff under none plans no guard step, and a carry: false tier beside it runs whole", func(t *testing.T) {
		f.writeInert(t, "none", noCarryTier1)
		f.edit(t, "docs/note.md", "inert note\n")
		g := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
		f.wantArgs(t, g, []string{"./..."})
		wantInertEmpty(t, g)
	})

	f.step(t, "an inert-only diff under dotnet runs no listed tier's command, and a carry: false tier beside it runs whole", func(t *testing.T) {
		f.writeDotnet(t, noCarryTier1)
		f.edit(t, "docs/note.md", "inert note\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1"), []string{"./..."})
	})

	f.step(t, "under the none scoper a Markdown-only diff runs the listed tiers whole, skipping a covered one", func(t *testing.T) {
		f.writeScoper(t, "none")
		f.edit(t, "docs/note.md", "another note\n")
		g := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
		f.wantArgs(t, g, []string{"./..."})
		if !strings.Contains(g.stdout.String(), "tier0 is covered by tier1") {
			t.Errorf("stdout = %q; want tier0 named as covered", g.stdout.String())
		}
	})

	f.step(t, "a key of scope all over an inert-only diff from the parent branch runs no tier's command", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		f.edit(t, "docs/note.md", "inert note for finalize\n")
		g := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, g)
		if out := g.stdout.String(); !strings.Contains(out, `scope all of --gate "finalize": every file changed since`) || !strings.Contains(out, "the scope is empty, so tier0 runs no command") {
			t.Errorf("stdout = %q; want the inert-only diff named and tier0 running no command", out)
		}
	})

	f.step(t, "a key of scope all runs whole over an inert-only edit in the prime, which has no parent branch", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		note := filepath.Join(f.prime, "docs", "note.md")
		if err := os.WriteFile(note, []byte("inert note edited in the prime\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g := f.gate(t, f.prime, nil, "--gate", "finalize")
		f.wantArgs(t, g, []string{"./..."})
		if strings.Contains(g.stdout.String(), "the scope is empty") {
			t.Errorf("stdout = %q; want no empty-scope line, since the prime has no parent branch to diff from", g.stdout.String())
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
	})
}

func TestGateTest_DotnetBuildStep(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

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

func TestGateTest_DotnetScopes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "a computed scope under dotnet runs the selected test project once with its class filter", func(t *testing.T) {
		f.writeDotnet(t, nil)
		f.edit(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Radius; }\n")
		g := f.gate(t, f.pair, nil)
		f.wantArgs(t, g, scopesCircleTestsArgs)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "computed" {
			t.Errorf("tier0 run record scope form = %q; want computed", run.ScopeForm)
		}
	})

	f.step(t, "a project file change under dotnet falls back to whole, naming the path", func(t *testing.T) {
		f.writeDotnet(t, nil)
		f.edit(t, "cs/Lib/Lib.csproj", "<Project Sdk=\"Microsoft.NET.Sdk\" />\n")
		g := f.gate(t, f.pair, nil)
		f.wantArgs(t, g, []string{"./..."})
		if !strings.Contains(g.stdout.String(), "falls back to whole: cs/Lib/Lib.csproj is neither inert nor a .cs file") {
			t.Errorf("stdout = %q; want the fallback and its reason", g.stdout.String())
		}
	})

	f.step(t, "--card under dotnet runs the project of the test class naming a card's member glyph target, and --main-packages adds nothing", func(t *testing.T) {
		f.writeDotnet(t, nil)
		f.writeCardPlan(t, "csharp")
		g := f.gate(t, f.pair, nil, "--card", "1")
		f.wantArgs(t, g, scopesCircleTestsArgs)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "card" {
			t.Errorf("tier0 run record scope form = %q; want card", run.ScopeForm)
		}
		f.wantArgs(t, f.gate(t, f.pair, nil, "--card", "1", "--main-packages"), scopesCircleTestsArgs)
	})

	f.step(t, "--card under dotnet names a selected project that a tier0 command without {targets} does not reach, and still exits 0", func(t *testing.T) {
		f.writeDotnet(t, func(cfg map[string]any) {
			tiers := cfg["tiers"].(map[string]any)
			tiers["tier0"].(map[string]any)["command"] = "'" + os.Args[0] + "' cs/Other/Other.csproj {filter}"
		})
		f.writeCardPlan(t, "csharp")
		g := f.gate(t, f.pair, nil, "--card", "1")
		if g.exit != 0 {
			t.Errorf("exit code = %d, stdout %q; want 0, since the line is output only", g.exit, g.stdout.String())
		}
		want := "gate test: the scope selected tests in cs/Lib.Tests/Lib.Tests.csproj, and no tier this call runs reaches that project, so this pass is not green for it; way forward: run \"lym gate test --tier 1 cs/Lib.Tests/Lib.Tests.csproj\""
		if !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), want)
		}
	})

	f.step(t, "--card under dotnet with a go plan runs whole, naming the reason", func(t *testing.T) {
		f.writeDotnet(t, nil)
		f.writeCardPlan(t, "go")
		g := f.gate(t, f.pair, nil, "--card", "1")
		f.wantArgs(t, g, []string{"./..."})
		want := `gate test: the scope falls back to whole: the plan's language "go" seeds no C# targets from its cards`
		if !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), want)
		}
	})

	f.step(t, "a narrowed dotnet pass records nothing, a --all run records the tier whole, and two vstest tiers then carry", func(t *testing.T) {
		const project = "cs/Lib.Tests/Lib.Tests.csproj"
		f.writeDotnet(t, func(cfg map[string]any) {
			tiers := cfg["tiers"].(map[string]any)
			for _, name := range []string{"tier0", "tier1"} {
				tier := tiers[name].(map[string]any)
				tier["all_targets"] = project
				tier["counter"] = "vstest"
			}
			delete(tiers["tier1"].(map[string]any), "covers")
		})

		base := gitkit.RevParse(t, f.pair, "HEAD")
		f.commitChange(t, "cs/Lib/Circle.cs", "namespace Lib;\n\npublic class Circle { public int Edge; }\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--base", base), scopesCircleTestsArgs)
		if entries := readGreen(f.greenPath).Entries; len(entries) != 0 {
			t.Errorf("green record = %+v; want nothing recorded for a narrowed project run", entries)
		}

		f.wantArgs(t, f.gate(t, f.pair, nil, "--all"), []string{project})
		first := f.gate(t, f.pair, nil, "--all", "--tier", "0", "--tier", "1")
		f.wantArgs(t, first, []string{project})
		f.wantCarried(t, f.gate(t, f.pair, nil, "--all", "--tier", "0", "--tier", "1"))
	})
}

func TestGateTest_DiffBaseDerivation(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "--diff runs a key of scope all over the diff from the merge base and is refused beside a key of scope diff", func(t *testing.T) {
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
		g := f.gate(t, f.pair, nil, "--gate", "finalize", "--diff")
		f.wantArgs(t, g, []string{"./lib", "./user"}, scopesGuardInvocation)
		f.wantDerivation(t, g, f.mergeBase, "tier0")
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "computed" || run.GateKey != "finalize" {
			t.Errorf("tier0 run record = %+v; want the computed scope of the finalize key", run)
		}
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "pr-review", "--diff"), `--gate "pr-review" has scope diff`, "way forward")
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "pr-review", "--tier0-base", f.mergeBase), `--gate "pr-review" has scope diff`, "way forward")
	})

	f.step(t, "a gate key's comments lint reads the branch's committed comments from the parent merge base and names that base", func(t *testing.T) {
		f.writeGates(t, "go", func(cfg map[string]any) {
			cfg["gates"].(map[string]any)["linted"] = map[string]any{"tiers": []int{0}, "scope": "all", "lints": []string{"comments"}}
		})
		merged := f.commitChange(t, "lib/wrapped.go", "package lib\n\n// Wrapped comment that breaks in the\n// middle of a sentence.\nfunc Wrapped() {}\n")
		g := f.gate(t, f.pair, nil, "--gate", "linted")
		for _, want := range []string{"lib/wrapped.go:3: wrapped break", "`lym loom lint-comments --base " + f.mergeBase + "`"} {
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
		if strings.Contains(output, "lib/wrapped.go:3") {
			t.Errorf("stdout = %q; want no finding in the merged tip's own comments", output)
		}
	})

	f.step(t, "--base runs the packages the diff from that revision reaches, then the guard step", func(t *testing.T) {
		base := gitkit.RevParse(t, f.pair, "HEAD")
		f.edit(t, "user/user.go", "package user\n\nimport \"example.com/scopes/lib\"\n\nfunc Two() int { return lib.One() + 2 }\n")
		g := f.gate(t, f.pair, nil, "--base", base)
		f.wantArgs(t, g, []string{"./user"}, scopesGuardInvocation)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "base" {
			t.Errorf("tier0 run record scope form = %q; want base", run.ScopeForm)
		}
	})

	f.step(t, "a diff run diffs from the newest whole-green ancestor, else from the parent merge base", func(t *testing.T) {
		f.commitChange(t, "other/other.go", "package other\n\nvar Seen = 1\n")
		g := f.gate(t, f.pair, nil)
		f.wantDerivation(t, g, f.mergeBase, "tier0")

		green := f.commitChange(t, "other/other.go", "package other\n\nvar Seen = 2\n")
		if whole := f.gate(t, f.pair, nil, "--all"); whole.exit != 0 {
			t.Fatalf("--all = exit %d, stdout %q; want a pass that records tier0 whole-green", whole.exit, whole.stdout.String())
		}
		f.commitChange(t, "lib/lib.go", "package lib\n\nfunc One() int { return 8 }\n")
		g = f.gate(t, f.pair, nil)
		f.wantDerivation(t, g, green, "tier0")
		f.wantArgs(t, g, []string{"./lib", "./user"}, scopesGuardInvocation)
	})

	f.step(t, "a dirty worktree diffs from the parent merge base although the record holds a whole-green ancestor", func(t *testing.T) {
		f.commitChange(t, "other/other.go", "package other\n\nvar Seen = 1\n")
		if whole := f.gate(t, f.pair, nil, "--all"); whole.exit != 0 {
			t.Fatalf("--all = exit %d, stdout %q; want a pass that records tier0 whole-green", whole.exit, whole.stdout.String())
		}
		f.commitChange(t, "lib/lib.go", "package lib\n\nfunc One() int { return 9 }\n")
		f.edit(t, "docs/note.md", "a dirtying note\n")
		f.wantDerivation(t, f.gate(t, f.pair, nil), f.mergeBase, "tier0")
	})

	f.step(t, "tiers on one base share one derivation line and tiers on different bases print one each", func(t *testing.T) {
		f.writeConfig(t, "go", func(cfg map[string]any) {
			delete(cfg["tiers"].(map[string]any)["tier1"].(map[string]any), "covers")
		})

		shared := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
		f.wantDerivation(t, shared, f.mergeBase, "tier0, tier1")
		if count := strings.Count(shared.stdout.String(), "gate test: diff scope from"); count != 1 {
			t.Errorf("derivation lines = %d in stdout %q; want 1", count, shared.stdout.String())
		}

		f.removeGreen(t)
		green := f.commitChange(t, "other/other.go", "package other\n\nvar Seen = 3\n")
		if whole := f.gate(t, f.pair, nil, "--tier", "0", "--all"); whole.exit != 0 {
			t.Fatalf("--tier 0 --all = exit %d, stdout %q; want a pass that records tier0 whole-green", whole.exit, whole.stdout.String())
		}
		f.commitChange(t, "other/other.go", "package other\n\nvar Seen = 4\n")
		split := f.gate(t, f.pair, nil, "--tier", "0", "--tier", "1")
		f.wantDerivation(t, split, green, "tier0")
		f.wantDerivation(t, split, f.mergeBase, "tier1")
		if count := strings.Count(split.stdout.String(), "gate test: diff scope from"); count != 2 {
			t.Errorf("derivation lines = %d in stdout %q; want 2", count, split.stdout.String())
		}
	})
}

func TestGateTest_Tier0BaseNarrowing(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)
	afterCommit := func(rel, content string) func(*testing.T, *scopesHub) string {
		return func(t *testing.T, f *scopesHub) string {
			base := f.commitChange(t, "lib/lib.go", "package lib\n\nfunc One() int { return 2 }\n")
			f.edit(t, rel, content)
			return base
		}
	}
	otherEdit := afterCommit("other/other.go", "package other\n\nvar Changed = true\n")
	whole := [][]string{{"./..."}, {"./..."}}
	tests := []struct {
		name        string
		scoper      string
		tier1Covers bool
		// prepare edits the pair and returns the --tier0-base revision.
		prepare func(*testing.T, *scopesHub) string
		want    [][]string
		// line is a stderr line the call prints, with %s standing for the revision; empty wants no derivation line.
		line string
		// wantBaseRecord checks tier0's run record for the base scope form of the finalize key.
		wantBaseRecord bool
	}{
		{
			name: "tier0 of a key of scope all runs over the diff from the revision and the key's other tiers whole", scoper: "go",
			prepare: otherEdit, want: [][]string{{"./other"}, {"./..."}, scopesGuardInvocation},
			line: "gate test: diff scope from %s for tier0", wantBaseRecord: true,
		},
		{name: "no kept tier is tier0", scoper: "go", tier1Covers: true, prepare: otherEdit, want: [][]string{{"./..."}}},
		{name: "a scoper other than go", scoper: "none", prepare: otherEdit, want: whole},
		{
			name: "an inert-only diff from the revision", scoper: "go",
			prepare: afterCommit("docs/note.md", "inert note\n"),
			want:    [][]string{{"./..."}, scopesGuardInvocation},
			line:    "gate test: diff scope from %s for tier0: every changed file is inert, so the scope is empty",
		},
		{
			name: "an inert-only diff from the merge base", scoper: "go",
			prepare: func(t *testing.T, f *scopesHub) string {
				f.edit(t, "docs/note.md", "inert note\n")
				return f.mergeBase
			},
			line: "every file changed since %s is inert, so the scope is empty",
		},
		{
			name: "a revision that is no ancestor of HEAD", scoper: "go",
			prepare: func(t *testing.T, f *scopesHub) string {
				return gitkit.Git(t, f.pair, "commit-tree", "HEAD^{tree}", "-m", "unrelated")
			},
			want: whole,
			line: "the scope falls back to whole: base %s is not an ancestor of HEAD",
		},
	}
	for _, tt := range tests {
		f.step(t, "--tier0-base narrows tier0 only where there is a set to narrow it to: "+tt.name, func(t *testing.T) {
			f.writeConfig(t, tt.scoper, func(cfg map[string]any) {
				cfg["inert_paths"] = []string{"*.md"}
				if !tt.tier1Covers {
					delete(cfg["tiers"].(map[string]any)["tier1"].(map[string]any), "covers")
				}
				cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0, 1}, "scope": "all"}}
			})
			base := tt.prepare(t, f)
			g := f.gate(t, f.pair, nil, "--gate", "finalize", "--tier0-base", base)
			f.wantArgs(t, g, tt.want...)
			output := g.stdout.String()
			if tt.line == "" {
				if strings.Contains(output, "diff scope from") {
					t.Errorf("stdout = %q; want no derivation line", output)
				}
			} else if line := fmt.Sprintf(tt.line, base); !strings.Contains(output, line) {
				t.Errorf("stdout = %q; want it to hold %q", output, line)
			}
			if tt.wantBaseRecord {
				if run, _ := runRecordOf(t, output, 0); run.ScopeForm != "base" || run.GateKey != "finalize" {
					t.Errorf("tier0 run record = %+v; want the base scope of the finalize key", run)
				}
			}
		})
	}

	f.step(t, "a diff_only tier of a key of scope all runs over the diff from the merge base and the key's other tiers whole", func(t *testing.T) {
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
	})
}

func TestGateTest_CardScope(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "--card with an unknown id is refused before any slot naming the plan's ids under every scoper", func(t *testing.T) {
		for _, scoper := range []string{"go", "none", "dotnet"} {
			f.writeScoper(t, scoper)
			f.wantRefusal(t, f.gate(t, f.pair, nil, "--card", "9"), "1-span", "way forward")
		}
	})

	f.step(t, "--card in a worktree with no plan is refused naming --all", func(t *testing.T) {
		f.wantRefusal(t, f.gate(t, f.prime, nil, "--card", "1"), "--all", "explicit targets")
	})

	f.step(t, "--gate with scope card and no --card is refused naming the key and the way forward", func(t *testing.T) {
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "card"), `"card"`, "--card <id>", "way forward")
	})

	f.step(t, "--card runs a card's packages and the packages that import them once per module, then the guard step over the guard tests outside them", func(t *testing.T) {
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

	f.step(t, "--card runs a dependent package's guard in the guard step unless a listed tier is or covers its tier", func(t *testing.T) {
		plankit.WriteTree(t, f.pair, map[string]string{
			"consumer/c.go":      "package consumer\n\nimport \"example.com/scopes/lib\"\n\nvar One = lib.One\n",
			"consumer/c_test.go": "//go:build tier1\n\npackage consumer\n\nimport \"testing\"\n\n//lym:guard\nfunc TestConsumerGuard(t *testing.T) {}\n",
			// The listed tier0, and tier1 which covers it, both run this one, so the guard step never names it.
			"consumer/c0_test.go": "package consumer\n\nimport \"testing\"\n\n//lym:guard\nfunc TestConsumerTierZeroGuard(t *testing.T) {}\n",
		})
		scoped := []string{"./lib", "./consumer", "./user"}

		// The change edits the consumer's tier1 test file, so tier1 runs over the consumer beside the listed tier0.
		f.wantArgs(t, f.gate(t, f.pair, nil, "--card", "1"),
			scoped, []string{"."}, []string{"./consumer"},
			append([]string{"vet", "-tags", "tier1"}, scoped...), []string{"vet", "-tags", "tier1", "."},
			scopesGuardInvocation)
		f.wantArgs(t, f.gate(t, f.pair, nil, "--card", "1", "--tier", "1"), scoped, []string{"."}, scopesGuardInvocation)
	})

	f.step(t, "--gate batch runs tier1 over the cards' and main packages alone, with their own watch skip, and its guard step takes a dependent's tier1 guard, unless tier1 covers tier0; --gate card runs every tier over the cards' packages alone and the guard tests of its tiers", func(t *testing.T) {
		// A watched test runs when its own file changed, so this file sits at the merge base.
		f.commitOnPrime(t, "consumer/c0_test.go",
			"package consumer\n\nimport \"testing\"\n\n//lym:guard\nfunc TestConsumerTierZeroGuard(t *testing.T) {}\n\n"+
				"//lym:watch *_linux.go\nfunc TestConsumerWatched(t *testing.T) {}\n",
			"add the consumer tests")
		plankit.WriteTree(t, f.pair, map[string]string{
			"consumer/c.go":      "package consumer\n\nimport \"example.com/scopes/lib\"\n\nvar One = lib.One\n",
			"consumer/c_test.go": "//go:build tier1\n\npackage consumer\n\nimport \"testing\"\n\n//lym:guard\nfunc TestConsumerGuard(t *testing.T) {}\n",
			"tool/main.go":       "package main\n\nfunc main() {}\n",
		})
		writeCardKeys := func(tier1CoversTier0 bool) {
			t.Helper()
			f.writeConfig(t, "go", func(cfg map[string]any) {
				if !tier1CoversTier0 {
					delete(cfg["tiers"].(map[string]any)["tier1"].(map[string]any), "covers")
				}
				cfg["gates"] = map[string]any{
					"batch": map[string]any{"tiers": []int{0, 1}, "scope": "card"},
					"card":  map[string]any{"tiers": []int{0, 1}, "scope": "card"},
				}
			})
		}
		scoped := []string{"./lib", "./consumer", "./user", "-skip", "^(TestConsumerWatched)$"}
		nested := []string{".", "-skip", "^(TestConsumerWatched)$"}
		scopedWithMain := []string{"./lib", "./consumer", "./user", "./tool", "-skip", "^(TestConsumerWatched)$"}

		writeCardKeys(false)
		batch := f.gate(t, f.pair, nil, "--gate", "batch", "--card", "1", "--main-packages")
		f.wantArgs(t, batch, scopedWithMain, nested, []string{"./lib", "./tool"}, []string{"."}, scopesGuardInvocation, []string{"./consumer", "-run", "^(TestConsumerGuard)$"})
		if want := "gate test: --gate batch runs tier1 over the cards' packages alone, not the packages that depend on them"; !strings.Contains(batch.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", batch.stdout.String(), want)
		}
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "card", "--card", "1"), []string{"./lib"}, []string{"."}, []string{"./lib"}, []string{"."},
			[]string{"./consumer", "./guardpkg", "-run", "^(TestConsumerTierZeroGuard|TestGuard)$"}, []string{"./consumer", "-run", "^(TestConsumerGuard)$"})

		writeCardKeys(true)
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "batch", "--card", "1"), scoped, nested, scopesGuardInvocation)
		// The kept tier1 covers tier0, so the guard step takes the guard tests of both.
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 4 }\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "card", "--card", "1"), []string{"./lib"}, []string{"."},
			[]string{"./consumer", "./guardpkg", "-run", "^(TestConsumerTierZeroGuard|TestGuard)$"}, []string{"./consumer", "-run", "^(TestConsumerGuard)$"})
	})

	f.step(t, "--card skips a //lym:watch test of a card's package that no change since the parent merge base concerns, and runs it once one does or with no parent branch", func(t *testing.T) {
		watchedPlan := f.plan
		watchedPlan.Cards = []plankit.Card{{Number: 1, Slug: "span", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"watched/w.go"}}}}}
		plankit.Write(t, planparser.PlanDir(f.pair), watchedPlan)
		f.wantArgs(t, f.gate(t, f.pair, nil, "--card", "1"), []string{"./watched", "-skip", "^(TestWatched)$"}, scopesGuardInvocation)

		f.edit(t, "watched/x_linux.go", "package watched\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--card", "1"), []string{"./watched"}, scopesGuardInvocation)

		plankit.Write(t, planparser.PlanDir(f.prime), watchedPlan)
		// The prime stands on the tree the pair's first call passed, whose guard step the hub record would carry.
		f.removeGreen(t)
		f.wantArgs(t, f.gate(t, f.prime, nil, "--card", "1"), []string{"./watched"}, scopesGuardInvocation)
	})

	f.step(t, "--card runs tier1 over a card's package whose tier1 test file the change edits, then vets the card's packages per module under tier1's tag, before the guard step, and under --gate card too", func(t *testing.T) {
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
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "card", "--card", "1"), []string{"./lib"}, []string{"."}, []string{"./lib"}, []string{"vet", "-tags", "tier1", "./lib"}, []string{"vet", "-tags", "tier1", "."}, scopesGuardInvocation)
		f.requireFree(t)
	})

	f.step(t, "--gate card runs the cards' packages alone and the guard tests of its own tiers, says so and records the key; --guards adds a higher tier's", func(t *testing.T) {
		f.edit(t, "guardpkg/g1_test.go", "//go:build tier1\n\npackage guardpkg\n\nimport \"testing\"\n\n//lym:guard\nfunc TestTierOneGuard(t *testing.T) {}\n")
		g := f.gate(t, f.pair, nil, "--gate", "card", "--card", "1")
		f.wantArgs(t, g, []string{"./lib"}, []string{"."}, scopesGuardInvocation)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "card" || run.GateKey != "card" {
			t.Errorf("tier0 run record = %+v; want the card scope form and gate key card", run)
		}
		if want := "gate test: --gate card runs the cards' packages alone and the guard tests of tier0; --gate batch runs the packages that depend on them and every guard test\n"; !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want the line %q", g.stdout.String(), want)
		}
		if want := "gate test: tier1, tier2, tier3, tier5, tier6, tier7" + notRunSuffix + "\n"; !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want the line naming every declared tier the pass did not run, %q", g.stdout.String(), want)
		}
		// A tree of its own, so the previous green run is not carried over it.
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 4 }\n")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "card", "--card", "1", "--guards"), []string{"./lib"}, []string{"."}, scopesGuardInvocation, []string{"./guardpkg", "-run", "^(TestTierOneGuard)$"})
	})

	f.step(t, "--card with --main-packages adds the module's main packages to the card's packages, nothing under none, and is refused naming the module when go list fails", func(t *testing.T) {
		plankit.WriteTree(t, f.pair, map[string]string{"tool/main.go": "package main\n\nfunc main() {}\n"})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--card", "1", "--main-packages"), []string{"./lib", "./user", "./tool"}, []string{"."}, scopesGuardInvocation)

		f.writeScoper(t, "none")
		f.wantArgs(t, f.gate(t, f.pair, nil, "--card", "1", "--main-packages"), []string{"./..."})
		f.writeScoper(t, "go")

		f.edit(t, "go.mod", "this is not a go.mod\n")
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--card", "1", "--main-packages"), "--main-packages", "module at .", "way forward")
	})

	f.step(t, "a passing --card call leaves a tier a listed tier covers out of the tiers it did not run", func(t *testing.T) {
		f.edit(t, "docs/note.md", "a dirtying note\n")
		g := f.gate(t, f.pair, nil, "--card", "1", "--tier", "1")
		if want := "gate test: tier2, tier3, tier5, tier6, tier7" + notRunSuffix + "\n"; g.exit != 0 || !strings.Contains(g.stdout.String(), want) {
			t.Errorf("gate = exit %d, stdout %q; want exit 0 and the line %q, without tier0, which tier1 covers", g.exit, g.stdout.String(), want)
		}
	})
}

func TestGateTest_GateKeyScopes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "--gate with scope all runs every tier whole, ignoring --card ids", func(t *testing.T) {
		f.writeGates(t, "go", nil)
		for i, key := range []string{"finalize", "adopt"} {
			// Each key's run is over a tree of its own, so the previous green run is not carried over it.
			f.edit(t, "lib/lib.go", fmt.Sprintf("package lib\n\nfunc One() int { return %d }\n", 4+10*i))
			g := f.gate(t, f.pair, nil, "--gate", key, "--card", "1")
			f.wantArgs(t, g, []string{"./..."})
			if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "all" || run.GateKey != key {
				t.Errorf("tier0 run record = %+v; want the all scope form and gate key %s", run, key)
			}
		}
	})

	f.step(t, "--gate with scope diff runs the computed scope, the changed package alone inside the low-risk paths, and runs whole on a whole fallback and under the none scoper", func(t *testing.T) {
		f.writeGates(t, "go", nil)
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 5 }\n")
		g := f.gate(t, f.pair, nil, "--gate", "pr-review")
		f.wantArgs(t, g, []string{"./lib", "./user"}, scopesGuardInvocation)
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "computed" || run.GateKey != "pr-review" {
			t.Errorf("tier0 run record = %+v; want the computed scope form and gate key pr-review", run)
		}

		f.writeGates(t, "go", func(cfg map[string]any) { cfg["risk"] = map[string]any{"low_paths": []string{"lib/*"}} })
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 9 }\n")
		low := f.gate(t, f.pair, nil, "--gate", "pr-review")
		f.wantArgs(t, low, []string{"./lib"}, scopesGuardInvocation)
		if line := "gate test: the change stays inside the paths gate.risk.low_paths names, so --gate pr-review runs the changed packages alone"; !strings.Contains(low.stdout.String(), line) {
			t.Errorf("stdout = %q; want it to hold %q", low.stdout.String(), line)
		}

		f.reset(t)
		f.writeGates(t, "go", nil)
		f.edit(t, "nested/n.go", "package nested\n\nvar Changed = 2\n")
		whole := f.gate(t, f.pair, nil, "--gate", "pr-review")
		f.wantArgs(t, whole, []string{"./..."})
		if !strings.Contains(whole.stdout.String(), "falls back to whole: nested/n.go is neither a Markdown file nor under a Go package directory") {
			t.Errorf("stdout = %q; want the whole fallback", whole.stdout.String())
		}

		f.writeGates(t, "none", nil)
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 11 }\n")
		none := f.gate(t, f.pair, nil, "--gate", "pr-review")
		f.wantArgs(t, none, []string{"./..."})
		if run, _ := runRecordOf(t, none.stdout.String(), 0); run.ScopeForm != "computed" || run.GateKey != "pr-review" {
			t.Errorf("tier run record = %+v; want the computed scope form and gate key pr-review", run)
		}
	})

	f.step(t, "--gate with scope own runs the packages that depend on the changed one only when the change touches a high-risk path", func(t *testing.T) {
		f.writeGates(t, "go", func(cfg map[string]any) { cfg["risk"] = map[string]any{"high_paths": []string{"lib/*"}} })
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 7 }\n")
		g := f.gate(t, f.pair, nil, "--gate", "darn-write")
		f.wantArgs(t, g, []string{"./lib", "./user"}, scopesGuardInvocation)
		if line := "gate test: the change touches a path gate.risk.high_paths names, so --gate darn-write runs the packages that depend on the changed packages too"; !strings.Contains(g.stdout.String(), line) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), line)
		}

		f.writeGates(t, "go", func(cfg map[string]any) { cfg["risk"] = map[string]any{"high_paths": []string{"core/*"}} })
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 8 }\n")
		calm := f.gate(t, f.pair, nil, "--gate", "darn-write")
		f.wantArgs(t, calm, []string{"./lib"}, scopesGuardInvocation)
		if line := "runs the packages that depend on the changed packages too"; strings.Contains(calm.stdout.String(), line) {
			t.Errorf("stdout = %q; want no line holding %q", calm.stdout.String(), line)
		}
	})

	f.step(t, "--gate with scope own runs the changed package alone, and the guard step takes a dependent package's guard test", func(t *testing.T) {
		f.writeGates(t, "go", nil)
		// The guard test lands on the parent branch first, so the diff from the merge base leaves the user package alone.
		f.commitOnPrime(t, "user/u_test.go", "package user\n\nimport \"testing\"\n\n//lym:guard\nfunc TestUserGuard(t *testing.T) {}\n", "add a guard test")
		f.edit(t, "lib/lib.go", "package lib\n\nfunc One() int { return 6 }\n")
		g := f.gate(t, f.pair, nil, "--gate", "darn-write")
		f.wantArgs(t, g, []string{"./lib"}, []string{"./guardpkg", "./user", "-run", "^(TestGuard|TestUserGuard)$"})
		if line := "gate test: --gate darn-write has scope own, so it runs the changed packages alone"; !strings.Contains(g.stdout.String(), line) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), line)
		}
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "computed" || run.GateKey != "darn-write" {
			t.Errorf("tier0 run record = %+v; want the computed scope form and gate key darn-write", run)
		}

		withCard := f.gate(t, f.pair, nil, "--gate", "darn-write", "--card", "1")
		f.wantArgs(t, withCard, []string{"./lib"}, []string{"./guardpkg", "./user", "-run", "^(TestGuard|TestUserGuard)$"})
		if run, _ := runRecordOf(t, withCard.stdout.String(), 0); run.ScopeForm != "computed" {
			t.Errorf("tier0 run record with --card = %+v; want the computed scope form", run)
		}
	})

	f.step(t, "explicit targets beside --gate replace the key's scope, and an unknown key is refused naming lym config gate", func(t *testing.T) {
		f.writeGates(t, "go", nil)
		g := f.gate(t, f.pair, nil, "--gate", "card", "./other")
		f.wantArgs(t, g, []string{"./other"})
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ScopeForm != "targets" || run.GateKey != "card" {
			t.Errorf("tier0 run record = %+v; want the targets scope form and gate key card", run)
		}
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "nosuch"), `"nosuch"`, "lym config gate")
	})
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

func TestGateTest_OnlyMarkersSelection(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)
	heldRun := []string{"./heldpkg", "-run", "^(TestHeld)$"}

	f.step(t, "a --gate call skips a //lym:only test its marker does not name, and a marked key runs only its marked tests", func(t *testing.T) {
		f.writeHeldTests(t)

		finalize := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, finalize, []string{"./...", "-skip", "^(TestHeld)$"})
		if want := `tier0 skips TestHeld, since their //lym:only markers do not name --gate "finalize"`; !strings.Contains(finalize.stdout.String(), want) {
			t.Errorf("stdout = %q; want the held line %q", finalize.stdout.String(), want)
		}
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), heldRun)
		// A test of the same name that another package holds back leaves the marked one running.
		plankit.WriteTree(t, f.pair, map[string]string{
			"samename/s_test.go": "package samename\n\nimport \"testing\"\n\n//lym:only finalize\nfunc TestHeld(t *testing.T) {}\n",
		})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), heldRun)
		if err := os.RemoveAll(filepath.Join(f.pair, "samename")); err != nil {
			t.Fatal(err)
		}
		f.wantArgs(t, f.gate(t, f.pair, nil, "--all"), []string{"./..."})

		// The card scope leaves heldpkg out, so only the guard step could run its held guard.
		skip := "^(TestHeld|TestLandingGuard)$"
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "batch", "--card", "1"),
			[]string{"./lib", "./user", "-skip", skip}, []string{".", "-skip", skip}, scopesGuardInvocation)
	})

	f.step(t, "explicit targets narrow a marked key's call to its marked tests in the packages they name, or are refused", func(t *testing.T) {
		f.writeHeldTests(t)

		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "./heldpkg"), heldRun)
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "./heldpkg/..."), heldRun)
		oneTest := "lym gate test --tier <its tier> <its package> -- -run '^<its name>$'"
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "./lib"), "no package that ./lib names", "way forward",
			"a target names a package only by its path relative to the module", oneTest)
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "heldpkg"), "no package that heldpkg names")

		// A narrowed call names what it keeps and drops, and says so when it replaces the caller's -run.
		narrowed := `gate test: --gate "upkeep" has scope marked, so these targets narrow it to TestHeld; no package that ./lib names holds a test marked //lym:only upkeep`
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "./heldpkg", "./lib", "--", "-skip", "TestOther"),
			[]string{"./heldpkg", "-skip", "TestOther", "-run", "^(TestHeld)$"})
		running := f.gate(t, f.pair, nil, "--gate", "upkeep", "./heldpkg", "./lib", "--", "-run", "TestOther")
		f.wantArgs(t, running, []string{"./heldpkg", "-run", "TestOther", "-run", "^(TestHeld)$"})
		if want := narrowed + "; the guard step's -run over those names replaces the caller's -run; way forward for any other test: " + oneTest + "\n"; !strings.Contains(running.stdout.String(), want) {
			t.Errorf("stdout = %q; want the line %q", running.stdout.String(), want)
		}

		// A pattern names the packages below its directory.
		plankit.WriteTree(t, f.pair, map[string]string{
			"deep/inner/i_test.go": "package inner\n\nimport \"testing\"\n\n//lym:only upkeep\nfunc TestInner(t *testing.T) {}\n",
		})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "./deep/..."), []string{"./deep/inner", "-run", "^(TestInner)$"})

		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "-C", "nested", "."), []string{".", "-run", "^(TestNestedHeld)$"})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "finalize", "-C", "nested", "."), []string{".", "-skip", "^(TestNestedHeld)$"})
	})
}

func TestGateTest_OnlyMarkersRefusals(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "a marked key is refused under the none scoper", func(t *testing.T) {
		f.writeHeldTests(t)
		f.writeScoper(t, "none")
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), "needs the go scoper", `"none"`)
	})

	f.step(t, "a marked tier1 test runs under tier1 for a key listing tier0 alone, and a manual tier1 only for a key that lists it or a tier covering it", func(t *testing.T) {
		f.writeHeldTests(t)
		plankit.WriteTree(t, f.pair, map[string]string{
			"heldpkg/h1_test.go": "//go:build tier1\n\npackage heldpkg\n\nimport \"testing\"\n\n//lym:only upkeep\nfunc TestHeldTierOne(t *testing.T) {}\n",
		})
		bothTiers := [][]string{{"./heldpkg", "-run", "^(TestHeld)$"}, {"./heldpkg", "-run", "^(TestHeldTierOne)$"}}
		upkeep := f.gate(t, f.pair, nil, "--gate", "upkeep")
		f.wantArgs(t, upkeep, bothTiers...)
		// The two tiers share one command, so the settings tell them apart:
		// tier1's slots: all records as 0, where tier0 records 1.
		if run, _ := guardRunRecordOf(t, upkeep.stdout.String(), 1); !run.GuardStep || run.Tier != 1 || run.Slots != 0 {
			t.Errorf("tier1 guard run record = %+v; want a guard step of tier1 under its slots: all", run)
		}
		// A target naming the package runs its marked tier1 test under tier1 too, not under the key's tier0 alone.
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "./heldpkg"), bothTiers...)

		writeManualTierOne := func(mutate func(cfg map[string]any)) {
			f.writeConfig(t, "go", func(cfg map[string]any) {
				cfg["tiers"].(map[string]any)["tier1"].(map[string]any)["manual"] = true
				if mutate != nil {
					mutate(cfg)
				}
			})
		}
		writeManualTierOne(nil)
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), "marks TestHeldTierOne in tier1, which is manual", "list tier1 in gate.gates.upkeep")
		writeManualTierOne(func(cfg map[string]any) {
			cfg["gates"] = map[string]any{"upkeep": map[string]any{"tiers": []int{0, 1}, "scope": "marked"}}
		})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), bothTiers...)
		writeManualTierOne(func(cfg map[string]any) {
			cfg["tiers"].(map[string]any)["tier6"].(map[string]any)["covers"] = []int{1}
			cfg["gates"] = map[string]any{"upkeep": map[string]any{"tiers": []int{6}, "scope": "marked"}}
		})
		f.wantArgs(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), bothTiers...)
	})

	f.step(t, "a marked key with no marked test, a marker naming no gate key and an unlistable module are refused", func(t *testing.T) {
		f.writeHeldTests(t)
		f.edit(t, "heldpkg/h_test.go", "package heldpkg\n\nimport \"testing\"\n\n//lym:only finalize\nfunc TestHeld(t *testing.T) {}\n")
		if err := os.Remove(filepath.Join(f.pair, "nested", "n_test.go")); err != nil {
			t.Fatal(err)
		}
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), "is marked //lym:only upkeep", "way forward")

		f.edit(t, "heldpkg/h_test.go", "package heldpkg\n\nimport \"testing\"\n\n//lym:only nosuch\nfunc TestHeld(t *testing.T) {}\n")
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "finalize"), `TestHeld in heldpkg names the gate key "nosuch"`, "way forward")

		f.edit(t, "go.mod", "this is not a go.mod\n")
		unlistable := f.gate(t, f.pair, nil, "--gate", "finalize")
		f.wantArgs(t, unlistable, []string{"./..."})
		if want := "cannot list the //lym:only tests of"; !strings.Contains(unlistable.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", unlistable.stdout.String(), want)
		}
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "upkeep"), "cannot list the packages of", "way forward")
		f.wantRefusal(t, f.gate(t, f.pair, nil, "--gate", "upkeep", "./heldpkg"), "cannot list the packages of", "way forward")
	})
}

func TestGateTest_GreenCarry(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)

	f.step(t, "an all run after a green diff run runs only the packages the diff run did not cover, and a third all run carries whole", func(t *testing.T) {
		gitkit.CommitFile(t, f.pair, "lib/lib.go", "package lib\n\nfunc One() int { return 7 }\n", "change lib")
		base := gitkit.RevParse(t, f.pair, "HEAD~1")

		diff := f.real(t, "--base", base)
		f.wantArgs(t, diff, []string{"./lib", "./user"}, scopesGuardInvocation)

		second := f.real(t, "--all")
		f.wantArgs(t, second, []string{"./guardpkg", "./other", "./watched"})

		f.wantCarried(t, f.real(t, "--all"))
	})

	f.step(t, "a changed tier command, a different tree and -- -count=1 each break the carry", func(t *testing.T) {
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
		f.wantCarried(t, f.real(t, "--all"))

		if withArgs := f.real(t, "--all", "--", "-count=1"); withArgs.exit != 0 || !reflect.DeepEqual(withArgs.tierArgs(t), [][]string{{"./...", "-count=1"}}) {
			t.Errorf("--all -- -count=1 = exit %d, tier invocations %q; want the tier to run whole under the new args", withArgs.exit, withArgs.tierArgs(t))
		}
		f.wantCarried(t, f.real(t, "--all"))

		gitkit.CommitFile(t, f.pair, "docs/note.md", "a committed note\n", "change the tree")
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})

		f.writeConfig(t, "go", func(cfg map[string]any) {
			tier0 := cfg["tiers"].(map[string]any)["tier0"].(map[string]any)
			tier0["command"] = tier0["command"].(string) + " extra"
		})
		f.wantArgs(t, f.real(t, "--all"), []string{"./...", "extra"})
	})

	f.step(t, "--card carries a vet run that passed on the same clean tree", func(t *testing.T) {
		gitkit.CommitFile(t, f.pair, "lib/use_test.go", fmt.Sprintf(scopesTier1File, "One"), "add a tier1 file")

		first := f.real(t, "--card", "1")
		if line := vetSummary(t, first.stdout.String()); first.exit != 0 || !strings.Contains(line, " exit 0 ") || strings.Contains(line, " carried ") {
			t.Fatalf("first call = exit %d, vet summary line %q; want a pass that ran the vet", first.exit, line)
		}

		second := f.real(t, "--card", "1")
		// A --card call never prints the all scope form, so this call counts carried lines instead of using wantCarried.
		if got := second.tierArgs(t); second.exit != 0 || len(got) != 0 || strings.Count(second.stdout.String(), " carried ") != 4 {
			t.Errorf("second call = exit %d, tier invocations %q, stdout %q; want the listed tier, the edited tier1, the vet run and the guard step carried", second.exit, got, second.stdout.String())
		}
		if line := vetSummary(t, second.stdout.String()); !strings.Contains(line, " carried ") {
			t.Errorf("second call vet summary line = %q; want it marked carried", line)
		}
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

	f.step(t, "the green entry of a run that held tests back, and the one an inert carry writes, name them", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		f.commitChange(t, "heldpkg/h.go", "package heldpkg\n")
		held := f.commitChange(t, "heldpkg/h_test.go", "package heldpkg\n\nimport \"testing\"\n\n//lym:only upkeep\nfunc TestHeld(t *testing.T) {}\n")
		f.removeGreen(t)
		// wantHeld checks the one entry written for commit.
		wantHeld := func(commit string) {
			t.Helper()
			var got [][]string
			for _, entry := range readGreen(f.greenPath).Entries {
				if entry.Commit == commit {
					got = append(got, entry.Held)
				}
			}
			if want := [][]string{{"TestHeld"}}; !reflect.DeepEqual(got, want) {
				t.Errorf("held tests of the entries for %s = %q; want %q", commit, got, want)
			}
		}

		f.wantArgs(t, f.real(t, "--gate", "parent-align"), []string{"./...", "-skip", "^(TestHeld)$"})
		wantHeld(held)

		carried := f.commitChange(t, "docs/note.md", "an inert commit over held tests\n")
		f.wantCarried(t, f.real(t, "--gate", "parent-align"))
		wantHeld(carried)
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

	f.step(t, "an --all run after a narrowed pass of the same tree runs the rest and names both runs", func(t *testing.T) {
		first := f.real(t, "./lib")
		f.wantArgs(t, first, []string{"./lib"})
		firstLog := summaryLogPath(t, first.stdout.String(), 0)

		second := f.real(t, "--all")
		run, _ := runRecordOf(t, second.stdout.String(), 0)
		if second.exit != 0 || run.Carried || !slices.Equal(run.ReusedFrom, []string{firstLog}) {
			t.Errorf("--all = exit %d, record carried %v, reused_from %q; want a run of the rest naming %q", second.exit, run.Carried, run.ReusedFrom, firstLog)
		}
		want := []string{firstLog, summaryLogPath(t, second.stdout.String(), 0)}
		slices.Sort(want)
		if !slices.ContainsFunc(readGreen(f.greenPath).Entries, func(entry greenEntry) bool { return entry.Whole && slices.Equal(entry.Runs, want) }) {
			t.Errorf("green record = %+v; want a whole entry naming the runs %q", readGreen(f.greenPath).Entries, want)
		}
	})

	f.step(t, "a finalize run reruns over inert-only history and carries only a pass of its own tree", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		// A code change since the merge base keeps the finalize scope whole, so only the green record can skip the tier.
		f.commitChange(t, "other/other.go", "package other\n\nvar Seen = 5\n")
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
		f.commitChange(t, "docs/note.md", "an inert commit before the landing gate\n")
		// Another key's carry writes an entry for this tree, on which no run passed.
		f.wantCarried(t, f.real(t, "--gate", "parent-align"))
		f.wantArgs(t, f.real(t, "--gate", "finalize"), []string{"./..."})
		f.wantCarried(t, f.real(t, "--gate", "finalize"))
	})

	f.step(t, "a finalize key of scope diff diffs from the parent merge base, not from a whole-green ancestor", func(t *testing.T) {
		f.writeInert(t, "go", func(cfg map[string]any) {
			cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0}, "scope": "diff"}}
		})
		f.commitChange(t, "other/other.go", "package other\n\nvar Seen = 6\n")
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
		f.commitChange(t, "docs/note.md", "an inert commit before a narrowed landing gate\n")
		f.wantArgs(t, f.real(t, "--gate", "finalize"), []string{"./other"}, scopesGuardInvocation)
	})

	f.step(t, "an --all run runs after a committed non-inert change although a whole ancestor is green", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
		f.commitChange(t, "lib/lib.go", "package lib\n\nfunc One() int { return 10 }\n")
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
	})

	f.step(t, "an --all run on a dirty tree runs whole although the history is inert-only", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
		f.commitChange(t, "docs/note.md", "another inert commit\n")
		f.edit(t, "docs/note.md", "a dirtying note\n")
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
	})

	f.step(t, "a carry: false tier runs again over inert-only history", func(t *testing.T) {
		f.writeInert(t, "go", func(cfg map[string]any) { cfg["tiers"].(map[string]any)["tier0"].(map[string]any)["carry"] = false })
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
		f.commitChange(t, "docs/note.md", "a third inert commit\n")
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
	})

	f.step(t, "a changed inert_paths list voids the entries an inert carry would use", func(t *testing.T) {
		f.writeInert(t, "go", nil)
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
		f.writeInert(t, "go", func(cfg map[string]any) { cfg["inert_paths"] = []string{"*.md", "*.txt"} })
		f.commitChange(t, "docs/note.md", "a fourth inert commit\n")
		f.wantArgs(t, f.real(t, "--all"), []string{"./..."})
	})
}

func TestGateTest_CardTimeout(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)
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
}

func TestGateTest_VetFailureNamesTheVetRun(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)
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
}

func TestRunGate_TellsItsObserverEachTier(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newScopesHub(t)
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
}
