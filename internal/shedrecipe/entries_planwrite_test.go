// entries_planwrite_test.go covers planWriteEntry through the Calls it makes.
// The told table is evaluated once and carries the row's gate.
// It reaches the seat runner with the prior-plan amendment on a fresh spawn only, and the commit closure fires.

package shedrecipe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// withPlanTable fills env.PlanTable with a one-lead table writing output and returns the count of times the source was evaluated.
func withPlanTable(env *Env, output string) *int {
	evaluations := 0
	env.PlanTable = func() (seatengine.Table, error) {
		evaluations++
		return seatengine.Table{
			RolePrefix: "plan",
			Segment:    segmentcolor.Plan,
			Seats:      []seatengine.Seat{{Stencil: "loom-template-plan", Outputs: []string{output}}},
		}, nil
	}
	return &evaluations
}

// TestPlanWriteEntry_CallDone drives the happy-path producer's Call once against a done lead.
// It asserts the told table was evaluated once and reached the seat runner with the row's gate, the returned OutputPointer.Path is the lead's first output, and the injected commit closure fired exactly once.
// env.AnchorPath from newTestEnv is a real directory that contains no plan directory, so the rotation is a legitimate absent-directory no-op here.
func TestPlanWriteEntry_CallDone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	env := newTestEnv(t)
	output := filepath.Join(env.AnchorPath, "00-overview.md")
	evaluations := withPlanTable(&env, output)
	commitCalls := 0
	env.CommitPlan = func() error {
		commitCalls++
		return nil
	}
	fake := &shedfake.SeatRunner{Results: []seatengine.Result{leadDoneResult(output)}}
	env.Seats = fake

	producer, err := planWriteEntry(RowIdentity{Name: "Row"}, gatesCfg("plan", 2), env)
	if err != nil {
		t.Fatalf("planWriteEntry() error = %v; want nil", err)
	}
	pointer := shedfake.RequireOutcome(t, producer, shedengine.Done)

	if *evaluations != 1 {
		t.Errorf("table source evaluated %d times; want 1", *evaluations)
	}
	if len(fake.GotTables) != 1 {
		t.Fatalf("seat runner saw %d tables; want 1", len(fake.GotTables))
	}
	gate := fake.GotTables[0].Gate
	if len(gate) != 1 || gate[0].Name != "plan" || gate[0].Attempts != 2 || gate[0].Forked == nil {
		t.Errorf("table gate = %+v; want one \"plan\" entry with 2 attempts and the lens-review closure", gate)
	}
	if pointer.Path != output {
		t.Errorf("Call() OutputPointer.Path = %q; want the lead's first output %q", pointer.Path, output)
	}
	if commitCalls != 1 {
		t.Errorf("commit closure invoked %d times; want exactly 1", commitCalls)
	}

	// An exhausted gate's reason names the row's findings file, so an entry that drops the chain fails here.
	withGateFindingsFile(&env, t.TempDir())
	env.Seats = &shedfake.SeatRunner{Results: []seatengine.Result{failedGateResult(output)}}
	producer, err = planWriteEntry(RowIdentity{Name: "Row"}, Config{}, env)
	if err != nil {
		t.Fatalf("planWriteEntry() error = %v; want nil", err)
	}
	stuck := shedfake.RequireOutcome(t, producer, shedengine.Stuck)
	requireNamesFindingsFile(t, env, "Row", stuck.Reason)
}

