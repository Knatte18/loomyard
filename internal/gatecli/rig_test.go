// rig_test.go is the shared test rig: the hub builders, seeders, config writers and runners the tests build on.

package gatecli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/verifyrun"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// gateRun is one `lym gate test` process to start.
type gateRun struct {
	cwd  string
	args []string
	// env holds extra KEY=VALUE entries for the gate process, and so for its tier commands.
	env []string
	// realGo makes the prebuild and the vet step run the real go command instead of the stand-in.
	realGo bool
}

// runningGate is a started gate process and the files and buffers its run leaves.
type runningGate struct {
	cmd    *exec.Cmd
	stdout bytes.Buffer
	stderr bytes.Buffer
	record string
	// exit is the exit code of a gate a helper has waited for.
	exit int
}

// startGate starts the test binary in the gate role and returns it running.
func startGate(t *testing.T, run gateRun) *runningGate {
	t.Helper()
	holdHeavyTree(t, gateTreeUnits)

	g := &runningGate{record: filepath.Join(t.TempDir(), "standin.json")}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	g.cmd = execkit.CommandContext(ctx, os.Args[0], run.args...)
	// The outer environment's slot, enclosing gate or strand, must not make the gate think it is nested or an agent's.
	// Its own-call mark must not make the gate think lym started it.
	// Its GOFLAGS is dropped too: a session value differing from the tier's would add an env line to every run.
	g.cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, gateslot.InheritEnv+"=") || strings.HasPrefix(entry, enclosingGateEnv+"=") || strings.HasPrefix(entry, agentname.StrandNameEnv+"=") || strings.HasPrefix(entry, gateslot.OwnCallEnv+"=") || strings.HasPrefix(entry, "GOFLAGS=")
	})
	g.cmd.Env = append(g.cmd.Env, helperEnv+"="+helperRoleGate, helperCwdEnv+"="+run.cwd, helperRecordEnv+"="+g.record)
	if !run.realGo {
		g.cmd.Env = append(g.cmd.Env, helperGoEnv+"="+os.Args[0])
	}
	g.cmd.Env = append(g.cmd.Env, run.env...)
	// A child that outlives its gate keeps the output pipe open,
	// and the delay lets Wait return so the test reports that instead of hanging.
	g.cmd.WaitDelay = 5 * time.Second
	g.cmd.Stdout = &g.stdout
	g.cmd.Stderr = &g.stderr
	if err := g.cmd.Start(); err != nil {
		t.Fatalf("start gate: %v", err)
	}
	t.Cleanup(func() { _ = g.cmd.Process.Kill() })
	return g
}

// wait waits for the gate to end and returns its exit code.
func (g *runningGate) wait(t *testing.T) int {
	t.Helper()

	err := g.cmd.Wait()
	if err == nil {
		return 0
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("wait gate: %v", err)
	}
	return exitErr.ExitCode()
}

// stop ends a gate that holds its tier, and waits for it.
// Where the platform has a catchable signal, the gate kills its tier's whole tree before it ends.
func (g *runningGate) stop(t *testing.T) {
	t.Helper()

	if runtime.GOOS == "windows" {
		_ = g.cmd.Process.Kill()
	} else if err := g.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	g.wait(t)
}

