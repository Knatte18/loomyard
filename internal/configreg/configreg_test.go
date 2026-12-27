// configreg_test.go — tests for the module registry.

package configreg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestLookup_BeamCarriesThePullRequestModesReinterpretationAfterThePerTaskOne pins a registration of the beam module.
// The reinterpretation of beam.pull_request's renamed on and merge comes after the per-task one.
// The one that flags a beam.autonomy of off comes before the one that rewrites the booleans to off,
// and the one that folds the autonomy cells comes after both.
// Dropping either leaves a hub's beam.yaml holding a renamed value unloadable.
// Only the two triage changes, the batch cap's and the filer wait's, judge the board's entries too.
//
//testtiming:keep pins the order and shape of the beam module's Reinterpretations entries, which no walk test reads
func TestLookup_BeamCarriesThePullRequestModesReinterpretationAfterThePerTaskOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	module, ok := Lookup("beam")
	if !ok {
		t.Fatal("Lookup(beam) found = false; want true")
	}
	var ids []string
	for _, change := range module.Reinterpretations {
		ids = append(ids, change.ID)
		if change.Rewrite == nil || !change.RunsWithoutFile {
			t.Errorf("reinterpretation %q has Rewrite nil %t, RunsWithoutFile %t; want a Rewrite and RunsWithoutFile set", change.ID, change.Rewrite == nil, change.RunsWithoutFile)
		}
		if judges, want := change.FlagEntries != nil, change.ID == "beam-triage-batch-cap" || change.ID == "beam-triage-filer-wait"; judges != want {
			t.Errorf("reinterpretation %q has FlagEntries set %t; want %t", change.ID, judges, want)
		}
	}
	want := []string{"beam-per-task-settings", "beam-pull-request-modes", "beam-autonomy-full", "beam-autonomy-two-levels", "beam-autonomy-levels", "beam-autonomy-off-on", "beam-pull-request-merge-in", "beam-triage-batch-cap", "beam-triage-filer-wait"}
	if !slices.Equal(ids, want) {
		t.Errorf("Lookup(beam).Reinterpretations IDs = %q; want %q", ids, want)
	}
}

// Dropping the retired copies reinterpretation or the own scope one
// leaves a hub's gate.yaml holding the retired copies key or the writer keys at scope diff.
func TestLookup_GateCarriesTheOwnScopeReinterpretationAfterTheRetiredCopiesOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	module, ok := Lookup("gate")
	if !ok {
		t.Fatal("Lookup(gate) found = false; want true")
	}
	var ids []string
	for _, change := range module.Reinterpretations {
		ids = append(ids, change.ID)
	}
	want := []string{gateslot.RetiredCopiesReinterpretationID, gateslot.OwnScopeReinterpretationID, gateslot.RiskProfileSettingsReinterpretationID, gateslot.FarmTierParallelPerFarmReinterpretationID, gateslot.DiffOnlyNarrowingReinterpretationID, gateslot.RustCratesNarrowingReinterpretationID, gateslot.EveryLanguageNarrowingReinterpretationID, gateslot.BurlerFixCommentsLintReinterpretationID, gateslot.FarmEnabledEveryFarmReinterpretationID, gateslot.TmuxTierNamedReinterpretationID}
	if !slices.Equal(ids, want) {
		t.Errorf("Lookup(gate).Reinterpretations IDs = %q; want %q", ids, want)
	}
}

