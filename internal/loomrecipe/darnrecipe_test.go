// darnrecipe_test.go covers New and Routing over the darn recipe: the PR-Review and Code-Review routing through Describe,
// the perch shared with loom's recipe bar its answer key, the verify budget on both verify-gated rows,
// and the review budget on the perch, with the refusal of a budget out of range.

package loomrecipe

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/contracts/recipes"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDarnPerch_SharesLoomsPerchBarTheAnswerKey(t *testing.T) {
	tiergate.Require(t, 0)
	rowsOf := func(name string) map[string]shedbuild.Row {
		t.Helper()
		recipe, err := parseEmbeddedRecipe(name)
		if err != nil {
			t.Fatalf("parseEmbeddedRecipe(%s) error = %v; want nil", name, err)
		}
		rows := map[string]shedbuild.Row{}
		for _, row := range recipe.Producers {
			rows[row.Name] = row
		}
		return rows
	}
	darn, loom := rowsOf(shedrun.RecipeDarn), rowsOf(shedrun.RecipeTapestry)
	profileOf := func(row shedbuild.Row) map[string]any {
		profile, _ := row.Config["profile"].(map[string]any)
		return profile
	}

	shared := []string{"run_subdir", "subject", "role_prefix", "reviewer_fan_setting", "fixer_fan_setting", "auto_accept_setting", "rubric_stencil", "carry_over", "review_row"}
	for _, name := range []string{loomshed.NameCodeBouncer, loomshed.NameCodeBurlerReview, loomshed.NameCodeBurlerFix} {
		darnRow, loomRow := darn[name], loom[name]
		if darnRow.Segment != loomRow.Segment || darnRow.Engine != loomRow.Engine || darnRow.OnStuck != loomRow.OnStuck {
			t.Errorf("darn %s segment/engine/on_stuck = %q/%q/%q; want loom's %q/%q/%q", name, darnRow.Segment, darnRow.Engine, darnRow.OnStuck, loomRow.Segment, loomRow.Engine, loomRow.OnStuck)
		}
		for _, key := range shared {
			if !reflect.DeepEqual(darnRow.Config[key], loomRow.Config[key]) {
				t.Errorf("darn %s config %s = %v; want loom's %v", name, key, darnRow.Config[key], loomRow.Config[key])
			}
		}
		for _, key := range []string{"rubric_stencil", "fix-scope", "tool-use", "language-skills"} {
			if got, want := profileOf(darnRow)[key], profileOf(loomRow)[key]; !reflect.DeepEqual(got, want) {
				t.Errorf("darn %s profile %s = %v; want loom's %v", name, key, got, want)
			}
		}
	}

	answerKey := []any{"_lym/discussion/decision-record.md"}
	if got := darn[loomshed.NameCodeBouncer].Config["artifact_paths"]; !reflect.DeepEqual(got, answerKey) {
		t.Errorf("darn Code-Bouncer artifact_paths = %v; want %v", got, answerKey)
	}
	fasit, _ := profileOf(darn[loomshed.NameCodeBurlerReview])["fasit"].(map[string]any)
	if got := fasit["paths"]; !reflect.DeepEqual(got, answerKey) {
		t.Errorf("darn Code-Burler-Review fasit paths = %v; want %v", got, answerKey)
	}
	// The instructions read the decision record as the task's scope, with its added entries as amendments.
	instructions, _ := fasit["instructions"].(string)
	for _, want := range []string{"Added after Discussion", "## Goal"} {
		if !strings.Contains(instructions, want) {
			t.Errorf("darn Code-Burler-Review fasit instructions lack %q; got %q", want, instructions)
		}
	}
}

