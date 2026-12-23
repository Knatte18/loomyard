// recipe_test.go holds the tests whose subject is the recipe itself rather than New's built list.
// They cover the table over the recipe variants and the consistency rules of the shipped recipes.
// They also cover New's two split-argument coherence failures and its construction failures on a bad Env field.

package loomrecipe

import (
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/shedcheckkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestNew_StatusPathCoherence protects the split: ShedPaths holds duplicates of Env.StatusPath and Env.StatusLockPath.
// A divergent fill between the Env copy and the ShedPaths copy (read by Shed) is silent:
// Shed persists to one file while a row reads another, so New checks the pair itself, ahead of shedbuild.Build.
func TestNew_StatusPathCoherence(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("StatusPath", func(t *testing.T) {
		env, paths := testEnv(t)
		paths.StatusPath = paths.StatusPath + ".other"

		shed, err := New(shedrun.RecipeTapestry, env, paths)
		if err == nil {
			t.Fatalf("New() error = nil; want non-nil error for a divergent StatusPath pair")
		}
		if shed != nil {
			t.Errorf("New() shed = %+v; want nil alongside a non-nil error", shed)
		}
		if !strings.Contains(err.Error(), env.StatusPath) || !strings.Contains(err.Error(), paths.StatusPath) {
			t.Errorf("New() error = %q; want it to name both divergent values %q and %q", err.Error(), env.StatusPath, paths.StatusPath)
		}
	})

	t.Run("StatusLockPath", func(t *testing.T) {
		env, paths := testEnv(t)
		paths.StatusLockPath = paths.StatusLockPath + ".other"

		shed, err := New(shedrun.RecipeTapestry, env, paths)
		if err == nil {
			t.Fatalf("New() error = nil; want non-nil error for a divergent StatusLockPath pair")
		}
		if shed != nil {
			t.Errorf("New() shed = %+v; want nil alongside a non-nil error", shed)
		}
		if !strings.Contains(err.Error(), env.StatusLockPath) || !strings.Contains(err.Error(), paths.StatusLockPath) {
			t.Errorf("New() error = %q; want it to name both divergent values %q and %q", err.Error(), env.StatusLockPath, paths.StatusLockPath)
		}
	})
}

// TestNew_ConstructionFailureNamesOffendingRow covers a construction failure that names the offending row.
// A bad Env field makes New return a non-nil error and a nil *shedengine.Shed.
// Without that check on a missing landing closure, New would return a list that panics at call time.
func TestNew_ConstructionFailureNamesOffendingRow(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range []struct {
		name    string
		mutate  func(env *shedrecipe.Env)
		wantRow string
	}{
		{"an empty Cwd", func(env *shedrecipe.Env) { env.Cwd = "" }, loomshed.NamePreflight},
		{"a missing landing closure", func(env *shedrecipe.Env) { env.Landing.Lock.Store = nil }, loomshed.NameFinalize},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env, paths := testEnv(t)
			tt.mutate(&env)

			shed, err := New(shedrun.RecipeTapestry, env, paths)
			if err == nil {
				t.Fatalf("New() error = nil; want non-nil")
			}
			if shed != nil {
				t.Errorf("New() shed = %+v; want nil alongside a non-nil error", shed)
			}
			if !strings.Contains(err.Error(), tt.wantRow) {
				t.Errorf("New() error = %q; want it to name the offending row %q", err, tt.wantRow)
			}
		})
	}
}

// TestRecipeEngines_ReportsExactlyLoomsOwnEngineSet asserts RecipeEngines() returns exactly the engines loom reaches.
// The expected set is the literal below plus wantProducerTable's engine column, sorted and de-duplicated.
// A silently empty return would disable the cross-consumer coverage guard rather than fail it.
func TestRecipeEngines_ReportsExactlyLoomsOwnEngineSet(t *testing.T) {
	tiergate.Require(t, 0)
	// The literal lists the engines a loom row can reach from other recipes:
	// the darn recipe's record row and writer, the sampler recipe's session row, and the pawl recipe's rows;
	// the raddle recipe's writer and file follow, and the hardener recipe's fix row.
	// The motif recipe's rows are all tapestry's.
	want := []string{"DarnWrite", "RecordWrite", "SamplerSession", "BeamUp", "BeamAwait", "BeamDown", "RaddleWrite", "RaddleFile", "HardenFix"}
	seen := map[string]bool{}
	for _, engine := range want {
		seen[engine] = true
	}
	for _, row := range wantProducerTable {
		engine := row.engine
		if seen[engine] {
			continue
		}
		seen[engine] = true
		want = append(want, engine)
	}
	sort.Strings(want)

	got := RecipeEngines()

	if len(got) != len(want) {
		t.Fatalf("RecipeEngines() = %v, want %v", got, want)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("RecipeEngines()[%d] = %q; want %q", i, got[i], w)
		}
	}
}

// recipeVariant is one row of the variants table: a recipe built over one set of options and what it must hold.
type recipeVariant struct {
	name   string
	recipe string
	// rows is the recipe's row order.
	rows []string
	// types is the concrete producer type of each row, nil where the case asserts none.
	types []reflect.Type
	// onDone holds the on_done target of each row it names.
	onDone map[string]string
	// onStuck holds every on_stuck target the recipe declares.
	onStuck map[string]string
	// engineRows maps an engine to the row that runs it, empty when the recipe has none.
	engineRows map[string]string
	prepare    func(env *shedrecipe.Env)
	check      func(t *testing.T, env shedrecipe.Env, shed *shedengine.Shed)
}