// TestPlanWriteEntry_CallAppendsPriorPlanBlock seeds a stale plan file under env.AnchorPath and a minimal prior-plan stencil into env.StencilsDir.
// A fresh spawn archives the stale plan and hands the seat runner a table whose Amendment is the rendered block;
// a live lead resumes with the stale plan left in place, no table run, and a table that carries no amendment.
func TestPlanWriteEntry_CallAppendsPriorPlanBlock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	seedStalePlan := func(t *testing.T) (env Env, planDir string, archived *[]string) {
		t.Helper()
		env = newTestEnv(t)
		writeStencil(t, env.StencilsDir, "loom-template-prior-plan", "PRIOR {{.archive_dir}}\n{{.moved_files}}\n")
		planDir = planparser.PlanDir(env.AnchorPath)
		if err := os.MkdirAll(planDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", planDir, err)
		}
		if err := os.WriteFile(filepath.Join(planDir, "00-overview.md"), []byte("stale"), 0o644); err != nil {
			t.Fatalf("write stale plan: %v", err)
		}
		withPlanTable(&env, filepath.Join(planDir, "00-overview.md"))
		env.CommitPlan = func() error { return nil }
		archived = new([]string)
		env.Rework.ArchiveRunRecord = func(dest string) error {
			*archived = append(*archived, dest)
			return nil
		}
		return env, planDir, archived
	}

	t.Run("FreshSpawnCarriesTheBlockAsAmendment", func(t *testing.T) {
		t.Parallel()
		env, planDir, archived := seedStalePlan(t)
		fake := &shedfake.SeatRunner{Results: []seatengine.Result{leadDoneResult(filepath.Join(planDir, "00-overview.md"))}}
		env.Seats = fake

		producer, err := planWriteEntry(RowIdentity{Name: "Row"}, Config{}, env)
		if err != nil {
			t.Fatalf("planWriteEntry() error = %v; want nil", err)
		}
		if _, _, err := producer.Call(context.Background()); err != nil {
			t.Fatalf("Call() error = %v; want nil", err)
		}

		if len(fake.GotTables) != 1 {
			t.Fatalf("seat runner saw %d tables; want 1", len(fake.GotTables))
		}
		if len(*archived) != 1 || filepath.Base((*archived)[0]) != "weaver" || filepath.Dir(filepath.Dir((*archived)[0])) != planDir {
			t.Errorf("ArchiveRunRecord calls = %v; want one call into an archive directory's weaver subdirectory under %s", *archived, planDir)
		}
		amendment := fake.GotTables[0].Amendment
		if !strings.HasPrefix(amendment, "\n") {
			t.Errorf("amendment = %q; want it to start with a blank line", amendment)
		}
		for _, want := range []string{"PRIOR " + planDir, "`00-overview.md`"} {
			if !strings.Contains(amendment, want) {
				t.Errorf("amendment = %q; want it to contain %q", amendment, want)
			}
		}
	})

	t.Run("LiveLeadResumesWithoutRotatingOrAmending", func(t *testing.T) {
		t.Parallel()
		env, planDir, archived := seedStalePlan(t)
		output := filepath.Join(planDir, "00-overview.md")
		fake := &shedfake.SeatRunner{
			LiveTables:    []seatengine.LiveTable{{Chair: liveSeatLead}},
			ResumeResults: []seatengine.Result{leadDoneResult(output)},
		}
		env.Seats = fake

		producer, err := planWriteEntry(RowIdentity{Name: "Row"}, Config{}, env)
		if err != nil {
			t.Fatalf("planWriteEntry() error = %v; want nil", err)
		}
		if _, _, err := producer.Call(context.Background()); err != nil {
			t.Fatalf("Call() error = %v; want nil", err)
		}

		if got, err := os.ReadFile(output); err != nil || string(got) != "stale" {
			t.Errorf("plan overview = %q, %v; want the stale file left in place", got, err)
		}
		if len(*archived) != 0 {
			t.Errorf("ArchiveRunRecord calls = %v; want none for a resume", *archived)
		}
		if len(fake.GotTables) != 0 {
			t.Errorf("seat runner ran %d tables; want none for a resume", len(fake.GotTables))
		}
		if len(fake.GotResumeTables) != 1 || fake.GotResumeTables[0].Amendment != "" {
			t.Errorf("resumed tables = %+v; want one carrying no amendment", fake.GotResumeTables)
		}
	})
}

