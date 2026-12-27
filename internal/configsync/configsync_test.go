// configsync_test.go — tests for config reconciliation.

package configsync

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/loggerconfig"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"gopkg.in/yaml.v3"
)

// writeModuleFile writes content as module's config file under dir, creating the config directory.
// It writes nothing for empty content.
func writeModuleFile(t *testing.T, dir, module, content string) {
	t.Helper()
	if content == "" {
		return
	}
	if err := os.MkdirAll(configengine.ConfigDir(dir), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(configengine.ConfigFile(dir, module), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s.yaml: %v", module, err)
	}
}

// lensesFixture returns a lenses.yaml document holding the template's config with edit's changes.
func lensesFixture(t *testing.T, edit func(cfg *lenses.Config)) string {
	t.Helper()
	var cfg lenses.Config
	if err := yaml.Unmarshal([]byte(lenses.ConfigTemplate()), &cfg); err != nil {
		t.Fatalf("decode the lenses template: %v", err)
	}
	edit(&cfg)
	out, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal the lenses fixture: %v", err)
	}
	return string(out)
}

// loadLensesWith returns the lenses config of a scratch anchor whose lenses.yaml holds content.
// The anchor has no lenses.yaml when content is empty.
func loadLensesWith(t *testing.T, content string) lenses.Config {
	t.Helper()
	anchor := t.TempDir()
	writeModuleFile(t, anchor, "lenses", content)
	cfg, err := lenses.Load(configengine.Dirs{Anchor: anchor})
	if err != nil {
		t.Fatalf("lenses.Load over %q: %v", content, err)
	}
	return cfg
}

// loadLensesAt returns the lenses config of dirs.
func loadLensesAt(t *testing.T, dirs configengine.Dirs) lenses.Config {
	t.Helper()
	cfg, err := lenses.Load(dirs)
	if err != nil {
		t.Fatalf("lenses.Load(%+v): %v", dirs, err)
	}
	return cfg
}

// lensSetFixture returns a sparse lenses.yaml document holding the given lens entries.
// It sets lenses.lens_set to lensSet, and leaves it out when lensSet is empty.
func lensSetFixture(t *testing.T, lensSet string, entries map[string]string) string {
	t.Helper()
	out, err := yaml.Marshal(struct {
		LensSet string            `yaml:"lens_set,omitempty"`
		Lenses  map[string]string `yaml:"lenses"`
	}{lensSet, entries})
	if err != nil {
		t.Fatalf("marshal the lens-set fixture: %v", err)
	}
	return string(out)
}

// moduleWant is what one ReconcileAll row expects of one module's Result and config file.
type moduleWant struct {
	applied bool
	// addedAny and removedNone pin that the Result reports some added keys and no removed ones.
	addedAny    bool
	removedNone bool
	// addedNone pins that the Result reports no added keys.
	addedNone  bool
	addedAll   []string
	removedAll []string
	// wantKeptExtra is the exact Result.KeptExtra; nil skips the check.
	wantKeptExtra []string
	// droppedAll lists names Result.Dropped must hold.
	droppedAll []string
	// wantFile is the file's exact content after the run; nil skips the check.
	wantFile        *string
	fileContains    []string
	fileNotContains []string
	// loadsAsBatcher pins that batcher.LoadProfiles loads the file after the run.
	loadsAsBatcher bool
	// wantLoadedLenses is what lenses.Load resolves after the run; nil skips the check.
	wantLoadedLenses *lenses.Config
	// loadUnchanged pins that lenses.Load over the base dir resolves the same before and after the run.
	loadUnchanged bool
	// movedHas are substrings that one line of Result.Moved holds; nil skips the check.
	movedHas []string
}