// records returns every complete record the stand-in has appended so far, in invocation order.
func (g *runningGate) records(t *testing.T) []standInRecord {
	t.Helper()

	data, err := os.ReadFile(g.record)
	if err != nil {
		return nil
	}
	var records []standInRecord
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if !strings.HasSuffix(line, "\n") {
			break
		}
		var record standInRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("stand-in record %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

// tierRecords returns the stand-in's tier invocations so far, in order, leaving out a build.
func (g *runningGate) tierRecords(t *testing.T) []standInRecord {
	t.Helper()

	return slices.DeleteFunc(g.records(t), func(record standInRecord) bool { return record.Build })
}

// standIn waits for the stand-in to record its first tier invocation and returns the record.
func (g *runningGate) standIn(t *testing.T) standInRecord {
	t.Helper()

	var record standInRecord
	eventuallyAt(t, "the stand-in's tier record", g.record, func() bool {
		if records := g.tierRecords(t); len(records) > 0 {
			record = records[0]
			return true
		}
		return false
	})
	return record
}

// tierArgs returns the arguments of each tier invocation the stand-in recorded, in order.
func (g *runningGate) tierArgs(t *testing.T) [][]string {
	t.Helper()

	var invocations [][]string
	for _, record := range g.tierRecords(t) {
		invocations = append(invocations, record.Args)
	}
	return invocations
}

// runGate runs the gate to its end and returns its exit code and stdout.
func runGate(t *testing.T, run gateRun) (int, string) {
	t.Helper()

	g := startGate(t, run)
	code := g.wait(t)
	return code, g.stdout.String()
}

// callGate runs a gate over run to its end and returns it with its exit code.
func callGate(t *testing.T, run gateRun) (*runningGate, int) {
	t.Helper()

	g := startGate(t, run)
	return g, g.wait(t)
}

// passGate runs a gate over run and fails the test unless it exits 0.
func passGate(t *testing.T, run gateRun) *runningGate {
	t.Helper()

	g, code := callGate(t, run)
	if code != 0 {
		t.Fatalf("gate %q = exit %d, stdout %q, stderr %q; want 0", run.args, code, g.stdout.String(), g.stderr.String())
	}
	return g
}

// requireSlotsFree fails the test unless every gate slot of pool ends up free with no wait record left in waitDir.
func requireSlotsFree(t *testing.T, pool *gateslot.Pool, waitDir string) {
	t.Helper()

	pollkit.WaitFor(t, eventualBound, eventualInterval, "the slots to be free", func() bool {
		holders, err := pool.Holders()
		return err == nil && len(holders) == 0
	})

	if waits, err := gateslot.ReadWaits(waitDir); err != nil || len(waits) != 0 {
		t.Errorf("ReadWaits = (%+v, %v); want no wait record left", waits, err)
	}
}

// setGateKey writes one gate.yaml key of the hub into layer.
func setGateKey(t *testing.T, h *hubforge.Hub, layer configengine.Layer, key, value string) {
	t.Helper()
	if err := configengine.Set(fabricengine.ConfigDirs(h.Location), gateslot.ConfigSpec(), layer, []yamlengine.KV{{Key: key, Value: value}}); err != nil {
		t.Fatal(err)
	}
}

// scenarioConfig returns the gate.yaml the scenario's hub holds, after mutate has changed it.
// tier0 runs the stand-in over targets and args with a GOFLAGS of its own;
// tier1 holds every slot; tier2 holds no placeholder; tier3 prebuilds lym;
// tier5 runs a real go test; tier6 runs the stand-in over targets and args;
// tier7 replaces its shell with the stand-in.
// The file has the older shape, whose scoper and build keys a load reads as the list of the hub's languages.
func scenarioConfig(t *testing.T, mutate func(cfg map[string]any)) []byte {
	t.Helper()

	standIn := "'" + os.Args[0] + "'"
	tier := func(command string, extra map[string]any) map[string]any {
		tier := map[string]any{"command": command, "all_targets": "./pkg", "timeout_min": 1, "counter": "go-json"}
		for key, value := range extra {
			tier[key] = value
		}
		return tier
	}
	cfg := map[string]any{
		"slots":  2,
		"scoper": "go",
		"tiers": map[string]any{
			"tier0": tier(standIn+" {targets} {args}", map[string]any{"parallel": 3, "env": map[string]string{"GOFLAGS": "-trimpath -p={parallel}"}}),
			"tier1": tier(standIn+" {targets} {args}", map[string]any{"slots": "all"}),
			"tier2": tier(standIn+" whole", nil),
			"tier3": tier(standIn+" {targets} {args}", map[string]any{"parallel": 3, "prebuilt_lym": true}),
			"tier5": tier("go test -json {targets} {args}", map[string]any{"all_targets": "./..."}),
			"tier6": tier(standIn+" {targets} {args}", nil),
			"tier7": tier("exec "+standIn+" {targets} {args}", nil),
		},
	}
	if mutate != nil {
		mutate(cfg)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// withLanguagesReversed returns gateYAML, which lists its languages, with that list in the opposite order.
func withLanguagesReversed(t *testing.T, gateYAML []byte) []byte {
	t.Helper()
	var document yaml.Node
	if err := yaml.Unmarshal(gateYAML, &document); err != nil {
		t.Fatal(err)
	}
	root := document.Content[0]
	at := slices.IndexFunc(root.Content, func(node *yaml.Node) bool { return node.Value == gateslot.LanguagesKey })
	if at < 0 {
		t.Fatalf("the gate config lists no languages:\n%s", gateYAML)
	}
	list := root.Content[at+1]
	// Reversing the nodes puts each value before its key, so each pair is then turned back.
	slices.Reverse(list.Content)
	for i := 0; i+1 < len(list.Content); i += 2 {
		list.Content[i], list.Content[i+1] = list.Content[i+1], list.Content[i]
	}
	reversed, err := yaml.Marshal(&document)
	if err != nil {
		t.Fatal(err)
	}
	return reversed
}

// standaloneWorktree returns a git worktree outside every hub, holding gate.yaml when withConfig is set.
func standaloneWorktree(t *testing.T, withConfig bool) string {
	t.Helper()
	dir := t.TempDir()
	gitkit.Git(t, dir, "init", "-q")
	if withConfig {
		file := configengine.ConfigFile(dir, "gate")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, scenarioConfig(t, func(cfg map[string]any) { cfg["scoper"] = "none" }), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// scenarioHub is one fixture hub to run `lym gate test` over, with a gate config written into it.
// The steps of a flow share it one after another, and a step that needs another gate config rewrites it.
type scenarioHub struct {
	hub *hubforge.Hub
	// configPath is the hub's gate.yaml.
	configPath string
	// defaultConfig is the gate.yaml the hub starts with, which a step that breaks the config rewrites to repair it.
	defaultConfig []byte
	prime         string
	pool          *gateslot.Pool
	waitDir       string
	// buildDir is a directory under the prime for a shared build step to run in.
	buildDir string
	// dirt is a file in the prime that keeps its worktree dirty.
	// The prime starts dirty, so the green record neither carries nor records;
	// a flow that tests the carry cleans it first and makes it dirty again after.
	dirt string
}

// newScenarioHub copies a hub anchored at its root and writes the default gate config into it.
// It also writes the dirt file into the prime and creates the build dir.
func newScenarioHub(t *testing.T) *scenarioHub {
	t.Helper()

	// The flow's steps start gate calls one after another, so the flow holds their units throughout.
	holdHeavyTree(t, gateTreeUnits)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	f := &scenarioHub{
		hub:           h,
		configPath:    configengine.ConfigFile(h.BoardDir(), "gate"),
		defaultConfig: scenarioConfig(t, nil),
		prime:         h.PrimeWorktree(),
		pool:          hubgeom.GateSlots(h.Location),
		waitDir:       gateslot.WaitDir(h.Location.AnchorPath()),
	}
	f.buildDir = filepath.Join(f.prime, "sub")
	f.dirt = filepath.Join(f.prime, "dirt.txt")
	f.writeConfig(t, f.defaultConfig)
	f.makeDirty(t)
	if err := os.MkdirAll(f.buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// writeConfig replaces the hub's gate.yaml with data.
func (f *scenarioHub) writeConfig(t *testing.T, data []byte) {
	t.Helper()

	if err := os.WriteFile(f.configPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeEnvFile writes an env module file with content at path, creating its directory.
func (f *scenarioHub) writeEnvFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// requireFree fails the test unless every gate slot of the hub ends up free with no wait record left.
func (f *scenarioHub) requireFree(t *testing.T) {
	t.Helper()

	requireSlotsFree(t, f.pool, f.waitDir)
}

// acquire takes one slot of the hub's pool for site and releases it when the test ends.
func (f *scenarioHub) acquire(t *testing.T, site string) *gateslot.Lease {
	t.Helper()

	lease, err := f.pool.Acquire(context.Background(), gateslot.Holder{Worktree: "/other/worktree", Site: site})
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	return lease
}

// writeModule writes a nested module named name under the prime holding files, and returns its directory.
func (f *scenarioHub) writeModule(t *testing.T, name string, files map[string]string) string {
	t.Helper()

	root := filepath.Join(f.prime, name)
	files["go.mod"] = "module example.com/" + name + "\n\ngo 1.21\n"
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// clean removes the dirt file, so the prime's worktree is clean and the green record carries and records.
func (f *scenarioHub) clean(t *testing.T) {
	t.Helper()

	if err := os.Remove(f.dirt); err != nil {
		t.Fatal(err)
	}
}

// makeDirty writes the dirt file, so the prime's worktree is dirty and the green record neither carries nor records.
func (f *scenarioHub) makeDirty(t *testing.T) {
	t.Helper()

	if err := os.WriteFile(f.dirt, []byte("dirt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// withSharedBuild returns a change to a gate config that declares a build step over the stand-in, run in dir.
// It also sets shared_build on tier0 and tier6.
func withSharedBuild(dir string) func(cfg map[string]any) {
	return func(cfg map[string]any) {
		cfg["build"] = map[string]any{"command": "'" + os.Args[0] + "' sharedbuild", "dir": dir, "env": map[string]string{"BUILD_MARK": "1"}, "timeout_min": 1}
		tiers := cfg["tiers"].(map[string]any)
		for _, name := range []string{"tier0", "tier6"} {
			tiers[name].(map[string]any)["shared_build"] = true
		}
	}
}

// scopesConfig returns the gate.yaml of the scopes hub: tier0 over ./..., tier1 covering it, and the given scoper.
func scopesConfig(t *testing.T, scoper string) []byte {
	t.Helper()

	return scopesConfigWith(t, scoper, nil)
}

// scopesConfigWith returns the gate.yaml of the scopes hub with the given scoper, then lets mutate change the config.
// The stand-in prints `go test -json` lines for every tier.
// Under another scoper than go, tier0 and tier1 name it themselves, so they are of its language whatever their counter.
func scopesConfigWith(t *testing.T, scoper string, mutate func(cfg map[string]any)) []byte {
	t.Helper()

	return scenarioConfig(t, func(cfg map[string]any) {
		cfg["scoper"] = scoper
		tiers := cfg["tiers"].(map[string]any)
		for _, name := range []string{"tier0", "tier1"} {
			tiers[name].(map[string]any)["all_targets"] = "./..."
			if scoper != "go" {
				tiers[name].(map[string]any)["scoper"] = scoper
			}
		}
		tiers["tier1"].(map[string]any)["covers"] = []int{0}
		if mutate != nil {
			mutate(cfg)
		}
	})
}

// scopesHub is one fixture hub seeded with the scopes module and a card plan, shared by the steps of one flow.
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
	// primeChanged says a step committed to the prime or edited its files since the last reset.
	primeChanged bool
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
// A step that changes the prime sets primeChanged, which commitOnPrime and editPrime do themselves.
func (f *scopesHub) reset(t *testing.T) {
	t.Helper()
	changed := []string{f.pair}
	if f.primeChanged {
		changed = append(changed, f.prime)
	}
	for _, tree := range changed {
		gitkit.Git(t, tree, "reset", "-q", "--hard", f.seed)
		gitkit.Git(t, tree, append([]string{"clean", "-fdq", "--"}, scopesTreeDirs...)...)
	}
	f.primeChanged = false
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

// writeCardPlan replaces the pair's plan with one of language whose one card targets target.
func (f *scopesHub) writeCardPlan(t *testing.T, language, target string) {
	t.Helper()
	plan := f.plan
	plan.Language = language
	plan.Cards = []plankit.Card{{Number: 1, Slug: "span", Groups: []plankit.Group{{Label: "Edit", Targets: []string{target}}}}}
	plankit.Write(t, planparser.PlanDir(f.pair), plan)
}

// edit replaces the pair's file rel with content.
func (f *scopesHub) edit(t *testing.T, rel, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.pair, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// editPrime replaces the prime's file rel with content.
func (f *scopesHub) editPrime(t *testing.T, rel, content string) {
	t.Helper()
	f.primeChanged = true
	if err := os.WriteFile(filepath.Join(f.prime, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commitOnPrime commits content to rel on the prime and fast-forwards the pair onto it,
// so the merge base the pair diffs from holds the file.
func (f *scopesHub) commitOnPrime(t *testing.T, rel, content, message string) {
	t.Helper()
	f.primeChanged = true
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

// requireFree fails the test unless every gate slot of the hub ends up free.
func (f *scopesHub) requireFree(t *testing.T) {
	t.Helper()
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the slots to be free", func() bool {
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

// startCappedGate starts a capped call from cwd, with the gate helper given a strand.
// The stand-in record is at record, the keep-warm cap is capWait, and env follows them in the environment.
func startCappedGate(t *testing.T, cwd, record, capWait string, env []string, args ...string) *runningGate {
	t.Helper()

	all := slices.Concat([]string{capStrandEntry, helperRecordEnv + "=" + record, helperCapEnv + "=" + capWait}, pollEnv, env)
	return startGate(t, gateRun{cwd: cwd, args: append([]string{"test"}, args...), env: all})
}

// detachRig is one fixture hub holding the gate.yaml every call shares, and the stand-in record each call appends to.
type detachRig struct {
	t        *testing.T
	h        *hubforge.Hub
	prime    string
	anchor   string
	pool     *gateslot.Pool
	observed *runningGate
}

// newDetachRig builds a hub whose gate.yaml declares the scenario tiers and two keys.
// The `finalize` key runs tier0, and the `weave` key runs tier0 and tier6.
// Its tier0 is never carried, so a step's call over a tree an earlier step passed on still starts a runner.
// Its tier3 is not billed, and its tier6 is a tmux tier.
// It settles every runner its calls started when the test ends.
func newDetachRig(t *testing.T) *detachRig {
	t.Helper()

	// The flow's steps start gate calls of a stand-in tier one after another, so the flow holds their light units throughout.
	holdHeavyTree(t, lightTreeUnits)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	config := scenarioConfig(t, func(cfg map[string]any) {
		cfg["gates"] = map[string]any{
			"finalize": map[string]any{"tiers": []int{0}, "scope": "all"},
			"weave":    map[string]any{"tiers": []int{0, 6}, "scope": "all"},
		}
		cfg["tiers"].(map[string]any)["tier0"].(map[string]any)["carry"] = false
		cfg["tiers"].(map[string]any)["tier3"].(map[string]any)["billed"] = false
		cfg["tiers"].(map[string]any)["tier6"].(map[string]any)["tmux"] = true
	})
	if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), config, 0o644); err != nil {
		t.Fatal(err)
	}
	rig := &detachRig{
		t: t, h: h, prime: h.PrimeWorktree(), anchor: h.Location.AnchorPath(), pool: hubgeom.GateSlots(h.Location),
		observed: &runningGate{record: filepath.Join(t.TempDir(), "standin.json")},
	}
	t.Cleanup(func() { settleRunners(t, rig.anchor, rig.observed) })
	return rig
}

// step runs fn as a subtest of the rig's test, one after the other with the steps before it.
// The rig's helpers report to the subtest while fn runs.
func (r *detachRig) step(name string, fn func(t *testing.T)) {
	r.t.Helper()

	parent := r.t
	parent.Run(name, func(t *testing.T) {
		r.t = t
		defer func() { r.t = parent }()
		fn(t)
	})
}

// call starts a capped call from the prime over the targets args name.
func (r *detachRig) call(capWait string, env []string, args ...string) *runningGate {
	r.t.Helper()

	return startCappedGate(r.t, r.prime, r.observed.record, capWait, env, args...)
}

// currentRun returns the run the prime's key for the targets names as current.
func (r *detachRig) currentRun(targets ...string) detachRun {
	r.t.Helper()

	return currentRunOf(r.t, r.anchor, r.prime, targets...)
}

// invocations returns the tier invocations the stand-in recorded over every call of the rig.
func (r *detachRig) invocations() []standInRecord {
	r.t.Helper()

	return r.observed.tierRecords(r.t)
}

// waitInvocations waits for the stand-in to have recorded count tier invocations and returns the latest.
func (r *detachRig) waitInvocations(count int) standInRecord {
	r.t.Helper()

	eventuallyAt(r.t, "the stand-in's tier invocations", r.observed.record, func() bool { return len(r.invocations()) >= count })
	records := r.invocations()
	return records[count-1]
}

// holdRun starts a capped call over targets whose stand-in holds its tier, and waits for its going answer.
// env follows the hold in the call's environment.
// It returns the run the call started or joined and the stand-in's record of it.
// Every earlier stand-in of the rig must have recorded by the time of the call, so that the next record is this run's.
func (r *detachRig) holdRun(capWait string, env []string, targets ...string) (detachRun, standInRecord) {
	r.t.Helper()

	before := len(r.invocations())
	requireGoing(r.t, r.call(capWait, slices.Concat(holdEnv, env), targets...), "")
	held := r.waitInvocations(before + 1)
	return r.currentRun(targets...), held
}

// requireFree fails the test unless every gate slot of the hub ends up free with no wait record left.
func (r *detachRig) requireFree() {
	r.t.Helper()

	requireSlotsFree(r.t, r.pool, gateslot.WaitDir(r.anchor))
}

// writePlan replaces the plan of the rig's prime with one of cards.
func (r *detachRig) writePlan(cards ...plankit.Card) {
	r.t.Helper()

	planDir := planparser.PlanDir(r.anchor)
	if err := os.RemoveAll(planDir); err != nil {
		r.t.Fatal(err)
	}
	plankit.Write(r.t, planDir, plankit.Plan{Approved: true, Cards: cards})
}

// cardCall starts a capped `card-verify` call for the card id from the prime.
func (r *detachRig) cardCall(capWait string, env []string, id string) *runningGate {
	r.t.Helper()

	all := slices.Concat([]string{capStrandEntry, helperRecordEnv + "=" + r.observed.record, helperCapEnv + "=" + capWait}, pollEnv, env)
	return startGate(r.t, gateRun{cwd: r.prime, args: []string{"card-verify", id}, env: all})
}

// cardRun returns the current run of the key of a `card-verify` call that names the card id, once there is one.
func (r *detachRig) cardRun(id string) detachRun {
	r.t.Helper()

	location, inHub, err := resolveHub(r.prime)
	if err != nil || !inHub {
		r.t.Fatalf("resolveHub(%s) = (%v, %v); want a hub", r.prime, inHub, err)
	}
	return currentRunIn(r.t, detachKeyDir(r.anchor, verbCardVerify, location.WorktreePath(), []string{id}))
}

// seedRedFirstModule writes the gate config gate into the hub h and commits a Go module to its prime worktree.
// The module holds the packages calc and other, each a source file with two one-line functions, One and Two, and no test.
// It returns the prime worktree.
func seedRedFirstModule(t *testing.T, h *hubforge.Hub, gate string) string {
	t.Helper()
	if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), []byte(gate), 0o644); err != nil {
		t.Fatal(err)
	}
	prime := h.PrimeWorktree()
	plankit.WriteTree(t, prime, map[string]string{
		"go.mod":         "module " + redFirstModule + "\n\ngo 1.21\n",
		"calc/calc.go":   "package calc\n\nfunc One() int { return 1 }\n\nfunc Two() int { return 2 }\n",
		"other/other.go": "package other\n\nfunc One() int { return 1 }\n\nfunc Two() int { return 2 }\n",
	})
	gitkit.Git(t, prime, "add", "go.mod", "calc", "other")
	gitkit.Git(t, prime, "commit", "-q", "-m", "seed the "+redFirstModule+" module")
	return prime
}

// editRedFirstCalc replaces from with to in calc.go of root, leaving the change uncommitted.
func editRedFirstCalc(t *testing.T, root, from, to string) {
	t.Helper()
	file := filepath.Join(root, "calc", "calc.go")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), from) {
		t.Fatalf("calc.go holds no %q to replace", from)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(data), from, to, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// pythonCallFixture is the worktree of a python call test.
// It holds a module calc.py and a test file with its data under app, the tier's directory.
// It also holds a package testing beside calc.py, which only the tests' conftest.py imports.
// The package's `__init__.py` imports its module numbers.py.
// It also holds a snapshot under app, outside the test directory.
// The diff changes calc.py, both files of testing, data.json and the snapshot.
// It changes the test file from baseTests to headTests.
// The working tree also holds a virtual environment the base's commit lacks.
type pythonCallFixture struct {
	// testFile is the base name of the test file under app/tests.
	testFile             string
	baseTests, headTests string
}

// pythonSnapshotPath is the worktree-relative slash path of the snapshot a python call test's diff changes.
const pythonSnapshotPath = "app/checks/__snapshots__/calc_test.ambr"

// testPath returns the worktree-relative slash path of testFile under app/tests.
func (f pythonCallFixture) testPath() string {
	return "app/tests/" + f.testFile
}

// changed returns the worktree-relative slash paths that differ between the base and the working tree.
func (f pythonCallFixture) changed() []string {
	return []string{"app/calc.py", "app/testing/__init__.py", "app/testing/numbers.py", f.testPath(), "app/tests/data.json", pythonSnapshotPath}
}

// baseFiles returns the files of the base's commit.
func (f pythonCallFixture) baseFiles() map[string]string {
	return map[string]string{
		"app/calc.py": "base calc\n", "app/testing/__init__.py": "from .numbers import two\nbase testing\n", "app/testing/numbers.py": "base numbers\n",
		"app/tests/conftest.py": "import testing\n", "app/tests/data.json": "base data\n",
		f.testPath(): f.baseTests, pythonSnapshotPath: "base snapshot\n",
	}
}

// headFiles returns the files of the working tree; withVenv adds its virtual environment.
func (f pythonCallFixture) headFiles(withVenv bool) map[string]string {
	files := map[string]string{
		"app/calc.py": "head calc\n", "app/testing/__init__.py": "from .numbers import two\nhead testing\n", "app/testing/numbers.py": "head numbers\n",
		f.testPath(): f.headTests, "app/tests/data.json": "head data\n", pythonSnapshotPath: "head snapshot\n",
	}
	if withVenv {
		files["app/.venv/pyvenv.cfg"] = pythonVenvConfig
	}
	return files
}

// checkoutFiles returns the files a checkout of the base holds when a tier runs.
// They are the base's code, the working tree's tests, data and snapshot and the linked environment.
func (f pythonCallFixture) checkoutFiles() map[string]string {
	return map[string]string{
		"app/calc.py": "base calc\n", "app/testing/__init__.py": "from .numbers import two\nhead testing\n", "app/testing/numbers.py": "head numbers\n",
		f.testPath(): f.headTests, "app/tests/data.json": "head data\n", pythonSnapshotPath: "head snapshot\n",
		"app/.venv/pyvenv.cfg": pythonVenvConfig,
	}
}

// pythonCallConfig returns the gate config of a key whose tiers all run pytest in app and set results.
func pythonCallConfig(tiers []int, results string) gateslot.Config {
	declared := map[string]gateslot.Tier{}
	for _, number := range tiers {
		declared[tierName(number)] = gateslot.Tier{Command: "pytest {targets} {args}", Dir: "app", Results: results}
	}
	return gateslot.Config{Scoper: "python", Languages: langtable.Shipped(), Tiers: declared}
}

// redFirstOverBase runs `red-first --gate rf` over head in a new hub, against a commit of base, under gateYAML.
// It returns the verb's exit code and output.
func redFirstOverBase(t *testing.T, gateYAML string, base, head map[string]string) (int, string) {
	t.Helper()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), []byte(gateYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	prime := h.PrimeWorktree()
	plankit.WriteTree(t, prime, base)
	gitkit.Git(t, prime, append([]string{"add"}, slices.Sorted(maps.Keys(base))...)...)
	gitkit.Git(t, prime, "commit", "-q", "-m", "the base")
	rev := gitkit.RevParse(t, prime, "HEAD")
	plankit.WriteTree(t, prime, head)

	var out bytes.Buffer
	code := clihelp.ExecuteIn(Command(), prime, &out, []string{"red-first", "--gate", "rf", "--base", rev})
	return code, out.String()
}

// typescriptCallFixture is the worktree of a typescript call test.
// It holds a module and a test file under web/src, and a test helper under web/test.
// It also holds a module test-utils.ts under web/src, which only the helper imports.
// The diff changes both modules and the helper, and the test file when it names one.
// The working tree's root tsconfig.json extends a package.
type typescriptCallFixture struct {
	// testFile is the base name of the changed test file under web/src; empty for a diff that changes none.
	testFile string
	// skippedFile is the base name of a second changed test file there; empty for none.
	skippedFile string
	// unreadAliases gives the working tree a root package.json with workspaces, so an import may stay unresolved.
	unreadAliases bool
}

// typescriptHeadHelper is the text of the fixture's test helper in the working tree.
const typescriptHeadHelper = "import '../src/test-utils';\nhead helpers\n"

// testPath returns the worktree-relative slash path of testFile under web/src.
func (f typescriptCallFixture) testPath() string {
	return "web/src/" + f.testFile
}

// withSkippedFile adds the second test file to files with text, when there is one, and returns files.
func (f typescriptCallFixture) withSkippedFile(files map[string]string, text string) map[string]string {
	if f.skippedFile != "" {
		files["web/src/"+f.skippedFile] = text
	}
	return files
}

// changed returns the worktree-relative slash paths that differ between the base and the working tree.
func (f typescriptCallFixture) changed() []string {
	changed := []string{"web/src/halve.ts", "web/src/test-utils.ts", "web/test/helpers.ts"}
	if f.testFile != "" {
		changed = append(changed, f.testPath())
	}
	if f.skippedFile != "" {
		changed = append(changed, "web/src/"+f.skippedFile)
	}
	return changed
}

// baseFiles returns the files of the base's commit.
func (f typescriptCallFixture) baseFiles() map[string]string {
	files := map[string]string{"web/src/halve.ts": "base halve\n", "web/src/test-utils.ts": "base utils\n", "web/test/helpers.ts": "base helpers\n"}
	if f.testFile != "" {
		files[f.testPath()] = "base test\n"
	}
	return f.withSkippedFile(files, "base test\n")
}

// headFiles returns the files of the working tree; installed adds its installed packages at the root.
func (f typescriptCallFixture) headFiles(installed bool) map[string]string {
	files := map[string]string{
		"web/src/halve.ts": "head halve\n", "web/src/test-utils.ts": "head utils\n", "web/test/helpers.ts": typescriptHeadHelper,
		"tsconfig.json": "{\"extends\": \"@tsconfig/node20/tsconfig.json\"}\n",
	}
	if f.testFile != "" {
		files[f.testPath()] = "head test\n"
	}
	if installed {
		files[typescriptInstallMarker] = typescriptInstalled
	}
	if f.unreadAliases {
		files["package.json"] = "{\"workspaces\": []}\n"
	}
	return f.withSkippedFile(files, "head test\n")
}

// checkoutFiles returns the files a checkout of the base holds when a tier runs.
// They are the base's module, the working tree's test file and helper, and the linked packages.
func (f typescriptCallFixture) checkoutFiles() map[string]string {
	utils := "head utils\n"
	if f.unreadAliases {
		utils = "base utils\n"
	}
	return f.withSkippedFile(map[string]string{
		"web/src/halve.ts": "base halve\n", "web/src/test-utils.ts": utils, "web/test/helpers.ts": typescriptHeadHelper,
		f.testPath(): "head test\n", typescriptInstallMarker: typescriptInstalled,
	}, "head test\n")
}

// writeDotnetFixture commits the files of the .NET fixture in a fresh git repository outside every hub.
// It returns the repository root and the NuGet global-packages folder the restores read.
// It fails the test when dotnet has no SDK or the test packages are not in the global-packages folder.
func writeDotnetFixture(t *testing.T, dotnet string) (repo, packages string) {
	t.Helper()
	files, packages := dotnetFixtureFiles(t, dotnet)
	repo = plankit.Repo(t, files)
	gitkit.Git(t, repo, "init", "-q")
	gitkit.Git(t, repo, "add", "-A")
	gitkit.Git(t, repo, "commit", "-q", "-m", "the .NET fixture")
	return repo, packages
}

// dotnetFixtureFiles returns the files of a .NET solution by worktree-relative path,
// and the NuGet global-packages folder the restores read.
// The solution holds two production projects, Circles with a Circle type and Squares with a Square type.
// One NUnit test project references both, with a test class naming each type.
// The fixture is shaped so MSBuild builds two projects in parallel and starts an out-of-process node.
// The worktree's own gate.yaml, at `_lym/config/gate.yaml`, selects the dotnet scoper.
// It names a shared build of the solution and a vstest tier that runs the test project without building.
// It fails the test when dotnet has no SDK or the test packages are not in the global-packages folder.
func dotnetFixtureFiles(t *testing.T, dotnet string) (files map[string]string, packages string) {
	t.Helper()

	framework, packages := requireDotnetTestPackages(t, dotnet)
	testProject := `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
    <IsPackable>false</IsPackable>
  </PropertyGroup>
  <ItemGroup>
` + dotnetPackageReferences + `  </ItemGroup>
  <ItemGroup>
    <ProjectReference Include="..\Circles\Circles.csproj" />
    <ProjectReference Include="..\Squares\Squares.csproj" />
  </ItemGroup>
</Project>
`
	library := func(typeName, member string) string {
		return "namespace " + typeName + "s;\n\npublic class " + typeName + "\n{\n    public double " + member + " = 1;\n\n    public double Area() => 3.14 * " + member + " * " + member + ";\n}\n"
	}
	libraryProject := `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
  </PropertyGroup>
</Project>
`
	tests := func(typeName string) string {
		return "using NUnit.Framework;\nusing " + typeName + "s;\n\nnamespace Fixture.Tests;\n\n[TestFixture]\npublic class " + typeName + "Tests\n{\n    [Test]\n    public void AreaIsPositive() { Assert.That(new " + typeName + "().Area(), Is.GreaterThan(0)); }\n\n    [Test]\n    public void AreaGrowsWithSize() { Assert.That(new " + typeName + "().Area(), Is.LessThan(100)); }\n}\n"
	}

	quotedPackages, err := verifyrun.QuoteArg(runtime.GOOS, packages)
	if err != nil {
		t.Fatalf("quote %s for the shell: %v", packages, err)
	}
	gateYAML, err := yaml.Marshal(map[string]any{
		"slots": 1,
		"languages": map[string]any{
			"dotnet": map[string]any{"build": map[string]any{"command": "dotnet build Fixture.sln -m --source " + quotedPackages, "timeout_min": 5}},
		},
		"tiers": map[string]any{
			"tier0": map[string]any{
				"command":      "dotnet test {targets} --no-build {filter}",
				"all_targets":  "Fixture.Tests/Fixture.Tests.csproj",
				"counter":      "vstest",
				"shared_build": true,
				"timeout_min":  5,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	return map[string]string{
		".gitignore":                         "bin/\nobj/\n.lym/\n",
		"_lym/config/gate.yaml":              string(gateYAML),
		"Fixture.sln":                        dotnetSolution,
		"Circles/Circles.csproj":             libraryProject,
		"Circles/Circle.cs":                  library("Circle", "Radius"),
		"Squares/Squares.csproj":             libraryProject,
		"Squares/Square.cs":                  library("Square", "Side"),
		"Fixture.Tests/Fixture.Tests.csproj": testProject,
		"Fixture.Tests/CircleTests.cs":       tests("Circle"),
		"Fixture.Tests/SquareTests.cs":       tests("Square"),
	}, packages
}

// runDotnetProbe runs dotnet with args in dir and returns its combined output.
// The run has telemetry, the banner and the first-run setup off.
func runDotnetProbe(dotnet, dir string, args ...string) ([]byte, error) {
	cmd := execkit.Command(dotnet, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), dotnetEnv()...)
	return cmd.CombinedOutput()
}

// runPytest runs `python -m pytest args` in dir and returns its combined output.
func runPytest(t *testing.T, python, dir string, args ...string) (string, error) {
	t.Helper()
	return runInDir(t, dir, python, append([]string{"-m", "pytest"}, args...)...)
}

// runInDir runs name with args in dir, with no Python bytecode written, and returns its combined output.
func runInDir(t *testing.T, dir, name string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := execkit.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	return output.String(), err
}

// newStrayRepo returns a git repository root that ignores `*.ignored` and holds no other file.
func newStrayRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	gitkit.Git(t, root, "init", "-q")
	gitkit.CommitFile(t, root, ".gitignore", "*.ignored\n", "ignore")
	return root
}

// strayRequest returns a request rooted at root that writes its stderr lines to stderr.
func strayRequest(root string, stderr io.Writer) testRequest {
	return testRequest{root: root, stderr: stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
}

// strayRun returns a tier1 run of command with one invocation in each of dirs.
func strayRun(command string, dirs ...string) tierRun {
	var invocations []invocation
	for _, dir := range dirs {
		invocations = append(invocations, invocation{dir: dir})
	}
	return tierRun{number: 1, tier: gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1}, invocations: invocations}
}

// strayLinePrefix returns the opening of the stray-file line that names files.
func strayLinePrefix(files ...string) string {
	quoted := make([]string, len(files))
	for i, name := range files {
		quoted[i] = strconv.Quote(name)
	}
	return "gate test: tier1 left new untracked files in the worktree: " + strings.Join(quoted, ", ") + "; "
}

// verifyCard returns a plan card whose `**Verify:**` line is verify.
func verifyCard(number int, slug, verify string) plankit.Card {
	return plankit.Card{Number: number, Slug: slug, Verify: verify, Groups: []plankit.Group{{Label: "Edit", Targets: []string{"x.go"}}}}
}

// writeTierModule writes a module with package a, whose test requires tier 1, and package b, whose test requires tier 0.
func writeTierModule(t *testing.T) string {
	t.Helper()
	moduleDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(moduleDir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const header = "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n"
	for dir, tier := range map[string]string{"a": "1", "b": "0"} {
		if err := os.MkdirAll(filepath.Join(moduleDir, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		content := header + "func TestP(t *testing.T) {\n\ttiergate.Require(t, " + tier + ")\n}\n"
		if err := os.WriteFile(filepath.Join(moduleDir, dir, "p_test.go"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return moduleDir
}