func TestNewDarn_Routing(t *testing.T) {
	tiergate.Require(t, 0)
	// build builds the darn recipe with the darn switch named on set to true, and none when it is empty.
	build := func(t *testing.T, reviewBudget int, on string) map[string]shedengine.ProducerDef {
		t.Helper()
		env, paths := testEnv(t)
		setCodeBudget(&env, reviewBudget)
		env.Setting = func(module, key string) (any, error) {
			if module == "darn" && key == on {
				return true, nil
			}
			return envkit.TemplateSetting(module, key)
		}
		shed, err := New(shedrun.RecipeDarn, env, paths)
		if err != nil {
			t.Fatalf("New() error = %v; want nil", err)
		}
		rows := map[string]shedengine.ProducerDef{}
		for _, p := range shed.Producers {
			rows[p.Name] = p
		}
		return rows
	}

	t.Run("Drift-Baseline follows Preflight and Drift-Await follows it, Drift-Expect follows Drift-Await, Darn-Write follows Drift-Expect, Drift-Verify and the perch follow Darn-Write, and Finalize declares no reroute", func(t *testing.T) {
		rows := build(t, 4, "")
		if preflight := rows[loomshed.NamePreflight]; preflight.OnDone != loomshed.NameRecordWrite {
			t.Errorf("Preflight OnDone = %q; want %q", preflight.OnDone, loomshed.NameRecordWrite)
		}
		if record := rows[loomshed.NameRecordWrite]; record.OnDone != loomshed.NameDriftBaseline || record.OnStuck != "" || record.Segment != "" {
			t.Errorf("Record-Write OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", record.OnDone, record.OnStuck, record.Segment, loomshed.NameDriftBaseline)
		}
		if baseline := rows[loomshed.NameDriftBaseline]; baseline.OnDone != loomshed.NameDriftAwait || baseline.OnStuck != "" || baseline.Segment != "" {
			t.Errorf("Drift-Baseline OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", baseline.OnDone, baseline.OnStuck, baseline.Segment, loomshed.NameDriftAwait)
		}
		if await := rows[loomshed.NameDriftAwait]; await.OnDone != loomshed.NameDriftExpect || await.OnStuck != "" || await.Segment != "" {
			t.Errorf("Drift-Await OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", await.OnDone, await.OnStuck, await.Segment, loomshed.NameDriftExpect)
		}
		if expect := rows[loomshed.NameDriftExpect]; expect.OnDone != loomshed.NameDarnWrite || expect.OnStuck != "" || expect.Segment != "" {
			t.Errorf("Drift-Expect OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", expect.OnDone, expect.OnStuck, expect.Segment, loomshed.NameDarnWrite)
		}
		darn := rows[loomshed.NameDarnWrite]
		if darn.OnDone != loomshed.NameDriftVerify || darn.OnStuck != "" || darn.OnReroute != loomshed.NameDriftExpect || darn.Segment != "" {
			t.Errorf("Darn-Write OnDone/OnStuck/OnReroute/Segment = %q/%q/%q/%q; want %q/empty/%q/empty", darn.OnDone, darn.OnStuck, darn.OnReroute, darn.Segment, loomshed.NameDriftVerify, loomshed.NameDriftExpect)
		}
		if verify := rows[loomshed.NameDriftVerify]; verify.OnDone != loomshed.NameCodeBouncer || verify.OnStuck != "" || verify.Segment != "" {
			t.Errorf("Drift-Verify OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", verify.OnDone, verify.OnStuck, verify.Segment, loomshed.NameCodeBouncer)
		}
		bouncer, review, fix := rows[loomshed.NameCodeBouncer], rows[loomshed.NameCodeBurlerReview], rows[loomshed.NameCodeBurlerFix]
		if bouncer.OnDone != loomshed.NameDriftRecheck || bouncer.OnStuck != loomshed.NameCodeBurlerReview || review.OnStuck != loomshed.NameCodeBurlerFix || fix.OnStuck != loomshed.NameCodeBouncer {
			t.Errorf("Code-Bouncer OnDone/OnStuck = %q/%q, review OnStuck = %q, fix OnStuck = %q; want %q/%q, %q, %q", bouncer.OnDone, bouncer.OnStuck, review.OnStuck, fix.OnStuck, loomshed.NameDriftRecheck, loomshed.NameCodeBurlerReview, loomshed.NameCodeBurlerFix, loomshed.NameCodeBouncer)
		}
		if recheck := rows[loomshed.NameDriftRecheck]; recheck.OnDone != loomshed.NameLostChecks || recheck.OnStuck != "" || recheck.Segment != "" {
			t.Errorf("Drift-Recheck OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", recheck.OnDone, recheck.OnStuck, recheck.Segment, loomshed.NameLostChecks)
		}
		if lost := rows[loomshed.NameLostChecks]; lost.OnDone != loomshed.NameDescribe || lost.OnStuck != "" || lost.Segment != "" {
			t.Errorf("Lost-Checks OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", lost.OnDone, lost.OnStuck, lost.Segment, loomshed.NameDescribe)
		}
		describe := rows[loomshed.NameDescribe]
		if describe.OnDone != loomshed.NameDossierFile || describe.OnStuck != "" {
			t.Errorf("Describe OnDone/OnStuck = %q/%q; want %q/empty", describe.OnDone, describe.OnStuck, loomshed.NameDossierFile)
		}
		if dossier := rows[loomshed.NameDossierFile]; dossier.OnDone != loomshed.NameNoChangeCheck || dossier.OnStuck != "" || dossier.Segment != "" {
			t.Errorf("Dossier-File OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", dossier.OnDone, dossier.OnStuck, dossier.Segment, loomshed.NameNoChangeCheck)
		}
		if check := rows[loomshed.NameNoChangeCheck]; check.OnDone != loomshed.NamePRReview || check.OnStuck != "" || check.Segment != "" {
			t.Errorf("No-Change-Check OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", check.OnDone, check.OnStuck, check.Segment, loomshed.NamePRReview)
		}
		for on, wantHolds := range map[string]map[string]bool{
			"":          {loomshed.NameDossierFile: false, loomshed.NameNoChangeCheck: false, loomshed.NamePRReview: true, loomshed.NameFinalize: true},
			"dossier":   {loomshed.NameDossierFile: true, loomshed.NameNoChangeCheck: false, loomshed.NamePRReview: false, loomshed.NameFinalize: false},
			"no_change": {loomshed.NameDossierFile: false, loomshed.NameNoChangeCheck: true, loomshed.NamePRReview: true, loomshed.NameFinalize: true},
		} {
			gated := build(t, 4, on)
			for name, want := range wantHolds {
				if gated[name].EntryGate == nil {
					t.Fatalf("%s EntryGate = nil; want a gate on a darn switch", name)
				}
				if holds, _, err := gated[name].EntryGate(); err != nil || holds != want {
					t.Errorf("%s EntryGate() with the darn switch %q on = %v, %v; want %v, nil", name, on, holds, err, want)
				}
			}
		}
		if describe.EntryGate == nil {
			t.Fatal("Describe EntryGate = nil; want a gate on the Code-Review budget")
		}
		if holds, _, err := describe.EntryGate(); err != nil || !holds {
			t.Errorf("Describe EntryGate() with a review budget of 4 = %v, %v; want true, nil", holds, err)
		}
		if prReview := rows[loomshed.NamePRReview]; prReview.OnDone != loomshed.NameFinalize || prReview.OnStuck != "" || prReview.Segment != "" {
			t.Errorf("PR-Review OnDone/OnStuck/Segment = %q/%q/%q; want %q/empty/empty", prReview.OnDone, prReview.OnStuck, prReview.Segment, loomshed.NameFinalize)
		}
		if finalize := rows[loomshed.NameFinalize]; finalize.OnReroute != "" || finalize.OnDone != "" || finalize.OnStuck != "" {
			t.Errorf("Finalize OnDone/OnStuck/OnReroute = %q/%q/%q; want all empty, so its Done ends the run", finalize.OnDone, finalize.OnStuck, finalize.OnReroute)
		}
		if bouncer.Segment != codeReviewSegment || review.Segment != bouncer.Segment || fix.Segment != bouncer.Segment {
			t.Errorf("segments Code-Bouncer/review/fix = %q/%q/%q; want all %s", bouncer.Segment, review.Segment, fix.Segment, codeReviewSegment)
		}
		if bouncer.MaxBounces != 4 || review.MaxBounces != 4 || fix.MaxBounces != 4 {
			t.Errorf("MaxBounces Code-Bouncer/review/fix = %d/%d/%d; want 4/4/4", bouncer.MaxBounces, review.MaxBounces, fix.MaxBounces)
		}
	})

	t.Run("on_done from Record-Write walks Drift-Baseline, Drift-Await, Drift-Expect and Darn-Write, the route a goto back to Record-Write takes", func(t *testing.T) {
		rows := build(t, 4, "")
		row := loomshed.NameRecordWrite
		for _, want := range []string{loomshed.NameDriftBaseline, loomshed.NameDriftAwait, loomshed.NameDriftExpect, loomshed.NameDarnWrite} {
			row = rows[row].OnDone
			if row != want {
				t.Fatalf("on_done walk from Record-Write reached %q; want %q", row, want)
			}
		}
	})

	t.Run("New refuses the batten recipe naming lym batten", func(t *testing.T) {
		env, paths := testEnv(t)
		_, err := New(shedrun.RecipeBatten, env, paths)
		if err == nil || !strings.Contains(err.Error(), "lym batten") {
			t.Errorf("New(batten) error = %v; want a refusal naming lym batten", err)
		}
	})

	t.Run("a review budget of 0 keeps every edge and gates Describe off", func(t *testing.T) {
		rows := build(t, 0, "")
		if got := rows[loomshed.NameDriftVerify].OnDone; got != loomshed.NameCodeBouncer {
			t.Errorf("Drift-Verify OnDone = %q; want %q", got, loomshed.NameCodeBouncer)
		}
		describe := rows[loomshed.NameDescribe]
		if describe.EntryGate == nil {
			t.Fatal("Describe EntryGate = nil; want a gate on the Code-Review budget")
		}
		if holds, _, err := describe.EntryGate(); err != nil || holds {
			t.Errorf("Describe EntryGate() with a review budget of 0 = %v, %v; want false, nil", holds, err)
		}
	})

	t.Run("a review budget below 0 is refused with the way forward before any row builds", func(t *testing.T) {
		env, paths := testEnv(t)
		env.Segments[codeReviewSegment] = shedrecipe.SegmentSettings{MaxBounces: -1, MaxBouncesKey: "code.max_bounces", ConfigFile: "loom.yaml"}
		env.Landing.OpenFabric = nil
		shed, err := New(shedrun.RecipeDarn, env, paths)
		if err == nil || shed != nil {
			t.Fatalf("New() = %v, %v; want nil and an error", shed, err)
		}
		want := `loomrecipe: bounce budget of review segment "Code-Review" = -1 from code.max_bounces in loom.yaml; want 0 or more; way forward: set code.max_bounces in loom.yaml`
		if err.Error() != want {
			t.Errorf("New() error = %q; want %q", err.Error(), want)
		}
	})

	t.Run("a missing Code-Review segment is refused before any row builds", func(t *testing.T) {
		env, paths := testEnv(t)
		delete(env.Segments, codeReviewSegment)
		env.Landing.OpenFabric = nil
		shed, err := New(shedrun.RecipeDarn, env, paths)
		if err == nil || shed != nil {
			t.Fatalf("New() = %v, %v; want nil and an error", shed, err)
		}
		for _, want := range []string{codeReviewSegment, loomSegmentTableWayForward} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("New() error = %q; want it to contain %q", err, want)
			}
		}
	})

	t.Run("a diverging status path is refused first", func(t *testing.T) {
		env, paths := testEnv(t)
		paths.StatusPath += ".other"
		if _, err := New(shedrun.RecipeDarn, env, paths); err == nil || !strings.Contains(err.Error(), "StatusPath") {
			t.Errorf("New() error = %v; want it to name StatusPath", err)
		}
	})
}