// TestReconcileAll pins what a run does to each module's file and Result.
// A dry run reports and writes nothing.
// An apply adds the template's missing keys and prunes stale ones.
// An absent file is seeded from the template.
// A seed-only module (such as `models`) is materialized verbatim exactly once and never rewritten:
// not even to resurrect a key the operator removed.
// A non-seed-only module in the same run is still pruned.
//
//testtiming:keep pins the dry run's untouched bytes and each module's Applied, Removed, KeptExtra and Dropped result, which the idempotence and failure tests never assert
func TestReconcileAll(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const loomStale = "friction:\n  timeout_min: 480\nstale_key: old_value\n"
	const modelsAlias = "zephyr:\n  engine: claude\n  model: claude-zephyr-1\n"
	const modelsTrimmed = "sonnet:\n  engine: claude\n  model: sonnet\n"
	loggerTemplate := loggerconfig.ConfigTemplate()
	modelsTemplate := modelspec.ConfigTemplate()
	lensesLacksSecurity := lensesFixture(t, func(cfg *lenses.Config) {
		delete(cfg.Lenses, "security")
		cfg.Lenses["hub-lens"] = "Hub emphasis.\n"
	})
	lensesWithHubLens := lensesFixture(t, func(cfg *lenses.Config) {
		cfg.Lenses["hub-lens"] = "Hub emphasis.\n"
	})
	var hubLensConfig lenses.Config
	if err := yaml.Unmarshal([]byte(lensesWithHubLens), &hubLensConfig); err != nil {
		t.Fatalf("decode the hub-lens fixture: %v", err)
	}
	csharpLenses, baseLenses := loadLensesWith(t, "lens_set: csharp\n").Lenses, loadLensesWith(t, "").Lenses
	lensesCSharpPick := lensSetFixture(t, "csharp", map[string]string{
		"concurrency":    csharpLenses["concurrency"],
		"error-handling": baseLenses["error-handling"],
	})

	tests := []struct {
		name  string
		seed  map[string]string
		apply bool
		want  map[string]moduleWant
	}{
		{
			name:  "dry run reports missing and stale keys and writes nothing",
			seed:  map[string]string{"loom": loomStale},
			apply: false,
			want: map[string]moduleWant{
				"loom": {applied: false, addedAny: true, removedAll: []string{"stale_key"}, wantFile: ptr(loomStale)},
			},
		},
		{
			name:  "apply rewrites a stale file and leaves a present seed-only file alone",
			seed:  map[string]string{"loom": loomStale, "models": modelsAlias},
			apply: true,
			want: map[string]moduleWant{
				"loom": {
					applied:         true,
					removedAll:      []string{"stale_key"},
					fileContains:    []string{"review:\n", "max_bounces:"},
					fileNotContains: []string{"stale_key"},
				},
				"models": {applied: false, removedNone: true, wantFile: ptr(modelsAlias)},
			},
		},
		{
			name:  "a standalone loom file's old key is moved to its new path",
			seed:  map[string]string{"loom": "code_max_bounces: 2\n"},
			apply: true,
			want: map[string]moduleWant{"loom": {
				applied:         true,
				fileContains:    []string{"max_bounces: 2"},
				fileNotContains: []string{"code_max_bounces"},
				movedHas:        []string{"loom.yaml moved loom.code_max_bounces to loom.code.max_bounces"},
			}},
		},
		{
			name:  "absent logger.yaml is seeded from the template",
			apply: true,
			want:  map[string]moduleWant{"logger": {applied: true, wantFile: &loggerTemplate}},
		},
		{
			name:  "stale reed claude key is reconciled away",
			seed:  map[string]string{"reed": "tmux: C:\\tools\\tmux.exe\nclaude: C:\\tools\\claude.exe\n"},
			apply: true,
			want: map[string]moduleWant{
				"reed": {applied: true, removedAll: []string{"claude"}, fileNotContains: []string{"claude:"}},
			},
		},
		{
			name:  "stale reed header block is removed",
			seed:  map[string]string{"reed": "tmux: C:\\tools\\tmux.exe\nheader:\n  template: \"\"\n  height_rows: 1\n"},
			apply: true,
			want: map[string]moduleWant{
				"reed": {
					applied:         true,
					removedAll:      []string{"header.template", "header.height_rows"},
					fileNotContains: []string{"header:"},
				},
			},
		},
		{
			name:  "retired reed layout keys are reconciled away",
			seed:  map[string]string{"reed": "tmux: C:\\tools\\tmux.exe\ncollapsed_rows: 3\nmin_full_rows: 3\nselvage:\n  height_rows: 1\n"},
			apply: true,
			want: map[string]moduleWant{
				"reed": {
					applied:         true,
					removedAll:      []string{"collapsed_rows", "min_full_rows", "selvage.height_rows"},
					fileNotContains: []string{"collapsed_rows:", "min_full_rows:", "selvage:"},
				},
			},
		},
		{
			name:  "absent batcher file is seeded from the template",
			apply: true,
			want:  map[string]moduleWant{"batcher": {applied: true, fileContains: []string{"profiles: {}"}, loadsAsBatcher: true}},
		},
		{
			name:  "absent seed-only file is materialized verbatim",
			apply: true,
			want:  map[string]moduleWant{"models": {applied: true, addedAny: true, removedNone: true, wantFile: &modelsTemplate}},
		},
		{
			name:  "present seed-only file with an operator alias is untouched",
			seed:  map[string]string{"models": modelsAlias},
			apply: true,
			want:  map[string]moduleWant{"models": {applied: false, removedNone: true, wantFile: ptr(modelsAlias)}},
		},
		{
			name:  "present seed-only file with a template key removed is not resurrected",
			seed:  map[string]string{"models": modelsTrimmed},
			apply: true,
			want:  map[string]moduleWant{"models": {applied: false, wantFile: ptr(modelsTrimmed)}},
		},
		{
			name:  "dry run reports template-equal entries dropped and a hub-only lens kept, adds no missing lens and writes nothing",
			seed:  map[string]string{"lenses": lensesLacksSecurity},
			apply: false,
			want: map[string]moduleWant{"lenses": {
				addedNone:     true,
				removedNone:   true,
				wantKeptExtra: []string{"lenses.hub-lens"},
				droppedAll:    []string{"fans.standard", "lenses.generic"},
				wantFile:      &lensesLacksSecurity,
			}},
		},
		{
			name:  "apply over the template plus a hub-only lens keeps only the hub-only lens",
			seed:  map[string]string{"lenses": lensesWithHubLens},
			apply: true,
			want: map[string]moduleWant{"lenses": {
				applied:          true,
				addedNone:        true,
				removedNone:      true,
				wantKeptExtra:    []string{"lenses.hub-lens"},
				droppedAll:       []string{"fans.standard", "lenses.generic", "lenses.security"},
				fileContains:     []string{"lenses:\n    hub-lens: |\n        Hub emphasis.\n", "fans: {}"},
				fileNotContains:  []string{"Review broadly with no single area of emphasis"},
				wantLoadedLenses: &hubLensConfig,
			}},
		},
		{
			name:  "apply under a standalone lens_set drops a lens equal to the layer's prose and keeps one equal to the base's",
			seed:  map[string]string{"lenses": lensesCSharpPick},
			apply: true,
			want: map[string]moduleWant{"lenses": {
				applied:         true,
				droppedAll:      []string{"lenses.concurrency"},
				fileContains:    []string{"error-handling:", "lens_set: csharp"},
				fileNotContains: []string{"concurrency:"},
				loadUnchanged:   true,
			}},
		},
		{
			name:  "apply prunes the retired beam keys test_map_every and test_map_upkeep",
			seed:  map[string]string{"beam": "test_map_every: 0\ntest_map_upkeep: false\n"},
			apply: true,
			want: map[string]moduleWant{"beam": {
				applied:         true,
				removedAll:      []string{"test_map_every", "test_map_upkeep"},
				fileNotContains: []string{"test_map_every", "test_map_upkeep"},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			baseDir := t.TempDir()
			if err := os.MkdirAll(configengine.ConfigDir(baseDir), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			for module, content := range tt.seed {
				writeModuleFile(t, baseDir, module, content)
			}

			var loadedBefore lenses.Config
			if tt.want["lenses"].loadUnchanged {
				loadedBefore = loadLensesAt(t, configengine.Dirs{Anchor: baseDir})
			}

			results, err := ReconcileAll(baseDir, "", Options{Apply: tt.apply})
			if err != nil {
				t.Fatalf("ReconcileAll(%v): %v", tt.apply, err)
			}

			for module, want := range tt.want {
				if want.loadUnchanged {
					if loadedAfter := loadLensesAt(t, configengine.Dirs{Anchor: baseDir}); !reflect.DeepEqual(loadedAfter, loadedBefore) {
						t.Errorf("lenses.Load after the run differs from before: got %+v; want %+v", loadedAfter, loadedBefore)
					}
				}
				result := findResult(results, module)
				if result == nil {
					t.Errorf("%s result not found", module)
					continue
				}
				if result.Applied != want.applied {
					t.Errorf("%s.Applied = %v; want %v", module, result.Applied, want.applied)
				}
				if want.addedAny && len(result.Added) == 0 {
					t.Errorf("%s.Added is empty; want the template's missing keys", module)
				}
				if want.removedNone && len(result.Removed) != 0 {
					t.Errorf("%s.Removed = %v; want empty", module, result.Removed)
				}
				if want.addedNone && len(result.Added) != 0 {
					t.Errorf("%s.Added = %v; want empty", module, result.Added)
				}
				if want.wantKeptExtra != nil && !slices.Equal(result.KeptExtra, want.wantKeptExtra) {
					t.Errorf("%s.KeptExtra = %v; want %v", module, result.KeptExtra, want.wantKeptExtra)
				}
				for _, name := range want.droppedAll {
					if !slices.Contains(result.Dropped, name) {
						t.Errorf("%s.Dropped = %v; want it to contain %q", module, result.Dropped, name)
					}
				}
				for _, key := range want.addedAll {
					if !slices.Contains(result.Added, key) {
						t.Errorf("%s.Added = %v; want it to contain %q", module, result.Added, key)
					}
				}
				for _, key := range want.removedAll {
					if !slices.Contains(result.Removed, key) {
						t.Errorf("%s.Removed = %v; want it to contain %q", module, result.Removed, key)
					}
				}
				for _, line := range want.movedHas {
					if !strings.Contains(strings.Join(result.Moved, "\n"), line) {
						t.Errorf("%s.Moved = %q; want a line holding %q", module, result.Moved, line)
					}
				}
				if want.loadsAsBatcher {
					if _, err := batcher.LoadProfiles(configengine.Dirs{Anchor: baseDir}); err != nil {
						t.Errorf("batcher.LoadProfiles after the run = %v; want nil error", err)
					}
				}
				if want.wantLoadedLenses != nil {
					loaded, err := lenses.Load(configengine.Dirs{Anchor: baseDir})
					if err != nil {
						t.Errorf("lenses.Load after the run = %v; want nil error", err)
					} else if !reflect.DeepEqual(loaded, *want.wantLoadedLenses) {
						t.Errorf("lenses.Load after the run = %+v; want %+v", loaded, *want.wantLoadedLenses)
					}
				}

				got, err := os.ReadFile(configengine.ConfigFile(baseDir, module))
				if err != nil {
					t.Fatalf("read %s.yaml: %v", module, err)
				}
				if want.wantFile != nil && string(got) != *want.wantFile {
					t.Errorf("%s.yaml = %q; want %q", module, got, *want.wantFile)
				}
				for _, sub := range want.fileContains {
					if !strings.Contains(string(got), sub) {
						t.Errorf("%s.yaml = %q; want it to contain %q", module, got, sub)
					}
				}
				for _, sub := range want.fileNotContains {
					if strings.Contains(string(got), sub) {
						t.Errorf("%s.yaml = %q; want it not to contain %q", module, got, sub)
					}
				}
			}
		})
	}
}

func TestReconcileAll_Idempotent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tmpDir := t.TempDir()
	configDir := configengine.ConfigDir(tmpDir)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	results1, err := ReconcileAll(tmpDir, "", Options{Apply: true})
	if err != nil {
		t.Fatalf("ReconcileAll first apply: %v", err)
	}

	results2, err := ReconcileAll(tmpDir, "", Options{Apply: true})
	if err != nil {
		t.Fatalf("ReconcileAll second apply: %v", err)
	}

	if len(results2) != len(results1) {
		t.Errorf("result count changed: %d -> %d", len(results1), len(results2))
	}

	for _, result := range results2 {
		if result.Applied {
			t.Errorf("module %s shows Applied=true on second run; want false (idempotent)", result.Module)
		}
		if len(result.Added) > 0 {
			t.Errorf("module %s reports Added on second run; want empty (idempotent)", result.Module)
		}
		if len(result.Removed) > 0 {
			t.Errorf("module %s reports Removed on second run; want empty (idempotent)", result.Module)
		}
	}
}

// TestDecideHubBaseFile_SeedsFromHubPrimeOrTemplate pins where each module's hub base file decision starts from:
// a present hub file is never replaced;
// an absent board.yaml or landing.yaml is seeded from the prime's copy when it has one,
// and an absent fabric.yaml never reads the prime.
func TestDecideHubBaseFile_SeedsFromHubPrimeOrTemplate(t *testing.T) {
	tiergate.Require(t, 0)
	const primeBoard = "types:\n  spike: A time-boxed investigation\nlabels:\n  area-x: Area X\n"
	const hubBoard = "readme: README.md\ndesign_prefix: design-\ntypes:\n  bug: Hub bug\nlabels: {}\n"
	t.Parallel()
	lensesTunedHubFile := lensesFixture(t, func(cfg *lenses.Config) {
		delete(cfg.Lenses, "security")
		delete(cfg.Fans, "twill-discussion")
		cfg.Lenses["generic"] = "Tuned generic prose.\n"
		cfg.Lenses["hub-lens"] = "Hub emphasis.\n"
		cfg.Fans["standard"] = []string{"hub-lens"}
		cfg.Fans["hub-fan"] = []string{"generic"}
	})
	lensesCSharpPick := lensSetFixture(t, "csharp", map[string]string{
		"concurrency":    loadLensesWith(t, "lens_set: csharp\n").Lenses["concurrency"],
		"error-handling": loadLensesWith(t, "").Lenses["error-handling"],
	})

	tests := []struct {
		name         string
		module       string
		hubFile      string
		primeFile    string
		seedDefaults bool
		pruneUnknown bool
		// wantNoFile pins that the decision writes no file.
		wantNoFile   bool
		wantSeed     string
		wantContains []string
		wantAbsent   []string
		// withTemplateBase writes the module's current template as the template base beside the hub file.
		withTemplateBase bool
		// wantAdded and wantKeptExtra are the applied result's Added and KeptExtra, compared sorted; nil skips the check.
		wantAdded     []string
		wantKeptExtra []string
		// wantAddedHas names entries the applied result's Added must hold.
		wantAddedHas []string
		// wantDropped and wantNotDropped are names the applied result's Dropped must and must not hold.
		wantDropped    []string
		wantNotDropped []string
		// wantFileError means the decision fails with a *FileError naming the module.
		wantFileError bool
		// wantMoved is the number of lines the applied result's Moved holds; a second apply moves nothing.
		wantMoved int
	}{
		{
			name:           "lenses default under lens_set drops a lens equal to the layer's prose and keeps one equal to the base's",
			module:         "lenses",
			hubFile:        lensesCSharpPick,
			wantSeed:       SeedHub,
			wantDropped:    []string{"lenses.concurrency"},
			wantNotDropped: []string{"lenses.error-handling"},
		},
		{
			name:         "lenses default absent is seeded from a prime holding lens_set and drops the layer-equal lens",
			module:       "lenses",
			primeFile:    lensesCSharpPick,
			seedDefaults: true,
			wantSeed:     SeedPrime,
			wantContains: []string{"lens_set: csharp", "error-handling:"},
			wantAbsent:   []string{"concurrency:"},
		},
		{
			name:     "lenses default present keeps tuned and hub-only entries and drops template-equal ones",
			module:   "lenses",
			hubFile:  lensesTunedHubFile,
			wantSeed: SeedHub,
			wantContains: []string{
				"Tuned generic prose.", "standard:\n        - hub-lens\n", "hub-lens:", "hub-fan:",
			},
			wantAbsent:     []string{"security:", "twill-discussion:", "correctness:", "full:"},
			wantAdded:      []string{},
			wantKeptExtra:  []string{"fans.hub-fan", "lenses.hub-lens"},
			wantDropped:    []string{"fans.full", "lenses.correctness"},
			wantNotDropped: []string{"fans.standard", "fans.twill-discussion", "lenses.generic", "lenses.security"},
		},
		{
			name:         "loom default absent with a prime copy is seeded with the prime's non-template units",
			module:       "loom",
			primeFile:    "friction:\n  timeout_min: 500\n",
			seedDefaults: true,
			wantSeed:     SeedPrime,
			wantContains: []string{"timeout_min: 500"},
			wantAbsent:   []string{"review:\n"},
			wantAdded:    []string{},
		},
		{
			name:         "loom default absent and no prime copy starts as the header-only base",
			module:       "loom",
			seedDefaults: true,
			wantSeed:     SeedTemplate,
			wantContains: []string{configengine.SparseBaseHeader},
			wantAbsent:   []string{"review:\n"},
		},
		{
			name:         "loom default present moves its old keys and keeps a neighbour's comment",
			module:       "loom",
			hubFile:      "# keep me\nsubagent_model: haiku\ncode_max_bounces: 2\n",
			wantSeed:     SeedHub,
			wantContains: []string{"# keep me\nsubagent_model: haiku\n", "code:\n    max_bounces: 2\n"},
			wantAbsent:   []string{"code_max_bounces"},
			wantMoved:    1,
		},
		{
			name:         "loom default absent seeded from a prime copy holding an old key carries its value",
			module:       "loom",
			primeFile:    "code_max_bounces: 2\n",
			seedDefaults: true,
			wantSeed:     SeedPrime,
			wantContains: []string{"code:\n    max_bounces: 2\n"},
			wantAbsent:   []string{"code_max_bounces"},
			wantMoved:    1,
		},
		{
			name:         "loom default present keeps a key the template lacks and gains no template key",
			module:       "loom",
			hubFile:      "friction:\n  timeout_min: 7\npr_review: old\n",
			primeFile:    "friction:\n  timeout_min: 480\n",
			seedDefaults: true,
			wantSeed:     SeedHub,
			wantContains: []string{"timeout_min: 7", "pr_review: old"},
			wantAbsent:   []string{"480", "review:\n"},
			wantAdded:    []string{},
		},
		{
			name:         "loom default present keeps a key the template lacks without SeedDefaults",
			module:       "loom",
			hubFile:      "friction:\n  timeout_min: 7\npr_review: old\n",
			wantSeed:     SeedHub,
			wantContains: []string{"timeout_min: 7", "pr_review: old"},
			wantAbsent:   []string{"review:\n"},
		},
		{
			name:         "loom default is pruned of a key the template lacks under PruneUnknown",
			module:       "loom",
			hubFile:      "friction:\n  timeout_min: 7\npr_review: old\n",
			pruneUnknown: true,
			wantSeed:     SeedHub,
			wantContains: []string{"timeout_min: 7"},
			wantAbsent:   []string{"pr_review", "review:\n"},
		},
		{
			name:         "loom default left with no unit by a prune is written as the header-only base",
			module:       "loom",
			hubFile:      "pr_review: old\n",
			pruneUnknown: true,
			wantSeed:     SeedHub,
			wantContains: []string{configengine.SparseBaseHeader},
			wantAbsent:   []string{"pr_review"},
		},
		{
			name:         "beam default absent is seeded from the prime with its per-task keys",
			module:       "beam",
			primeFile:    "autonomy: on\nmax_runs: 5\n",
			seedDefaults: true,
			wantSeed:     SeedPrime,
			wantContains: []string{"max_runs: 5", "autonomy: on"},
		},
		{
			name:         "beam default absent seeded from a prime holding only per-task keys keeps them",
			module:       "beam",
			primeFile:    "pull_request: \"off\"\n",
			seedDefaults: true,
			wantSeed:     SeedPrime,
			wantContains: []string{"pull_request: \"off\""},
			wantAbsent:   []string{configengine.SparseBaseHeader},
		},
		{
			name:       "loom default absent stays absent without SeedDefaults",
			module:     "loom",
			primeFile:  "friction:\n  timeout_min: 480\n",
			wantNoFile: true,
		},
		{
			name:         "models default absent is seeded from the prime and gains the template aliases it lacks",
			module:       "models",
			primeFile:    "zephyr:\n  engine: claude\n  model: claude-zephyr-1\n",
			seedDefaults: true,
			wantSeed:     SeedPrime,
			wantContains: []string{"zephyr:\n  engine: claude\n  model: claude-zephyr-1\n", "sonnet:"},
		},
		{
			name:             "models default absent seeded from the prime gains the template aliases it lacks although a template base holds them",
			module:           "models",
			primeFile:        "zephyr:\n  engine: claude\n  model: claude-zephyr-1\n",
			seedDefaults:     true,
			withTemplateBase: true,
			wantSeed:         SeedPrime,
			wantAddedHas:     []string{"sonnet"},
			wantContains:     []string{"zephyr:\n  engine: claude\n  model: claude-zephyr-1\n", "sonnet:"},
		},
		{
			name:         "models default present keeps its own alias and gains the template aliases it lacks",
			module:       "models",
			hubFile:      "zephyr:\n  engine: claude\n  model: claude-zephyr-1\n",
			seedDefaults: true,
			wantSeed:     SeedHub,
			wantContains: []string{"zephyr:\n  engine: claude\n  model: claude-zephyr-1\n", "sonnet:"},
		},
		{
			name:         "board absent with a prime copy is seeded from the prime",
			module:       "board",
			primeFile:    primeBoard,
			wantSeed:     SeedPrime,
			wantContains: []string{"spike: A time-boxed investigation", "area-x: Area X"},
			wantAbsent:   []string{"enhancement:", "design_prefix:"},
		},
		{
			name:         "board absent and no prime copy starts as the header-only base",
			module:       "board",
			wantSeed:     SeedTemplate,
			wantContains: []string{configengine.SparseBaseHeader},
			wantAbsent:   []string{"enhancement:"},
		},
		{
			name:         "board present is never replaced by a differing prime copy",
			module:       "board",
			hubFile:      hubBoard,
			primeFile:    primeBoard,
			wantSeed:     SeedHub,
			wantContains: []string{"bug: Hub bug"},
			wantAbsent:   []string{"spike:", "area-x:"},
		},
		{
			name:         "landing absent with a prime copy is seeded from the prime",
			module:       "landing",
			primeFile:    "deploy: make deploy-prime\n",
			wantSeed:     SeedPrime,
			wantContains: []string{"make deploy-prime"},
			wantAbsent:   []string{"deploy_branches:"},
		},
		{
			name:         "landing absent and no prime copy starts as the header-only base",
			module:       "landing",
			wantSeed:     SeedTemplate,
			wantContains: []string{configengine.SparseBaseHeader},
			wantAbsent:   []string{"deploy_branches:"},
		},
		{
			name:         "fabric absent ignores the prime copy",
			module:       "fabric",
			primeFile:    "branch_prefix: prime/\npathspec: \"\"\n",
			wantSeed:     SeedTemplate,
			wantContains: []string{configengine.SparseBaseHeader},
			wantAbsent:   []string{"prime/", "branch_prefix:"},
		},
		{
			name:         "profiles absent starts from the template's starting profiles",
			module:       "profiles",
			wantSeed:     SeedTemplate,
			wantContains: []string{"defaults:", "light:", "solid:", "docs:"},
		},
		{
			name:         "profiles present with no template base gain every template unit they lack and keep their own profile",
			module:       "profiles",
			hubFile:      "broad:\n  darn:\n    loom: {code: {max_bounces: 2}}\n",
			wantSeed:     SeedHub,
			wantContains: []string{"broad:\n  darn:\n    loom: {code: {max_bounces: 2}}\n", "defaults:", "light:", "solid:", "docs:"},
		},
		{
			name:          "profiles present that fails to parse is refused and left untouched",
			module:        "profiles",
			hubFile:       "light: [\n",
			wantFileError: true,
		},
		{
			name:         "darn present keeps its tree_scope trees and their targets",
			module:       "darn",
			hubFile:      "tree_scope:\n  tools: ./tools/...\n  docs: \"\"\n",
			wantSeed:     SeedHub,
			wantContains: []string{"tools: ./tools/...", "docs: \"\""},
			wantAbsent:   []string{"review:\n"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := lookupModule(t, tt.module)
			in := hubBaseFile{}
			if tt.hubFile != "" {
				in.existing, in.present = []byte(tt.hubFile), true
			}
			if tt.primeFile != "" {
				in.prime = []byte(tt.primeFile)
			}
			if tt.withTemplateBase {
				in.templateBase, in.templateBasePresent = templateBaseContent(m), true
			}

			outcome, err := decideHubBaseFile(m, testBoardDir, testPrimeDir, in, tt.pruneUnknown, tt.seedDefaults)
			if tt.wantFileError {
				var fileErr *FileError
				if !errors.As(err, &fileErr) || fileErr.Module != tt.module {
					t.Errorf("decideHubBaseFile() error = %v; want a *FileError naming module %q", err, tt.module)
				}
				return
			}
			if err != nil {
				t.Fatalf("decideHubBaseFile() error = %v", err)
			}
			result := outcome.result
			if result.Seed != tt.wantSeed || result.Layer != configengine.LayerDefault {
				t.Errorf("result = %+v; want Seed %q and Layer default", result, tt.wantSeed)
			}
			if tt.wantAdded != nil && !slices.Equal(sortedCopy(result.Added), tt.wantAdded) {
				t.Errorf("Added = %v; want %v", result.Added, tt.wantAdded)
			}
			if len(result.Moved) != tt.wantMoved {
				t.Errorf("Moved = %q; want %d lines", result.Moved, tt.wantMoved)
			}
			if tt.wantMoved > 0 {
				again, err := decideHubBaseFile(m, testBoardDir, testPrimeDir, appliedHubBase(in, outcome), tt.pruneUnknown, tt.seedDefaults)
				if err != nil {
					t.Fatalf("decideHubBaseFile() over the applied file: %v", err)
				}
				if again.file != nil || len(again.result.Moved) > 0 {
					t.Errorf("second decision = %+v, file %q; want nothing moved or written", again.result, again.file)
				}
			}
			for _, name := range tt.wantAddedHas {
				if !slices.Contains(result.Added, name) {
					t.Errorf("Added = %v; want it to contain %q", result.Added, name)
				}
			}
			if tt.wantKeptExtra != nil && !slices.Equal(sortedCopy(result.KeptExtra), tt.wantKeptExtra) {
				t.Errorf("KeptExtra = %v; want %v", result.KeptExtra, tt.wantKeptExtra)
			}
			if tt.module == runprofile.ModuleName && outcome.templateBase == nil {
				t.Errorf("template base unwritten; want it written beside a board that held none")
			}
			for _, name := range tt.wantDropped {
				if !slices.Contains(result.Dropped, name) {
					t.Errorf("Dropped = %v; want it to contain %q", result.Dropped, name)
				}
			}
			for _, name := range tt.wantNotDropped {
				if slices.Contains(result.Dropped, name) {
					t.Errorf("Dropped = %v; want it not to contain %q", result.Dropped, name)
				}
			}
			if tt.wantNoFile {
				if outcome.file != nil {
					t.Errorf("file = %q; want the default left unwritten without SeedDefaults", outcome.file)
				}
				return
			}
			got := outcome.file
			if got == nil {
				got = in.existing
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(string(got), want) {
					t.Errorf("hub file = %q; want it to contain %q", got, want)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(string(got), absent) {
					t.Errorf("hub file = %q; want it not to contain %q", got, absent)
				}
			}
		})
	}
}

// TestReconcileHubWideAt_WritesOnlyOnApply pins what the hub-wide reconcile reads and writes around its decisions.
// A dry run writes nothing.
// An apply seeds an absent file from the prime's copy and writes each changed file and an absent template base.
// It leaves an absent repo default absent without SeedDefaults.
// A second apply writes nothing, and a lens file under a lens_set loads the same throughout.
// An unreadable template base fails both runs, naming the base.
func TestReconcileHubWideAt_WritesOnlyOnApply(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	lensesCSharpPick := lensSetFixture(t, "csharp", map[string]string{
		"concurrency":    loadLensesWith(t, "lens_set: csharp\n").Lenses["concurrency"],
		"error-handling": loadLensesWith(t, "").Lenses["error-handling"],
	})
	profiles := lookupModule(t, runprofile.ModuleName)

	t.Run("a dry run writes nothing and an apply writes once", func(t *testing.T) {
		t.Parallel()
		boardDir, primeDir := t.TempDir(), t.TempDir()
		writeModuleFile(t, boardDir, "lenses", lensesCSharpPick)
		writeModuleFile(t, boardDir, "loom", "code_max_bounces: 2\n")
		writeModuleFile(t, primeDir, "board", "labels:\n  area-x: Area X\n")
		writeModuleFile(t, primeDir, "beam", "max_runs: 5\n")
		lensesBefore := loadLensesAt(t, configengine.Dirs{Board: boardDir})
		before := snapshotFiles(t, boardDir)

		dry, err := ReconcileHubWideAt(boardDir, primeDir, HubWideOptions{})
		if err != nil {
			t.Fatalf("ReconcileHubWideAt(dry) error = %v", err)
		}
		if after := snapshotFiles(t, boardDir); !reflect.DeepEqual(after, before) {
			t.Errorf("a dry run changed files: before %v, after %v", before, after)
		}
		for _, result := range dry {
			if result.Applied || result.WroteTemplateBase {
				t.Errorf("dry-run result = %+v; want nothing applied", result)
			}
		}
		if board := findResult(dry, "board"); board == nil || board.Seed != SeedPrime {
			t.Errorf("dry-run board result = %+v; want Seed %q", board, SeedPrime)
		}

		applied, err := ReconcileHubWideAt(boardDir, primeDir, HubWideOptions{Apply: true})
		if err != nil {
			t.Fatalf("ReconcileHubWideAt(apply) error = %v", err)
		}
		for _, module := range []string{"board", "lenses", "loom", runprofile.ModuleName} {
			if result := findResult(applied, module); result == nil || !result.Applied {
				t.Errorf("applied %s result = %+v; want Applied", module, result)
			}
		}
		if result := findResult(applied, runprofile.ModuleName); result == nil || !result.WroteTemplateBase {
			t.Errorf("applied profiles result = %+v; want WroteTemplateBase", result)
		}
		if result := findResult(applied, "beam"); result == nil || result.Applied {
			t.Errorf("applied beam result = %+v; want one that wrote nothing", result)
		}
		wantFiles := map[string]string{
			configengine.ConfigFile(boardDir, "beam"):                      "",
			configengine.ConfigFile(boardDir, "board"):                     "labels:\n  area-x: Area X\n",
			configengine.ConfigFile(boardDir, "loom"):                      "code:\n    max_bounces: 2\n",
			configengine.ConfigFile(boardDir, runprofile.ModuleName):       runprofile.ConfigTemplate(),
			configengine.TemplateBaseFile(boardDir, runprofile.ModuleName): string(templateBaseContent(profiles)),
		}
		for path, want := range wantFiles {
			got, err := os.ReadFile(path)
			if want == "" {
				if !os.IsNotExist(err) {
					t.Errorf("%s = %q, %v; want it absent", path, got, err)
				}
				continue
			}
			if err != nil || string(got) != want {
				t.Errorf("%s = %q, %v; want %q", path, got, err, want)
			}
		}
		if lensesAfter := loadLensesAt(t, configengine.Dirs{Board: boardDir}); !reflect.DeepEqual(lensesAfter, lensesBefore) {
			t.Errorf("lenses.Load after the apply = %+v; want %+v as before", lensesAfter, lensesBefore)
		}

		afterFirst := snapshotFiles(t, boardDir)
		second, err := ReconcileHubWideAt(boardDir, primeDir, HubWideOptions{Apply: true})
		if err != nil {
			t.Fatalf("second ReconcileHubWideAt(apply) error = %v", err)
		}
		for _, result := range second {
			if result.Applied || result.WroteTemplateBase {
				t.Errorf("second apply result = %+v; want nothing written", result)
			}
		}
		if afterSecond := snapshotFiles(t, boardDir); !reflect.DeepEqual(afterSecond, afterFirst) {
			t.Errorf("a second apply changed files: first %v, second %v", afterFirst, afterSecond)
		}
	})

	t.Run("an unreadable template base fails naming the base", func(t *testing.T) {
		t.Parallel()
		boardDir := t.TempDir()
		hubFile := runprofile.ConfigTemplate()
		writeModuleFile(t, boardDir, runprofile.ModuleName, hubFile)
		basePath := configengine.TemplateBaseFile(boardDir, runprofile.ModuleName)
		if err := os.Mkdir(basePath, 0o755); err != nil {
			t.Fatalf("make the template base a directory: %v", err)
		}
		for _, apply := range []bool{false, true} {
			_, err := ReconcileHubWideAt(boardDir, "", HubWideOptions{Apply: apply})
			var fileErr *FileError
			if !errors.As(err, &fileErr) || fileErr.Path != basePath || !strings.Contains(err.Error(), "read the template base") {
				t.Errorf("ReconcileHubWideAt(apply=%v) error = %v; want a *FileError naming %s", apply, err, basePath)
			}
		}
		if got, err := os.ReadFile(configengine.ConfigFile(boardDir, runprofile.ModuleName)); err != nil || string(got) != hubFile {
			t.Errorf("hub file = %q, %v after the failed runs; want it untouched", got, err)
		}
	})
}

// TestDecideHubBaseFile_SeedOnlyFileFollowsItsTemplate pins how a present profiles.yaml follows its template.
// The reference is the template base beside the hub file:
// a key left at the base's value takes the template's change; a key the operator set or removed stays;
// the decision writes an absent or stale base and leaves nothing for the next reconcile.
func TestDecideHubBaseFile_SeedOnlyFileFollowsItsTemplate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		lightDarn            = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_model: \"opus[medium]\"}}\n"
		lightDarnSolo        = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_fan: \"\", reviewer_model: \"opus[medium]\"}}\n"
		lightDarnOperator    = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_fan: standard, reviewer_model: \"opus[medium]\"}}\n"
		lightDarnNoModel     = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2}}\n"
		lightDarnOwnModel    = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_model: \"sonnet[high]\"}}\n"
		lightSamplerReview   = "    loom: {code: {max_bounces: 1, hard_max_bounces: 2}}\n    sampler: {code_review: true}\n"
		lightSamplerNoReview = "    loom: {code: {max_bounces: 1, hard_max_bounces: 2}}\n"
	)
	template := runprofile.ConfigTemplate()
	older := strings.Replace(template, lightDarn, lightDarnSolo, 1)
	withoutSamplerReview := strings.Replace(template, lightSamplerReview, lightSamplerNoReview, 1)
	withoutReviewerModel := strings.Replace(template, lightDarn, lightDarnNoModel, 1)
	m, ok := configreg.Lookup(runprofile.ModuleName)
	if !ok {
		t.Fatalf("module %q is not registered", runprofile.ModuleName)
	}
	currentBase := string(templateBaseContent(m))
	flatBytes, err := os.ReadFile(filepath.Join("testdata", "profiles-flat.yaml"))
	if err != nil {
		t.Fatalf("read the profiles template from before the key move: %v", err)
	}
	flat := string(flatBytes)

	t.Run("an old flat file and base move every block before the follow", func(t *testing.T) {
		t.Parallel()
		const flatSolidTapestry = "    loom: {discussion_max_bounces: 2, discussion_hard_max_bounces: 3, code_max_bounces: 1, code_hard_max_bounces: 2}\n"
		const added = "mine:\n  tapestry:\n    loom: {code_max_bounces: 3}\n"
		if !strings.Contains(flat, flatSolidTapestry) {
			t.Fatal("the fixture lacks the shipped block a row edits")
		}
		for _, tt := range []struct {
			name    string
			hubFile string
			// path leads to the value want, in the file after the apply; nil compares the whole file with the new template.
			path []string
			want any
		}{
			{name: "the untouched file takes the new template", hubFile: flat},
			{name: "a profile the operator added moves", hubFile: flat + added, path: []string{"mine", "tapestry", "loom", "code", "max_bounces"}, want: 3},
			{
				name:    "a profile whose name holds a dot moves",
				hubFile: flat + "v1.2:\n  tapestry:\n    loom: {code_max_bounces: 3}\n",
				path:    []string{"v1.2", "tapestry", "loom", "code", "max_bounces"},
				want:    3,
			},
			{
				name:    "a shipped block the operator changed stays theirs at the new path",
				hubFile: strings.Replace(flat, flatSolidTapestry, "    loom: {code_max_bounces: 3}\n", 1),
				path:    []string{"solid", "tapestry", "loom", "code", "max_bounces"},
				want:    3,
			},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				in := hubBaseFile{existing: []byte(tt.hubFile), present: true, templateBase: []byte(flat), templateBasePresent: true}
				outcome, err := decideHubBaseFile(m, testBoardDir, "", in, false, false)
				if err != nil {
					t.Fatalf("decideHubBaseFile(): %v", err)
				}
				if outcome.file == nil || len(outcome.result.Moved) == 0 {
					t.Fatalf("decision = %+v, file %q; want the file written with its moves listed", outcome.result, outcome.file)
				}
				got := outcome.file
				var value any
				if err := yaml.Unmarshal(got, &value); err != nil {
					t.Fatalf("parse the hub file: %v", err)
				}
				want := tt.want
				if tt.path == nil {
					if err := yaml.Unmarshal([]byte(template), &want); err != nil {
						t.Fatalf("parse the template: %v", err)
					}
				}
				for _, step := range tt.path {
					mapping, _ := value.(map[string]any)
					value = mapping[step]
				}
				if !reflect.DeepEqual(value, want) {
					t.Errorf("hub file value at %q = %v; want %v; file:\n%s", tt.path, value, want, got)
				}
			})
		}
	})

	tests := []struct {
		name    string
		hubFile string
		// baseFile is the template base beside the hub file; empty leaves it absent.
		baseFile string
		// wantBaseError, when set, expects the decision to fail with a FileError naming the template base and holding this text.
		wantBaseError string
		// wantAdded nil skips the Added check, and wantAddedHas lists paths Added must hold.
		wantAdded     []string
		wantAddedHas  []string
		wantUpdated   []string
		wantRemoved   []string
		wantDiffers   []string
		wantContains  []string
		wantAbsent    []string
		wantRewritten bool
	}{
		{
			name:          "a key left at the base's value follows the template's removal",
			hubFile:       older,
			baseFile:      older,
			wantAdded:     []string{},
			wantRemoved:   []string{"light.darn.loom.code.reviewer_fan"},
			wantContains:  []string{lightDarn},
			wantAbsent:    []string{lightDarnSolo},
			wantRewritten: true,
		},
		{
			name:         "a key the operator set is kept and listed when the template moved it",
			hubFile:      strings.Replace(template, lightDarn, lightDarnOperator, 1),
			baseFile:     older,
			wantAdded:    []string{},
			wantDiffers:  []string{"light.darn.loom.code.reviewer_fan: file standard, template absent"},
			wantContains: []string{lightDarnOperator},
		},
		{
			name:          "an unedited file without the reviewer model gains the template's",
			hubFile:       withoutReviewerModel,
			baseFile:      withoutReviewerModel,
			wantAddedHas:  []string{"light.darn.loom.code.reviewer_model"},
			wantContains:  []string{lightDarn},
			wantRewritten: true,
		},
		{
			name:         "an operator's own reviewer model is kept and listed",
			hubFile:      strings.Replace(template, lightDarn, lightDarnOwnModel, 1),
			baseFile:     withoutReviewerModel,
			wantAdded:    []string{},
			wantDiffers:  []string{"light.darn.loom.code.reviewer_model: file \"sonnet[high]\", template \"opus[medium]\""},
			wantContains: []string{lightDarnOwnModel},
		},
		{
			name:          "a key the template added since the base is added",
			hubFile:       withoutSamplerReview,
			baseFile:      withoutSamplerReview,
			wantAdded:     []string{"light.sampler.sampler"},
			wantContains:  []string{lightSamplerReview},
			wantRewritten: true,
		},
		{
			name:      "a key the operator removed stays removed",
			hubFile:   withoutSamplerReview,
			baseFile:  template,
			wantAdded: []string{},
		},
		{
			name:          "with no base a lacking key is added and a differing one kept and listed",
			hubFile:       "light:\n  darn:\n    loom: {code: {max_bounces: 4}}\n",
			wantAddedHas:  []string{"light.darn.loom.code.hard_max_bounces", "solid"},
			wantDiffers:   []string{"light.darn.loom.code.max_bounces: file 4, template 1"},
			wantContains:  []string{"    loom: {code: {max_bounces: 4, hard_max_bounces: 2, reviewer_model: ", "solid:"},
			wantRewritten: true,
		},
		{
			name:      "a file and base that hold the template change nothing",
			hubFile:   template,
			baseFile:  currentBase,
			wantAdded: []string{},
		},
		{
			name:          "a template base that is not a YAML mapping fails naming the base and the way forward",
			hubFile:       template,
			baseFile:      "- not\n- a mapping\n",
			wantBaseError: "delete it",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := hubBaseFile{existing: []byte(tt.hubFile), present: true}
			if tt.baseFile != "" {
				in.templateBase, in.templateBasePresent = []byte(tt.baseFile), true
			}
			outcome, err := decideHubBaseFile(m, testBoardDir, "", in, false, false)
			if tt.wantBaseError != "" {
				basePath := configengine.TemplateBaseFile(testBoardDir, runprofile.ModuleName)
				var fileErr *FileError
				if !errors.As(err, &fileErr) || fileErr.Path != basePath || !strings.Contains(err.Error(), tt.wantBaseError) {
					t.Errorf("decideHubBaseFile() error = %v; want a *FileError naming %s and holding %q", err, basePath, tt.wantBaseError)
				}
				return
			}
			if err != nil {
				t.Fatalf("decideHubBaseFile(): %v", err)
			}
			result := outcome.result
			if tt.wantAdded != nil && !slices.Equal(result.Added, tt.wantAdded) {
				t.Errorf("Added = %q; want %q", result.Added, tt.wantAdded)
			}
			for _, path := range tt.wantAddedHas {
				if !slices.Contains(result.Added, path) {
					t.Errorf("Added = %q; want it to hold %q", result.Added, path)
				}
			}
			for _, field := range []struct {
				name      string
				got, want []string
			}{
				{"Updated", result.Updated, tt.wantUpdated},
				{"Removed", result.Removed, tt.wantRemoved},
				{"Differs", result.Differs, tt.wantDiffers},
			} {
				if !slices.Equal(field.got, field.want) {
					t.Errorf("%s = %q; want %q", field.name, field.got, field.want)
				}
			}
			if rewritten := outcome.file != nil; rewritten != tt.wantRewritten {
				t.Errorf("file rewritten = %v; want %v", rewritten, tt.wantRewritten)
			}
			if wantBase := tt.baseFile != currentBase; (outcome.templateBase != nil) != wantBase {
				t.Errorf("template base written = %v; want %v", outcome.templateBase != nil, wantBase)
			}
			if outcome.templateBase != nil && string(outcome.templateBase) != currentBase {
				t.Errorf("template base = %q; want the header over the running template", outcome.templateBase)
			}
			hub := tt.hubFile
			if outcome.file != nil {
				hub = string(outcome.file)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(hub, want) {
					t.Errorf("hub file = %q; want it to contain %q", hub, want)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(hub, absent) {
					t.Errorf("hub file = %q; want it not to contain %q", hub, absent)
				}
			}

			again, err := decideHubBaseFile(m, testBoardDir, "", appliedHubBase(in, outcome), false, false)
			if err != nil {
				t.Fatalf("decideHubBaseFile() over the applied file: %v", err)
			}
			if r := again.result; again.file != nil || again.templateBase != nil || len(r.Added)+len(r.Updated)+len(r.Removed)+len(r.Differs) > 0 {
				t.Errorf("second decision = %+v; want nothing written or reported, since the base now records the template", r)
			}
		})
	}
}