// TestRecipeVariants builds each recipe variant through New and asserts its row order, rings and profile settings.
// An unknown recipe name is refused.
//
//testtiming:keep pins each recipe's on_done path, ring edges and review profile, which TestShippedRecipeRules never asserts
func TestRecipeVariants(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	discussionPerch := ringEdges(motifRowNames[1:]...)
	planPerch := ringEdges(loomshed.NamePlanBouncer, loomshed.NamePlanBurlerReview, loomshed.NamePlanBurlerFix)
	codePerch := ringEdges(loomshed.NameCodeBouncer, loomshed.NameCodeBurlerReview, loomshed.NameCodeBurlerFix)

	arrasTable := wantProducerTable[slices.IndexFunc(wantProducerTable, func(row wantProducerRow) bool { return row.name == loomshed.NamePreflight }):]

	var pawlRows []string
	var pawlTypes []reflect.Type
	pawlDone := map[string]string{}
	for _, row := range wantPawlRows() {
		pawlRows = append(pawlRows, row.name)
		pawlTypes = append(pawlTypes, row.producerType)
		pawlDone[row.name] = row.onDone
	}

	var tapestryTypes []reflect.Type
	for _, row := range wantProducerTable {
		tapestryTypes = append(tapestryTypes, row.producerType)
	}

	var darnTypes []reflect.Type
	for _, row := range wantDarnProducerTable {
		darnTypes = append(darnTypes, row.producerType)
	}

	variants := []recipeVariant{
		{
			name: "tapestry", recipe: shedrun.RecipeTapestry,
			rows:    rowNamesOf(wantProducerTable),
			types:   tapestryTypes,
			onStuck: mergedEdges(discussionPerch, planPerch, codePerch),
			check: func(t *testing.T, _ shedrecipe.Env, _ *shedengine.Shed) {
				assertTapestryBlocksMatchPreBlockRows(t)
			},
		},
		{
			name: "darn", recipe: shedrun.RecipeDarn,
			rows:  rowNamesOf(wantDarnProducerTable),
			types: darnTypes,
			onDone: chainEdges(
				loomshed.NamePreflight, loomshed.NameRecordWrite,
				loomshed.NameDriftBaseline, loomshed.NameDriftAwait, loomshed.NameDriftExpect,
				loomshed.NameDarnWrite, loomshed.NameDriftVerify, loomshed.NameCodeBouncer, loomshed.NameDriftRecheck,
				loomshed.NameDescribe, loomshed.NamePRReview, loomshed.NameFinalize,
			),
			onStuck:    codePerch,
			engineRows: map[string]string{"SamplerSession": ""},
			check: func(t *testing.T, _ shedrecipe.Env, _ *shedengine.Shed) {
				parsed := parsedRows(t, shedrun.RecipeDarn)
				for _, want := range wantDarnProducerTable {
					if got := parsed[want.name].Engine; got != want.engine {
						t.Errorf("recipe row %q engine = %q; want %q", want.name, got, want.engine)
					}
				}
			},
		},
		{
			name: "hardener", recipe: shedrun.RecipeHardener,
			rows: []string{
				loomshed.NamePreflight, loomshed.NameRecordWrite,
				loomshed.NameHardenBouncer, loomshed.NameHardenBurlerReview, loomshed.NameHardenBurlerFix,
				loomshed.NameDescribe, loomshed.NamePRReview, loomshed.NameFinalize,
			},
			onDone: chainEdges(
				loomshed.NamePreflight, loomshed.NameRecordWrite, loomshed.NameHardenBouncer,
				loomshed.NameDescribe, loomshed.NamePRReview, loomshed.NameFinalize,
			),
			onStuck: ringEdges(hardenRing...),
			check:   assertHardenerRingSettings,
		},
		{
			name: "pawl", recipe: shedrun.RecipePawl,
			rows:    pawlRows,
			types:   pawlTypes,
			onDone:  pawlDone,
			prepare: func(env *shedrecipe.Env) { delete(env.Segments, codeReviewSegment) },
			check:   assertPawlHasNoReviewAndRoutes,
		},
		{
			name: "raddle", recipe: shedrun.RecipeRaddle,
			rows: []string{loomshed.NameRecordWrite, loomshed.NameRaddleWrite, loomshed.NameRaddleFile},
			// Raddle-Write has no on_stuck, so its third failing gate attempt halts the run.
			onDone:     map[string]string{loomshed.NameRaddleWrite: loomshed.NameRaddleFile, loomshed.NameRaddleFile: ""},
			onStuck:    map[string]string{loomshed.NameRaddleFile: loomshed.NameRaddleWrite},
			engineRows: map[string]string{"RaddleWrite": loomshed.NameRaddleWrite},
			check:      assertRaddleSegmentBudgetAndGate,
		},
		samplerVariant("sampler", codePerch, map[string]bool{}, false, true),
		samplerVariant("sampler with code review", codePerch, map[string]bool{"code_review": true}, true, true),
		samplerVariant("sampler without landing", codePerch, map[string]bool{"land": false}, false, false),
		samplerVariant("sampler with code review without landing", codePerch, map[string]bool{"code_review": true, "land": false}, true, false),
		{
			name: "motif", recipe: shedrun.RecipeMotif,
			rows:    motifRowNames,
			onDone:  map[string]string{loomshed.NameDiscussionBouncer: ""},
			onStuck: discussionPerch,
		},
		{
			name: "arras", recipe: shedrun.RecipeArras,
			rows:    rowNamesOf(arrasTable),
			onDone:  map[string]string{loomshed.NameFinalize: ""},
			onStuck: mergedEdges(planPerch, codePerch),
		},
	}

	for _, tt := range variants {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env, paths := testEnv(t)
			if tt.prepare != nil {
				tt.prepare(&env)
			}
			shed, err := New(tt.recipe, env, paths)
			if err != nil {
				t.Fatalf("New(%q) error = %v; want nil", tt.recipe, err)
			}

			var names []string
			var types []reflect.Type
			stuck := map[string]string{}
			for _, def := range shed.Producers {
				names = append(names, def.Name)
				types = append(types, reflect.TypeOf(def.Producer))
				if def.OnStuck != "" {
					stuck[def.Name] = def.OnStuck
				}
			}
			if !slices.Equal(names, tt.rows) {
				t.Fatalf("New(%q) rows = %v; want %v", tt.recipe, names, tt.rows)
			}
			if tt.types != nil && !slices.Equal(types, tt.types) {
				t.Errorf("New(%q) producer types = %v; want %v", tt.recipe, types, tt.types)
			}
			if !maps.Equal(stuck, tt.onStuck) {
				t.Errorf("New(%q) on_stuck edges = %v; want %v", tt.recipe, stuck, tt.onStuck)
			}
			for name, want := range tt.onDone {
				if got := producerDef(t, shed, name).OnDone; got != want {
					t.Errorf("%s OnDone = %q; want %q", name, got, want)
				}
			}
			for engine, want := range tt.engineRows {
				row, found, err := EngineRow(tt.recipe, engine)
				if err != nil || row != want || found != (want != "") {
					t.Errorf("EngineRow(%q, %s) = %q, %v, %v; want %q", tt.recipe, engine, row, found, err, want)
				}
			}
			assertRowsProjectRecipe(t, tt.recipe, tt.rows)
			if tt.check != nil {
				tt.check(t, env, shed)
			}
		})
	}

	t.Run("batten rows and unknown names", func(t *testing.T) {
		t.Parallel()
		parsed, err := parseEmbeddedRecipe(shedrun.RecipeBatten)
		if err != nil {
			t.Fatalf("parseEmbeddedRecipe(batten) error = %v; want nil", err)
		}
		var want []string
		for _, row := range parsed.Producers {
			want = append(want, row.Name)
		}
		assertRowsProjectRecipe(t, shedrun.RecipeBatten, want)

		for name, call := range map[string]func(string) error{
			"RowNames":  func(recipe string) error { _, err := RowNames(recipe); return err },
			"Rows":      func(recipe string) error { _, err := Rows(recipe); return err },
			"EngineRow": func(recipe string) error { _, _, err := EngineRow(recipe, "SamplerSession"); return err },
		} {
			if err := call("no-such-recipe"); err == nil || !strings.Contains(err.Error(), "no-such-recipe") {
				t.Errorf("%s(%q) error = %v; want a refusal naming the recipe", name, "no-such-recipe", err)
			}
		}
	})
}