func TestDarnVerifyBudget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("stamped onto the verify gates of Darn-Write and Code-Burler-Fix only", func(t *testing.T) {
		recipe, err := shedbuild.Parse(recipes.DarnRecipe)
		if err != nil {
			t.Fatalf("shedbuild.Parse() error = %v; want nil", err)
		}
		gatedRows := verifyGatedRows(recipe)
		if want := []string{loomshed.NameDarnWrite, loomshed.NameCodeBurlerFix}; !reflect.DeepEqual(gatedRows, want) {
			t.Fatalf("verifyGatedRows() = %v; want %v", gatedRows, want)
		}
		for _, row := range gatedRows {
			if err := applyVerifyAttempts(&recipe, row, 7); err != nil {
				t.Fatalf("applyVerifyAttempts(%q) error = %v; want nil", row, err)
			}
		}
		want := map[string]map[any]any{
			loomshed.NameDarnWrite:     {"clean": 3, "verify": 7, "red-first": 3, "drift": 3, "description": 3, "followup": 3},
			loomshed.NameCodeBurlerFix: {"clean": 3, "verify": 7},
			loomshed.NameDescribe:      {"clean": 3, "description": 3, "followup": 3},
		}
		for _, row := range recipe.Producers {
			gates, _ := row.Config["gates"].([]any)
			got := map[any]any{}
			for _, g := range gates {
				entry := g.(map[string]any)
				got[entry["name"]] = entry["attempts"]
			}
			if wantGates, ok := want[row.Name]; ok && !reflect.DeepEqual(got, wantGates) {
				t.Errorf("%s gates attempts = %v; want %v", row.Name, got, wantGates)
			}
		}
	})

	t.Run("on the sampler recipe only Code-Burler-Fix is stamped and Describe keeps its gates", func(t *testing.T) {
		recipe, err := shedbuild.Parse(recipes.SamplerRecipe)
		if err != nil {
			t.Fatalf("shedbuild.Parse() error = %v; want nil", err)
		}
		gatedRows := verifyGatedRows(recipe)
		if want := []string{loomshed.NameCodeBurlerFix}; !reflect.DeepEqual(gatedRows, want) {
			t.Fatalf("verifyGatedRows() = %v; want %v", gatedRows, want)
		}
		for _, row := range gatedRows {
			if err := applyVerifyAttempts(&recipe, row, 7); err != nil {
				t.Fatalf("applyVerifyAttempts(%q) error = %v; want nil", row, err)
			}
		}
		want := map[string]map[any]any{
			loomshed.NameCodeBurlerFix: {"clean": 3, "verify": 7},
			loomshed.NameDescribe:      {"clean": 3, "description": 3, "followup": 3},
		}
		for _, row := range recipe.Producers {
			gates, _ := row.Config["gates"].([]any)
			got := map[any]any{}
			for _, g := range gates {
				entry := g.(map[string]any)
				got[entry["name"]] = entry["attempts"]
			}
			if wantGates, ok := want[row.Name]; ok && !reflect.DeepEqual(got, wantGates) {
				t.Errorf("%s gates attempts = %v; want %v", row.Name, got, wantGates)
			}
		}
	})

	t.Run("on the tapestry recipe Code-Burler-Fix runs the clean gate before verify", func(t *testing.T) {
		recipe, err := parseEmbeddedRecipe(shedrun.RecipeTapestry)
		if err != nil {
			t.Fatalf("parseEmbeddedRecipe(tapestry) error = %v; want nil", err)
		}
		var names []any
		for _, row := range recipe.Producers {
			if row.Name != loomshed.NameCodeBurlerFix {
				continue
			}
			gates, _ := row.Config["gates"].([]any)
			for _, g := range gates {
				names = append(names, g.(map[string]any)["name"])
			}
		}
		if want := []any{"clean", "verify"}; !reflect.DeepEqual(names, want) {
			t.Errorf("tapestry Code-Burler-Fix gate names = %v; want %v", names, want)
		}
	})

	t.Run("every recipe's Describe row runs the clean, the description and the followup gate, in that order", func(t *testing.T) {
		describeRows := 0
		for _, name := range shedrun.RecipeNames() {
			recipe, err := parseEmbeddedRecipe(name)
			if err != nil {
				t.Fatalf("parseEmbeddedRecipe(%q) error = %v; want nil", name, err)
			}
			for _, row := range recipe.Producers {
				if row.Engine != "Describe" {
					continue
				}
				describeRows++
				gates, _ := row.Config["gates"].([]any)
				var names []any
				for _, g := range gates {
					names = append(names, g.(map[string]any)["name"])
				}
				if want := []any{"clean", "description", "followup"}; !reflect.DeepEqual(names, want) {
					t.Errorf("%s recipe %s gate names = %v; want %v", name, row.Name, names, want)
				}
			}
		}
		if describeRows == 0 {
			t.Error("no recipe has a Describe row; want at least one")
		}
	})

	t.Run("a missing row or gate entry is an error", func(t *testing.T) {
		recipe, err := shedbuild.Parse(recipes.DarnRecipe)
		if err != nil {
			t.Fatalf("shedbuild.Parse() error = %v; want nil", err)
		}
		if err := applyVerifyAttempts(&recipe, "No-Such-Row", 2); err == nil {
			t.Error("applyVerifyAttempts() on a missing row: error = nil; want non-nil")
		}
		if err := applyVerifyAttempts(&recipe, loomshed.NameFinalize, 2); err == nil {
			t.Error("applyVerifyAttempts() on a row with no gates: error = nil; want non-nil")
		}
	})

	t.Run("a budget below 1 is refused with the way forward before any row builds", func(t *testing.T) {
		env, paths := testEnv(t)
		env.DarnVerifyAttempts = 0
		env.Landing.OpenFabric = nil
		shed, err := New(shedrun.RecipeDarn, env, paths)
		if err == nil || shed != nil {
			t.Fatalf("New() = %v, %v; want nil and an error", shed, err)
		}
		want := `loomrecipe: darn.verify_attempts = 0; want at least 1; way forward: run "lym config darn --set verify_attempts=<n>" from the prime, then "lym loom resume"`
		if err.Error() != want {
			t.Errorf("New() error = %q; want %q", err.Error(), want)
		}
	})
}