// TestPlanWriteEntry_GateConfig covers what the "plan" entry of the "gates" key is handed from the Env.
func TestPlanWriteEntry_GateConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("PlanWriteForkedGateChecksSymbolRenamesAgainstTheEnvsRenameTools", func(t *testing.T) {
		for _, tt := range []struct {
			name  string
			tools []string
			want  bool
		}{
			{"no rename tool", nil, true},
			{"a rename tool", []string{"gopls rename"}, false},
		} {
			t.Run(tt.name, func(t *testing.T) {
				env := newTestEnv(t)
				env.PlanIndex = noFindingsPlanIndex{}
				env.RenameTools = tt.tools
				plankit.Write(t, planparser.PlanDir(env.AnchorPath), symbolRenamePlan())

				gateSpec, err := planWriteGateSpec(gatesCfg("plan", 3), env)
				if err != nil {
					t.Fatalf("planWriteGateSpec() error = %v; want nil", err)
				}
				result, err := gateSpec[0].Forked()
				if err != nil {
					t.Fatalf("Forked() error = %v; want nil", err)
				}
				if got := strings.Contains(result.Findings, "rename-tool-missing"); got != tt.want {
					t.Errorf("Forked() = %+v; want rename-tool-missing: %v", result, tt.want)
				}
			})
		}
	})

	t.Run("PlanWriteGateChecksCreatedTestFilesAgainstTheEnvsTierTags", func(t *testing.T) {
		for _, tt := range []struct {
			name string
			tags []string
			want bool
		}{
			{"no tier tags", nil, false},
			{"tier tags", []string{"tier0", "tier1"}, true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				env := newTestEnv(t)
				env.PlanIndex = noFindingsPlanIndex{}
				env.TierTags = tt.tags
				plankit.Write(t, planparser.PlanDir(env.AnchorPath), plankit.Plan{
					Approved: true,
					Language: "go",
					Framing:  "Framing.",
					Cards: []plankit.Card{{
						Number:  1,
						Slug:    "first-card",
						Summary: "placeholder",
						Groups:  []plankit.Group{{Label: "Create", Targets: []string{"internal/x/new_test.go"}}},
						Intent:  "placeholder.",
					}},
				})

				gateSpec, err := planWriteGateSpec(gatesCfg("plan", 3), env)
				if err != nil {
					t.Fatalf("planWriteGateSpec() error = %v; want nil", err)
				}
				result, err := gateSpec[0].Gate()
				if err != nil {
					t.Fatalf("Gate() error = %v; want nil", err)
				}
				if got := strings.Contains(result.Findings, "test-tier-unstated"); got != tt.want {
					t.Errorf("Gate() = %+v; want test-tier-unstated: %v", result, tt.want)
				}
			})
		}
	})

	t.Run("PlanWriteGateChecksATouchedMarkedStructAgainstTheWorktreesSeamTests", func(t *testing.T) {
		env := newTestEnv(t)
		env.PlanIndex = noFindingsPlanIndex{}
		plankit.WriteTree(t, env.WorktreeRoot, map[string]string{
			"internal/s/s.go":      "package s\n\ntype Deps struct{}\n",
			"internal/c/c_test.go": "package c\n\nimport \"testing\"\n\n//lym:seam internal/s#Deps\nfunc TestDeps(t *testing.T) {}\n",
		})
		plankit.Write(t, planparser.PlanDir(env.AnchorPath), plankit.Plan{
			Approved: true,
			Language: "go",
			Framing:  "Framing.",
			Cards: []plankit.Card{{
				Number:        1,
				Slug:          "first-card",
				Summary:       "placeholder",
				Groups:        []plankit.Group{{Label: "Edit", Targets: []string{"internal/s#Deps"}}},
				Intent:        "placeholder.",
				ImpactSummary: "Touches the struct.",
			}},
		})

		gateSpec, err := planWriteGateSpec(gatesCfg("plan", 3), env)
		if err != nil {
			t.Fatalf("planWriteGateSpec() error = %v; want nil", err)
		}
		result, err := gateSpec[0].Gate()
		if err != nil {
			t.Fatalf("Gate() error = %v; want nil", err)
		}
		if result.Passed || !strings.Contains(result.Findings, "seam-test-unlisted") {
			t.Errorf("Gate() = %+v; want a failure naming seam-test-unlisted", result)
		}
	})

	t.Run("PlanWriteFixerRequestCarriesTheForkedClosureAndTheLensesSetting", func(t *testing.T) {
		for _, tt := range []struct {
			name   string
			lenses string
			want   bool
		}{
			{"no lenses", "", false},
			{"lenses", "twill-plan", true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				env := newTestEnv(t)
				env.Setting = fakeSetting(map[string]any{"arras.plan.gate_fixer": "opus", "arras.plan.lenses": tt.lenses})
				calls := recordGateFixer(&env)
				cfg := Config{"gates": []any{map[string]any{"name": "plan", "attempts": 3, "fixer": "arras.plan.gate_fixer"}}}
				if _, err := planWriteEntry(RowIdentity{Name: "Row"}, cfg, env); err != nil {
					t.Fatalf("planWriteEntry() error = %v; want nil", err)
				}
				if len(*calls) != 1 {
					t.Fatalf("GateFixer called %d times; want 1", len(*calls))
				}
				req := (*calls)[0]
				if req.Row != "Row" || req.Entry != "plan" || req.Model.Alias != "opus" {
					t.Errorf("request = row %q, entry %q, model %+v; want row Row, entry plan, alias opus", req.Row, req.Entry, req.Model)
				}
				if len(req.Spec) != 1 || req.Spec[0].Forked == nil {
					t.Errorf("request Spec = %+v; want the plan entry carrying its Forked closure", req.Spec)
				}
				if req.Forked != tt.want {
					t.Errorf("request Forked = %v; want %v", req.Forked, tt.want)
				}
				if req.SkipForked == nil {
					t.Errorf("request SkipForked = nil; want it set")
				}
			})
		}
	})

	t.Run("PlanWriteSetsForkedOnItsPlanEntry", func(t *testing.T) {
		env := newTestEnv(t)
		env.PlanIndex = noFindingsPlanIndex{}
		plankit.Write(t, planparser.PlanDir(env.AnchorPath), plankit.Plan{
			Approved: true,
			Language: "none",
			Framing:  "Framing.",
			Cards: []plankit.Card{{
				Number:  1,
				Slug:    "first-card",
				Summary: "placeholder",
				Groups:  []plankit.Group{{Label: "Create", Targets: []string{"internal/x/new.go"}}},
				Intent:  "placeholder.",
			}},
		})

		gateSpec, err := planWriteGateSpec(gatesCfg("plan", 3), env)
		if err != nil {
			t.Fatalf("planWriteGateSpec() error = %v; want nil", err)
		}
		if len(gateSpec) != 1 || gateSpec[0].Gate == nil || gateSpec[0].Forked == nil {
			t.Fatalf("planWriteGateSpec() = %+v; want one entry carrying Gate and Forked", gateSpec)
		}

		result, err := gateSpec[0].Gate()
		if err != nil || !result.Passed {
			t.Fatalf("Gate() = %+v, %v; want a pass for a plan the plain plan gate accepts", result, err)
		}
		result, err = gateSpec[0].Forked()
		if err != nil {
			t.Fatalf("Forked() error = %v; want nil", err)
		}
		if result.Passed || !strings.Contains(result.Findings, "lens-review-missing") {
			t.Errorf("Forked() = %+v; want a failure naming lens-review-missing, proving the lens-review closure", result)
		}
	})
}
