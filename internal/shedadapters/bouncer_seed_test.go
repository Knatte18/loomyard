// bouncer_seed_test.go covers Bouncer.Call's seed call, seed-side harvest and the re-bounce mode.
// The judge, replay, degradation, pointer-discipline, and stale-output scenarios live in the other bouncer test files.

package shedadapters

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBouncer_SeedCall_HappyPath also pins the spec the seed passes the shuttle.
// The spec holds its role and round, the configured model and absolute output paths.
// Its prompt carries the told parent, specs directory and engine's edit directive.
//
//testtiming:keep pins the seed call's spec, pointer and focus file, and that it writes no verdict or ledger
func TestBouncer_SeedCall_HappyPath(t *testing.T) {
	tiergate.Require(t, 0)
	specsDir := t.TempDir()
	shuttle := &shedfake.Shuttle{
		Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone},
	}
	shuttle.DuringRun = func() {
		path := shuttle.GotSpec.OutputFiles[0]
		content := "---\nround: 1\nexclude_lenses: []\nfocus: [\"check the thing\"]\n---\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
		}
	}
	fx := newBouncerFixture(t, withShuttle(shuttle), withSpecsMarker(specsDir))
	fx.Config.ParentName = "hub:parent"
	fx.Config.Models.Seed.Engine = "codex"
	b, cfg := fx.Build()

	ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
	if !reflect.DeepEqual(ptr, shedengine.OutputPointer{}) {
		t.Errorf("Call() pointer = %+v; want empty", ptr)
	}
	spec := shuttle.GotSpec
	if spec.Role != "bouncer-seed" || spec.Round != "1" || spec.ConfigRole != agentconfig.RoleBouncerSeed {
		t.Errorf("spec role, round, config role = %q, %q, %q; want bouncer-seed, 1, %q", spec.Role, spec.Round, spec.ConfigRole, agentconfig.RoleBouncerSeed)
	}
	if spec.Segment != segmentcolor.Review || spec.ModelChoice != cfg.Models.Seed || spec.PromptEngine != shuttle.EngineName(cfg.Models.Seed) {
		t.Errorf("spec segment, model, prompt engine = %q, %+v, %q; want the review segment and the seed pair", spec.Segment, spec.ModelChoice, spec.PromptEngine)
	}
	for _, want := range []string{"`hub:parent`", specsDir} {
		if !strings.Contains(spec.Prompt, want) {
			t.Errorf("seed prompt does not contain %q", want)
		}
	}
	if strings.Contains(spec.Prompt, "{{.specs_dir}}") {
		t.Error("seed prompt contains a literal \"{{.specs_dir}}\" marker; want it rendered")
	}
	stencilkit.RequireEditDirectiveOf(t, fx.StencilsDir, spec.Prompt, "codex", "claude")
	if len(spec.OutputFiles) != 1 || !filepath.IsAbs(spec.OutputFiles[0]) {
		t.Errorf("spec.OutputFiles = %v; want one absolute path", spec.OutputFiles)
	}

	focusRaw, err := os.ReadFile(FocusPath(cfg.RunDir, 1))
	if err != nil {
		t.Fatalf("ReadFile(round-1-focus.md) = %v; want nil", err)
	}
	if parsed, err := parseFocus(focusRaw); err != nil || parsed.Round != 1 {
		t.Errorf("parseFocus(...) = %+v, %v; want round 1", parsed, err)
	}
	requireFileAbsent(t, verdictPath(cfg.RunDir, 1))
	requireFileAbsent(t, ledgerPath(cfg.RunDir, 1))
}

// TestBouncer_RenderSeedPrompt_NamedSeedStencil pins that a named SeedStencil replaces the shared seed template.
// It also pins that SeedBrief fills its seed_brief marker, and that a SeedStencil no stencil answers fails construction.
func TestBouncer_RenderSeedPrompt_NamedSeedStencil(t *testing.T) {
	tiergate.Require(t, 0)
	const ownSeed = "harden-template-seed"
	const focus = "/abs/round-1-focus.md"
	tests := []struct {
		name      string
		brief     func() (string, error)
		wantSub   string
		wantError string
	}{
		{name: "TheBriefFillsTheNamedTemplate", brief: func() (string, error) { return "BRIEF TEXT", nil }, wantSub: "own seed: BRIEF TEXT " + focus},
		{name: "ABriefErrorFailsThePrompt", brief: func() (string, error) { return "", errors.New("board unreadable") }, wantError: "board unreadable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newBouncerFixture(t, withShuttle(&shedfake.Shuttle{}),
				withStencilOverrides(map[string]string{ownSeed: "own seed: {{.seed_brief}} {{.focus_path}}\n"}))
			fx.Config.SeedStencil = ownSeed
			fx.Config.SeedBrief = tt.brief
			b, _ := fx.Build()

			prompt, err := b.RenderSeedPrompt("s", focus)

			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Errorf("RenderSeedPrompt() error = %v; want one holding %q", err, tt.wantError)
				}
				return
			}
			if err != nil || !strings.Contains(prompt, tt.wantSub) {
				t.Errorf("RenderSeedPrompt() = %q, %v; want it to hold %q", prompt, err, tt.wantSub)
			}
		})
	}

	t.Run("AnUnknownSeedStencilFailsConstruction", func(t *testing.T) {
		fx := newBouncerFixture(t, withShuttle(&shedfake.Shuttle{}))
		fx.Config.SeedStencil = "harden-template-absent"
		if _, err := NewBouncer(fx.Config); err == nil || !strings.Contains(err.Error(), `SeedStencil "harden-template-absent"`) {
			t.Errorf("NewBouncer() error = %v; want one naming the SeedStencil", err)
		}
	})
}