// The batcher module's load check refuses a broken profile even when no implementer names it.
func TestLookup_BatcherChecksEveryProfile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	module, ok := Lookup("batcher")
	if !ok {
		t.Fatal("Lookup(batcher) found = false; want true")
	}

	anchor := t.TempDir()
	if err := os.MkdirAll(configengine.ConfigDir(anchor), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(configengine.ConfigFile(anchor, "batcher"), []byte("profiles:\n  mine:\n    batchifier: bogus\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	err := module.CheckLoad(configengine.Dirs{Anchor: anchor})
	if !errors.Is(err, configengine.ErrInvalid) || !strings.Contains(err.Error(), "bogus") {
		t.Errorf("CheckLoad() = %v; want ErrInvalid naming %q", err, "bogus")
	}
}

// TestLookup_ProfilesMovesTheJacquardBlocksLast pins the profiles reinterpretations.
// The arras blocks' carry runs after the drops, so it judges the defaults the retired arras and pawl drops left.
// The retired arras drop removes that recipe's entries, and the pawl drop the default of a recipe with no block.
// Dropping the carry gives a tuned profile's arras runs the template's values instead of the hub's tapestry ones.
// The move of the jacquard blocks under arras runs last, so the retired arras drop never judges a moved block.
//
//testtiming:keep pins the order of the profiles module's Reinterpretations entries, which no walk test reads
func TestLookup_ProfilesMovesTheJacquardBlocksLast(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	module, ok := Lookup("profiles")
	if !ok {
		t.Fatal("Lookup(profiles) found = false; want true")
	}
	var ids []string
	for _, change := range module.Reinterpretations {
		ids = append(ids, change.ID)
		if change.Rewrite == nil {
			t.Errorf("reinterpretation %q has no Rewrite; want one", change.ID)
		}
	}
	// The per-recipe blocks change runs first, so every later change reads profiles of one block per recipe.
	want := []string{"profiles-per-recipe-blocks", "profiles-pull-request-modes", "profiles-autonomy-full", "profiles-autonomy-two-levels", "profiles-autonomy-levels", "profiles-autonomy-off-on", "profiles-drift-judge-ask-parent-default", "profiles-arras-dropped", "profiles-pawl-default-dropped", "profiles-jacquard-blocks", "profiles-jacquard-renamed-arras", "profiles-triage-batch-cap", "profiles-triage-filer-wait"}
	if !slices.Equal(ids, want) {
		t.Errorf("Lookup(profiles).Reinterpretations IDs = %q; want %q", ids, want)
	}
}

// Every `lym config` surface renders the registry in its order, so an out-of-sort or repeated entry is user-visible.
// Membership is pinned by a separate test.
func TestNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	got := Names()
	for i := 1; i < len(got); i++ {
		if got[i-1] >= got[i] {
			t.Errorf("Names() = %v; want strictly ascending, got %q before %q", got, got[i-1], got[i])
		}
	}
	for _, name := range got {
		tmpl, ok := Template(name)
		if !ok || tmpl == nil {
			t.Errorf("Template(%q) = _, %v; want a template function", name, ok)
			continue
		}
		if tmpl() == "" {
			t.Errorf("Template(%q)() is empty; want a non-empty template", name)
		}
		if module, _ := Lookup(name); module.CheckLoad == nil {
			t.Errorf("Lookup(%q).CheckLoad is nil; want the module's loader", name)
		}
	}
}

// Seed-only modules hold an open-ended, operator-owned key set; hub-wide modules describe facts about the hub.
//
//testtiming:keep pins which modules carry the SeedOnly and HubWide flags, which the covering TestFill never asserts
func TestModules_SeedOnlyAndHubWideFlags(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, m := range Modules() {
		wantSeedOnly := m.Name == "models" || m.Name == "profiles"
		if m.SeedOnly != wantSeedOnly {
			t.Errorf("Modules(): module %q SeedOnly = %v; want %v", m.Name, m.SeedOnly, wantSeedOnly)
		}
		wantHubWide := m.Name == "action" || m.Name == "agents" || m.Name == "fabric" || m.Name == "board" || m.Name == "creel" || m.Name == "gate" || m.Name == "heddle" || m.Name == "hibernate" || m.Name == "ide" || m.Name == "landing" || m.Name == "darn" || m.Name == "desktop" || m.Name == "drift" || m.Name == "env" || m.Name == "hardener" || m.Name == "language" || m.Name == "profiles" || m.Name == "report" || m.Name == "sampler" || m.Name == "selfreport" || m.Name == "slack" || m.Name == "view"
		if m.HubWide != wantHubWide {
			t.Errorf("Modules(): module %q HubWide = %v; want %v", m.Name, m.HubWide, wantHubWide)
		}
		wantSeedsFromPrime := m.Name == "landing"
		if m.SeedsFromPrime != wantSeedsFromPrime {
			t.Errorf("Modules(): module %q SeedsFromPrime = %v; want %v", m.Name, m.SeedsFromPrime, wantSeedsFromPrime)
		}
		spec := m.Spec()
		if spec.Name != m.Name || string(spec.Template) != m.Template() || !slices.Equal(spec.OpenMaps, m.OpenMaps) || !slices.Equal(spec.PerNameMaps, m.PerNameMaps) || spec.HubWide != m.HubWide || spec.SeedOnly != m.SeedOnly {
			t.Errorf("Modules(): module %q Spec() = {Name: %q, OpenMaps: %v, PerNameMaps: %v, HubWide: %v, SeedOnly: %v}; want it to carry the entry's own name, template text, open maps, per-name maps, hub-wide flag and seed-only flag", m.Name, spec.Name, spec.OpenMaps, spec.PerNameMaps, spec.HubWide, spec.SeedOnly)
		}
	}
	for _, engine := range shuttleengines.ConfigModules() {
		if _, found := Lookup(engine.Name); !found {
			t.Errorf("Lookup(%q) found no module; want every shuttle engine's config module registered", engine.Name)
		}
	}
}

// Only the drift default change carries the board entries' run_settings and the local layers.
//
//testtiming:keep pins the orch, loom, motif, drift and batcher rows' Reinterpretations entries, which no walk test reads
func TestModules_RowsRegisterTheirReinterpretation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		module  string
		wantIDs []string
	}{
		{"orch", []string{"orch-remote-control-off-by-default"}},
		{"loom", []string{"loom-code-auto-accept-escalates-blocking", "loom-raddle-auto-approve-every-level"}},
		{"motif", []string{"motif-discussion-interactive-every-level"}},
		{"drift", []string{"drift-skip-file-retired", "drift-judge-ask-parent-default"}},
		{"batcher", []string{"batcher-active-retired"}},
	}
	for _, tt := range tests {
		t.Run(tt.module, func(t *testing.T) {
			t.Parallel()
			m, found := Lookup(tt.module)
			if !found {
				t.Fatalf("Lookup(%q) found no module; want it registered", tt.module)
			}
			var ids []string
			for _, change := range m.Reinterpretations {
				ids = append(ids, change.ID)
				if change.Rewrite == nil {
					t.Errorf("%s reinterpretation %q has a nil Rewrite; want the rewrite function", tt.module, change.ID)
				}
				carries := change.ID == "drift-judge-ask-parent-default"
				if (change.CarryEntrySettings != nil) != carries || (change.CarryLocal != nil) != carries {
					t.Errorf("%s reinterpretation %q has CarryEntrySettings set %t, CarryLocal set %t; want both %t",
						tt.module, change.ID, change.CarryEntrySettings != nil, change.CarryLocal != nil, carries)
				}
			}
			if !slices.Equal(ids, tt.wantIDs) {
				t.Errorf("%s Reinterpretations IDs = %q; want %q", tt.module, ids, tt.wantIDs)
			}
		})
	}
}