func TestDarnRouting(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("rows and the review budget on the perch", func(t *testing.T) {
		routing, err := Routing(shedrun.RecipeDarn, map[string]int{codeReviewSegment: 2})
		if err != nil {
			t.Fatalf("Routing() error = %v; want nil", err)
		}
		var names []string
		budgets := map[string]int{}
		for _, p := range routing.Producers {
			names = append(names, p.Name)
			budgets[p.Name] = p.MaxBounces
		}
		var want []string
		for _, row := range wantDarnProducerTable {
			want = append(want, row.name)
		}
		if !reflect.DeepEqual(names, want) {
			t.Errorf("Routing() rows = %v; want %v", names, want)
		}
		for _, row := range []string{loomshed.NameCodeBouncer, loomshed.NameCodeBurlerReview, loomshed.NameCodeBurlerFix} {
			if budgets[row] != 2 {
				t.Errorf("Routing() MaxBounces %s = %d; want 2", row, budgets[row])
			}
		}
	})

	t.Run("a review budget of 0 keeps every edge and applies the budget to the perch rows", func(t *testing.T) {
		routing, err := Routing(shedrun.RecipeDarn, map[string]int{codeReviewSegment: 0})
		if err != nil {
			t.Fatalf("Routing() error = %v; want nil", err)
		}
		for _, p := range routing.Producers {
			if p.Name == loomshed.NameDriftVerify && p.OnDone != loomshed.NameCodeBouncer {
				t.Errorf("Drift-Verify OnDone = %q; want %q", p.OnDone, loomshed.NameCodeBouncer)
			}
			if p.Segment == codeReviewSegment && p.MaxBounces != 0 {
				t.Errorf("%s MaxBounces = %d; want the budget 0", p.Name, p.MaxBounces)
			}
		}
	})

	t.Run("a review budget below 0 is refused naming the segment", func(t *testing.T) {
		_, err := Routing(shedrun.RecipeDarn, map[string]int{codeReviewSegment: -1})
		if err == nil {
			t.Fatal("Routing() with a negative entry error = nil; want non-nil")
		}
		for _, want := range []string{codeReviewSegment, "loom.yaml"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Routing() error = %q; want it to contain %q", err, want)
			}
		}
	})

	t.Run("a map lacking Code-Review is refused", func(t *testing.T) {
		_, err := Routing(shedrun.RecipeDarn, map[string]int{})
		if err == nil {
			t.Fatal("Routing() without a Code-Review entry error = nil; want non-nil")
		}
		for _, want := range []string{codeReviewSegment, loomSegmentTableWayForward} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Routing() error = %q; want it to contain %q", err, want)
			}
		}
	})
}