// samplerVariant is the sampler recipe under one set of its perch and landing options.
// perch and land are whether the Code-Review rows and the landing rows pass their entry gates.
func samplerVariant(name string, codePerch map[string]string, options map[string]bool, perch, land bool) recipeVariant {
	return recipeVariant{
		name: name, recipe: shedrun.RecipeSampler,
		rows: []string{
			loomshed.NamePreflight, loomshed.NameRecordWrite,
			loomshed.NameDriftBaseline, loomshed.NameDriftAwait, loomshed.NameDriftExpect,
			loomshed.NameSamplerSession, loomshed.NameDriftVerify,
			loomshed.NameCodeBouncer, loomshed.NameCodeBurlerReview, loomshed.NameCodeBurlerFix,
			loomshed.NameDriftRecheck, loomshed.NameDescribe, loomshed.NamePRReview, loomshed.NameFinalize,
		},
		onDone: chainEdges(
			loomshed.NamePreflight, loomshed.NameRecordWrite,
			loomshed.NameDriftBaseline, loomshed.NameDriftAwait, loomshed.NameDriftExpect,
			loomshed.NameSamplerSession, loomshed.NameDriftVerify, loomshed.NameCodeBouncer, loomshed.NameDriftRecheck,
			loomshed.NameDescribe, loomshed.NamePRReview, loomshed.NameFinalize,
		),
		onStuck:    codePerch,
		engineRows: map[string]string{"SamplerSession": loomshed.NameSamplerSession},
		prepare: func(env *shedrecipe.Env) {
			env.Setting = func(module, key string) (any, error) {
				if value, ok := options[key]; ok && module == "sampler" {
					return value, nil
				}
				return envkit.TemplateSetting(module, key)
			}
			setCodeBudget(env, 0)
		},
		check: func(t *testing.T, _ shedrecipe.Env, shed *shedengine.Shed) {
			for row, want := range map[string]bool{
				loomshed.NameCodeBouncer: perch, loomshed.NameCodeBurlerReview: perch, loomshed.NameCodeBurlerFix: perch,
				loomshed.NameDescribe: land, loomshed.NamePRReview: land, loomshed.NameFinalize: land,
			} {
				def := producerDef(t, shed, row)
				if def.EntryGate == nil {
					t.Fatalf("%s EntryGate = nil; want a gate", row)
				}
				if holds, _, err := def.EntryGate(); err != nil || holds != want {
					t.Errorf("%s EntryGate() = %v, %v; want %v, nil", row, holds, err, want)
				}
			}
			if def := producerDef(t, shed, loomshed.NameFinalize); def.OnReroute != "" {
				t.Errorf("%s OnReroute = %q; want none", loomshed.NameFinalize, def.OnReroute)
			}
		},
	}
}

// rowNamesOf returns the row names of table in order.
func rowNamesOf(table []wantProducerRow) []string {
	names := make([]string, 0, len(table))
	for _, row := range table {
		names = append(names, row.name)
	}
	return names
}

// chainEdges maps each row to the one after it, and the last row to none.
func chainEdges(rows ...string) map[string]string {
	edges := ringEdges(rows...)
	edges[rows[len(rows)-1]] = ""
	return edges
}

// ringEdges maps each row to the one after it, and the last row back to the first.
func ringEdges(rows ...string) map[string]string {
	edges := make(map[string]string, len(rows))
	for i, row := range rows {
		edges[row] = rows[(i+1)%len(rows)]
	}
	return edges
}

// mergedEdges returns one map holding every edge of edges.
func mergedEdges(edges ...map[string]string) map[string]string {
	merged := map[string]string{}
	for _, part := range edges {
		maps.Copy(merged, part)
	}
	return merged
}

// parsedRows returns the expanded embedded recipe's rows by name.
func parsedRows(t *testing.T, recipe string) map[string]shedbuild.Row {
	t.Helper()
	parsed, err := parseEmbeddedRecipe(recipe)
	if err != nil {
		t.Fatalf("parseEmbeddedRecipe(%q) error = %v; want nil", recipe, err)
	}
	rows := make(map[string]shedbuild.Row, len(parsed.Producers))
	for _, row := range parsed.Producers {
		rows[row.Name] = row
	}
	return rows
}

// assertRowsProjectRecipe asserts that RowNames returns want.
// It also asserts that Rows projects the expanded recipe's rows, block fields included.
func assertRowsProjectRecipe(t *testing.T, recipe string, want []string) {
	t.Helper()
	names, err := RowNames(recipe)
	if err != nil {
		t.Fatalf("RowNames(%q) error = %v; want nil", recipe, err)
	}
	if !slices.Equal(names, want) {
		t.Errorf("RowNames(%q) = %v; want %v", recipe, names, want)
	}
	rows, err := Rows(recipe)
	if err != nil {
		t.Fatalf("Rows(%q) error = %v; want nil", recipe, err)
	}
	parsed, err := parseEmbeddedRecipe(recipe)
	if err != nil {
		t.Fatalf("parseEmbeddedRecipe(%q) error = %v; want nil", recipe, err)
	}
	if len(rows) != len(parsed.Producers) {
		t.Fatalf("Rows(%q) has %d rows; want %d", recipe, len(rows), len(parsed.Producers))
	}
	for i, row := range parsed.Producers {
		wantRow := RecipeRow{
			Name: row.Name, Segment: row.Segment, OnStuck: row.OnStuck, OnDone: row.OnDone, Bouncer: row.Engine == "Bouncer",
			BlockPath: row.BlockPath, SkipTo: row.SkipTo, IsBlock: row.Engine == "Block",
		}
		if rows[i] != wantRow {
			t.Errorf("Rows(%q)[%d] = %+v; want %+v", recipe, i, rows[i], wantRow)
		}
	}
}

// hardenReviewSegment is the review segment of the hardener recipe's ring.
const hardenReviewSegment = "Harden-Review"