// Categories must name only paths the template holds,
// and the derived LocalKeys, LocalDenied and MachineKeys must match the record.
//
//testtiming:keep pins the classification of every module's whole key set, which TestPrepareRunSettings never asserts
func TestModules_EveryTemplateKeyClassified(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	wantLocalKeys := map[string][]string{
		"agents":   {"efforts"},
		"darn":     {"dossier", "gate_fixer", "no_change", "report_dir", "verify_attempts", "verify_budget_min", "writer", "writer_timeout_min", "writer_timeout_notice_min"},
		"drift":    {"enabled", "expect_model", "judge_ask_parent", "judge_interactive", "judge_model", "judge_parent_timeout_min", "scope"},
		"hardener": {"concurrency", "fixer", "hard_max_bounces", "harness", "judge", "live_attempts", "llm_driving", "max_bounces", "packages", "reviewer", "seed", "substrate", "verify_attempts"},
		"ide":      {"open_files", "render_markdown"},
		"landing":  {"conflict", "conflict_timeout_min", "describe", "describe_review", "describe_review_timeout_min", "describe_timeout_min", "fixer", "fixer_timeout_min", "pr_reviewer"},
		"sampler":  {"agent", "code_review", "land"},
		"slack":    {"remind_after_min"},
	}
	wantLocalDenied := map[string][]string{
		"batten":  {"close_window_command", "open_ide_command", "open_window_command", "seed_ide_command"},
		"beam":    {"autonomy_cells", "dobby_memory_max_mib", "hub_max_runs"},
		"claude":  {"account_letters", "account_numbers", "binary", "deny_ask_user_question", "pacing"},
		"codex":   {"binary", "sandbox_mode", "writable_roots"},
		"reed":    {"buttons", "debug_log", "mouse", "shell", "tmux", "tmux_conf"},
		"shuttle": {"deny_python", "run_dir"},
		"loom":    {"code.auto_accept", "code.fixer_fan"},
		"motif":   {"discussion.advisors", "discussion.auto_accept", "discussion.fixer_fan", "discussion.lenses", "discussion.reviewer_fan"},
		"arras":   {"plan.auto_accept", "plan.fixer_fan", "plan.reviewer_fan"},
		"lenses":  {"fans", "lens_set", "lenses", "remove"},
		"weaver":  {"verify_gate"},
	}
	for _, m := range Modules() {
		t.Run(m.Name, func(t *testing.T) {
			t.Parallel()
			spec := m.Spec()
			specFunc := runtime.FuncForPC(reflect.ValueOf(m.Spec).Pointer()).Name()
			units, err := yamlengine.LeafPaths([]byte(m.Template()), spec.OpenMaps, spec.WholeEntries)
			if err != nil {
				t.Fatalf("LeafPaths(%s template) error: %v", m.Name, err)
			}
			for _, unit := range units {
				if !coveredByEntry(spec, unit) {
					t.Errorf("template unit %q of %s is not classified; add %q to the Categories map %s returns, as configengine.CategoryNone to open it to the local layer or as the category that bars it", unit, m.Name, unit, specFunc)
				}
			}
			for entry := range spec.Categories {
				if !holdsPath(units, entry) {
					t.Errorf("Categories entry %q of %s names no template path; drop it from the Categories map %s returns, or add its line to the %s template", entry, m.Name, specFunc, m.Name)
				}
			}
			checkHubViewMarks(t, spec, units, specFunc)
			if want := wantLocalKeys[m.Name]; m.HubWide && !slices.Equal(m.LocalKeys, want) {
				t.Errorf("%s LocalKeys = %v; want %v; %s", m.Name, m.LocalKeys, want, keyListWayForward(fmt.Sprintf("wantLocalKeys[%q]", m.Name), m.LocalKeys, want))
			}
			if want := wantLocalDenied[m.Name]; !m.HubWide && !slices.Equal(m.LocalDenied, want) {
				t.Errorf("%s LocalDenied = %v; want %v; %s", m.Name, m.LocalDenied, want, keyListWayForward(fmt.Sprintf("wantLocalDenied[%q]", m.Name), m.LocalDenied, want))
			}
			if m.HubWide && len(m.LocalDenied) != 0 || !m.HubWide && len(m.LocalKeys) != 0 {
				t.Errorf("%s LocalKeys = %v, LocalDenied = %v; want only the list of its own kind", m.Name, m.LocalKeys, m.LocalDenied)
			}
			wantMachineKeys := []string{}
			if m.Name == "beam" {
				wantMachineKeys = []string{"dobby_memory_max_mib", "hub_max_runs"}
			}
			if m.Name == "gate" {
				wantMachineKeys = []string{"farm.tier_parallel", "slots", "tier_parallel"}
			}
			if m.Name == "desktop" {
				wantMachineKeys = []string{"buttons", "window_command", "window_placement", "window_wait_ms"}
			}
			if m.Name == "env" {
				wantMachineKeys = []string{"vars"}
			}
			if m.Name == "codex" {
				wantMachineKeys = []string{"sandbox_mode"}
			}
			if m.Name == "claude" {
				wantMachineKeys = []string{"account_numbers", "pacing"}
			}
			if m.Name == "fabric" {
				wantMachineKeys = []string{"archive_tag_retention_days", "branch_prefix", "push_ceiling_s", "push_interval_s", "push_max_age_min", "push_notice_after_min"}
			}
			if got := configengine.MachineKeys(spec); !slices.Equal(got, wantMachineKeys) {
				t.Errorf("%s MachineKeys = %v; want %v, so no stray machine file is read by a registered loader; %s", m.Name, got, wantMachineKeys, keyListWayForward(fmt.Sprintf("the wantMachineKeys of %s", m.Name), got, wantMachineKeys))
			}
		})
	}
}