// TestDecideHubBaseFile_ProfilesStillLoadAfterARecipesBlocksDrop pins a hub's upgrade past a recipe's dropped blocks.
// The recipe is pawl or the retired arras recipe.
// Its profiles.yaml and template base hold a template that still covered the recipe, with an operator's default for it.
// The follow and then the module's pending reinterpretations leave a file that loads.
// The default stays only while the profile it names keeps a block for the recipe.
// A hub that never dropped the retired arras blocks keeps the arras blocks the follow wrote.
// Those blocks belong to the recipe once named jacquard.
func TestDecideHubBaseFile_ProfilesStillLoadAfterARecipesBlocksDrop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		raddleBlock  = "  raddle:\n    loom: {raddle: {auto_approve: false}}\n"
		pawlBlock    = "  pawl:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2}}\n"
		ownPawlBlock = "  pawl:\n    loom: {code: {max_bounces: 4, hard_max_bounces: 5}}\n"
		// retiredArrasBlock holds loom.split keys, which the loom template does not carry.
		retiredArrasBlock    = "  arras:\n    loom: {split: {max_bounces: 1, hard_max_bounces: 2}}\n"
		ownRetiredArrasBlock = "  arras:\n    loom: {split: {max_bounces: 4, hard_max_bounces: 5}}\n"
	)
	m, ok := configreg.Lookup(runprofile.ModuleName)
	if !ok {
		t.Fatalf("module %q is not registered", runprofile.ModuleName)
	}
	// withRecipe returns template with block after every raddle block and a solid default for recipe after the raddle one.
	withRecipe := func(template, recipe, block string) string {
		withBlocks := strings.ReplaceAll(template, raddleBlock, raddleBlock+block)
		return strings.Replace(withBlocks, "  raddle: light\n", "  raddle: light\n  "+recipe+": solid\n", 1)
	}
	// ownLight returns profiles with the light profile's block replaced by own, as an operator's edit.
	ownLight := func(profiles, block, own string) string {
		return strings.Replace(profiles, raddleBlock+block+"solid:", raddleBlock+own+"solid:", 1)
	}
	olderPawl := withRecipe(runprofile.ConfigTemplate(), "pawl", pawlBlock)
	pawlLight := strings.Replace(olderPawl, "  pawl: solid\n", "  pawl: light\n", 1)
	// olderArras is the template that held the retired arras recipe beside the current one, then named jacquard.
	olderArras := withRecipe(strings.ReplaceAll(runprofile.ConfigTemplate(), "arras", "jacquard"), "arras", retiredArrasBlock)
	// arrasPending are the reinterpretations still to apply on a hub that carried the jacquard blocks.
	// That hub never dropped the retired arras blocks.
	arrasPending := []string{runprofile.ArrasDroppedReinterpretationID, runprofile.JacquardRenamedReinterpretationID}

	tests := []struct {
		name string
		// older is the template the hub's file last followed, and hubFile the file.
		older, hubFile string
		// pending lists the reinterpretations the hub has yet to apply, nil for every one.
		pending []string
		// recipe names the default the loaded file is checked for.
		recipe string
		// wantDefault is the recipe's default the loaded file holds, empty for none.
		wantDefault string
		// wantLines holds the opening of each rewrote or flagged line, in order.
		wantLines []string
	}{
		{
			name:      "a pawl default repointed at a profile left as shipped is dropped",
			older:     olderPawl,
			hubFile:   pawlLight,
			recipe:    "pawl",
			wantLines: []string{"defaults.pawl: light is dropped"},
		},
		{
			name:        "a pawl default naming a profile whose pawl block the operator edited stays",
			older:       olderPawl,
			hubFile:     ownLight(pawlLight, pawlBlock, ownPawlBlock),
			recipe:      "pawl",
			wantDefault: "light",
		},
		{
			name:      "a retired arras default and a tuned retired block are dropped",
			older:     olderArras,
			hubFile:   ownLight(strings.Replace(olderArras, "  arras: solid\n", "  arras: light\n", 1), retiredArrasBlock, ownRetiredArrasBlock),
			pending:   arrasPending,
			recipe:    "arras",
			wantLines: []string{"profiles.light.arras: dropped", "profiles.defaults.arras: light is dropped"},
		},
		{
			name:        "a jacquard default the operator set moves to arras beside the arras blocks the follow wrote",
			older:       olderArras,
			hubFile:     strings.Replace(olderArras, "  jacquard: solid\n", "  jacquard: light\n", 1),
			pending:     arrasPending,
			recipe:      "arras",
			wantDefault: "light",
			wantLines:   []string{"profiles.defaults.jacquard: moved to profiles.defaults.arras"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := hubBaseFile{existing: []byte(tt.hubFile), present: true, templateBase: []byte(tt.older), templateBasePresent: true}
			outcome, err := decideHubBaseFile(m, testBoardDir, "", in, false, false)
			if err != nil {
				t.Fatalf("decideHubBaseFile(): %v", err)
			}
			hub := in.existing
			if outcome.file != nil {
				hub = outcome.file
			}
			var lines []string
			for _, change := range m.Reinterpretations {
				if tt.pending != nil && !slices.Contains(tt.pending, change.ID) {
					continue
				}
				rewritten, rewrote, flagged, err := change.Rewrite(hub, nil)
				if err != nil {
					t.Fatalf("Rewrite(%s) error = %v; want none", change.ID, err)
				}
				hub, lines = rewritten, append(append(lines, rewrote...), flagged...)
			}
			if !slices.EqualFunc(lines, tt.wantLines, strings.HasPrefix) {
				t.Errorf("reinterpretation lines = %q; want lines opening %q", lines, tt.wantLines)
			}
			boardDir := t.TempDir()
			writeModuleFile(t, boardDir, runprofile.ModuleName, string(hub))
			profiles, err := runprofile.Load(configengine.Dirs{Board: boardDir})
			if err != nil {
				t.Fatalf("Load() after the upgrade: %v; file:\n%s", err, hub)
			}
			if got := profiles.Defaults[tt.recipe]; got != tt.wantDefault {
				t.Errorf("Load() defaults.%s = %q; want %q", tt.recipe, got, tt.wantDefault)
			}
		})
	}
}