// TestBouncer_SeedCall_SpawnProducedNothingUsable covers a seed call that ends with no focus file from the agent:
// it returns Stuck and writes an empty round-1 focus file.
func TestBouncer_SeedCall_SpawnProducedNothingUsable(t *testing.T) {
	tiergate.Require(t, 0)
	done := shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}
	tests := []struct {
		name    string
		shuttle *shedfake.Shuttle
		opts    []bouncerFixtureOpt
	}{
		// The template declares a marker the Go side does not supply.
		{"FillFailure", &shedfake.Shuttle{Result: done}, []bouncerFixtureOpt{withStencilOverrides(map[string]string{
			"bouncer-template-seed": "# Seed\n\n{{.rubric}} {{.artifacts}} {{.round}} {{.focus_path}} {{.unknown_marker}}\n",
		})}},
		{"RunError", &shedfake.Shuttle{Err: errors.New("run exploded")}, nil},
		{"NonOutcomeDone", &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}}, nil},
		{"AgentWroteNothing", &shedfake.Shuttle{Result: done}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, cfg := newBouncerFixture(t, append(tt.opts, withShuttle(tt.shuttle))...).Build()

			ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
			if !reflect.DeepEqual(ptr, shedengine.OutputPointer{}) {
				t.Errorf("Call() pointer = %+v; want empty", ptr)
			}

			focusRaw, err := os.ReadFile(FocusPath(cfg.RunDir, 1))
			if err != nil {
				t.Fatalf("ReadFile(round-1-focus.md) = %v; want nil (ensureFocus must synthesize a fallback)", err)
			}
			parsed, err := parseFocus(focusRaw)
			if err != nil {
				t.Fatalf("parseFocus(...) error = %v; want nil", err)
			}
			if parsed.Round != 1 || len(parsed.ExcludeLenses) != 0 || len(parsed.Focus) != 0 {
				t.Errorf("parsed focus = %+v; want an empty round 1", parsed)
			}
		})
	}
}

// TestBouncer_SeedSideHarvest_SurvivesALateFailure pins that the seed agent's focus file survives byte-identical;
// a late run error or a non-Done outcome leaves it unchanged.
//
//testtiming:keep pins that a focus file the seed agent wrote survives a late run error or a non-Done outcome byte-identical
func TestBouncer_SeedSideHarvest_SurvivesALateFailure(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name   string
		result shuttleengine.Result
		err    error
	}{
		{"a late run error", shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, errors.New("run failed after write")},
		{"a non-Done outcome", shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			written := "---\nround: 1\nexclude_lenses: []\nfocus: [\"real targeting\"]\n---\nrationale\n"
			shuttle := &shedfake.Shuttle{Result: tt.result, Err: tt.err}
			shuttle.DuringRun = func() {
				path := shuttle.GotSpec.OutputFiles[0]
				if err := os.WriteFile(path, []byte(written), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
				}
			}
			b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()

			shedfake.RequireOutcome(t, b, shedengine.Stuck)

			got, err := os.ReadFile(FocusPath(cfg.RunDir, 1))
			if err != nil {
				t.Fatalf("ReadFile(round-1-focus.md) = %v; want nil", err)
			}
			if string(got) != written {
				t.Errorf("round-1-focus.md = %q; want it byte-identical to what the agent wrote (%q)", got, written)
			}
		})
	}
}

// TestBouncer_ReBounceDegradesOnAnUndeterminableProbe pins the re-bounce's probe for a live seed agent.
// The probe names the seed spawn's own output and role, which is all Attach matches on.
// A probe which could not answer the liveness question is never read as "nothing is running":
// the re-bounce degrades rather than silently proceeding.
func TestBouncer_ReBounceDegradesOnAnUndeterminableProbe(t *testing.T) {
	tiergate.Require(t, 0)
	shuttle := &shedfake.Shuttle{
		Result:    shuttleengine.Result{Outcome: shuttleengine.OutcomeDone},
		AttachErr: errors.New("reed state unreadable"),
	}
	fx := newBouncerFixture(t, withShuttle(shuttle))
	fx.Config.RolePrefix = "plan"
	b, cfg := fx.Build()

	seeded := "---\nround: 1\nexclude_lenses: []\nfocus: [\"already seeded\"]\n---\n"
	if err := os.WriteFile(FocusPath(cfg.RunDir, 1), []byte(seeded), 0o644); err != nil {
		t.Fatalf("WriteFile(...) = %v; want nil", err)
	}

	ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
	if ptr.Path != "" || ptr.Reason == "" {
		t.Errorf("Call() pointer = %+v; want no path and the degrade cause", ptr)
	}
	spec := shuttle.GotAttachSpec
	if !slices.Equal(spec.OutputFiles, []string{FocusPath(cfg.RunDir, 1)}) || spec.Role != "plan-"+bouncerSeedRole || spec.Round != "1" {
		t.Errorf("probe outputs, role, round = %v, %q, %q; want the seed spawn's own", spec.OutputFiles, spec.Role, spec.Round)
	}
	if shuttle.Called {
		t.Error("Call() spawned through the shuttle seam after a failed probe; want no spawn")
	}
}