// checkHubViewMarks checks that every one of units, the template's keys, is marked for the hub view.
// It also checks that each mark names a template key and does what it says.
// specFunc names the function that returns spec.
func checkHubViewMarks(t *testing.T, spec configengine.Spec, units []string, specFunc string) {
	t.Helper()
	for _, unit := range units {
		if _, marked := configengine.HubViewAccess(spec, unit); !marked {
			t.Errorf("template key %q of %s has no hub view mark; add it to the HubView that %s returns: to Shown when its value widens what an agent may reach or decide or no run reads a written one, else to Writable", unit, spec.Name, specFunc)
		}
	}
	for _, key := range spec.HubView.Writable {
		if !slices.Contains(units, key) && !slices.Contains(spec.PerNameMaps, key) {
			t.Errorf("Writable mark %q of %s is no single template key; name each key, since a mark on an area also opens a key added there later", key, spec.Name)
		}
		if writable, _ := configengine.HubViewAccess(spec, key); !writable {
			t.Errorf("Writable mark %q of %s has no effect, since the key's category or a Shown mark closes it; drop the mark", key, spec.Name)
		}
	}
	for _, key := range spec.HubView.Shown {
		if !holdsPath(units, key) {
			t.Errorf("Shown mark %q of %s names no template key; drop it from the HubView that %s returns", key, spec.Name, specFunc)
		}
	}
	for _, key := range spec.HubView.Common {
		if !slices.Contains(spec.HubView.Writable, key) {
			t.Errorf("Common key %q of %s is not marked Writable; the common page is for keys the operator sets there", key, spec.Name)
		}
	}
}