// assertHardenerRingSettings asserts the hardener ring rows' profiles, settings, segment and budget.
func assertHardenerRingSettings(t *testing.T, _ shedrecipe.Env, _ *shedengine.Shed) {
	rows := parsedRows(t, shedrun.RecipeHardener)

	profile, _ := rows[loomshed.NameHardenBurlerReview].Config["profile"].(map[string]any)
	for key, want := range map[string]any{"tool-use": true, "fix-scope": "source", "rubric_stencil": "harden-rubric-review"} {
		if got := profile[key]; got != want {
			t.Errorf("review profile %s = %v; want %v", key, got, want)
		}
	}
	if _, present := rows[loomshed.NameHardenBurlerFix].Config["gates"]; present {
		t.Errorf("%s config has a gates key; want none, the engine fixes its gates", loomshed.NameHardenBurlerFix)
	}
	if got := rows[loomshed.NameHardenBouncer].Config["seed_stencil"]; got != "harden-template-seed" {
		t.Errorf("%s config seed_stencil = %v; want harden-template-seed, the seed that writes the charter", loomshed.NameHardenBouncer, got)
	}

	for name, settings := range map[string]map[string]string{
		loomshed.NameHardenBouncer:      {"reviewer_fan_setting": "hardener.reviewer_fan", "auto_accept_setting": "hardener.auto_accept"},
		loomshed.NameHardenBurlerReview: {"reviewer_fan_setting": "hardener.reviewer_fan", "fixer_fan_setting": "hardener.fixer_fan"},
		loomshed.NameHardenBurlerFix:    {"fixer_fan_setting": "hardener.fixer_fan"},
	} {
		for key, reference := range settings {
			if got := rows[name].Config[key]; got != reference {
				t.Errorf("%s config %s = %v; want %q", name, key, got, reference)
			}
		}
	}

	routing, err := Routing(shedrun.RecipeHardener, map[string]int{hardenReviewSegment: 2})
	if err != nil {
		t.Fatalf("Routing(hardener) error = %v; want nil", err)
	}
	if routing.Entry != loomshed.NamePreflight {
		t.Errorf("Routing(hardener).Entry = %q; want %q", routing.Entry, loomshed.NamePreflight)
	}
	seen := map[string]bool{}
	for _, row := range routing.Producers {
		if !slices.Contains(hardenRing, row.Name) {
			continue
		}
		seen[row.Name] = true
		if row.Segment != hardenReviewSegment || row.MaxBounces != 2 {
			t.Errorf("%s segment/MaxBounces = %q/%d; want %q/2", row.Name, row.Segment, row.MaxBounces, hardenReviewSegment)
		}
	}
	for _, name := range hardenRing {
		if !seen[name] {
			t.Errorf("Routing() has no row %q", name)
		}
	}
}

// assertPawlHasNoReviewAndRoutes asserts that no pawl row has a review segment or a reroute,
// and that Routing projects the same rows.
func assertPawlHasNoReviewAndRoutes(t *testing.T, _ shedrecipe.Env, shed *shedengine.Shed) {
	for _, def := range shed.Producers {
		if def.OnReroute != "" || def.Segment != "" || def.MaxBounces != 0 {
			t.Errorf("row %q OnReroute/Segment/MaxBounces = %q/%q/%d; want none", def.Name, def.OnReroute, def.Segment, def.MaxBounces)
		}
	}

	routing, err := Routing(shedrun.RecipePawl, map[string]int{})
	if err != nil {
		t.Fatalf("Routing(pawl) error = %v; want nil", err)
	}
	if routing.Entry != loomshed.NamePreflight {
		t.Errorf("Routing(pawl).Entry = %q; want %q", routing.Entry, loomshed.NamePreflight)
	}
	want := wantPawlRows()
	if len(routing.Producers) != len(want) {
		t.Fatalf("Routing(pawl) has %d rows; want %d", len(routing.Producers), len(want))
	}
	for i, w := range want {
		if got := routing.Producers[i]; got.Name != w.name || got.OnDone != w.onDone || got.OnReroute != "" {
			t.Errorf("Routing(pawl) row %d = %q -> %q, reroute %q; want %q -> %q, no reroute", i, got.Name, got.OnDone, got.OnReroute, w.name, w.onDone)
		}
	}
}

// assertRaddleSegmentBudgetAndGate asserts the segment the raddle rows share, the filing budget and the write gate.
func assertRaddleSegmentBudgetAndGate(t *testing.T, _ shedrecipe.Env, shed *shedengine.Shed) {
	write, file := producerDef(t, shed, loomshed.NameRaddleWrite), producerDef(t, shed, loomshed.NameRaddleFile)
	if write.Segment != file.Segment || file.Segment == "" {
		t.Errorf("Raddle-Write segment = %q, Raddle-File segment = %q; want one shared non-empty segment", write.Segment, file.Segment)
	}
	if file.MaxBounces != 3 {
		t.Errorf("Raddle-File max_bounces = %d; want 3", file.MaxBounces)
	}

	gates, _ := parsedRows(t, shedrun.RecipeRaddle)[loomshed.NameRaddleWrite].Config["gates"].([]any)
	if len(gates) != 1 {
		t.Fatalf("Raddle-Write gates = %v; want the one raddle gate", gates)
	}
	if gate, _ := gates[0].(map[string]any); gate["name"] != "raddle" || gate["attempts"] != 3 {
		t.Errorf("Raddle-Write gate = %v; want the raddle gate with 3 attempts", gates[0])
	}
}

// tapestryBeforeMotifFile names the testdata file holding the tapestry recipe rows that precede its blocks.
const tapestryBeforeMotifFile = "tapestry-rows-before-motif.yaml"

// withCurrentSettingNames returns row with every setting reference of its config and entry gate renamed.
// Each takes the name of the module that owns it now.
// The pre-block fixture names tapestry.* and loom.discussion.*, which arras and motif replaced.
func withCurrentSettingNames(row shedbuild.Row) shedbuild.Row {
	row.Config = renameSettingRefs(row.Config).(map[string]any)
	if len(row.EntryGate) > 0 {
		gate := make(shedbuild.EntryChecks, len(row.EntryGate))
		for i, check := range row.EntryGate {
			gate[i] = renameSettingRefs(check).(string)
		}
		row.EntryGate = gate
	}
	return row
}

// renameSettingRefs returns value with each string that begins with an old module prefix renamed, through maps and lists.
func renameSettingRefs(value any) any {
	switch typed := value.(type) {
	case string:
		if rest, ok := strings.CutPrefix(typed, "tapestry."); ok {
			return "arras." + rest
		}
		if rest, ok := strings.CutPrefix(typed, "loom.discussion."); ok {
			return "motif.discussion." + rest
		}
		return typed
	case map[string]any:
		if typed == nil {
			return typed
		}
		renamed := make(map[string]any, len(typed))
		for key, entry := range typed {
			renamed[key] = renameSettingRefs(entry)
		}
		return renamed
	case []any:
		renamed := make([]any, len(typed))
		for i, entry := range typed {
			renamed[i] = renameSettingRefs(entry)
		}
		return renamed
	}
	return value
}