// snapshotFiles returns every file under dir by its slash path relative to dir, with its content.
func snapshotFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(content)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", dir, err)
	}
	return files
}

// parsedFile returns the mapping the YAML file at path holds, and false when the file is absent.
func parsedFile(t *testing.T, path string) (doc map[string]any, present bool) {
	t.Helper()
	content, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return doc, true
}

// writeLocalFile writes content as module's local override file under anchor.
func writeLocalFile(t *testing.T, anchor, module, content string) {
	t.Helper()
	path := configengine.LocalFile(anchor, module)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// movedLine reports whether some result's Moved holds a line containing fragment.
func movedLine(results []Result, fragment string) bool {
	for _, result := range results {
		for _, line := range result.Moved {
			if strings.Contains(line, fragment) {
				return true
			}
		}
	}
	return false
}

// assertNoCrossResult fails when results hold a result of the retired tapestry module or a line of a cross-module move.
func assertNoCrossResult(t *testing.T, results []Result) {
	t.Helper()
	if findResult(results, "tapestry") != nil {
		t.Errorf("a second reconcile reported the retired tapestry module: %+v", results)
	}
	if movedLine(results, " moved tapestry.") || movedLine(results, " loom.discussion") {
		t.Errorf("a second reconcile moved a cross-module key: %+v", results)
	}
}

// crossMoveRow is one row of the cross-module move tables.
type crossMoveRow struct {
	name string
	// apply and pruneUnknown are the options of the reconcile.
	apply, pruneUnknown bool
	// wantDocs maps a module to the mapping its file holds afterwards.
	wantDocs map[string]map[string]any
	// wantAbsent lists the modules whose file is absent afterwards.
	wantAbsent []string
	// wantMoved lists fragments that some result's Moved line holds.
	wantMoved []string
	// wantUnchanged pins that no file changed.
	wantUnchanged bool
}

// TestReconcileHubWideAt_MovesAcrossModules pins that a hub-wide reconcile moves the keys another module's table names.
// The keys leave the old module's file for the owning module's, which a clone's reconcile without SeedDefaults creates.
// A retired module's file becomes a stub that only RemoveRetiredStubs removes.
func TestReconcileHubWideAt_MovesAcrossModules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	header := configengine.SparseBaseHeader
	const tapestryPlan = "plan:\n  max_bounces: 2\n"
	const loomDiscussion = "discussion:\n  reviewer_fan: full\n  max_bounces: 1\n"
	const motifStandard = "discussion:\n  reviewer_fan: standard\n"
	planDoc := map[string]any{"plan": map[string]any{"max_bounces": 2}}
	tests := []struct {
		crossMoveRow
		files              map[string]string
		removeRetiredStubs bool
		// wantStub pins that tapestry.yaml is the stub naming arras.yaml.
		wantStub bool
		// wantFiles maps a module to the exact content of its file afterwards.
		wantFiles map[string]string
		// wantRemoved lists the modules that have one applied result for a removal.
		wantRemoved []string
	}{
		{
			crossMoveRow: crossMoveRow{
				name:      "ClonePathCreatesTheNewModuleFileAndStubsTheOldOne",
				apply:     true,
				wantDocs:  map[string]map[string]any{"arras": planDoc},
				wantMoved: []string{"moved tapestry.plan.max_bounces to arras.plan.max_bounces"},
			},
			files:    map[string]string{"tapestry": tapestryPlan, "loom": header},
			wantStub: true,
		},
		{
			crossMoveRow: crossMoveRow{
				name:  "DiscussionBlockMovesAndTheNewValueWins",
				apply: true,
				wantDocs: map[string]map[string]any{
					"motif": {"discussion": map[string]any{"reviewer_fan": "standard", "max_bounces": 1}},
				},
				wantMoved: []string{
					"dropped loom.discussion.reviewer_fan, since motif.discussion.reviewer_fan is set",
					"moved loom.discussion.max_bounces to motif.discussion.max_bounces",
				},
			},
			files:     map[string]string{"loom": loomDiscussion, "motif": motifStandard},
			wantFiles: map[string]string{"loom": header},
		},
		{
			crossMoveRow: crossMoveRow{
				name:          "DryRunWithPruneUnknownReportsTheMovesAndWritesNothing",
				pruneUnknown:  true,
				wantMoved:     []string{"moved tapestry.plan.max_bounces to arras.plan.max_bounces", "dropped loom.discussion.reviewer_fan"},
				wantUnchanged: true,
			},
			files: map[string]string{"tapestry": tapestryPlan, "loom": loomDiscussion, "motif": motifStandard},
		},
		{
			crossMoveRow: crossMoveRow{
				name:      "RetiredFarmSlotsIsDroppedAndTheOtherFarmKeysStay",
				apply:     true,
				wantDocs:  map[string]map[string]any{"gate": {"farm": map[string]any{"enabled": true}}},
				wantMoved: []string{"gate.yaml dropped gate.farm.slots, which no loader reads"},
			},
			files: map[string]string{"gate": "farm:\n  slots: 4\n  enabled: true\n"},
		},
		{
			crossMoveRow: crossMoveRow{
				name:  "TheMainLanguageOfAGateFileBecomesTheListAndAnUnnamedTierNamesIt",
				apply: true,
				wantDocs: map[string]map[string]any{"gate": {
					"languages": map[string]any{"go": map[string]any{"build": map[string]any{"command": "make", "timeout_min": 1}}, "python": map[string]any{}},
					"tiers": map[string]any{
						"tier0": map[string]any{"command": "x", "timeout_min": 1, "counter": "go-json", "scoper": "go"},
						"tier1": map[string]any{"command": "y", "timeout_min": 1, "counter": "pytest", "results": "junit", "scoper": "python", "build": map[string]any{"command": "z", "timeout_min": 1}},
					},
				}},
				wantMoved: []string{
					"gate.yaml moved gate.scoper to gate.languages, which lists go, python",
					"gate.yaml moved gate.build to gate.languages.go.build",
					"gate.yaml set gate.tiers.tier0.scoper to go",
				},
			},
			files: map[string]string{"gate": "scoper: go\nbuild: {command: make, timeout_min: 1}\ntiers:\n  tier0: {command: x, timeout_min: 1, counter: go-json}\n" +
				"  tier1: {command: y, timeout_min: 1, counter: pytest, results: junit, scoper: python, build: {command: z, timeout_min: 1}}\n"},
		},
		{
			crossMoveRow: crossMoveRow{
				name:  "ARemovedImplementersKeysGoAndItsVerifyGateKeepsTheHubsTiersUnderTheNewName",
				apply: true,
				wantDocs: map[string]map[string]any{
					"gate":  {"gates": map[string]any{"weave": map[string]any{"tiers": []any{0, 1}, "scope": "all"}}},
					"arras": planDoc,
				},
			},
			files: map[string]string{
				"gate":    "gates:\n  webster: {tiers: [0, 1], scope: all}\n  webster-fix: {tiers: [0, 1], scope: diff}\n",
				"arras":   "implementer: webster\n" + tapestryPlan,
				"webster": "master: opus\n",
			},
			wantFiles: map[string]string{"webster": string(retiredStub("webster", ""))},
		},
		{
			crossMoveRow: crossMoveRow{
				name:       "RemoveRetiredStubsRemovesEveryFileThatHoldsNoKey",
				apply:      true,
				wantDocs:   map[string]map[string]any{"arras": planDoc},
				wantAbsent: []string{"tapestry", "webster"},
			},
			files:              map[string]string{"tapestry": string(retiredStub("tapestry", "arras")), "arras": header + tapestryPlan, "webster": header},
			removeRetiredStubs: true,
			wantRemoved:        []string{"tapestry", "webster"},
		},
		{
			crossMoveRow: crossMoveRow{
				name:       "RemoveRetiredStubsRemovesTheEmptiedFileInsteadOfStubbingIt",
				apply:      true,
				wantDocs:   map[string]map[string]any{"arras": planDoc},
				wantAbsent: []string{"tapestry"},
				wantMoved:  []string{"moved tapestry.plan.max_bounces to arras.plan.max_bounces"},
			},
			files:              map[string]string{"tapestry": tapestryPlan, "loom": header},
			removeRetiredStubs: true,
			wantRemoved:        []string{"tapestry"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardDir := t.TempDir()
			for module, content := range tt.files {
				writeModuleFile(t, boardDir, module, content)
			}
			before := snapshotFiles(t, boardDir)
			opts := HubWideOptions{Apply: tt.apply, PruneUnknown: tt.pruneUnknown, RemoveRetiredStubs: tt.removeRetiredStubs}
			results, err := ReconcileHubWideAt(boardDir, "", opts)
			if err != nil {
				t.Fatalf("ReconcileHubWideAt() error = %v", err)
			}

			if tt.wantUnchanged {
				if after := snapshotFiles(t, boardDir); !reflect.DeepEqual(after, before) {
					t.Errorf("a dry run changed files: before %v, after %v", before, after)
				}
				if loomResult := findResult(results, "loom"); loomResult == nil || slices.ContainsFunc(loomResult.Removed, func(path string) bool { return strings.HasPrefix(path, "discussion") }) {
					t.Errorf("loom's result = %+v; want one that reports no Removed path under discussion", loomResult)
				}
			}
			for _, fragment := range tt.wantMoved {
				if !movedLine(results, fragment) {
					t.Errorf("no result holds a Moved line with %q: %+v", fragment, results)
				}
			}
			for module, want := range tt.wantDocs {
				got, present := parsedFile(t, configengine.ConfigFile(boardDir, module))
				if !present || !reflect.DeepEqual(got, want) {
					t.Errorf("%s.yaml = %v (present %v); want %v", module, got, present, want)
				}
			}
			for _, module := range tt.wantAbsent {
				if _, present := parsedFile(t, configengine.ConfigFile(boardDir, module)); present {
					t.Errorf("%s.yaml is present; want it removed", module)
				}
			}
			for module, want := range tt.wantFiles {
				if got, _ := os.ReadFile(configengine.ConfigFile(boardDir, module)); string(got) != want {
					t.Errorf("%s.yaml = %q; want %q", module, got, want)
				}
			}
			for _, module := range tt.wantRemoved {
				count := 0
				for _, result := range results {
					if result.Module == module && result.Applied {
						count++
					}
				}
				if count != 1 {
					t.Errorf("%d applied results for %s; want one", count, module)
				}
			}
			if tt.wantStub {
				stub, err := os.ReadFile(configengine.ConfigFile(boardDir, "tapestry"))
				if err != nil || string(stub) != string(retiredStub("tapestry", "arras")) {
					t.Errorf("tapestry.yaml = %q (error %v); want the stub naming arras.yaml", stub, err)
				}
				arras, _ := os.ReadFile(configengine.ConfigFile(boardDir, "arras"))
				if !strings.HasPrefix(string(arras), header) {
					t.Errorf("arras.yaml = %q; want it to start with the sparse header", arras)
				}
				cfg, err := loomengine.LoadTapestryConfig(configengine.Dirs{Board: boardDir}, loomengine.ArrasModule)
				if err != nil || cfg.Plan.MaxBounces == nil || *cfg.Plan.MaxBounces != 2 {
					t.Errorf("LoadTapestryConfig() plan.max_bounces = %v (error %v); want 2", cfg.Plan.MaxBounces, err)
				}
			}

			if !tt.apply {
				return
			}
			afterFirst := snapshotFiles(t, boardDir)
			second, err := ReconcileHubWideAt(boardDir, "", opts)
			if err != nil {
				t.Fatalf("second ReconcileHubWideAt() error = %v", err)
			}
			assertNoCrossResult(t, second)
			if afterSecond := snapshotFiles(t, boardDir); !reflect.DeepEqual(afterSecond, afterFirst) {
				t.Errorf("a second reconcile changed files: first %v, second %v", afterFirst, afterSecond)
			}
		})
	}
}