// keyListWayForward returns a message on how to make the expected list called list match got:
// which keys to add to it and drop from it, or to sort it when only the order differs.
// It is the way forward when the classification change behind the mismatch is meant.
func keyListWayForward(list string, got, want []string) string {
	var steps []string
	if added := keysOutside(want, got); len(added) > 0 {
		steps = append(steps, fmt.Sprintf("add %q to %s", added, list))
	}
	if dropped := keysOutside(got, want); len(dropped) > 0 {
		steps = append(steps, fmt.Sprintf("drop %q from %s", dropped, list))
	}
	if len(steps) == 0 {
		return fmt.Sprintf("sort %s in this test", list)
	}
	return "if the classification is meant, " + strings.Join(steps, " and ") + " in this test"
}

func TestKeyListWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		got  []string
		want []string
		msg  string
	}{
		{"AddOnly", []string{"a", "b"}, []string{"a"}, `if the classification is meant, add ["b"] to wantList in this test`},
		{"DropOnly", []string{"a"}, []string{"a", "b"}, `if the classification is meant, drop ["b"] from wantList in this test`},
		{"AddAndDrop", []string{"a", "c"}, []string{"a", "b"}, `if the classification is meant, add ["c"] to wantList and drop ["b"] from wantList in this test`},
		{"OrderOnly", []string{"b", "a"}, []string{"a", "b"}, "sort wantList in this test"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := keyListWayForward("wantList", tt.got, tt.want); got != tt.msg {
				t.Errorf("keyListWayForward(%v, %v) = %q; want %q", tt.got, tt.want, got, tt.msg)
			}
		})
	}
}

// keysOutside returns the keys that list does not hold, in their own order.
func keysOutside(list, keys []string) []string {
	var outside []string
	for _, key := range keys {
		if !slices.Contains(list, key) {
			outside = append(outside, key)
		}
	}
	return outside
}

