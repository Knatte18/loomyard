// config_test.go covers loading the hub-wide gate config over a bare temp directory.
// The directory holds a gate.yaml and nothing else: no hub and no git.

package gateslot

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestConfigSpec_SetNestedKeys pins that a hub --set reaches one key inside a declared tier or the build step.
// A number decodes as a number and an env value as a string, so the hub file still loads.
// A key no tier holds is refused naming it, leaving the hub file byte for byte.
func TestConfigSpec_SetNestedKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, key := range []string{PackageBudgetSecKey, PackageBudgetExemptKey, PackageCountMarginKey, PackageCPUFactorKey} {
		if got := ConfigSpec().Categories[key]; got != configengine.CategoryGuard {
			t.Errorf("ConfigSpec().Categories[%q] = %v; want the guard category, so no run's agent lifts its package's budget", key, got)
		}
	}
	dirs := configengine.Dirs{Board: seedGateConfig(t, baseKeys+tier0Flow)}
	pairs := []yamlengine.KV{
		{Key: "tiers.tier0.env.LYM_TEST_TIER", Value: "0"},
		{Key: "tiers.tier0.timeout_min", Value: "30"},
		{Key: "build.command", Value: "go build ./..."},
		{Key: "build.timeout_min", Value: "5"},
		{Key: "build.env.CGO_ENABLED", Value: "0"},
	}
	if _, err := configengine.Set(dirs, ConfigSpec(), configengine.LayerDefault, pairs); err != nil {
		t.Fatalf("Set() = %v; want nil", err)
	}
	cfg, err := LoadConfig(dirs)
	if err != nil {
		t.Fatalf("LoadConfig() = %v; want nil", err)
	}
	tier := cfg.Tiers["tier0"]
	if tier.Command != "go test -json {targets} {args}" || tier.TimeoutMin != 30 || !maps.Equal(tier.Env, map[string]string{"LYM_TEST_TIER": "0"}) {
		t.Errorf("LoadConfig() tier0 = %+v; want command kept, timeout_min 30 and env LYM_TEST_TIER=0", tier)
	}
	if cfg.Build.Command != "go build ./..." || cfg.Build.TimeoutMin != 5 || !maps.Equal(cfg.Build.Env, map[string]string{"CGO_ENABLED": "0"}) {
		t.Errorf("LoadConfig() build = %+v; want command go build ./..., timeout_min 5 and env CGO_ENABLED=0", cfg.Build)
	}

	path := configengine.ConfigFile(dirs.Board, "gate")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = configengine.Set(dirs, ConfigSpec(), configengine.LayerDefault, []yamlengine.KV{{Key: "tiers.tier0.envv.X", Value: "1"}})
	if err == nil || !strings.Contains(err.Error(), "tiers.tier0 holds no key envv") {
		t.Errorf("Set(tiers.tier0.envv.X) = %v; want a refusal naming envv", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("hub file after the refusal = %q; want it unchanged %q", after, before)
	}
}

var templateDefaults = Config{
	Slots: 2, BusyQuitSec: 120, MemoryQuitMB: 4096, FixerTimeoutMin: 30, PlanTier0BudgetSec: 60, PackageBudgetSec: 60,
	PackageCountMargin: 0.2, PackageCPUFactor: 1.5, Format: true,
	Gates: map[string]GateKey{
		"card":            {Tiers: []int{0}, Scope: "card", Lints: []string{"comments", "pattern"}, Fixer: "sonnet[medium]"},
		"batch":           {Tiers: []int{0}, Scope: "card"},
		"webster":         {Tiers: []int{0}, Scope: "all"},
		"finalize":        {Tiers: []int{0}, Scope: "all"},
		"adopt":           {Tiers: []int{0}, Scope: "all"},
		"webster-fix":     {Tiers: []int{0}, Scope: "diff"},
		"darn-write":      {Tiers: []int{0}, Scope: "own"},
		"code-burler-fix": {Tiers: []int{0}, Scope: "own", Lints: []string{"comments"}},
		"pr-review":       {Tiers: []int{0}, Scope: "diff"},
		"upkeep":          {Tiers: []int{0}, Scope: "marked"},

		"harden-live":       {Tiers: []int{0}, Scope: "diff"},
		"harden-burler-fix": {Tiers: []int{0}, Scope: "diff"},
	},
	Scoper: "none",
	Farm:   FarmConfig{Transport: FarmTransportDirect, Packages: []string{"gcc", "git", "tmux", "jq"}},
}

// equateEmpty makes a nil and an empty map or slice equal:
// a Config holds either for an empty gate.yaml collection.
// It leaves out the language table, which every load takes whole from the shipped one.
var equateEmpty = cmp.Options{cmpopts.EquateEmpty(), cmpopts.IgnoreFields(Config{}, "Languages")}

// hubWith returns the template defaults with mutate applied to a copy.
func hubWith(mutate func(*Config)) Config {
	cfg := templateDefaults
	cfg.Tiers = map[string]Tier{}
	cfg.TierParallel = map[string]int{}
	mutate(&cfg)
	return cfg
}

// unparsableFixerRefusal is the refusal of a card key whose fixer value is text modelspec.Parse rejects.
func unparsableFixerRefusal(spec string) string {
	_, err := modelspec.Parse(spec)
	return fmt.Sprintf(`config key "gate.gates.card.fixer": %q is no model-spec: %v; set a model-spec such as sonnet[medium], or "" to turn the fixer off, with "lym config gate" from the prime%s`, spec, err, roleClause)
}

// fixIt is the way forward every key refusal of a load carries.
const fixIt = `; fix it with "lym config gate" from the prime` + roleClause

// baseKeys is a hub file holding the slot keys alone, so a row states only the keys it tests.
const baseKeys = "slots: 2\n"

// hubTier0 is a hub file declaring tier0, so a machine gate.tier_parallel entry for it takes part in the load.
const hubTier0 = baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest}}`

// machineBadParallel is a machine file whose gate.tier_parallel entry the load refuses.
const machineBadParallel = "tier_parallel:\n  tier0: 0\n"

// badParallelKey is the key a refusal of machineBadParallel names.
const badParallelKey = `config key "gate.tier_parallel.tier0": "0"`

// tier0Flow is a tiers block whose tier0 is written whole in flow form, with parallel and slots absent.
const tier0Flow = `tiers:
  tier0: {command: "go test -json {targets} {args}", all_targets: ./..., timeout_min: 60, counter: go-json}