// TestReconcileAll_MovesAcrossModules pins that a worktree reconcile moves the keys another module's table names.
// It covers the worktree and local layers, a dry run and a standalone checkout whose worktree file is the base.
func TestReconcileAll_MovesAcrossModules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const localDiscussion = "discussion:\n  timeout_min: 30\n"
	tests := []struct {
		crossMoveRow
		standalone bool
		worktree   map[string]string
		local      map[string]string
		// wantWorktree and wantLocal map a module to the mapping its file holds afterwards.
		wantWorktree map[string]map[string]any
		wantLocal    map[string]map[string]any
		// absentWorktree and absentLocal list the modules whose file is absent afterwards.
		absentWorktree, absentLocal []string
	}{
		{
			crossMoveRow: crossMoveRow{
				name:         "TapestryFileMovesToArrasAndGoesAway",
				apply:        true,
				pruneUnknown: true,
				wantMoved:    []string{"moved tapestry.gate_fixer to arras.gate_fixer", "moved tapestry.plan_max_bounces to arras.plan_max_bounces"},
			},
			worktree:       map[string]string{"tapestry": "implementer: weaver\ngate_fixer: opus\nplan_max_bounces: 3\n"},
			wantWorktree:   map[string]map[string]any{"arras": {"gate_fixer": "opus", "plan": map[string]any{"max_bounces": 3}}},
			absentWorktree: []string{"tapestry"},
		},
		{
			crossMoveRow: crossMoveRow{
				name:         "JacquardFileMovesToArrasAndGoesAway",
				apply:        true,
				pruneUnknown: true,
				wantMoved:    []string{"moved jacquard.gate_fixer to arras.gate_fixer", "moved jacquard.plan.max_bounces to arras.plan.max_bounces"},
			},
			worktree:       map[string]string{"jacquard": "gate_fixer: opus\nplan:\n  max_bounces: 3\n"},
			wantWorktree:   map[string]map[string]any{"arras": {"gate_fixer": "opus", "plan": map[string]any{"max_bounces": 3}}},
			absentWorktree: []string{"jacquard"},
		},
		{
			crossMoveRow: crossMoveRow{
				name:         "LoomDiscussionKeysMoveToMotifAndLoomKeepsTheRest",
				apply:        true,
				pruneUnknown: true,
			},
			worktree: map[string]string{"loom": "discussion: opus\ndiscussion_max_bounces: 2\ncode:\n  max_bounces: 4\n"},
			wantWorktree: map[string]map[string]any{
				"motif": {"discussion": map[string]any{"model": "opus", "max_bounces": 2}},
				"loom":  {"code": map[string]any{"max_bounces": 4}},
			},
		},
		{
			crossMoveRow: crossMoveRow{
				name:         "LocalFileMovesAndGoesAway",
				apply:        true,
				pruneUnknown: true,
			},
			local:       map[string]string{"loom": localDiscussion},
			wantLocal:   map[string]map[string]any{"motif": {"discussion": map[string]any{"timeout_min": 30}}},
			absentLocal: []string{"loom"},
		},
		{
			crossMoveRow: crossMoveRow{
				name:          "DryRunReportsTheMoveAndWritesNothing",
				pruneUnknown:  true,
				wantMoved:     []string{"moved loom.discussion.timeout_min to motif.discussion.timeout_min"},
				wantUnchanged: true,
			},
			local: map[string]string{"loom": localDiscussion},
		},
		{
			crossMoveRow: crossMoveRow{
				name:         "StandaloneWorktreeFilesAreTheBase",
				apply:        true,
				pruneUnknown: true,
				wantMoved:    []string{"moved loom.discussion.max_bounces to motif.discussion.max_bounces"},
			},
			standalone:     true,
			worktree:       map[string]string{"loom": "discussion:\n  max_bounces: 1\n", "tapestry": "gate_fixer: opus\n"},
			absentWorktree: []string{"tapestry"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			baseDir, boardDir := t.TempDir(), t.TempDir()
			if tt.standalone {
				boardDir = ""
			}
			for module, content := range tt.worktree {
				writeModuleFile(t, baseDir, module, content)
			}
			for module, content := range tt.local {
				writeLocalFile(t, baseDir, module, content)
			}
			before := snapshotFiles(t, baseDir)
			opts := Options{Apply: tt.apply, PruneUnknown: tt.pruneUnknown}
			results, err := ReconcileAll(baseDir, boardDir, opts)
			if err != nil {
				t.Fatalf("ReconcileAll() error = %v", err)
			}

			if tt.wantUnchanged {
				if after := snapshotFiles(t, baseDir); !reflect.DeepEqual(after, before) {
					t.Errorf("a dry run changed files: before %v, after %v", before, after)
				}
				loomLocal := findLayerResult(results, "loom", configengine.LayerLocal)
				if loomLocal == nil || slices.ContainsFunc(loomLocal.Removed, func(path string) bool { return strings.HasPrefix(path, "discussion") }) {
					t.Errorf("loom's local result = %+v; want one that reports no Removed path under discussion", loomLocal)
				}
			}
			for _, fragment := range tt.wantMoved {
				if !movedLine(results, fragment) {
					t.Errorf("no result holds a Moved line with %q: %+v", fragment, results)
				}
			}
			for module, want := range tt.wantWorktree {
				got, present := parsedFile(t, configengine.ConfigFile(baseDir, module))
				if !present || !reflect.DeepEqual(got, want) {
					t.Errorf("worktree %s.yaml = %v (present %v); want %v", module, got, present, want)
				}
			}
			for module, want := range tt.wantLocal {
				got, present := parsedFile(t, configengine.LocalFile(baseDir, module))
				if !present || !reflect.DeepEqual(got, want) {
					t.Errorf("local %s.yaml = %v (present %v); want %v", module, got, present, want)
				}
			}
			for _, module := range tt.absentWorktree {
				if _, present := parsedFile(t, configengine.ConfigFile(baseDir, module)); present {
					t.Errorf("worktree %s.yaml is present; want it removed", module)
				}
			}
			for _, module := range tt.absentLocal {
				if _, present := parsedFile(t, configengine.LocalFile(baseDir, module)); present {
					t.Errorf("local %s.yaml is present; want it removed", module)
				}
			}
			if tt.standalone {
				loom, _ := parsedFile(t, configengine.ConfigFile(baseDir, "loom"))
				if _, held := loom["discussion"]; held {
					t.Errorf("standalone loom.yaml = %v; want no discussion key", loom)
				}
			}

			if !tt.apply {
				return
			}
			afterFirst := snapshotFiles(t, baseDir)
			second, err := ReconcileAll(baseDir, boardDir, opts)
			if err != nil {
				t.Fatalf("second ReconcileAll() error = %v", err)
			}
			assertNoCrossResult(t, second)
			if afterSecond := snapshotFiles(t, baseDir); !reflect.DeepEqual(afterSecond, afterFirst) {
				t.Errorf("a second reconcile changed files: first %v, second %v", afterFirst, afterSecond)
			}
		})
	}
}