// coveredByEntry reports whether a Categories entry equals path or is an ancestor of it.
func coveredByEntry(spec configengine.Spec, path string) bool {
	for entry := range spec.Categories {
		if path == entry || strings.HasPrefix(path, entry+".") {
			return true
		}
	}
	return false
}

// holdsPath reports whether some unit equals entry or lies under it.
func holdsPath(units []string, entry string) bool {
	for _, unit := range units {
		if unit == entry || strings.HasPrefix(unit, entry+".") {
			return true
		}
	}
	return false
}

// The table holds keys whose local-layer verdict no loader test pins through its real load.
//
//testtiming:keep pins per-module local-layer verdicts and the refusal naming file and key, which TestLayerRunSettings never asserts
func TestModules_LocalLayerRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		module  string
		local   string
		wantKey string
		allowed bool
	}{
		{"agents", "skills:\n  darn: []\n", "skills", false},
		{"creel", "trusted_hubs:\n  - ly\n", "trusted_hubs", false},
		{"darn", "verify_attempts: 2\n", "verify_attempts", true},
		{"landing", "deploy_branches: false\n", "deploy_branches", false},
		{"language", "skills:\n  - scribe:a\n", "skills", false},
		{"reed", "mouse: true\n", "mouse", false},
		{"motif", "discussion:\n  advisors:\n    - name: critic\n      model: sonnet[low]\n", "discussion.advisors", false},
		{"motif", "discussion: {lenses: twill-discussion}\n", "discussion.lenses", false},
		{"arras", "plan: {lenses: \"\"}\n", "plan.lenses", true},
		{"arras", "plan: {reviewer_fan: \"\"}\n", "plan.reviewer_fan", false},
		{"shuttle", "claude_prompt_cache_ttl_roles:\n  worker: 1h\n", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.module+"/"+tt.wantKey, func(t *testing.T) {
			t.Parallel()
			m, ok := Lookup(tt.module)
			if !ok {
				t.Fatalf("Lookup(%q) found nothing", tt.module)
			}
			dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}
			localFile := configengine.LocalFile(dirs.Anchor, tt.module)
			if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(localFile, []byte(tt.local), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			_, err := configengine.Layers(dirs, m.Spec())
			if tt.allowed {
				if err != nil {
					t.Fatalf("Layers() error = %v; want the local override accepted", err)
				}
				return
			}
			if !errors.Is(err, configengine.ErrInvalid) {
				t.Fatalf("Layers() error = %v; want ErrInvalid", err)
			}
			if !strings.Contains(err.Error(), localFile) || !strings.Contains(err.Error(), tt.wantKey) {
				t.Errorf("Layers() error = %q; want it to name %q and %q", err, localFile, tt.wantKey)
			}
		})
	}
}

func TestTemplate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		module    string
		wantFound bool
	}{
		{"fabric", true},
		{"nope", false},
	}
	for _, tt := range tests {
		t.Run(tt.module, func(t *testing.T) {
			t.Parallel()
			got, ok := Template(tt.module)
			if ok != tt.wantFound {
				t.Fatalf("Template(%q) found = %v; want %v", tt.module, ok, tt.wantFound)
			}
			if !ok {
				return
			}
			if got == nil {
				t.Fatalf("Template(%q) returned nil function; want non-nil", tt.module)
			}
			if want := fabricengine.ConfigTemplate(); got() != want {
				t.Errorf("Template(%q)() = %q; want %q", tt.module, got(), want)
			}
		})
	}
}