// assertTapestryBlocksMatchPreBlockRows asserts that the expanded tapestry recipe holds Motif's rows, then Arras's.
// Each row is as the pre-block recipe held it, config included, but for the edges the blocks add:
// Motif enters Discussion-Write and Discussion-Bouncer exits to Arras.
// Arras enters Preflight, whose Done enters Record-Seed, then Ahead-Check and Ahead-Await ahead of Drift-Baseline.
// Plan-Bouncer's Done enters Dependency-Await ahead of Drift-Await.
// Two rows' configs also differ from the recording: Weave's holds no implementer_setting,
// and the fasit instructions of Plan-Burler-Review name the edits Weaver accepts.
// The top-level keys match the pre-block recipe's but for the entry, and arras's but for the entry equal tapestry's.
func assertTapestryBlocksMatchPreBlockRows(t *testing.T) {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("testdata", tapestryBeforeMotifFile))
	if err != nil {
		t.Fatalf("read %s: %v", tapestryBeforeMotifFile, err)
	}
	before, err := shedbuild.Parse(source)
	if err != nil {
		t.Fatalf("shedbuild.Parse(%s) = _, %v; want nil", tapestryBeforeMotifFile, err)
	}
	for i := range before.Producers {
		before.Producers[i] = withCurrentSettingNames(before.Producers[i])
	}
	expanded, err := parseEmbeddedRecipe(shedrun.RecipeTapestry)
	if err != nil {
		t.Fatalf("parseEmbeddedRecipe(tapestry) = _, %v; want nil", err)
	}

	want := []shedbuild.Row{{
		Name:      loomshed.NameMotif,
		Engine:    shedrecipe.EngineBlock,
		OnDone:    loomshed.NameDiscussionWrite,
		SkipTo:    loomshed.NameArras,
		Block:     shedrun.RecipeMotif,
		BlockGate: shedrecipe.BlockGateUndiscussed,
	}}
	var preflight shedbuild.Row
	var arrasRows []shedbuild.Row
	for _, row := range before.Producers {
		switch {
		case row.Name == loomshed.NamePreflight:
			preflight = row
		case slices.Contains(motifRowNames, row.Name):
			if row.Name == loomshed.NameDiscussionBouncer {
				row.OnDone = loomshed.NameArras
			}
			row.BlockPath = loomshed.NameMotif
			want = append(want, row)
		default:
			row.BlockPath = loomshed.NameArras
			if row.Name == loomshed.NameWeave {
				delete(row.Config, "implementer_setting")
			}
			if row.Name == loomshed.NamePlanBurlerReview {
				fasit := row.Config["profile"].(map[string]any)["fasit"].(map[string]any)
				fasit["instructions"] = strings.ReplaceAll(fasit["instructions"].(string), "Webster's auto-rebaseline accepts", "Weaver accepts")
			}
			if row.Name == loomshed.NamePlanBouncer {
				row.OnDone = loomshed.NameDependencyAwait
			}
			if row.Name == loomshed.NameDriftAwait {
				arrasRows = append(arrasRows, shedbuild.Row{
					Name: loomshed.NameDependencyAwait, Engine: "DependencyAwait", OnDone: loomshed.NameDriftAwait,
					OnReroute: loomshed.NamePlanBurlerReview, BlockPath: loomshed.NameArras,
					Config: map[string]any{"phase": "after-plan", "realign_cap_setting": "arras.plan_ahead.realign_cap"},
				})
			}
			arrasRows = append(arrasRows, row)
		}
	}
	preflight.OnDone = loomshed.NameRecordSeed
	preflight.BlockPath = loomshed.NameArras
	want = append(want,
		shedbuild.Row{
			Name:      loomshed.NameArras,
			Engine:    shedrecipe.EngineBlock,
			OnDone:    loomshed.NamePreflight,
			Block:     shedrun.RecipeArras,
			BlockGate: shedrecipe.BlockGateAlways,
		},
		preflight,
		shedbuild.Row{Name: loomshed.NameRecordSeed, Engine: shedrecipe.LoomSeedEngine, OnDone: loomshed.NameAheadCheck, BlockPath: loomshed.NameArras},
		shedbuild.Row{Name: loomshed.NameAheadCheck, Engine: "AheadCheck", OnDone: loomshed.NameAheadAwait, BlockPath: loomshed.NameArras, Config: map[string]any{
			"model_setting":          "arras.plan_ahead.check_model",
			"fallback_model_setting": "arras.plan.reviewer_model",
			"snapshot_wait_setting":  "arras.plan_ahead.snapshot_wait_min",
		}},
		shedbuild.Row{Name: loomshed.NameAheadAwait, Engine: "DependencyAwait", OnDone: loomshed.NameDriftBaseline, BlockPath: loomshed.NameArras, Config: map[string]any{
			"phase": "before-plan",
		}},
	)
	want = append(want, arrasRows...)

	if !reflect.DeepEqual(expanded.Producers, want) {
		t.Errorf("tapestry rows = %+v; want the Motif block's rows then the Arras block's %+v", expanded.Producers, want)
	}

	got, wantKeys := expanded, before
	got.Producers, wantKeys.Producers = nil, nil
	wantKeys.Entry = loomshed.NameMotif
	if !reflect.DeepEqual(got, wantKeys) {
		t.Errorf("tapestry top-level keys = %+v; want %+v", got, wantKeys)
	}

	arras, err := parseEmbeddedRecipe(shedrun.RecipeArras)
	if err != nil {
		t.Fatalf("parseEmbeddedRecipe(arras) = _, %v; want nil", err)
	}
	if arras.Entry != loomshed.NamePreflight {
		t.Errorf("arras entry = %q; want %q", arras.Entry, loomshed.NamePreflight)
	}
	arras.Producers, arras.Entry = nil, got.Entry
	if !reflect.DeepEqual(arras, got) {
		t.Errorf("arras top-level keys but entry = %+v; want tapestry's %+v", arras, got)
	}
}