// The board and prime dirs a decision names its files by; it reads neither.
const (
	testBoardDir = "/hub/board"
	testPrimeDir = "/hub/prime"
)

// lookupModule returns the registered module named name.
func lookupModule(t *testing.T, name string) configreg.Module {
	t.Helper()
	m, ok := configreg.Lookup(name)
	if !ok {
		t.Fatalf("module %q is not registered", name)
	}
	return m
}

// appliedHubBase returns what the next reconcile reads once an apply wrote outcome over in.
func appliedHubBase(in hubBaseFile, outcome hubBaseOutcome) hubBaseFile {
	next := in
	if outcome.file != nil {
		next.existing, next.present, next.prime = outcome.file, true, nil
	}
	if outcome.templateBase != nil {
		next.templateBase, next.templateBasePresent = outcome.templateBase, true
	}
	return next
}

// findResult returns the Result for the named module, or nil if absent.
func findResult(results []Result, module string) *Result {
	for i := range results {
		if results[i].Module == module {
			return &results[i]
		}
	}
	return nil
}

// sortedCopy returns a sorted copy of keys, so a comparison ignores report order.
func sortedCopy(keys []string) []string {
	out := slices.Clone(keys)
	slices.Sort(out)
	return out
}

// ptr returns a pointer to v, for a table field where nil means "unchecked".
func ptr[T any](v T) *T { return &v }