`

func seedGateConfig(t *testing.T, contents string) string {
	t.Helper()
	baseDir := t.TempDir()
	configDir := filepath.Join(baseDir, "_lym", "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if contents != "" {
		if err := os.WriteFile(filepath.Join(configDir, "gate.yaml"), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return baseDir
}

// TestConfig_LanguageRowReads pins the gate's reads of the hub's row:
// the red-first kind, the Go extras and the comment lint extensions.
// Go runs its changed tests by overlay, takes Go's extras and lints its source files' comments;
// Python runs its changed tests in a checkout of the base.
// A row without Go's extras lints no file, and a config naming no row of its table gets the zero row.
// The extras registry covers every gate extras kind the table declares.
func TestConfig_LanguageRowReads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.ExtrasKinds() {
		if _, ok := goExtrasByKind[kind]; !ok {
			t.Errorf("goExtrasByKind holds no entry for the gate extras kind %s; want one per declared kind", kind)
		}
	}
	tests := []struct {
		scoper       string
		wantRedFirst langtable.RedFirstKind
		wantExtras   bool
		// wantCommentExtensions are the extensions the comment lint reads.
		wantCommentExtensions []string
	}{
		{"go", langtable.RedFirstGoOverlay, true, []string{".go"}},
		{"python", langtable.RedFirstPythonCheckout, false, nil},
		{"no-such-row", langtable.RedFirstNone, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.scoper, func(t *testing.T) {
			t.Parallel()
			cfg := Config{Scoper: tt.scoper, Languages: langtable.Shipped()}
			if got := cfg.RedFirstMode(); got != tt.wantRedFirst {
				t.Errorf("Config{Scoper: %q}.RedFirstMode() = %v; want %v", tt.scoper, got, tt.wantRedFirst)
			}
			if got := cfg.GoExtras(); got != tt.wantExtras {
				t.Errorf("Config{Scoper: %q}.GoExtras() = %t; want %t", tt.scoper, got, tt.wantExtras)
			}
			if got := cfg.CommentLintExtensions(); !slices.Equal(got, tt.wantCommentExtensions) {
				t.Errorf("Config{Scoper: %q}.CommentLintExtensions() = %q; want %q", tt.scoper, got, tt.wantCommentExtensions)
			}
		})
	}
}

// TestConfig_NarrowingTrusted pins which changes a narrowed gate is trusted over:
// under the go scoper, Go files outside testdata and files under docs/ alone; under any other scoper, none.
func TestConfig_NarrowingTrusted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		scoper string
		paths  []string
		want   bool
	}{
		{"GoFilesAndDocs", "go", []string{"cmd/lym/main.go", "docs/overview.md", "internal/a/a_test.go"}, true},
		{"NoChange", "go", nil, true},
		{"TemplateBesideGoFile", "go", []string{"internal/a/a.go", "internal/a/template.yaml"}, false},
		{"MarkdownOutsideDocs", "go", []string{"internal/a/SKILL.md"}, false},
		{"ModuleFile", "go", []string{"go.mod"}, false},
		{"GoFileUnderTestdata", "go", []string{"internal/a/testdata/fixture/b.go"}, false},
		{"DocsUnderAPackage", "go", []string{"internal/docs/a.txt"}, false},
		{"NoneScoper", "none", []string{"internal/a/a.go"}, false},
		{"DotnetScoper", "dotnet", []string{"src/A.cs"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := (Config{Scoper: tt.scoper, Languages: langtable.Shipped()}).NarrowingTrusted(tt.paths); got != tt.want {
				t.Errorf("Config{Scoper: %q}.NarrowingTrusted(%q) = %t; want %t", tt.scoper, tt.paths, got, tt.want)
			}
		})
	}
}

// TestResolveCommandDir pins the one base every hub command's dir resolves against:
// the anchor for no dir, the worktree root for a relative dir, and an absolute dir as written.
func TestResolveCommandDir(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	anchor := filepath.Join(root, "dotnet")
	absolute := t.TempDir()
	tests := []struct {
		name string
		dir  string
		want string
	}{
		{"NoDirRunsInTheAnchor", "", anchor},
		{"ARelativeDirJoinsTheWorktreeRoot", "dotnet", filepath.Join(root, "dotnet")},
		{"DotIsTheWorktreeRoot", ".", root},
		{"AnAbsoluteDirIsKept", absolute, absolute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ResolveCommandDir(root, anchor, tt.dir); got != tt.want {
				t.Errorf("ResolveCommandDir(%q, %q, %q) = %q; want %q", root, anchor, tt.dir, got, tt.want)
			}
		})
	}
}

// TestCheckDirs pins that a tier or build dir resolving to no existing directory is refused.
// The refusal names its key and the resolved path; existing and unset dirs pass.
func TestCheckDirs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	anchor := filepath.Join(root, "dotnet")
	if err := os.MkdirAll(anchor, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "afile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const tier1 = "  tier1: {command: run, timeout_min: 1, counter: vstest}\n"
	tests := []struct {
		name  string
		tiers string
		build string
		// wantErr are the texts the refusal names; empty when the dirs pass.
		wantErr []string
	}{
		{
			name:  "ExistingAndUnsetDirsPass",
			tiers: "tiers:\n  tier0: {command: run, dir: dotnet, timeout_min: 1, counter: vstest}\n" + tier1,
			build: "build: {command: make, timeout_min: 1}\n",
		},
		{
			name:    "AMissingTierDirIsRefused",
			tiers:   "tiers:\n  tier0: {command: run, dir: dotnet/dotnet, timeout_min: 1, counter: vstest}\n",
			build:   "build: {}\n",
			wantErr: []string{`key "gate.tiers.tier0.dir"`, filepath.Join(root, "dotnet", "dotnet"), `"lym config gate" from the prime`},
		},
		{
			name:    "ADirNamingARegularFileIsRefused",
			tiers:   "tiers:\n  tier0: {command: run, dir: afile, timeout_min: 1, counter: vstest}\n",
			build:   "build: {}\n",
			wantErr: []string{`key "gate.tiers.tier0.dir"`, filepath.Join(root, "afile")},
		},
		{
			name:    "AMissingBuildDirIsRefused",
			tiers:   "tiers:\n" + tier1,
			build:   "build: {command: make, dir: gone, timeout_min: 1}\n",
			wantErr: []string{`key "gate.build.dir"`, filepath.Join(root, "gone")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			contents := strings.Replace(strings.Replace(ConfigTemplate(), "\ntiers: {}\n", "\n"+tt.tiers, 1), "\nbuild: {}\n", "\n"+tt.build, 1)
			err := CheckDirs(configengine.Dirs{Board: seedGateConfig(t, contents)}, root, anchor)
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Errorf("CheckDirs() = %v; want nil", err)
				}
				return
			}
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("CheckDirs() = %v; want an error naming %q", err, want)
				}
			}
		})
	}
}

// TestLoadConfig_TierCounterRulesComeFromTheDeclarations drives a tier through every counter kind langtable declares.
// Each kind's tier loads with the results format the declaration names, and with none where the declaration lets it.
// It is refused with any other format.
// test_cache loads only on a kind whose declaration lets it keep a test cache.
func TestLoadConfig_TierCounterRulesComeFromTheDeclarations(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	formats := []langtable.ResultsFormat{langtable.ResultsNone, langtable.ResultsTRX, langtable.ResultsJUnit}
	tierLine := func(kind langtable.CounterKind, format langtable.ResultsFormat, testCache bool) string {
		line := `tiers: {tier0: {command: "run {args}", timeout_min: 5, counter: ` + kind.String()
		if format != langtable.ResultsNone {
			line += ", results: " + format.String()
		}
		if testCache {
			line += ", test_cache: true"
		}
		return line + "}}\n"
	}
	for _, kind := range langtable.CounterKinds() {
		declared := kind.Declaration()
		for _, format := range formats {
			formatName := format.String()
			if format == langtable.ResultsNone {
				formatName = "none"
			}
			t.Run(kind.String()+"_Results_"+formatName, func(t *testing.T) {
				t.Parallel()
				_, err := LoadConfig(configengine.Dirs{Board: seedGateConfig(t, baseKeys+tierLine(kind, format, false))})
				wantLoads := format == declared.Results || (format == langtable.ResultsNone && declared.ResultsOptional)
				if loads := err == nil; loads != wantLoads {
					t.Errorf("LoadConfig(counter %s, results %q) error = %v; want it to load %t", kind, format, err, wantLoads)
				}
			})
		}
		t.Run(kind.String()+"_TestCache", func(t *testing.T) {
			t.Parallel()
			_, err := LoadConfig(configengine.Dirs{Board: seedGateConfig(t, baseKeys+tierLine(kind, declared.Results, true))})
			if loads := err == nil; loads != declared.TestCache {
				t.Errorf("LoadConfig(counter %s, test_cache true) error = %v; want it to load %t", kind, err, declared.TestCache)
			}
		})
	}
}

func TestLoadConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		contents string
		want     Config
		wantErr  string
	}{
		{"template loads to its defaults", ConfigTemplate(), hubWith(func(*Config) {}), ""},
		{"zero slots", "slots: 0\n", Config{}, `config key "gate.slots": 0; want at least 1; fix it with "lym config gate" from the prime` + roleClause},
		{"a retired go_parallel still loads, whatever its value", "slots: 2\ngo_parallel: 0\n", hubWith(func(*Config) {}), ""},
		{"a retired cli_wait_sec still loads", "slots: 3\ncli_wait_sec: 180\n", hubWith(func(c *Config) { c.Slots = 3 }), ""},
		{"a retired guard_tier still loads", "slots: 3\nguard_tier: 1\n", hubWith(func(c *Config) { c.Slots = 3 }), ""},
		{"a retired test_map_max_age_days still loads, whatever its value", "slots: 3\ntest_map_max_age_days: 0\n", hubWith(func(c *Config) { c.Slots = 3 }), ""},
		{"retired report-step keys still load", baseKeys + "redundancy_budget_min: 10\nmutation_max_mutants: 40\n", hubWith(func(*Config) {}), ""},
		{"busy_quit_sec zero turns the watchdog off", "slots: 2\nbusy_quit_sec: 0\n", hubWith(func(c *Config) { c.BusyQuitSec = 0 }), ""},
		{"memory_quit_mb zero turns the memory guard off", "slots: 2\nmemory_quit_mb: 0\n", hubWith(func(c *Config) { c.MemoryQuitMB = 0 }), ""},
		{"format false turns the format step off", baseKeys + "format: false\n", hubWith(func(c *Config) { c.Format = false }), ""},
		{
			"unused_imports turns the removal on and names paths it leaves", baseKeys + "unused_imports: {remove: true, leave_paths: [src/Legacy/]}\n",
			hubWith(func(c *Config) {
				c.UnusedImports = UnusedImportsConfig{Remove: true, LeavePaths: []string{"src/Legacy/"}}
			}), "",
		},
		{"negative memory_quit_mb", baseKeys + "memory_quit_mb: -1\n", Config{}, `config key "gate.memory_quit_mb": -1; want at least 0` + fixIt},
		{"tier with memory_mb 0", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest, memory_mb: 0}}`, Config{}, `config key "gate.tiers.tier0.memory_mb": 0; want at least 1, or no memory_mb for a tier with no cap of its own` + fixIt},
		{
			"a tier in flow form reads parallel and slots as 1", baseKeys + tier0Flow,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "go test -json {targets} {args}", AllTargets: "./...", Parallel: 1, TimeoutMin: 60, Counter: "go-json", Slots: 1}
			}), "",
		},
		{
			"a tier with slots all, covers and every key loads", baseKeys + `tiers:
  tier0: {command: "go test", timeout_min: 5, counter: vstest}
  tier1: {about: integration, command: "go test -tags integration {targets}", all_targets: ./..., dir: sub, env: {GOFLAGS: "-p={parallel}"}, parallel: 3, timeout_min: 30, counter: go-json, covers: [0], slots: all, prebuilt_lym: true, memory_mb: 8192, farm: false}
`,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "go test", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1}
				c.Tiers["tier1"] = Tier{About: "integration", Command: "go test -tags integration {targets}", Dir: "sub", Env: map[string]string{"GOFLAGS": "-p={parallel}"}, AllTargets: "./...", Parallel: 3, TimeoutMin: 30, Counter: "go-json", Covers: []int{0}, Slots: 0, PrebuiltLym: true, MemoryMB: 8192, NoFarm: true}
			}), "",
		},
		{
			"gate keys naming an undeclared tier still load, a tuned key keeping the template's lints", baseKeys + "gates:\n  card: {tiers: [3], scope: card}\n  push: {tiers: [0, 1], scope: diff}\n",
			hubWith(func(c *Config) {
				c.Gates = maps.Clone(templateDefaults.Gates)
				c.Gates["card"] = GateKey{Tiers: []int{3}, Scope: "card", Lints: []string{"comments", "pattern"}, Fixer: "sonnet[medium]"}
				c.Gates["push"] = GateKey{Tiers: []int{0, 1}, Scope: "diff"}
			}), "",
		},
		{
			"a card key with fixer empty loads the fixer off", baseKeys + "gates:\n  card: {fixer: \"\"}\n",
			hubWith(func(c *Config) {
				c.Gates = maps.Clone(templateDefaults.Gates)
				c.Gates["card"] = GateKey{Tiers: []int{0}, Scope: "card", Lints: []string{"comments", "pattern"}}
			}), "",
		},
		{
			"a fixer on a key but card", baseKeys + "gates:\n  webster: {tiers: [0], scope: all, fixer: \"sonnet[medium]\"}\n", Config{},
			`config key "gate.gates.webster.fixer": a fixer is only for the card key, since only its agent call hands a red verdict to a fixer; remove fixer from that key with "lym config gate" from the prime` + roleClause,
		},
		{"an unparsable fixer on the card key", baseKeys + "gates:\n  card: {fixer: \"???\"}\n", Config{}, unparsableFixerRefusal("???")},
		{"fixer_timeout_min zero", baseKeys + "fixer_timeout_min: 0\n", Config{}, `config key "gate.fixer_timeout_min": 0; want at least 1` + fixIt},
		{"plan_tier0_budget_sec negative", baseKeys + "plan_tier0_budget_sec: -1\n", Config{}, `config key "gate.plan_tier0_budget_sec": -1; want at least 0` + fixIt},
		{"package_budget_sec negative", baseKeys + "package_budget_sec: -1\n", Config{}, `config key "gate.package_budget_sec": -1; want at least 0` + fixIt},
		{"package_count_margin negative", baseKeys + "package_count_margin: -0.1\n", Config{}, `config key "gate.package_count_margin": -0.1; want at least 0` + fixIt},
		{
			"package_cpu_factor below 1", baseKeys + "package_cpu_factor: 0.5\n", Config{},
			`config key "gate.package_cpu_factor": 0.5; want at least 1, or 0 to turn the CPU check off` + fixIt,
		},
		{
			"a negative exemption budget", baseKeys + "package_budget_exempt: [{package: example.com/m/a, budget_sec: -5}]\n", Config{},
			`config key "gate.package_budget_exempt": package "example.com/m/a" has budget_sec "-5"; want an integer of at least 0` + fixIt,
		},
		{
			"a package exempted twice", baseKeys + "package_budget_exempt: [{package: example.com/m/a, budget_sec: 300}, {package: example.com/m/a, budget_sec: 400}]\n", Config{},
			`config key "gate.package_budget_exempt": package "example.com/m/a" is listed twice; want one entry per package` + fixIt,
		},
		{
			"exemptions load in order, one at or under the default dropped",
			baseKeys + "package_budget_sec: 30\npackage_budget_exempt: [{package: example.com/m/slow, budget_sec: 300}, {package: example.com/m/cut, budget_sec: 30}, {package: example.com/m/slower, budget_sec: \"600\"}]\n",
			hubWith(func(c *Config) {
				c.PackageBudgetSec = 30
				c.PackageBudgetExempt = []BudgetExemption{{Package: "example.com/m/slow", BudgetSec: 300}, {Package: "example.com/m/slower", BudgetSec: 600}}
			}), "",
		},
		{
			"a tuned key still holding a reports list loads, the list ignored",
			baseKeys + "gates:\n  darn-write: {tiers: [0, 1], scope: diff, reports: [reach, redundancy, mutation]}\n  pr-review: {reports: [], tiers: [0], scope: diff}\n",
			hubWith(func(c *Config) {
				c.Gates = maps.Clone(templateDefaults.Gates)
				c.Gates["darn-write"] = GateKey{Tiers: []int{0, 1}, Scope: "diff"}
			}), "",
		},
		{"scope card on a key but card and batch", baseKeys + "gates:\n  finalize: {tiers: [0], scope: card}\n", Config{}, `config key "gate.gates.finalize": scope card is only for the card and batch keys` + fixIt},
		{"an unknown scope", baseKeys + "gates:\n  finalize: {tiers: [0], scope: some}\n", Config{}, `config key "gate.gates.finalize": scope "some"; want card, diff, own, all or marked` + fixIt},
		{
			"the retired scope coverage names the migrating way forward", baseKeys + "gates:\n  webster-fix: {tiers: [0], scope: coverage}\n", Config{},
			`config key "gate.gates.webster-fix": scope coverage is retired, since the gate no longer selects tests from the coverage maps; set gate.gates.webster-fix.scope to diff with "lym config gate" from the prime` + roleClause,
		},
		{"an unknown lint", baseKeys + "gates:\n  finalize: {tiers: [0], scope: all, lints: [spelling]}\n", Config{}, `config key "gate.gates.finalize": lint "spelling"; want comments, pattern or tiers` + fixIt},
		{
			"a key's lints load in order", baseKeys + "gates:\n  finalize: {tiers: [0], scope: all, lints: [pattern, tiers, comments]}\n",
			hubWith(func(c *Config) {
				c.Gates = maps.Clone(templateDefaults.Gates)
				c.Gates["finalize"] = GateKey{Tiers: []int{0}, Scope: "all", Lints: []string{"pattern", "tiers", "comments"}}
			}), "",
		},
		{"a key in the retired list shape", baseKeys + "gates:\n  card: [0]\n", Config{}, `config key "gate.gates.card": the retired list shape; write it as a mapping with tiers and scope, such as {tiers: [0], scope: diff}, with "lym config gate" from the prime` + roleClause},
		{
			"a manual tier above tier0 loads", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest}, tier3: {command: y, timeout_min: 5, counter: vstest, manual: true}}`,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "x", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1}
				c.Tiers["tier3"] = Tier{Command: "y", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1, Manual: true}
			}), "",
		},
		{"a manual tier0", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest, manual: true}}`, Config{}, `config key "gate.tiers.tier0.manual": true; want false, since tier0 is the tier a call with no tier flag runs` + fixIt},
		{"tier without command", baseKeys + `tiers: {tier0: {timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.command": missing; want the shell command a run executes` + fixIt},
		{"tier without timeout_min", baseKeys + `tiers: {tier0: {command: x, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.timeout_min": missing; want at least 1` + fixIt},
		{"tier with timeout_min 0", baseKeys + `tiers: {tier0: {command: x, timeout_min: 0, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.timeout_min": 0; want at least 1` + fixIt},
		{"tier without counter", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5}}`, Config{}, `config key "gate.tiers.tier0.counter": missing; want go-json, vstest, pytest, vitest or nextest` + fixIt},
		{"tier with an unknown counter", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: tap}}`, Config{}, `config key "gate.tiers.tier0.counter": "tap"; want go-json, vstest, pytest, vitest or nextest` + fixIt},
		{"command with {targets} and no all_targets", baseKeys + `tiers: {tier0: {command: "go test {targets}", timeout_min: 5, counter: go-json}}`, Config{}, `config key "gate.tiers.tier0.all_targets": missing; want the targets of a whole run, since the command holds {targets} or {test_targets}` + fixIt},
		{"command with {test_targets} alone and no all_targets", baseKeys + `tiers: {tier0: {command: "go test {test_targets}", timeout_min: 5, counter: go-json}}`, Config{}, `config key "gate.tiers.tier0.all_targets": missing; want the targets of a whole run, since the command holds {targets} or {test_targets}` + fixIt},
		{"tier with parallel 0", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest, parallel: 0}}`, Config{}, `config key "gate.tiers.tier0.parallel": 0; want at least 1` + fixIt},
		{"tier with slots 0", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest, slots: 0}}`, Config{}, `config key "gate.tiers.tier0.slots": "0"; want all or a count of at least 1` + fixIt},
		{"tier with slots everything", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest, slots: everything}}`, Config{}, `config key "gate.tiers.tier0.slots": "everything"; want all or a count of at least 1` + fixIt},
		{"tier key whose number overflows int", baseKeys + `tiers: {tier99999999999999999999: {command: x, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier99999999999999999999": want a tier number that fits an int, such as tier0` + fixIt},
		{"covers a tier that is not lower", baseKeys + `tiers: {tier1: {command: x, timeout_min: 5, counter: vstest, covers: [1]}}`, Config{}, `config key "gate.tiers.tier1.covers": 1; want tier numbers lower than 1` + fixIt},
		{"tier key not spelled tier<N>", baseKeys + `tiers: {fast: {command: x, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.fast": want a name spelled tier<N>, such as tier0` + fixIt},
		{"unknown scoper", baseKeys + "scoper: ruby\n", Config{}, `config key "gate.scoper": "ruby"; want go, none, dotnet, python, typescript or rust` + fixIt},
		{"scoper dotnet", baseKeys + "scoper: dotnet\n", hubWith(func(c *Config) { c.Scoper = "dotnet" }), ""},
		{"scoper python", baseKeys + "scoper: python\n", hubWith(func(c *Config) { c.Scoper = "python" }), ""},
		{"farm enabled", baseKeys + "farm: {enabled: true}\n", hubWith(func(c *Config) { c.Farm.Enabled = true }), ""},
		{"farm toolchains", baseKeys + "farm: {toolchains: [dotnet]}\n", hubWith(func(c *Config) { c.Farm.Toolchains = []string{"dotnet"} }), ""},
		{"farm peers keep their order", baseKeys + "farm: {peers: [septim, osl46]}\n", hubWith(func(c *Config) { c.Farm.Peers = []string{"septim", "osl46"} }), ""},
		{"a farm peer listed twice", baseKeys + "farm: {peers: [septim, septim]}\n", Config{}, `config key "gate.farm.peers": "septim" is listed twice; want each peer machine once` + fixIt},
		{"a farm peer holding a space", baseKeys + "farm: {peers: [\"sep tim\"]}\n", Config{}, `config key "gate.farm.peers": "sep tim"; want a peer machine name with no space or control character, or unset the key with an empty list` + fixIt},
		{"a farm toolchain listed twice", baseKeys + "farm: {toolchains: [dotnet, dotnet]}\n", Config{}, `config key "gate.farm.toolchains": "dotnet" is listed twice; want each language once` + fixIt},
		{
			"farm tier_parallel loads a count per farm machine, and one a --set writes as a string",
			baseKeys + "tiers: {tier1: {command: x, timeout_min: 5, counter: vstest}, tier2: {command: x, timeout_min: 5, counter: vstest}}\nfarm: {tier_parallel: {septim: {tier1: 16, tier2: \"8\"}, octavia: {tier1: 4}}}\n",
			hubWith(func(c *Config) {
				c.Tiers["tier1"] = Tier{Command: "x", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1}
				c.Tiers["tier2"] = Tier{Command: "x", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1}
				c.Farm.TierParallel = map[string]map[string]int{"septim": {"tier1": 16, "tier2": 8}, "octavia": {"tier1": 4}}
			}), "",
		},
		{"farm tier_parallel for an undeclared tier loads and is dropped", baseKeys + "farm: {tier_parallel: {septim: {tier7: 2}}}\n", hubWith(func(c *Config) {}), ""},
		{"farm tier_parallel 0", baseKeys + "farm: {tier_parallel: {septim: {tier1: 0}}}\n", Config{}, `config key "gate.farm.tier_parallel.septim.tier1": "0"; want an integer of at least 1` + fixIt},
		{
			"farm tier_parallel keyed by tier alone", baseKeys + "farm: {tier_parallel: {tier1: 8}}\n", Config{},
			`config key "gate.farm.tier_parallel.tier1": "8"; want a mapping of tier name to count under the farm machine's name, such as gate.farm.tier_parallel.<farm machine>.<tier>` + fixIt,
		},
		{
			"a risk mapping loads all four keys", baseKeys + `risk: {high_paths: ["core/*"], low_paths: ["*.md"], high_profile: wide, low_profile: speed}` + "\n",
			hubWith(func(c *Config) {
				c.Risk = RiskConfig{HighPaths: []string{"core/*"}, LowPaths: []string{"*.md"}, HighProfile: "wide", LowProfile: "speed"}
			}), "",
		},
		{
			"filter, shared_build and carry false beside a build and inert_paths", baseKeys + `tiers: {tier0: {command: "dotnet test {filter}", filter: "Category!=Slow", shared_build: true, carry: false, timeout_min: 5, counter: vstest}, tier1: {command: x, timeout_min: 5, counter: vstest, carry: true}}
build: {command: "dotnet build", timeout_min: 10}
inert_paths: ["*.md", "docs/*"]
`,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "dotnet test {filter}", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1, Filter: "Category!=Slow", SharedBuild: true, NoCarry: true}
				c.Tiers["tier1"] = Tier{Command: "x", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1}
				c.Build = BuildStep{Command: "dotnet build", TimeoutMin: 10}
				c.InertPaths = []string{"*.md", "docs/*"}
			}), "",
		},
		{
			"test_cache true loads on a go-json tier", baseKeys + `tiers: {tier0: {command: "go test {args}", test_cache: true, timeout_min: 5, counter: go-json}}`,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "go test {args}", Parallel: 1, TimeoutMin: 5, Counter: "go-json", Slots: 1, TestCache: true}
			}), "",
		},
		{
			"results trx loads on a vstest tier whose command holds {args}", baseKeys + `tiers: {tier0: {command: "dotnet test {args}", results: trx, timeout_min: 5, counter: vstest}}`,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "dotnet test {args}", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1, Results: "trx"}
			}), "",
		},
		{
			"results junit loads on a pytest tier whose command holds {args}", baseKeys + `tiers: {tier0: {command: "python3 -m pytest {args}", results: junit, timeout_min: 5, counter: pytest}}`,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "python3 -m pytest {args}", Parallel: 1, TimeoutMin: 5, Counter: "pytest", Slots: 1, Results: "junit"}
			}), "",
		},
		{"test_cache on a vstest tier", baseKeys + `tiers: {tier0: {command: x, test_cache: true, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.test_cache": true, but the counter "vstest" keeps no test result cache; want counter go-json, or no test_cache` + fixIt},
		{"diff_only beside carry false", baseKeys + `tiers: {tier0: {command: x, diff_only: true, carry: false, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.diff_only": true beside gate.tiers.tier0.carry false, which runs the tier whole; want one of the two dropped` + fixIt},
		{
			"watch_paths loads in order", baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest}, tier5: {command: x, manual: true, watch_paths: ["lymnet/farm*/*", "*.sum"], timeout_min: 5, counter: vstest}}`,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "x", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1}
				c.Tiers["tier5"] = Tier{Command: "x", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1, Manual: true, WatchPaths: []string{"lymnet/farm*/*", "*.sum"}}
			}), "",
		},
		{"a malformed watch_paths pattern", baseKeys + `tiers: {tier0: {command: x, watch_paths: ["lymnet/["], timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.watch_paths": "lymnet/[" is malformed: syntax error in pattern; want path.Match patterns` + fixIt},
		{"filter on a command with no {filter}", baseKeys + `tiers: {tier0: {command: x, filter: "A", timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.filter": set, but the command holds no {filter}; want {filter} in the command or no filter` + fixIt},
		{
			"test_timeout_min defaults or loads on a command with {test_timeout}", baseKeys + `tiers: {tier0: {command: "go test -timeout {test_timeout}", timeout_min: 30, counter: go-json}, tier1: {command: "go test -timeout {test_timeout}", test_timeout_min: 25, timeout_min: 30, counter: go-json}}`,
			hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "go test -timeout {test_timeout}", Parallel: 1, TimeoutMin: 30, TestTimeoutMin: DefaultTestTimeoutMin, Counter: "go-json", Slots: 1}
				c.Tiers["tier1"] = Tier{Command: "go test -timeout {test_timeout}", Parallel: 1, TimeoutMin: 30, TestTimeoutMin: 25, Counter: "go-json", Slots: 1}
			}), "",
		},
		{"test_timeout_min on a command with no {test_timeout}", baseKeys + `tiers: {tier0: {command: x, test_timeout_min: 25, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.test_timeout_min": set, but the command holds no {test_timeout}; want {test_timeout} in the command or no test_timeout_min` + fixIt},
		{"test_timeout_min 0", baseKeys + `tiers: {tier0: {command: "t {test_timeout}", test_timeout_min: 0, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.test_timeout_min": 0; want at least 1` + fixIt},
		{"results other than trx", baseKeys + `tiers: {tier0: {command: "dotnet test {args}", results: xml, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.results": "xml"; want trx, junit or no results` + fixIt},
		{"a pytest tier with no results", baseKeys + `tiers: {tier0: {command: "python3 -m pytest {args}", timeout_min: 5, counter: pytest}}`, Config{}, `config key "gate.tiers.tier0.counter": "pytest", but no results junit is set; want results junit, since the counts come from the results file the gate asks for` + fixIt},
		{"results junit on a vstest tier", baseKeys + `tiers: {tier0: {command: "dotnet test {args}", results: junit, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.results": "junit", but the counter "vstest" reads results trx; want results trx, or no results` + fixIt},
		{"results junit on a command with no {args}", baseKeys + `tiers: {tier0: {command: "python3 -m pytest", results: junit, timeout_min: 5, counter: pytest}}`, Config{}, `config key "gate.tiers.tier0.results": "junit", but the command holds no {args}; want {args} in the command, where the gate puts the words that write the results file, or no results` + fixIt},
		{"results trx on a go-json tier", baseKeys + `tiers: {tier0: {command: "go test {args}", results: trx, timeout_min: 5, counter: go-json}}`, Config{}, `config key "gate.tiers.tier0.results": "trx", but the counter "go-json" reads no results file; want no results` + fixIt},
		{"build without command", baseKeys + "build: {dir: x, timeout_min: 5}\n", Config{}, `config key "gate.build.command": missing; want the shell command the build runs` + fixIt},
		{"build without timeout_min", baseKeys + "build: {command: b}\n", Config{}, `config key "gate.build.timeout_min": missing; want at least 1` + fixIt},
		{"build with timeout_min 0", baseKeys + "build: {command: b, timeout_min: 0}\n", Config{}, `config key "gate.build.timeout_min": 0; want at least 1` + fixIt},
		{"shared_build with no build step", baseKeys + `tiers: {tier0: {command: x, shared_build: true, timeout_min: 5, counter: vstest}}`, Config{}, `config key "gate.tiers.tier0.shared_build": true, but the hub declares no build step; want a build step or shared_build false` + fixIt},
		{"refuse_raw entry with a double space", baseKeys + `refuse_raw: ["go  test"]`, Config{}, `config key "gate.refuse_raw": "go  test"; want one or more words of letters, digits, '.', '_' and '-' separated by single spaces` + fixIt},
		{"covers a negative tier", baseKeys + `tiers: {tier1: {command: x, timeout_min: 5, counter: vstest, covers: [-1]}}`, Config{}, `config key "gate.tiers.tier1.covers": -1; want tier numbers lower than 1` + fixIt},
		{"refuse_raw entry with a shell character", baseKeys + `refuse_raw: ["go;test"]`, Config{}, `config key "gate.refuse_raw": "go;test"; want one or more words of letters, digits, '.', '_' and '-' separated by single spaces` + fixIt},
		{"absent busy_quit_sec takes the template value", "slots: 2\n", hubWith(func(*Config) {}), ""},
		{"negative busy_quit_sec", "slots: 2\nbusy_quit_sec: -1\n", Config{}, `config key "gate.busy_quit_sec": -1; want at least 0; fix it with "lym config gate" from the prime` + roleClause},
		{"absent file names the one way forward", "", Config{}, `gate config absent; run "lym fabric reconcile"; a session lym refuses the verb from reports status: FAILED and the orch runs it`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := LoadConfig(configengine.Dirs{Board: seedGateConfig(t, tc.contents)})
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("LoadConfig() error = %v; want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig() error = %v; want none", err)
			}
			if diff := cmp.Diff(tc.want, got, equateEmpty); diff != "" {
				t.Fatalf("LoadConfig() mismatch (-want +got):\n%s", diff)
			}
		})
	}

	for _, key := range []string{"slots", "busy_quit_sec"} {
		t.Run("a local "+key+" is refused naming the local file and the key", func(t *testing.T) {
			t.Parallel()
			board, anchor := seedGateConfig(t, ConfigTemplate()), seedGateConfig(t, "")
			if err := os.MkdirAll(configengine.ScratchDir(anchor), 0o755); err != nil {
				t.Fatal(err)
			}
			localPath := configengine.LocalFile(anchor, "gate")
			if err := os.WriteFile(localPath, []byte(key+": 9\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			_, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
			if !errors.Is(err, configengine.ErrInvalid) {
				t.Fatalf("LoadConfig() error = %v; want ErrInvalid", err)
			}
			for _, want := range []string{localPath, key, "remove " + localPath + ", which takes no gate key"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("LoadConfig() error = %q; want it to contain %q", err.Error(), want)
				}
			}
		})
	}

	// refusedListen lists the key and the way forward a refused machine gate.farm.listen names.
	refusedListen := func(listen string) func(hub, machine string) []string {
		return func(string, string) []string {
			return []string{`config key "gate.farm.listen": "` + listen + `"`, `"lym config gate --layer machine --unset farm.listen" from the prime`}
		}
	}

	machineTests := []struct {
		name string
		// hub is the hub file's contents; "" leaves it absent.
		hub     string
		machine string
		// boardOnly loads with no anchor, as a hub-file check does.
		boardOnly bool
		want      Config
		// wantErr is the exact message, built from the hub and machine file paths.
		wantErr func(hub, machine string) string
		// wantInvalid requires the error to be marked configengine.ErrInvalid.
		wantInvalid bool
		// wantContains lists text a failure must hold, for the paths and keys a row does not pin whole.
		wantContains func(hub, machine string) []string
		// wantMissing lists text a failure must not hold.
		wantMissing func(hub, machine string) []string
		wantAbsent  bool
		// wantListen is the decoded gate.farm.listen of a load that passes.
		wantListen string
		// local is the anchor's local override file contents; "" leaves it absent.
		local string
		// anchorWithoutLym marks an anchor with no _lym/, so the load never stacks the local file.
		anchorWithoutLym bool
		// wantLocalClause requires the failure to name the local file for removal, ahead of the role clause.
		wantLocalClause bool
	}{
		{
			name: "a local file the load refuses is named for removal ahead of the role clause", hub: hubTier0, machine: machineBadParallel, local: "slots: 9\n",
			wantInvalid: true, wantLocalClause: true,
		},
		{
			name: "a local file under an anchor with no _lym is left out of the way forward", hub: hubTier0, machine: machineBadParallel, local: "slots: 9\n", anchorWithoutLym: true,
			wantContains: func(hub, machine string) []string { return []string{badParallelKey} },
			wantMissing:  func(hub, machine string) []string { return []string{"remove", "takes no gate key"} },
		},
		{
			name: "a comment-only local file is left out of the way forward", hub: hubTier0, machine: machineBadParallel, local: "# nothing set\n",
			wantContains: func(hub, machine string) []string { return []string{badParallelKey} },
			wantMissing:  func(hub, machine string) []string { return []string{"takes no gate key"} },
		},
		{
			name: "a machine go_parallel is dropped as retired", hub: baseKeys, machine: "go_parallel: 8\n",
			want: hubWith(func(*Config) {}),
		},
		{
			name: "a machine retired farm.slots loads and is kept as the retired count", hub: baseKeys, machine: "farm:\n  slots: 8\n",
			want: hubWith(func(c *Config) { c.RetiredFarmSlots = 8 }),
		},
		{
			name: "a machine farm.peers entry decodes in its order", hub: baseKeys, machine: "farm:\n  peers: [septim, neve]\n",
			want: hubWith(func(c *Config) { c.Farm.Peers = []string{"septim", "neve"} }),
		},
		{
			name: "a machine tier_parallel entry beats the tier's own parallel", hub: baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest, parallel: 4}}`, machine: "tier_parallel:\n  tier0: 2\n",
			want: hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "x", Parallel: 2, TimeoutMin: 5, Counter: "vstest", Slots: 1}
				c.TierParallel["tier0"] = 2
			}),
		},
		{
			name: "a machine tier_parallel entry written as the string a scalar set writes", hub: baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest}}`, machine: "tier_parallel:\n  tier0: \"3\"\n",
			want: hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "x", Parallel: 3, TimeoutMin: 5, Counter: "vstest", Slots: 1}
				c.TierParallel["tier0"] = 3
			}),
		},
		{
			name: "a machine tier_parallel entry for an undeclared tier loads and is dropped", hub: baseKeys, machine: "tier_parallel:\n  tier7: 2\n",
			want: hubWith(func(*Config) {}),
		},
		{
			name: "a machine tier_parallel entry below 1 names both files and both ways forward", hub: baseKeys + `tiers: {tier0: {command: x, timeout_min: 5, counter: vstest}}`, machine: "tier_parallel:\n  tier0: 0\n",
			wantErr: func(hub, machine string) string {
				return `config key "gate.tier_parallel.tier0": "0"; want an integer of at least 1` + twoFileWayForward(hub, machine)
			},
		},
		{
			name: "a machine tier_parallel entry that is no integer names both files", hub: baseKeys, machine: "tier_parallel:\n  tier0: many\n",
			wantErr: func(hub, machine string) string {
				return `config key "gate.tier_parallel.tier0": "many"; want an integer of at least 1` + twoFileWayForward(hub, machine)
			},
		},
		{
			name: "a machine busy_quit_sec is refused as a cross-pair key", hub: "slots: 2\n", machine: "busy_quit_sec: 9\n",
			wantInvalid: true,
			wantErr: func(hub, machine string) string {
				return "machine config file " + machine + `: key "gate.busy_quit_sec" is cross-pair and cannot be set in a machine override; way forward: remove it from the machine override and set it in the hub file through "lym config gate" from the prime` + twoFileWayForward(hub, machine)
			},
		},
		{
			name: "a machine cli_wait_sec is refused as retired", hub: "slots: 2\n", machine: "cli_wait_sec: 180\n",
			wantInvalid:  true,
			wantContains: func(hub, machine string) []string { return []string{machine, `"gate.cli_wait_sec"`, "retired"} },
		},
		{
			name: "a board-only load never stacks the machine file", hub: hubTier0, machine: machineBadParallel, boardOnly: true,
			want: hubWith(func(c *Config) {
				c.Tiers["tier0"] = Tier{Command: "x", Parallel: 1, TimeoutMin: 5, Counter: "vstest", Slots: 1}
			}),
		},
		{
			name: "a machine file beside an absent hub file is still absent", machine: "tier_parallel:\n  tier0: 2\n",
			wantAbsent: true,
		},
		{
			name: "a machine farm.listen is decoded as written", hub: baseKeys, machine: "farm:\n  listen: 0.0.0.0:41234\n",
			want: hubWith(func(*Config) {}), wantListen: "0.0.0.0:41234",
		},
		{
			name: "a machine farm.listen with no port is refused", hub: baseKeys, machine: "farm:\n  listen: 0.0.0.0\n",
			wantContains: refusedListen("0.0.0.0"),
		},
		{
			name: "a machine farm.listen port above 65535 is refused", hub: baseKeys, machine: "farm:\n  listen: host:70000\n",
			wantContains: refusedListen("host:70000"),
		},
		{
			name: "a machine farm.listen port that is no number is refused", hub: baseKeys, machine: "farm:\n  listen: host:http\n",
			wantContains: refusedListen("host:http"),
		},
		{
			name: "a machine farm.listen port 0 is refused", hub: baseKeys, machine: "farm:\n  listen: host:0\n",
			wantContains: refusedListen("host:0"),
		},
		{
			name: "a machine farm.ssh is decoded as written", hub: baseKeys, machine: "farm:\n  ssh: ssh://root@farm.lan:2222\n",
			want: hubWith(func(c *Config) { c.Farm.SSH = "ssh://root@farm.lan:2222" }),
		},
		{
			name: "a machine farm.ssh that ssh would read as an option is refused", hub: baseKeys, machine: "farm:\n  ssh: -oProxyCommand=x\n",
			wantContains: func(string, string) []string {
				return []string{`config key "gate.farm.ssh": "-oProxyCommand=x"`, `"lym config gate --layer machine --unset farm.ssh" from the prime`}
			},
		},
		{
			name: "a machine farm.ssh holding a space is refused", hub: baseKeys, machine: "farm:\n  ssh: \"root@farm.lan true\"\n",
			wantContains: func(string, string) []string { return []string{`config key "gate.farm.ssh": "root@farm.lan true"`} },
		},
		{
			name: "a machine farm.transport is decoded as written", hub: baseKeys, machine: "farm:\n  transport: ssh\n",
			want: hubWith(func(c *Config) { c.Farm.Transport = FarmTransportSSH }),
		},
		{
			name: "a machine farm.transport of neither value is refused", hub: baseKeys, machine: "farm:\n  transport: tunnel\n",
			wantContains: func(string, string) []string {
				return []string{`config key "gate.farm.transport": "tunnel"; want direct, where the farm dials this machine's listener, or ssh`}
			},
		},
		{
			name: "a machine farm.slots, a retired key, loads and the config carries no slot count", hub: baseKeys, machine: "farm:\n  slots: -1\n",
			want: hubWith(func(*Config) {}),
		},
	}
	for _, tc := range machineTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			board, anchor := seedGateConfig(t, tc.hub), seedGateConfig(t, "")
			if tc.anchorWithoutLym {
				anchor = t.TempDir()
			}
			machinePath := configengine.MachineFile(board, "gate")
			if err := os.MkdirAll(filepath.Dir(machinePath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(machinePath, []byte(tc.machine), 0o644); err != nil {
				t.Fatal(err)
			}
			localPath := configengine.LocalFile(anchor, "gate")
			if tc.local != "" {
				if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(localPath, []byte(tc.local), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			dirs := configengine.Dirs{Anchor: anchor, Board: board}
			if tc.boardOnly {
				dirs.Anchor = ""
			}

			got, err := LoadConfig(dirs)
			hubPath := configengine.ConfigFile(board, "gate")
			switch {
			case tc.wantAbsent:
				if !errors.Is(err, ErrConfigAbsent) {
					t.Fatalf("LoadConfig() error = %v; want ErrConfigAbsent", err)
				}
			case tc.wantErr != nil || tc.wantContains != nil || tc.wantLocalClause:
				if err == nil {
					t.Fatalf("LoadConfig() = %+v, nil; want an error", got)
				}
				if tc.wantErr != nil && err.Error() != tc.wantErr(hubPath, machinePath) {
					t.Errorf("LoadConfig() error = %q; want %q", err.Error(), tc.wantErr(hubPath, machinePath))
				}
				if tc.wantContains != nil {
					for _, want := range tc.wantContains(hubPath, machinePath) {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("LoadConfig() error = %q; want it to contain %q", err.Error(), want)
						}
					}
				}
				if tc.wantMissing != nil {
					for _, unwanted := range tc.wantMissing(hubPath, machinePath) {
						if strings.Contains(err.Error(), unwanted) {
							t.Errorf("LoadConfig() error = %q; want it without %q", err.Error(), unwanted)
						}
					}
				}
				if clause := "; remove " + localPath + ", which takes no gate key" + roleClause; tc.wantLocalClause && !strings.Contains(err.Error(), clause) {
					t.Errorf("LoadConfig() error = %q; want it to contain %q", err.Error(), clause)
				}
				if tc.wantInvalid && !errors.Is(err, configengine.ErrInvalid) {
					t.Errorf("LoadConfig() error = %v; want ErrInvalid", err)
				}
			default:
				if err != nil {
					t.Fatalf("LoadConfig() error = %v; want none", err)
				}
				want := tc.want
				want.Farm.Listen = tc.wantListen
				if diff := cmp.Diff(want, got, equateEmpty); diff != "" {
					t.Fatalf("LoadConfig() mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// twoFileWayForward is the way forward of a failure with a machine file in the stack.
func twoFileWayForward(hub, machine string) string {
	return "; the hub file " + hub + ", the machine file " + machine + " or the file the error names holds the value: " +
		`fix the hub file with "lym config gate" from the prime, and the machine file with "lym config gate --layer machine" from the prime, ` +
		"or, when that refuses a key the machine file holds, by removing " + machine + "; " +
		`"lym config gate --resolved" names the layer holding each value` + roleClause
}

// TemplateConfig decodes the embedded template alone, the config the tests compare loaded configs against.
func TemplateConfig() (Config, error) {
	return decodeConfig([]byte(ConfigTemplate()), false, langtable.Shipped())
}

func TestTemplateConfigAndLimits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cfg, err := TemplateConfig()
	if err != nil {
		t.Fatalf("TemplateConfig() error = %v; want none", err)
	}
	if diff := cmp.Diff(templateDefaults, cfg, equateEmpty); diff != "" {
		t.Fatalf("TemplateConfig() mismatch (-want +got):\n%s", diff)
	}
	want := Limits{Slots: 2, BusyQuit: 120 * time.Second}
	if got := cfg.Limits(); got != want {
		t.Errorf("Limits() = %+v; want %+v", got, want)
	}
	if cfg.FixerTimeoutMin != 30 {
		t.Errorf("FixerTimeoutMin = %d; want 30", cfg.FixerTimeoutMin)
	}
	if got := cfg.FixerTimeout(); got != 30*time.Minute {
		t.Errorf("FixerTimeout() = %v; want 30m", got)
	}

	board, anchor := seedGateConfig(t, baseKeys+`tiers: {tier0: {command: x, timeout_min: 5, counter: vstest, parallel: 4}}`), seedGateConfig(t, "")
	machinePath := configengine.MachineFile(board, "gate")
	if err := os.MkdirAll(filepath.Dir(machinePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(machinePath, []byte("tier_parallel:\n  tier0: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	machineCfg, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
	if err != nil {
		t.Fatalf("LoadConfig() error = %v; want none", err)
	}
	if got := machineCfg.Limits().Tier0Parallel; got != 2 {
		t.Errorf("Limits().Tier0Parallel = %d; want the machine override 2", got)
	}
}

// TestLoadConfig_StandaloneAbsentNamesTheWorktreeWrite pins the way forward of a standalone load with no gate.yaml.
func TestLoadConfig_StandaloneAbsentNamesTheWorktreeWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	_, err := LoadConfig(configengine.Dirs{Anchor: seedGateConfig(t, "")})
	if !errors.Is(err, ErrConfigAbsent) {
		t.Fatalf("LoadConfig() error = %v; want ErrConfigAbsent", err)
	}
	for _, want := range []string{`run "lym config gate"`, "_lym directory", "creating"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("LoadConfig() error = %q; want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "lym fabric reconcile") {
		t.Errorf("LoadConfig() error = %q; want it without lym fabric reconcile, which only a hub has", err)
	}
}

// The logger's output is process-global, so this test does not run in parallel.
func TestLoadConfig_DropsIgnoredEntriesWithAWarning(t *testing.T) {
	tiergate.Require(t, 0)
	const machineStep = `lym config gate --layer machine`
	tests := []struct {
		name string
		// machine is the machine file's contents; "" loads a standalone worktree whose own file holds the entry.
		machine string
		// wantMachineStep tells whether the warning names the machine-layer editor session.
		wantMachineStep bool
	}{
		{"hub with a machine layer names both steps", "tier_parallel:\n  tier7: 2\n", true},
		{"standalone worktree names plain lym config gate alone", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			var dirs configengine.Dirs
			if tc.machine == "" {
				dirs = configengine.Dirs{Anchor: seedGateConfig(t, baseKeys+"tier_parallel:\n  tier7: 2\n")}
			} else {
				board, anchor := seedGateConfig(t, baseKeys), seedGateConfig(t, "")
				machinePath := configengine.MachineFile(board, "gate")
				if err := os.MkdirAll(filepath.Dir(machinePath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(machinePath, []byte(tc.machine), 0o644); err != nil {
					t.Fatal(err)
				}
				dirs = configengine.Dirs{Anchor: anchor, Board: board}
			}

			cfg, err := LoadConfig(dirs)
			if err != nil {
				t.Fatalf("LoadConfig() error = %v; want the load to succeed", err)
			}
			if len(cfg.TierParallel) != 0 {
				t.Errorf("LoadConfig() TierParallel = %v; want the undeclared tier's entry dropped", cfg.TierParallel)
			}
			warning := logs.String()
			if !strings.Contains(warning, "tier7") || !strings.Contains(warning, "lym config gate") {
				t.Errorf("warning = %q; want it to name tier7 and plain lym config gate", warning)
			}
			if got := strings.Contains(warning, machineStep); got != tc.wantMachineStep {
				t.Errorf("warning = %q; names %q = %v, want %v", warning, machineStep, got, tc.wantMachineStep)
			}
		})
	}

	t.Run("an exemption at or under the default is dropped with a warning that it can go", func(t *testing.T) {
		logs := logcapture.Capture(t)
		cfg, err := LoadConfig(configengine.Dirs{Board: seedGateConfig(t, baseKeys+"package_budget_exempt: [{package: example.com/m/cut, budget_sec: 60}]\n")})
		if err != nil {
			t.Fatalf("LoadConfig() error = %v; want the load to succeed", err)
		}
		if len(cfg.PackageBudgetExempt) != 0 {
			t.Errorf("LoadConfig() PackageBudgetExempt = %v; want the entry dropped", cfg.PackageBudgetExempt)
		}
		warning := logs.String()
		for _, want := range []string{"example.com/m/cut", "gate.package_budget_exempt", "can go"} {
			if !strings.Contains(warning, want) {
				t.Errorf("warning = %q; want it to name %q", warning, want)
			}
		}
	})
}

func TestConfig_Inert(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// A tier's watch_paths match as inert_paths do, so each row also holds the first path the patterns match as a tier's.
	tests := []struct {
		name        string
		patterns    []string
		paths       []string
		wantInert   []bool
		wantAll     bool
		wantWatched string
	}{
		{"a base-name pattern matches at any depth", []string{"*.md"}, []string{"docs/a.md", "a.md", "a.cs"}, []bool{true, true, false}, false, "docs/a.md"},
		{"a slash pattern matches the whole path", []string{"docs/*"}, []string{"src/docs/a.md", "docs/a.md"}, []bool{false, true}, false, "docs/a.md"},
		{"a malformed pattern matches nothing", []string{"[", "*.md"}, []string{"a.cs", "a.md"}, []bool{false, true}, false, "a.md"},
		{"every path inert", []string{"*.md", "docs/*"}, []string{"a.md", "docs/b.png"}, []bool{true, true}, true, "a.md"},
		{"one non-inert path among inert ones", []string{"*.md"}, []string{"b.cs", "a.md"}, []bool{false, true}, false, "a.md"},
		{"an empty list is never all inert", nil, []string{"a.md"}, []bool{false}, false, ""},
		{"an empty path set is never all inert", []string{"*.md"}, nil, nil, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := Config{InertPaths: tc.patterns}
			for i, rel := range tc.paths {
				if got := cfg.Inert(rel); got != tc.wantInert[i] {
					t.Errorf("Inert(%q) = %v; want %v", rel, got, tc.wantInert[i])
				}
			}
			if got := cfg.AllInert(tc.paths); got != tc.wantAll {
				t.Errorf("AllInert(%q) = %v; want %v", tc.paths, got, tc.wantAll)
			}
			watched, ok := Tier{WatchPaths: tc.patterns}.WatchedChange(tc.paths)
			if watched != tc.wantWatched || ok != (tc.wantWatched != "") {
				t.Errorf("WatchedChange(%q) = %q, %v; want %q", tc.paths, watched, ok, tc.wantWatched)
			}
		})
	}
}

func TestUnusedImportsConfig_Leaves(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	imports := UnusedImportsConfig{LeavePaths: []string{"src/Legacy/", "*.g.cs", "tools/*"}}
	for rel, want := range map[string]bool{
		"src/Legacy/A.cs": true, "src/Legacy/deep/er/A.cs": true, "src/LegacyNot/A.cs": false, "other/src/Legacy/A.cs": false,
		"src/New/Model.g.cs": true, "tools/A.cs": true, "tools/deep/A.cs": false, "src/New/A.cs": false,
	} {
		if got := imports.Leaves(rel); got != want {
			t.Errorf("Leaves(%q) = %v; want %v", rel, got, want)
		}
	}
}

func TestConfig_RiskOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	risk := RiskConfig{HighPaths: []string{"core/*"}, LowPaths: []string{"*.md", "docs/*"}, HighProfile: "wide", LowProfile: "speed"}
	tests := []struct {
		name        string
		risk        RiskConfig
		paths       []string
		want        RiskLevel
		wantProfile string
	}{
		{"one high-risk path among low-risk ones ranks high", risk, []string{"a.md", "core/c.go"}, RiskHigh, "wide"},
		{"every path low-risk ranks low", risk, []string{"a.md", "docs/b.png"}, RiskLow, "speed"},
		{"a path outside both lists ranks none", risk, []string{"a.md", "lib/l.go"}, RiskNone, ""},
		{"an empty change ranks none", risk, nil, RiskNone, ""},
		{"a hub with no patterns ranks none", RiskConfig{}, []string{"a.md"}, RiskNone, ""},
		{"a level naming no profile gives none", RiskConfig{HighPaths: []string{"core/*"}}, []string{"core/c.go"}, RiskHigh, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := Config{Risk: tc.risk}
			got := cfg.RiskOf(tc.paths)
			if got != tc.want {
				t.Errorf("RiskOf(%q) = %q; want %q", tc.paths, got, tc.want)
			}
			if profile := cfg.RiskProfile(got); profile != tc.wantProfile {
				t.Errorf("RiskProfile(%q) = %q; want %q", got, profile, tc.wantProfile)
			}
		})
	}
}

func TestConfig_TierUse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	twoTier := Config{
		Tiers: map[string]Tier{"tier0": {About: "unit tests"}, "tier1": {About: "integration tests"}},
		Gates: map[string]GateKey{
			"card": {Tiers: []int{0}, Scope: "card"}, "batch": {Tiers: []int{0, 1}, Scope: "card"},
			"webster-fix": {Tiers: []int{0, 1}, Scope: "diff"}, "webster": {Tiers: []int{0, 1}, Scope: "all"}, "finalize": {Tiers: []int{0, 1}, Scope: "all"},
			"push": {Tiers: []int{0, 1}, Scope: "diff"}, "dangling": {Tiers: []int{0, 2}, Scope: "diff"}, "empty": {Scope: "diff"},
		},
	}

	t.Run("Gate", func(t *testing.T) {
		t.Parallel()
		got, err := twoTier.Gate("push")
		if err != nil || !slices.Equal(got.Tiers, []int{0, 1}) || got.Scope != "diff" {
			t.Errorf("Gate(push) = (%+v, %v); want tiers [0 1] and scope diff", got, err)
		}
		wantHeld := `gates holds no key "nope"; the keys it holds are batch, card, dangling, empty, finalize, push, webster, webster-fix`
		if _, err := twoTier.Gate("nope"); err == nil || !strings.Contains(err.Error(), wantHeld) {
			t.Errorf("Gate(nope) error = %v; want the no-such-key refusal naming the keys the config holds, %q", err, wantHeld)
		}
		if _, err := (Config{}).Gate("nope"); err == nil || !strings.Contains(err.Error(), `gates holds no key "nope"; it holds no key at all`) {
			t.Errorf("Config{}.Gate(nope) error = %v; want the no-such-key refusal saying the config holds no key", err)
		}
	})

	t.Run("MeasureCall", func(t *testing.T) {
		t.Parallel()
		cfg := Config{
			Tiers: map[string]Tier{
				"tier0": {Command: "dotnet test {targets} {args}"}, "tier1": {Command: "dotnet test All.sln {args}"}, "tier2": {Command: "dotnet test All.sln"},
				"tier4": {Command: "dotnet test All.sln {args}", Covers: []int{0, 2}},
			},
			Gates: map[string]GateKey{
				"covered": {Tiers: []int{0, 4}, Scope: "diff"}, "coverednoargs": {Tiers: []int{2, 4}, Scope: "diff"},
				"darn-write": {Tiers: []int{0}, Scope: "diff"}, "whole": {Tiers: []int{1}, Scope: "diff"}, "mixed": {Tiers: []int{0, 1}, Scope: "diff"},
				"noargs": {Tiers: []int{2}, Scope: "diff"}, "cardkey": {Tiers: []int{0}, Scope: "card"}, "dangling": {Tiers: []int{3}, Scope: "diff"},
			},
		}
		withoutTier0 := Config{
			Tiers: map[string]Tier{"tier1": {Command: "dotnet test All.sln {args}"}},
			Gates: map[string]GateKey{"darn-write": {Tiers: []int{1}, Scope: "diff"}},
		}
		tests := []struct {
			name string
			cfg  Config
			key  string
			want string
			// wantErr is a part of the refusal, empty for a key the call can name.
			wantErr string
		}{
			{name: "a key whose tier takes targets names the target", cfg: cfg, key: "darn-write", want: "lym gate test --gate darn-write <its package or test project> -- <args>"},
			{name: "a key whose tiers take no targets names none", cfg: cfg, key: "whole", want: "lym gate test --gate whole -- <args>"},
			{name: "a key mixing a tier that takes targets with one that does not names the target", cfg: cfg, key: "mixed", want: "lym gate test --gate mixed <its package or test project> -- <args>"},
			{name: "a covered tier that takes targets adds no target word", cfg: cfg, key: "covered", want: "lym gate test --gate covered -- <args>"},
			{name: "a covered tier whose command holds no {args} is not refused", cfg: cfg, key: "coverednoargs", want: "lym gate test --gate coverednoargs -- <args>"},
			{name: "a hub that declares no tier names no call, since no call runs a test there", cfg: Config{Gates: cfg.Gates}, key: "darn-write", want: ""},
			{name: "a key the config does not hold is refused", cfg: cfg, key: "nope", wantErr: `gates holds no key "nope"`},
			{name: "a key naming an undeclared tier is refused", cfg: cfg, key: "dangling", wantErr: "gates.dangling lists tier3, which the hub does not declare"},
			{name: "a hub that declares tiers but no tier0 is refused", cfg: withoutTier0, key: "darn-write", wantErr: "the hub declares tiers but no tier0"},
			{name: "a key of scope card is refused", cfg: cfg, key: "cardkey", wantErr: "gates.cardkey has scope card"},
			{name: "a key whose tier takes no {args} is refused", cfg: cfg, key: "noargs", wantErr: "gates.noargs lists tier2, whose command holds no {args}"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := tt.cfg.MeasureCall(tt.key)
				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) || got != "" {
						t.Errorf("MeasureCall(%q) = %q, %v; want no call and a refusal holding %q", tt.key, got, err, tt.wantErr)
					}
					return
				}
				if err != nil || got != tt.want {
					t.Errorf("MeasureCall(%q) = %q, %v; want %q, nil", tt.key, got, err, tt.want)
				}
			})
		}
	})

	t.Run("TierList", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			cfg     Config
			gate    string
			want    []int
			wantErr string
		}{
			{"a declared list", twoTier, "batch", []int{0, 1}, ""},
			{"a gate the config holds no list for", twoTier, "nope", nil, `gates holds no key "nope"`},
			{"a list naming an undeclared tier", twoTier, "dangling", nil, "gates.dangling lists tier2, which the hub does not declare"},
			{"an empty list for any gate", twoTier, "empty", nil, "gates.empty is empty, and every gate verifies at least one tier"},
			{"an empty list for a gate lym reads", Config{Tiers: twoTier.Tiers, Gates: map[string]GateKey{"webster-fix": {Scope: "diff"}}}, "webster-fix", nil, "gates.webster-fix is empty, and every gate verifies at least one tier"},
			{"a hub with no tier0", Config{Tiers: map[string]Tier{"tier1": {}}, Gates: twoTier.Gates}, "batch", nil, "the hub declares tiers but no tier0"},
			{"a hub that declares no tier", Config{Gates: twoTier.Gates}, "batch", nil, ""},
			{"a hub that declares no tier and a gate the config holds no list for", Config{Gates: twoTier.Gates}, "nope", nil, `gates holds no key "nope"`},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := tt.cfg.TierList(tt.gate)
				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.HasSuffix(err.Error(), `; fix it with "lym config gate" from the prime`+roleClause) {
						t.Fatalf("TierList(%q) error = %v; want it to contain %q and end with the role clause", tt.gate, err, tt.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("TierList(%q) error = %v; want none", tt.gate, err)
				}
				if diff := cmp.Diff(tt.want, got, equateEmpty); diff != "" {
					t.Errorf("TierList(%q) mismatch (-want +got):\n%s", tt.gate, diff)
				}
			})
		}
	})

	t.Run("Tier", func(t *testing.T) {
		t.Parallel()
		if got, err := twoTier.Tier(1); err != nil || got.About != "integration tests" {
			t.Errorf("Tier(1) = (%+v, %v); want the declared tier", got, err)
		}
		_, err := twoTier.Tier(5)
		want := `gate config: the hub declares no tier5, the key gate.tiers.tier5; fix it with "lym config gate" from the prime` + roleClause
		if err == nil || err.Error() != want {
			t.Errorf("Tier(5) error = %v; want %q", err, want)
		}
	})

	t.Run("RequireTier0", func(t *testing.T) {
		t.Parallel()
		refusal := `gate config: the hub declares tiers but no tier0, so no gate and no call of lym gate test has a tier to run; ` +
			`declare gate.tiers.tier0 with "lym config gate --set 'tiers.tier0={command: ..., all_targets: ..., timeout_min: ..., counter: ...}'"; ` +
			`fix it with "lym config gate" from the prime` + roleClause
		tests := []struct {
			name    string
			cfg     Config
			wantErr string
		}{
			{name: "a hub that declares tier0 passes", cfg: twoTier},
			{name: "a hub that declares no tier passes", cfg: Config{Gates: twoTier.Gates}},
			{name: "a hub that declares tiers but no tier0 is refused", cfg: Config{Tiers: map[string]Tier{"tier1": {}}, Gates: twoTier.Gates}, wantErr: refusal},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				err := tt.cfg.RequireTier0()
				if tt.wantErr == "" {
					if err != nil {
						t.Errorf("RequireTier0() = %v; want nil", err)
					}
					return
				}
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("RequireTier0() = %v; want %q", err, tt.wantErr)
				}
			})
		}
	})

	t.Run("GateCall", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			gate  string
			cards []string
			want  string
			// wantAgent is the call AgentGateCall renders, the same without --wait.
			wantAgent string
		}{
			{"batch", []string{"01", "02"}, "lym gate test --wait --gate batch --card 01 --card 02", "lym gate test --gate batch --card 01 --card 02"},
			{"card", []string{"03"}, "lym gate test --wait --gate card --card 03", "lym gate test --gate card --card 03"},
			{"webster", nil, "lym gate test --wait --gate webster", "lym gate test --gate webster"},
		}
		for _, tt := range tests {
			got, err := twoTier.GateCall(tt.gate, tt.cards...)
			if err != nil || got != tt.want {
				t.Errorf("GateCall(%q, %v) = (%q, %v); want (%q, nil)", tt.gate, tt.cards, got, err, tt.want)
			}
			gotAgent, err := twoTier.AgentGateCall(tt.gate, tt.cards...)
			if err != nil || gotAgent != tt.wantAgent {
				t.Errorf("AgentGateCall(%q, %v) = (%q, %v); want (%q, nil)", tt.gate, tt.cards, gotAgent, err, tt.wantAgent)
			}
		}
		if _, err := twoTier.GateCall("nope"); err == nil {
			t.Error("GateCall(nope) error = nil; want the Gate refusal")
		}
		if _, err := twoTier.AgentGateCall("nope"); err == nil {
			t.Error("AgentGateCall(nope) error = nil; want the Gate refusal")
		}
	})

	t.Run("TiersValue", func(t *testing.T) {
		t.Parallel()
		want := "- tier0: unit tests\n- tier1: integration tests\n" +
			"- gate card: [0] card\n- gate batch: [0, 1] card\n- gate webster: [0, 1] all\n- gate finalize: [0, 1] all\n- gate webster-fix: [0, 1] diff"
		if got := twoTier.TiersValue(); got != want {
			t.Errorf("TiersValue() = %q; want %q", got, want)
		}
		budgeted := twoTier
		budgeted.PlanTier0BudgetSec = 45
		wantBudget := want + "\n- plan tier0 budget: 45 seconds, the most a plan's new and changed tier0 tests may add to one tier0 run"
		if got := budgeted.TiersValue(); got != wantBudget {
			t.Errorf("TiersValue() with a plan tier0 budget = %q; want %q", got, wantBudget)
		}
		dotnet := twoTier
		dotnet.Scoper, dotnet.Languages = "dotnet", langtable.Shipped()
		wantDotnet := "- language: csharp, which a plan of the hub's dotnet row writes in its overview\n" + want
		if got := dotnet.TiersValue(); got != wantDotnet {
			t.Errorf("TiersValue() under the dotnet scoper = %q; want %q", got, wantDotnet)
		}
		template, err := TemplateConfig()
		if err != nil {
			t.Fatal(err)
		}
		if got := template.TiersValue(); got != "none" {
			t.Errorf("template TiersValue() = %q; want none, since the template declares no tier", got)
		}
		untiered := template
		untiered.Scoper, untiered.Languages = "dotnet", langtable.Shipped()
		wantUntiered := "- language: csharp, which a plan of the hub's dotnet row writes in its overview"
		if got := untiered.TiersValue(); got != wantUntiered {
			t.Errorf("TiersValue() under the dotnet scoper with no tier = %q; want %q", got, wantUntiered)
		}
	})
}