// TestPastPlanApproval pins which rows of the shipped recipes follow the plan's approval.
// Those are the rows after the plan's Bouncer, the code review ring included, never the plan rows or their review ring.
// A recipe with no plan has none, and an unknown recipe name is refused.
func TestPastPlanApproval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		recipe string
		row    string
		want   bool
	}{
		{shedrun.RecipeArras, loomshed.NameWeave, true},
		{shedrun.RecipeArras, loomshed.NameDriftAwait, true},
		{shedrun.RecipeArras, loomshed.NameDependencyAwait, true},
		{shedrun.RecipeArras, loomshed.NameAheadAwait, false},
		{shedrun.RecipeArras, loomshed.NameFinalize, true},
		{shedrun.RecipeTapestry, loomshed.NameWeave, true},
		{shedrun.RecipeArras, loomshed.NameCodeBurlerReview, true},
		{shedrun.RecipeArras, loomshed.NameCodeBurlerFix, true},
		{shedrun.RecipeTapestry, loomshed.NameCodeBurlerFix, true},
		{shedrun.RecipeArras, loomshed.NamePlanBurlerReview, false},
		{shedrun.RecipeArras, loomshed.NamePreflight, false},
		{shedrun.RecipeArras, loomshed.NamePlanWrite, false},
		{shedrun.RecipeArras, loomshed.NamePlanBouncer, false},
		{shedrun.RecipeArras, loomshed.NamePlanBurlerFix, false},
		{shedrun.RecipeDarn, loomshed.NameDarnWrite, false},
		{shedrun.RecipeArras, "No-Such-Row", false},
	} {
		got, err := PastPlanApproval(tt.recipe, tt.row)
		if err != nil || got != tt.want {
			t.Errorf("PastPlanApproval(%q, %q) = %v, %v; want %v, nil", tt.recipe, tt.row, got, err, tt.want)
		}
	}

	if _, err := PastPlanApproval("no-such-recipe", loomshed.NameWeave); err == nil || !strings.Contains(err.Error(), "no-such-recipe") {
		t.Errorf("PastPlanApproval(%q) error = %v; want a refusal naming the recipe", "no-such-recipe", err)
	}
}

// TestAmendmentTarget pins that loom's recipe names Plan-Burler-Review and that darn's and batten's name none;
// an unknown recipe name is refused.
func TestAmendmentTarget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		recipe string
		want   string
	}{
		{shedrun.RecipeTapestry, "Plan-Burler-Review"},
		{shedrun.RecipeDarn, ""},
		{shedrun.RecipeBatten, ""},
	} {
		t.Run(tt.recipe, func(t *testing.T) {
			t.Parallel()
			got, err := AmendmentTarget(tt.recipe)
			if err != nil {
				t.Fatalf("AmendmentTarget(%q) error = %v; want nil", tt.recipe, err)
			}
			if got != tt.want {
				t.Errorf("AmendmentTarget(%q) = %q; want %q", tt.recipe, got, tt.want)
			}
		})
	}

	if _, err := AmendmentTarget("no-such-recipe"); err == nil || !strings.Contains(err.Error(), "no-such-recipe") {
		t.Errorf("AmendmentTarget(%q) error = %v; want a refusal naming the recipe", "no-such-recipe", err)
	}
}

// TestEntryNumbers pins the entry numbering on the shipped recipes and on a constructed one.
func TestEntryNumbers(t *testing.T) {
	tiergate.Require(t, 0)
	numbersOf := func(t *testing.T, recipe string) map[string]int {
		t.Helper()
		rows, err := Rows(recipe)
		if err != nil {
			t.Fatalf("Rows(%q) = %v", recipe, err)
		}
		return EntryNumbers(rows)
	}
	for _, tt := range []struct {
		name   string
		recipe string
		want   map[string]int
	}{
		{"loom", shedrun.RecipeTapestry, map[string]int{
			"Motif": 1, "Discussion-Write": 2,
			"Discussion-Bouncer": 3, "Discussion-Burler-Review": 3, "Discussion-Burler-Fix": 3,
			"Arras": 4, "Preflight": 5, "Record-Seed": 6, "Ahead-Check": 7, "Ahead-Await": 8,
			"Drift-Baseline": 9,
			"Parts-Write":    10, "Parts-Plan-Write": 11,
			"Plan-Write":   12,
			"Plan-Bouncer": 13, "Plan-Burler-Review": 13, "Plan-Burler-Fix": 13,
			"Dependency-Await": 14,
			"Drift-Await":      15, "Drift-Expect": 16,
			"Weave": 17, "Drift-Verify": 18,
			"Code-Bouncer": 19, "Code-Burler-Review": 19, "Code-Burler-Fix": 19,
			"Drift-Recheck": 20, "Describe": 21, "PR-Review": 22, "Finalize": 23,
		}},
		{"motif", shedrun.RecipeMotif, map[string]int{
			"Discussion-Write": 1, "Discussion-Bouncer": 2, "Discussion-Burler-Review": 2, "Discussion-Burler-Fix": 2,
		}},
		{"batten", shedrun.RecipeBatten, map[string]int{"Run-Shed": 6, "Close-Window": 7, "Land": 8}},
		{"darn", shedrun.RecipeDarn, map[string]int{"Record-Write": 2, "Drift-Baseline": 3, "Drift-Await": 4, "Drift-Expect": 5, "Darn-Write": 6, "Drift-Verify": 7, "Code-Bouncer": 8, "Code-Burler-Review": 8, "Code-Burler-Fix": 8, "Drift-Recheck": 9, "Describe": 10, "PR-Review": 11, "Finalize": 12}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := numbersOf(t, tt.recipe)
			for row, want := range tt.want {
				if got[row] != want {
					t.Errorf("EntryNumbers(%s)[%q] = %d; want %d", tt.recipe, row, got[row], want)
				}
			}
		})
	}

	constructed := []RecipeRow{
		{Name: "A"},
		{Name: "B", Segment: "S"},
		{Name: "C", Segment: "S"},
		{Name: "D", Segment: "R", Bouncer: true},
		{Name: "E", Segment: "R"},
	}
	want := map[string]int{"A": 1, "B": 2, "C": 3, "D": 4, "E": 4}
	if got := EntryNumbers(constructed); !reflect.DeepEqual(got, want) {
		t.Errorf("EntryNumbers(constructed) = %v; want %v", got, want)
	}
	if _, ok := EntryNumbers(constructed)["missing"]; ok {
		t.Error("EntryNumbers(constructed) has a key for a row not among the rows")
	}
	if got := EntryNumbers(nil); len(got) != 0 {
		t.Errorf("EntryNumbers(nil) = %v; want empty", got)
	}
}

// shippedRule is one row of the shipped-recipe rules table.
type shippedRule struct {
	name string
	// breaking returns one message per row of the expanded recipe that breaks the rule.
	breaking func(t *testing.T, recipe string, parsed shedbuild.Recipe) []string
}