// TestReconcileAll_SparseLayers pins that in a hub a worktree file and a local file are sparse layers.
// Nothing is ever added, and a key the template lacks stays and is reported preserved unless PruneUnknown is set.
// An absent file stays absent, a seed-only module's files are untouched, and a file emptied by a prune is deleted.
// A local file loses such a key either way.
func TestReconcileAll_SparseLayers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const modelsAlias = "zephyr:\n  engine: claude\n  model: claude-zephyr-1\n"
	tests := []struct {
		name   string
		module string
		layer  configengine.Layer
		// content is the layer file before the run; empty means the file is absent.
		content string
		// wantFile is the file after the run; nil means it must not exist.
		wantFile    *string
		wantApplied bool
		wantRemoved []string
		// wantResult is false when the layer is absent and no result is reported.
		wantResult    bool
		wantKeptExtra []string
		pruneUnknown  bool
		wantPreserved []string
		// wantMoved are the lines of Result.Moved without the leading file path.
		wantMoved []string
	}{
		{
			name: "worktree file moves its old keys and keeps a neighbour's comment", module: "loom", layer: configengine.LayerWorktree,
			content:     "# keep me\nsubagent_model: haiku\ncode_max_bounces: 2\n",
			wantFile:    ptr("# keep me\nsubagent_model: haiku\ncode:\n    max_bounces: 2\n"),
			wantApplied: true, wantResult: true,
			wantMoved: []string{"moved loom.code_max_bounces to loom.code.max_bounces"},
		},
		{
			name: "local file keeps the values of its old keys through the prune of unknown keys", module: "loom", layer: configengine.LayerLocal,
			content:     "code_max_bounces: 2\n",
			wantFile:    ptr("code:\n    max_bounces: 2\n"),
			wantApplied: true, wantResult: true,
			wantMoved: []string{"moved loom.code_max_bounces to loom.code.max_bounces"},
		},
		{
			name: "local file drops an old key holding null", module: "loom", layer: configengine.LayerLocal,
			content:     "code_max_bounces: ~\n",
			wantApplied: true, wantResult: true,
			wantMoved: []string{"dropped loom.code_max_bounces, which was null"},
		},
		{
			name: "worktree file keeps a hub-only lens and stays byte-identical", module: "lenses", layer: configengine.LayerWorktree,
			content: "lenses:\n  hub-lens: |\n    Hub emphasis.\n", wantFile: ptr("lenses:\n  hub-lens: |\n    Hub emphasis.\n"),
			wantKeptExtra: []string{"lenses.hub-lens"}, wantResult: true,
		},
		{
			name: "worktree file loses a key the template lacks under PruneUnknown and gains no template key", module: "loom", layer: configengine.LayerWorktree,
			content: "friction:\n    timeout_min: 480\nstale_key: old\n", wantFile: ptr("friction:\n    timeout_min: 480\n"),
			wantApplied: true, wantRemoved: []string{"stale_key"}, wantResult: true, pruneUnknown: true,
		},
		{
			name: "worktree file keeps a key the template lacks without PruneUnknown and reports it preserved", module: "loom", layer: configengine.LayerWorktree,
			content: "friction:\n    timeout_min: 480\nnewer_key: x\n", wantFile: ptr("friction:\n    timeout_min: 480\nnewer_key: x\n"),
			wantResult: true, wantPreserved: []string{"newer_key"},
		},
		{
			name: "worktree file keeps a retired key without PruneUnknown like any other key the template lacks", module: "loom", layer: configengine.LayerWorktree,
			content: "friction:\n    timeout_min: 480\nnewer_key: x\npr_review: x\n", wantFile: ptr("friction:\n    timeout_min: 480\nnewer_key: x\npr_review: x\n"),
			wantResult: true, wantPreserved: []string{"newer_key", "pr_review"},
		},
		{
			name: "absent worktree file stays absent", module: "loom", layer: configengine.LayerWorktree,
			wantResult: true,
		},
		{
			name: "local file is pruned without PruneUnknown and reported with layer local", module: "loom", layer: configengine.LayerLocal,
			content: "review:\n    max_bounces: 2\nstale_key: old\n", wantFile: ptr("review:\n    max_bounces: 2\n"),
			wantApplied: true, wantRemoved: []string{"stale_key"}, wantResult: true,
		},
		{
			name: "seed-only worktree file is left byte-identical", module: "models", layer: configengine.LayerWorktree,
			content: modelsAlias, wantFile: ptr(modelsAlias), wantResult: true,
		},
		{
			name: "seed-only local file is left byte-identical", module: "models", layer: configengine.LayerLocal,
			content: modelsAlias, wantFile: ptr(modelsAlias), wantResult: true,
		},
		{
			name: "file emptied by a prune is deleted", module: "loom", layer: configengine.LayerWorktree,
			content: "stale_key: old\n", wantApplied: true, wantRemoved: []string{"stale_key"}, wantResult: true, pruneUnknown: true,
		},
		{
			name: "absent local file reports nothing", module: "loom", layer: configengine.LayerLocal,
		},
		{
			name: "a local loom file keeps a solo code.reviewer_fan", module: "loom", layer: configengine.LayerLocal,
			content: "code:\n    reviewer_fan: \"\"\n", wantFile: ptr("code:\n    reviewer_fan: \"\"\n"), wantResult: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor, boardDir := t.TempDir(), t.TempDir()
			path := configengine.ConfigFile(anchor, tt.module)
			if tt.layer == configengine.LayerLocal {
				path = configengine.LocalFile(anchor, tt.module)
			}
			if tt.content != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}

			dry, err := ReconcileAll(anchor, boardDir, Options{PruneUnknown: tt.pruneUnknown})
			if err != nil {
				t.Fatalf("ReconcileAll(dry): %v", err)
			}
			if tt.content != "" {
				if got, _ := os.ReadFile(path); string(got) != tt.content {
					t.Errorf("dry run changed %s to %q; want %q", path, got, tt.content)
				}
			}
			if dryResult := findLayerResult(dry, tt.module, tt.layer); dryResult != nil && dryResult.Applied {
				t.Errorf("dry run result = %+v; want Applied false", dryResult)
			}

			results, err := ReconcileAll(anchor, boardDir, Options{Apply: true, PruneUnknown: tt.pruneUnknown})
			if err != nil {
				t.Fatalf("ReconcileAll(apply): %v", err)
			}
			result := findLayerResult(results, tt.module, tt.layer)
			if (result != nil) != tt.wantResult {
				t.Fatalf("result for %s layer %s = %+v; want present = %v", tt.module, tt.layer, result, tt.wantResult)
			}
			if result != nil {
				if result.Applied != tt.wantApplied || !slices.Equal(result.Removed, tt.wantRemoved) || len(result.Added) != 0 {
					t.Errorf("result = %+v; want Applied %v, Removed %v and nothing Added", result, tt.wantApplied, tt.wantRemoved)
				}
				if !slices.Equal(result.KeptExtra, tt.wantKeptExtra) {
					t.Errorf("KeptExtra = %v; want %v", result.KeptExtra, tt.wantKeptExtra)
				}
				if !slices.Equal(result.Preserved, tt.wantPreserved) {
					t.Errorf("Preserved = %v; want %v", result.Preserved, tt.wantPreserved)
				}
				var wantMoved []string
				for _, line := range tt.wantMoved {
					wantMoved = append(wantMoved, path+" "+line)
				}
				if !slices.Equal(result.Moved, wantMoved) {
					t.Errorf("Moved = %q; want %q", result.Moved, wantMoved)
				}
			}
			// A second run finds no old key.
			again, err := ReconcileAll(anchor, boardDir, Options{Apply: true, PruneUnknown: tt.pruneUnknown})
			if err != nil {
				t.Fatalf("ReconcileAll(second apply): %v", err)
			}
			if r := findLayerResult(again, tt.module, tt.layer); r != nil && (r.Applied || len(r.Moved) > 0) {
				t.Errorf("second apply result = %+v; want nothing moved or written", r)
			}
			got, readErr := os.ReadFile(path)
			if tt.wantFile == nil {
				if !os.IsNotExist(readErr) {
					t.Errorf("%s = %q (err %v); want it absent", path, got, readErr)
				}
				return
			}
			if string(got) != *tt.wantFile {
				t.Errorf("%s = %q; want %q", path, got, *tt.wantFile)
			}
		})
	}
}