//testtiming:keep pins each module's registered OpenMaps and found flag, which TestPrepareRunSettings never asserts
func TestLookup(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		module       string
		wantFound    bool
		wantOpenMaps []string
	}{
		{"batcher", true, nil},
		{"board", true, []string{"types", "labels"}},
		{"loom", true, []string{
			"review.reviewer_model", "review.fixer_model",
			"code.reviewer_model", "code.fixer_model",
			"code.reviewer_fan",
			"code.fixer_fan",
			"code.assist_reviewer_model",
			"code.assist_reviewer_fan",
		}},
		{"motif", true, []string{
			"discussion.reviewer_model", "discussion.fixer_model",
			"discussion.reviewer_fan", "discussion.fixer_fan",
			"discussion.assist_reviewer_model", "discussion.assist_reviewer_fan",
			"discussion.advisors",
		}},
		{"tapestry", false, nil},
		{"arras", true, []string{"plan.reviewer_model", "plan.fixer_model", "plan.reviewer_fan", "plan.fixer_fan", "plan.assist_reviewer_model", "plan.assist_reviewer_fan"}},
		{"darn", true, []string{"tree_scope"}},
		{"reed", true, []string{"buttons.task", "buttons.beam", "buttons.prime"}},
		{"shuttle", true, nil},
		{"view", true, []string{"layouts"}},
		{"burler", false, nil},
		{"bogus", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.module, func(t *testing.T) {
			t.Parallel()
			m, ok := Lookup(tt.module)
			if ok != tt.wantFound {
				t.Fatalf("Lookup(%q) found = %v; want %v", tt.module, ok, tt.wantFound)
			}
			if !ok {
				return
			}
			if m.Template == nil {
				t.Errorf("Lookup(%q).Template is nil; want the module's template", tt.module)
			}
			if !slices.Equal(m.OpenMaps, tt.wantOpenMaps) {
				t.Errorf("Lookup(%q).OpenMaps = %v; want %v", tt.module, m.OpenMaps, tt.wantOpenMaps)
			}
		})
	}
}

func TestFingerprint(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	base := func() []Module {
		return []Module{
			{Name: "alpha", Template: func() string { return "a: 1\n" }, OpenMaps: []string{"a"}},
			{Name: "beta", Template: func() string { return "b: 2\n" }},
		}
	}
	withOverlayDocument := func(document string) func(m []Module) {
		return func(m []Module) {
			m[1].Spec = func() configengine.Spec {
				return configengine.Spec{Overlay: configengine.Overlay{Selector: "pick", Documents: map[string][]byte{"x": []byte(document)}}}
			}
		}
	}
	tests := []struct {
		name   string
		mutate func(m []Module)
		same   bool
	}{
		{"identical copy", func(m []Module) {}, true},
		{"a Spec holding no overlay", func(m []Module) {
			m[1].Spec = func() configengine.Spec { return configengine.Spec{} }
		}, true},
		{"a Spec holding an overlay document", withOverlayDocument("a: 1\n"), false},
		{"changed template", func(m []Module) { m[1].Template = func() string { return "b: 3\n" } }, false},
		{"flipped HubWide", func(m []Module) { m[0].HubWide = true }, false},
		{"flipped SeedOnly", func(m []Module) { m[0].SeedOnly = true }, false},
		{"flipped SeedsFromPrime", func(m []Module) { m[0].SeedsFromPrime = true }, false},
		{"added OpenMaps entry", func(m []Module) { m[1].OpenMaps = []string{"b"} }, false},
		{"added PerNameMaps entry", func(m []Module) { m[1].PerNameMaps = []string{"b"} }, false},
		{"renamed module", func(m []Module) { m[0].Name = "gamma" }, false},
		{"swapped CheckLoad hook", func(m []Module) {
			m[0].CheckLoad = func(configengine.Dirs) error { return nil }
		}, true},
	}
	want := fingerprintOf(base())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mods := base()
			tt.mutate(mods)
			if got := fingerprintOf(mods); (got == want) != tt.same {
				t.Errorf("fingerprintOf equals base = %v, want %v", got == want, tt.same)
			}
		})
	}

	one, other := base(), base()
	withOverlayDocument("a: 1\n")(one)
	withOverlayDocument("a: 2\n")(other)
	if fingerprintOf(one) == fingerprintOf(other) {
		t.Errorf("fingerprintOf is equal for overlay documents that differ in bytes; want it to differ")
	}

	if got := Fingerprint(); got != fingerprintOf(Modules()) || got != Fingerprint() {
		t.Errorf("Fingerprint() = %q, want it equal to fingerprintOf(Modules()) and stable across calls", got)
	}
}