// TestShippedRecipeRules asserts that no embedded recipe has a row that breaks a consistency rule.
//
//testtiming:keep pins what the recipe files set, such as no forking gated row and the Weave round's one drift gate
func TestShippedRecipeRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	shipped := make(map[string]shedbuild.Recipe, len(embeddedRecipes))
	for name := range embeddedRecipes {
		parsed, err := parseEmbeddedRecipe(name)
		if err != nil {
			t.Fatalf("parseEmbeddedRecipe(%q) error = %v; want nil", name, err)
		}
		shipped[name] = parsed
	}

	for _, rule := range []shippedRule{
		{"no structural finding", structuralFindings},
		{"Finalize and PR-Review declare no reroute", landingReroutes},
		{"Weave reroutes to the plan review", weaveRerouteBreaks},
		{"cluster excludes agree with the partner's fan", func(_ *testing.T, _ string, parsed shedbuild.Recipe) []string {
			return clusterExcludesMismatches(parsed)
		}},
		{"fan settings agree within a segment", fanSettingBreaks},
		{"code rounds carry the language skills", languageSkillBreaks},
		{"the rows that ask the parent set the decision switches", decisionSwitchBreaks},
		{"no gated row authorizes fork subagents", gatedForkBreaks},
		{"the Weave round carries no gate key", weaveGateBreaks},
		{"Bouncer rows carry over their own segment", carryOverBreaks},
		{"review rows take their perch's name as role prefix", rolePrefixBreaks},
	} {
		t.Run(rule.name, func(t *testing.T) {
			t.Parallel()
			for recipe, parsed := range shipped {
				if broken := rule.breaking(t, recipe, parsed); len(broken) != 0 {
					t.Errorf("recipe %s: %s", recipe, strings.Join(broken, "; "))
				}
			}
		})
	}
}

// carryOverBreaks returns the Bouncer rows whose carry_over is not the segment the row belongs to.
// A Bouncer files its carry-over entry under the segment that key alone names.
func carryOverBreaks(_ *testing.T, _ string, parsed shedbuild.Recipe) []string {
	var broken []string
	for _, row := range parsed.Producers {
		if row.Engine != bouncerEngine {
			continue
		}
		if got := row.Config["carry_over"]; row.Segment == "" || got != row.Segment {
			broken = append(broken, fmt.Sprintf("row %q carry_over = %v, segment = %q; want carry_over equal to a non-empty segment", row.Name, got, row.Segment))
		}
	}
	return broken
}

// rolePrefixBreaks returns the review ring rows whose role_prefix is not the name of their segment's perch.
// The assistant's bound is resolved for the chair role formed from that name.
func rolePrefixBreaks(_ *testing.T, recipe string, parsed shedbuild.Recipe) []string {
	perchOf := map[string]loomengine.Perch{
		"Discussion-Review": loomengine.PerchDiscussion,
		"Plan-Review":       loomengine.PerchPlan,
		codeReviewSegment:   loomengine.PerchCode,
	}
	var broken []string
	ringRows := 0
	for _, row := range parsed.Producers {
		perch, ok := perchOf[row.Segment]
		if !ok || !slices.Contains([]string{bouncerEngine, "BurlerReview", "BurlerFix"}, row.Engine) {
			continue
		}
		ringRows++
		if got, _ := row.Config["role_prefix"].(string); got != string(perch) {
			broken = append(broken, fmt.Sprintf("row %q role_prefix = %q; want %q", row.Name, got, perch))
		}
	}
	// Without a ring row in the main recipe the rule would pass on a renamed segment.
	if recipe == shedrun.RecipeTapestry && ringRows == 0 {
		broken = append(broken, "no review ring row")
	}
	return broken
}

// structuralFindings builds the recipe against testEnv and returns the structural check's findings.
func structuralFindings(t *testing.T, recipe string, parsed shedbuild.Recipe) []string {
	t.Helper()
	env, _ := testEnv(t)
	built, err := shedbuild.Build(parsed, env)
	if err != nil {
		return []string{fmt.Sprintf("shedbuild.Build() error = %v", err)}
	}
	var broken []string
	for _, finding := range shedcheckkit.Check(built, parsed.Entry, parsed.Terminals) {
		broken = append(broken, fmt.Sprint(finding))
	}
	return broken
}

// landingReroutes returns the Finalize and PR-Review rows that declare a reroute edge.
func landingReroutes(_ *testing.T, _ string, parsed shedbuild.Recipe) []string {
	var broken []string
	for _, row := range parsed.Producers {
		if (row.Name == loomshed.NameFinalize || row.Name == loomshed.NamePRReview) && row.OnReroute != "" {
			broken = append(broken, fmt.Sprintf("row %q reroutes to %q; want no reroute", row.Name, row.OnReroute))
		}
	}
	return broken
}

// weaveRerouteBreaks returns the rows that break the path a Weaver plan conflict travels.
// The Weave row reroutes to the plan review, whose fasit instructions name the conflict record.
func weaveRerouteBreaks(_ *testing.T, _ string, parsed shedbuild.Recipe) []string {
	record := path.Join(lymdirs.DotLymDirName, lymdirs.ImplementerDirName, runplan.ConflictRecordName)
	var broken []string
	for _, row := range parsed.Producers {
		switch row.Name {
		case loomshed.NameWeave:
			if row.OnReroute != loomshed.NamePlanBurlerReview {
				broken = append(broken, fmt.Sprintf("row %q reroutes to %q; want %q", row.Name, row.OnReroute, loomshed.NamePlanBurlerReview))
			}
		case loomshed.NamePlanBurlerReview:
			profile, _ := row.Config["profile"].(map[string]any)
			fasit, _ := profile["fasit"].(map[string]any)
			instructions, _ := fasit["instructions"].(string)
			if !strings.Contains(instructions, record) {
				broken = append(broken, fmt.Sprintf("row %q fasit instructions do not name %q", row.Name, record))
			}
		}
	}
	return broken
}

// fanSettingBreaks returns the review ring rows that name other fan or auto-accept settings than their segment's.
// A Bouncer names the reviewer fan and auto-accept, a review row both fans, and a fix row the fixer fan.
func fanSettingBreaks(_ *testing.T, _ string, parsed shedbuild.Recipe) []string {
	prefixes := map[string]string{
		"Discussion-Review": "motif.discussion",
		"Plan-Review":       "arras.plan",
		codeReviewSegment:   "loom.code",
		hardenReviewSegment: "hardener",
	}
	keys := map[string][]string{
		"Bouncer":      {"reviewer_fan", "auto_accept"},
		"BurlerReview": {"reviewer_fan", "fixer_fan"},
		"BurlerFix":    {"fixer_fan"},
		"HardenFix":    {"fixer_fan"},
	}
	var broken []string
	for _, row := range parsed.Producers {
		named, ringRow := keys[row.Engine]
		if !ringRow || row.Segment == "" {
			continue
		}
		for _, key := range []string{"reviewer_fan", "fixer_fan", "auto_accept"} {
			want := ""
			if slices.Contains(named, key) {
				want = prefixes[row.Segment] + "." + key
			}
			if got, _ := row.Config[key+"_setting"].(string); got != want {
				broken = append(broken, fmt.Sprintf("row %q %s_setting = %q; want %q", row.Name, key, got, want))
			}
		}
	}
	return broken
}