// TestReconcileAll_HubWideModuleHasNoWorktreeResult pins that a hub-wide module is never reconciled as a worktree file.
// Only its local override file is reconciled, and only when present.
//
//testtiming:keep pins that a hub-wide module yields no worktree result and that its per-worktree file is left as it was, which the sparse-layer test never asserts
func TestReconcileAll_HubWideModuleHasNoWorktreeResult(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	baseDir, boardDir := t.TempDir(), t.TempDir()
	writeModuleFile(t, baseDir, "board", "labels:\n  area-x: Area X\n")

	results, err := ReconcileAll(baseDir, boardDir, Options{Apply: true})
	if err != nil {
		t.Fatalf("ReconcileAll: %v", err)
	}
	for _, result := range results {
		if result.Module == "board" || result.Module == "fabric" {
			t.Errorf("result %+v reports a hub-wide module; want none", result)
		}
	}
	if got, err := os.ReadFile(configengine.ConfigFile(baseDir, "board")); err != nil || string(got) != "labels:\n  area-x: Area X\n" {
		t.Errorf("per-worktree board.yaml = %q, %v; want it left as it was", got, err)
	}
	if _, err := os.Stat(configengine.ConfigFile(baseDir, "fabric")); !os.IsNotExist(err) {
		t.Errorf("per-worktree fabric.yaml written (stat err = %v)", err)
	}
}

// TestDecideHubBaseFile_PrunesUnknownKeysOnlyWhenAsked pins that a present board file keeps a key the template lacks.
// That holds for a retired key as for any other: it stays and is reported preserved unless PruneUnknown is set.
//
//testtiming:keep pins the exact Preserved and Removed lists of a kept unknown key, which the seed tests never assert
func TestDecideHubBaseFile_PrunesUnknownKeysOnlyWhenAsked(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name          string
		module        string
		content       string
		pruneUnknown  bool
		wantFile      string
		wantApplied   bool
		wantRemoved   []string
		wantPreserved []string
		// wantMoved are the lines of Result.Moved without the leading file path.
		wantMoved []string
	}{
		{
			name: "a key the template lacks stays and is reported preserved", module: "landing", content: "newer_key: 1\n",
			wantFile: "newer_key: 1\n", wantPreserved: []string{"newer_key"},
		},
		{
			name: "a retired key stays beside a preserved key", module: "landing", content: "newer_key: 1\npublish_verify: x\n",
			wantFile: "newer_key: 1\npublish_verify: x\n", wantPreserved: []string{"newer_key", "publish_verify"},
		},
		{
			name: "PruneUnknown prunes every key the template lacks", module: "landing", content: "newer_key: 1\npublish_verify: x\n", pruneUnknown: true,
			wantFile: configengine.SparseBaseHeader, wantApplied: true, wantRemoved: []string{"newer_key", "publish_verify"},
		},
		{
			name: "an old key whose new path is set is dropped and the new value stays", module: "loom", content: "code_max_bounces: 2\ncode: {max_bounces: 3}\n",
			wantFile: "code: {max_bounces: 3}\n", wantApplied: true,
			wantMoved: []string{"dropped loom.code_max_bounces, since loom.code.max_bounces is set"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := configengine.ConfigFile(testBoardDir, tt.module)
			var wantMoved []string
			for _, line := range tt.wantMoved {
				wantMoved = append(wantMoved, path+" "+line)
			}
			in := hubBaseFile{existing: []byte(tt.content), present: true}
			outcome, err := decideHubBaseFile(lookupModule(t, tt.module), testBoardDir, "", in, tt.pruneUnknown, false)
			if err != nil {
				t.Fatalf("decideHubBaseFile(): %v", err)
			}
			result := outcome.result
			if written := outcome.file != nil; written != tt.wantApplied || !slices.Equal(result.Removed, tt.wantRemoved) || !slices.Equal(result.Preserved, tt.wantPreserved) || !slices.Equal(result.Moved, wantMoved) {
				t.Errorf("result = %+v, written %v; want written %v, Removed %v, Preserved %v, Moved %q", result, written, tt.wantApplied, tt.wantRemoved, tt.wantPreserved, wantMoved)
			}
			got := tt.content
			if outcome.file != nil {
				got = string(outcome.file)
			}
			if got != tt.wantFile {
				t.Errorf("%s = %q; want %q", path, got, tt.wantFile)
			}
		})
	}
}

// findLayerResult returns the Result for the named module and layer, or nil if absent.
func findLayerResult(results []Result, module string, layer configengine.Layer) *Result {
	for i := range results {
		if results[i].Module == module && results[i].Layer == layer {
			return &results[i]
		}
	}
	return nil
}

// TestReconcile_FailureNamesItsFile pins that a reconcile failure is a *FileError.
// The error names the module and the absolute path of the file that failed, and the path leads the message.
func TestReconcile_FailureNamesItsFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const unparseable = "key: [unclosed\n"
	const unknownLensSet = "lens_set: nope\n"
	tests := []struct {
		name       string
		run        func(baseDir, boardDir string) error
		module     string
		wantInBase bool
		// content is the failing file's bytes; empty keeps unparseable.
		content string
		// wantErr are substrings the message must hold.
		wantErr []string
		// worktreeFile is written as the module's file in the base dir beside a content file at the board dir.
		worktreeFile string
		// templateBase is written as the module's template base at the board dir, and is then the failing file.
		templateBase string
	}{
		{
			name: "ReconcileHubWideAt seeding from a prime copy whose old key cannot move names the prime's copy",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileHubWideAt(boardDir, baseDir, HubWideOptions{SeedDefaults: true})
				return err
			},
			module:     "loom",
			wantInBase: true,
			content:    "code: scalar\ncode_max_bounces: 2\n",
			wantErr:    []string{"move the old keys of loom"},
		},
		{
			name: "ReconcileHubWideAt on a profiles template base whose block cannot move names the base",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileHubWideAt(boardDir, "", HubWideOptions{})
				return err
			},
			module:       "profiles",
			content:      "mine: {}\n",
			templateBase: "solid:\n  tapestry:\n    loom:\n      code: scalar\n      code_max_bounces: 2\n",
			wantErr:      []string{"solid.tapestry: move the old keys of loom"},
		},
		{
			name: "ReconcileAll on an unparseable per-worktree file",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileAll(baseDir, boardDir, Options{})
				return err
			},
			module:     "batcher",
			wantInBase: true,
		},
		{
			name: "ReconcileAll on a loom file whose old key cannot move",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileAll(baseDir, boardDir, Options{})
				return err
			},
			module:     "loom",
			wantInBase: true,
			content:    "code: scalar\ncode_max_bounces: 2\n",
			wantErr:    []string{"move the old keys of loom"},
		},
		{
			name: "ReconcileAll on an unparseable shuttle.yaml",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileAll(baseDir, boardDir, Options{})
				return err
			},
			module:     "shuttle",
			wantInBase: true,
		},
		{
			name: "ReconcileHubWideAt on an unparseable hub file",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileHubWideAt(boardDir, "", HubWideOptions{})
				return err
			},
			module: "fabric",
		},
		{
			name: "ReconcileAll standalone on an unknown lens_set names its own file",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileAll(baseDir, "", Options{})
				return err
			},
			module:     "lenses",
			wantInBase: true,
			content:    unknownLensSet,
			wantErr:    []string{"names no shipped layer"},
		},
		{
			name: "ReconcileAll in a hub on a worktree file under an unknown lens_set names the board file",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileAll(baseDir, boardDir, Options{})
				return err
			},
			module:       "lenses",
			content:      unknownLensSet,
			worktreeFile: "fans:\n  mine:\n    - generic\n",
			wantErr:      []string{"names no shipped layer"},
		},
		{
			name: "ReconcileHubWideAt on a hub file holding an unknown lens_set names the hub file",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileHubWideAt(boardDir, "", HubWideOptions{})
				return err
			},
			module:  "lenses",
			content: unknownLensSet,
			wantErr: []string{"names no shipped layer"},
		},
		{
			name: "ReconcileHubWideAt seeding from a prime copy under an unknown lens_set names the prime's copy",
			run: func(baseDir, boardDir string) error {
				_, err := ReconcileHubWideAt(boardDir, baseDir, HubWideOptions{SeedDefaults: true})
				return err
			},
			module:     "lenses",
			wantInBase: true,
			content:    unknownLensSet,
			wantErr:    []string{"names no shipped layer", "delete the lens_set line from"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			baseDir, boardDir := t.TempDir(), t.TempDir()
			fileDir := boardDir
			if tt.wantInBase {
				fileDir = baseDir
			}
			content := tt.content
			if content == "" {
				content = unparseable
			}
			writeModuleFile(t, fileDir, tt.module, content)
			if tt.worktreeFile != "" {
				writeModuleFile(t, baseDir, tt.module, tt.worktreeFile)
			}
			if tt.templateBase != "" {
				if err := os.WriteFile(configengine.TemplateBaseFile(boardDir, tt.module), []byte(tt.templateBase), 0o644); err != nil {
					t.Fatalf("write the template base: %v", err)
				}
			}

			err := tt.run(baseDir, boardDir)

			var fileErr *FileError
			if !errors.As(err, &fileErr) {
				t.Fatalf("error = %v, want a *FileError", err)
			}
			wantPath := configengine.ConfigFile(fileDir, tt.module)
			if tt.templateBase != "" {
				wantPath = configengine.TemplateBaseFile(boardDir, tt.module)
			}
			if fileErr.Module != tt.module || fileErr.Path != wantPath {
				t.Errorf("FileError{Module: %q, Path: %q}, want module %q path %q", fileErr.Module, fileErr.Path, tt.module, wantPath)
			}
			if !strings.HasPrefix(err.Error(), wantPath+": ") {
				t.Errorf("message = %q, want it to start with %q", err.Error(), wantPath+": ")
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("message = %q, want it to contain %q", err.Error(), want)
				}
			}
		})
	}
}

// TestPrimeSeedError pins how a failed prime seed is reported.
// An invalid-config failure names the prime's copy.
// The extra "delete the selector line" step is added only for a module that has an overlay selector.
// Any other failure is returned unchanged.
func TestPrimeSeedError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	invalid := configengine.MarkInvalid(errors.New("names no shipped layer"))
	other := errors.New("disk full")
	tests := []struct {
		name   string
		module string
		err    error
		// wantFileError says the result is a *FileError naming the prime's copy; otherwise it is err itself.
		wantFileError bool
		wantDelete    bool
	}{
		{"InvalidWithSelector", "lenses", invalid, true, true},
		{"InvalidWithoutSelector", "batcher", invalid, true, false},
		{"OtherFailureWithSelector", "lenses", other, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			module, ok := configreg.Lookup(tt.module)
			if !ok {
				t.Fatalf("Lookup(%q) found no module", tt.module)
			}
			primeDir := t.TempDir()

			got := primeSeedError(module, primeDir, tt.err)

			if !tt.wantFileError {
				if got != tt.err {
					t.Errorf("primeSeedError() = %v; want the error unchanged", got)
				}
				return
			}
			var fileErr *FileError
			wantPath := configengine.ConfigFile(primeDir, tt.module)
			if !errors.As(got, &fileErr) || fileErr.Module != tt.module || fileErr.Path != wantPath {
				t.Fatalf("primeSeedError() = %v; want a *FileError for module %q at %q", got, tt.module, wantPath)
			}
			if !errors.Is(got, configengine.ErrInvalid) {
				t.Errorf("primeSeedError() = %v; want it to keep ErrInvalid", got)
			}
			if hasDelete := strings.Contains(got.Error(), "also delete"); hasDelete != tt.wantDelete {
				t.Errorf("primeSeedError() = %q; delete step present = %v, want %v", got, hasDelete, tt.wantDelete)
			}
		})
	}
}