// languageSkillBreaks returns a message when the rows carrying language-skills are not the recipe's code-round rows.
func languageSkillBreaks(_ *testing.T, recipe string, parsed shedbuild.Recipe) []string {
	code := []string{loomshed.NameCodeBurlerFix, loomshed.NameCodeBurlerReview}
	want := map[string][]string{
		shedrun.RecipeTapestry: code,
		shedrun.RecipeArras:    code,
		shedrun.RecipeDarn:     code,
		shedrun.RecipeSampler:  code,
		shedrun.RecipeHardener: {loomshed.NameHardenBurlerFix, loomshed.NameHardenBurlerReview},
	}[recipe]

	var got, broken []string
	for _, row := range parsed.Producers {
		profile, _ := row.Config["profile"].(map[string]any)
		value, present := profile["language-skills"]
		if !present {
			continue
		}
		if value != true {
			broken = append(broken, fmt.Sprintf("row %q language-skills = %#v; want the boolean true", row.Name, value))
		}
		got = append(got, row.Name)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		broken = append(broken, fmt.Sprintf("rows carrying language-skills = %v; want %v", got, want))
	}
	return broken
}

// decisionSwitches names the rows of one recipe that set each switch handing a review round to the run's parent.
type decisionSwitches struct {
	escalate, escalated, blocking, scopeClosed []string
}

// decisionSwitchBreaks returns a message per switch whose rows are not the recipe's expected ones.
// escalate_decisions sends a Bouncer round's decision-class findings to the run's parent.
// decisions_escalated keeps them out of the same segment's fixer.
// blocking_escalates sends a spent budget with an open BLOCKING finding to the parent.
// scope_closed marks a segment that runs after the task's scope closed.
// The Plan-Review rows set none, so their fix row keeps its own parent notice.
func decisionSwitchBreaks(_ *testing.T, recipe string, parsed shedbuild.Recipe) []string {
	codeOnly := decisionSwitches{
		escalate:    []string{loomshed.NameCodeBouncer},
		escalated:   []string{loomshed.NameCodeBurlerFix},
		blocking:    []string{loomshed.NameCodeBouncer},
		scopeClosed: []string{loomshed.NameCodeBouncer},
	}
	discussionAndCode := codeOnly
	discussionAndCode.escalate = []string{loomshed.NameCodeBouncer, loomshed.NameDiscussionBouncer}
	discussionAndCode.escalated = []string{loomshed.NameCodeBurlerFix, loomshed.NameDiscussionBurlerFix}
	want := map[string]decisionSwitches{
		shedrun.RecipeTapestry: discussionAndCode,
		shedrun.RecipeArras:    codeOnly,
		shedrun.RecipeDarn:     codeOnly,
		shedrun.RecipeSampler:  codeOnly,
		shedrun.RecipeMotif: {
			escalate:  []string{loomshed.NameDiscussionBouncer},
			escalated: []string{loomshed.NameDiscussionBurlerFix},
		},
		shedrun.RecipeHardener: {
			escalate:  []string{loomshed.NameHardenBouncer},
			escalated: []string{loomshed.NameHardenBurlerFix},
		},
	}[recipe]

	var broken []string
	for key, wantRows := range map[string][]string{
		"escalate_decisions":  want.escalate,
		"decisions_escalated": want.escalated,
		"blocking_escalates":  want.blocking,
		"scope_closed":        want.scopeClosed,
	} {
		var got []string
		for _, row := range parsed.Producers {
			if set, _ := row.Config[key].(bool); set {
				got = append(got, row.Name)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, wantRows) {
			broken = append(broken, fmt.Sprintf("rows with %s = %v; want %v", key, got, wantRows))
		}
	}
	return broken
}

// gateQuiescence is why a gated row may not fork.
// A turn end with an outstanding fork is a wait, so no gate may run while a fork subagent is live.
// A row that breaks this re-opens that decision rather than widening the rule.
const gateQuiescence = "no gate may run while a fork is live"

// gatedForkBreaks returns the rows that could run a gate while a fork subagent is live.
// A gated row is a writer, the Implementer or BurlerFix, and receives no reviewer fan.
// A BurlerFix fixer forks only under the fixer fan its review row recorded, so only it names one while gated.
// No row carries a literal cluster-fan: a fan reaches a row only through the hub config.
func gatedForkBreaks(_ *testing.T, recipe string, parsed shedbuild.Recipe) []string {
	var broken []string
	gatedRows := 0
	for _, row := range parsed.Producers {
		profile, _ := row.Config["profile"].(map[string]any)
		if _, literal := profile["cluster-fan"]; literal {
			broken = append(broken, fmt.Sprintf("row %q carries a literal cluster-fan key", row.Name))
		}
		if gates, _ := row.Config["gates"].([]any); len(gates) == 0 {
			continue
		}
		gatedRows++
		switch row.Engine {
		case "DiscussionWrite", "PlanWrite", "PartsWrite", "PartsPlanWrite", "DarnWrite", "DriftExpect", "DriftVerify", "Describe", "PRRework", "RaddleWrite", "Implementer":
			_, reviewer := row.Config["reviewer_fan_setting"]
			_, fixer := row.Config["fixer_fan_setting"]
			if reviewer || fixer {
				broken = append(broken, fmt.Sprintf("gated row %q names a fan setting: %s", row.Name, gateQuiescence))
			}
		case "BurlerFix":
		default:
			broken = append(broken, fmt.Sprintf("gated row %q has engine %q: %s", row.Name, row.Engine, gateQuiescence))
		}
	}
	// Without a gated row in the main recipe the rule would pass on a renamed key.
	if recipe == shedrun.RecipeTapestry && gatedRows == 0 {
		broken = append(broken, "no row carries a gates list")
	}
	return broken
}

// weaveGateBreaks returns the Implementer rows whose gates are other than the drift entry.
// The guards element is left out: the row takes it out before it builds Weaver, so it never runs at a turn end.
func weaveGateBreaks(_ *testing.T, recipe string, parsed shedbuild.Recipe) []string {
	var broken []string
	implementers := 0
	for _, row := range parsed.Producers {
		if row.Engine != "Implementer" {
			continue
		}
		implementers++
		allGates, _ := row.Config["gates"].([]any)
		var gates []any
		for _, gate := range allGates {
			if fmt.Sprint(gate) != "map[attempts:1 fixer:arras.gate_fixer guards:darn-guards name:guards]" {
				gates = append(gates, gate)
			}
		}
		if len(gates) != 1 || fmt.Sprint(gates[0]) != "map[attempts:3 name:drift]" {
			broken = append(broken, fmt.Sprintf("row %q gates = %v; want the drift entry with 3 attempts: %s", row.Name, allGates, gateQuiescence))
		}
	}
	if recipe == shedrun.RecipeTapestry && implementers == 0 {
		broken = append(broken, "no row has the Implementer engine")
	}
	return broken
}
