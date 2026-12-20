// bouncerprompt_test.go covers how BouncerConfig.ClusterExcludes and WebsterRecord reach the seed and judge fills.
// It also covers the judge prompt offering CIRCLING only from the checkpoint round.

package shedadapters

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assertExcludeLensesText fails t unless the prompt names exclude_lenses exactly when clusterExcludes is true.
func assertExcludeLensesText(t *testing.T, prompt string, clusterExcludes bool) {
	t.Helper()

	if has := strings.Contains(prompt, "exclude_lenses"); has != clusterExcludes {
		t.Errorf("prompt names exclude_lenses = %v; want %v", has, clusterExcludes)
	}
}

//testtiming:keep pins the rounds and config for which the decision rule names CIRCLING and renders the lighter rule
func TestDecisionRuleMarker_CirclingOnlyFromTheCheckpoint(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range []struct {
		name             string
		round            int
		checkpoint       int
		firstRaisedGates bool
		wantCircling     bool
		wantLighter      bool
	}{
		{"round 1 below the checkpoint", 1, 2, false, false, false},
		{"round 2 below the checkpoint", 2, 3, false, false, true},
		{"at the checkpoint", 2, 2, false, true, true},
		{"round 1 at the checkpoint", 1, 1, false, true, false},
		{"above the checkpoint with first-raised keys gating", 5, 2, true, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := decisionRuleMarker(tt.round, tt.checkpoint, tt.firstRaisedGates)
			call := fmt.Sprintf("decisionRuleMarker(%d, %d, %t)", tt.round, tt.checkpoint, tt.firstRaisedGates)
			if has := strings.Contains(got, "keys open in an earlier round"); has != tt.wantLighter {
				t.Errorf("%s renders the lighter rule = %v; want %v", call, has, tt.wantLighter)
			}
			if has := strings.Contains(got, "CIRCLING"); has != tt.wantCircling {
				t.Errorf("%s names CIRCLING = %v; want %v", call, has, tt.wantCircling)
			}
		})
	}
}

//testtiming:keep pins that the checkpoint round and FirstRaisedGates configured on the Bouncer reach the judge prompt's decision rule
func TestBouncer_JudgePromptOffersCirclingOnlyFromTheCheckpoint(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range []struct {
		name             string
		checkpoint       int
		firstRaisedGates bool
		wantCircling     bool
		wantLighter      bool
	}{
		{"at the checkpoint, first-raised keys not gating", 2, false, true, true},
		{"below the checkpoint, first-raised keys gating", 3, true, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newBouncerFixture(t).Config
			cfg.CirclingCheckpoint = tt.checkpoint
			cfg.FirstRaisedGates = tt.firstRaisedGates
			cfg.Shuttle = judgeFakeShuttle(1, bouncerVerdictContent("CONTINUE"), bouncerLedgerContent(1), true)
			b, err := NewBouncer(cfg)
			if err != nil {
				t.Fatalf("NewBouncer(...) error = %v; want nil", err)
			}
			judge := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
			for round := 1; round <= 2; round++ {
				report := cfg.RunDir + "/" + cfg.ReportName(round)
				if err := os.WriteFile(report, []byte(bouncerReport(round)), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", report, err)
				}
				if round == 2 {
					b.cfg.Shuttle = judge
				}
				shedfake.CallOK(t, b)
			}

			_, rest, _ := strings.Cut(judge.GotSpec.Prompt, "## Decision rule")
			section, _, found := strings.Cut(rest, "## Output files")
			if !found {
				t.Fatalf("judge prompt has no Decision rule section:\n%s", judge.GotSpec.Prompt)
			}
			if has := strings.Contains(section, "CIRCLING"); has != tt.wantCircling {
				t.Errorf("round 2 decision rule names CIRCLING = %v; want %v\n%s", has, tt.wantCircling, section)
			}
			if has := strings.Contains(section, "on a key first raised in the latest round does not block it"); has != tt.wantLighter {
				t.Errorf("round 2 decision rule is the lighter one = %v; want %v\n%s", has, tt.wantLighter, section)
			}
		})
	}
}

// The rubric carries the webster_record and gate_tiers markers.
//
//testtiming:keep pins that the exclude_lenses text reaches the judge prompt exactly when ClusterExcludes is set, and that the WebsterRecord note reaches the rubric in both
func TestBouncer_ClusterExcludesReachesSeedAndJudgePrompts(t *testing.T) {
	tiergate.Require(t, 0)
	const websterRecord = "Webster has begun these batches."
	rubric := withStencilOverrides(map[string]string{bouncerFixtureRubricName: "Record: {{.webster_record}}\nTiers:\n{{.gate_tiers}}\n"})
	const gateTiers = "- tier1: build first\n- gate card: [1]"
	for _, tt := range []struct {
		name            string
		judge           bool
		clusterExcludes bool
	}{
		{"Seed", false, true},
		{"Judge_ClusterExcludes=false", true, false},
		{"Judge_ClusterExcludes=true", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
			cfg := newBouncerFixture(t, rubric).Config
			cfg.Shuttle = shuttle
			cfg.ClusterExcludes = tt.clusterExcludes
			cfg.WebsterRecord = func() string { return websterRecord }
			cfg.GateTiers = gateTiers
			b, err := NewBouncer(cfg)
			if err != nil {
				t.Fatalf("NewBouncer(...) error = %v; want nil", err)
			}
			if tt.judge {
				report := cfg.RunDir + "/" + cfg.ReportName(1)
				if err := os.WriteFile(report, []byte("# Round 1 report\n\nA finding.\n"), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", report, err)
				}
			}

			shedfake.CallOK(t, b)
			// The seed prompt never names exclude_lenses.
			assertExcludeLensesText(t, shuttle.GotSpec.Prompt, tt.judge && tt.clusterExcludes)
			if !strings.Contains(shuttle.GotSpec.Prompt, "Record: "+websterRecord) {
				t.Errorf("prompt = %q; want the rubric to carry the WebsterRecord note", shuttle.GotSpec.Prompt)
			}
			if !strings.Contains(shuttle.GotSpec.Prompt, gateTiers) {
				t.Errorf("prompt = %q; want the rubric to carry the gate tier lines", shuttle.GotSpec.Prompt)
			}
		})
	}

	// A judge call of round 1 over a record written the way the review row leaves it:
	// the spawn's names, then the review half merged.
	recordedFan := func(t *testing.T, runDir string) {
		t.Helper()
		if err := recordRoundFans(runDir, 1, time.Now, "fan-a", ""); err != nil {
			t.Fatalf("recordRoundFans() = %v; want nil", err)
		}
		err := mergeRoundUsage(runDir, 1, time.Now, func(u *roundUsage) { u.Lenses, u.Review = []string{"a"}, &halfUsage{} })
		if err != nil {
			t.Fatalf("mergeRoundUsage() = %v; want nil", err)
		}
	}
	for _, tt := range []struct {
		name     string
		fans     []string
		record   func(t *testing.T, runDir string)
		wantAsk  bool
		wantNote bool
	}{
		{name: "the same fan next round asks", fans: []string{"fan-a"}, record: recordedFan, wantAsk: true},
		{name: "a different fan next round asks for none", fans: []string{"fan-a", "fan-b"}, record: recordedFan},
		{
			name: "a flagless record asks for none and notes it",
			fans: []string{"fan-a"},
			record: func(t *testing.T, runDir string) {
				t.Helper()
				if err := writeRoundUsage(runDir, 1, roundUsage{Fan: "fan-a", Lenses: []string{"a"}, Review: &halfUsage{}}); err != nil {
					t.Fatalf("writeRoundUsage() = %v; want nil", err)
				}
			},
			wantNote: true,
		},
		{name: "a missing record asks for none and notes it", fans: []string{"fan-a"}, wantNote: true},
	} {
		t.Run("Judge_ClusterFans/"+tt.name, func(t *testing.T) {
			shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
			cfg := newBouncerFixture(t, rubric).Config
			cfg.Shuttle = shuttle
			cfg.ClusterFans = tt.fans
			b, err := NewBouncer(cfg)
			if err != nil {
				t.Fatalf("NewBouncer(...) error = %v; want nil", err)
			}
			report := cfg.RunDir + "/" + cfg.ReportName(1)
			if err := os.WriteFile(report, []byte("# Round 1 report\n\nA finding.\n"), 0o644); err != nil {
				t.Fatalf("WriteFile(%q) = %v; want nil", report, err)
			}
			if tt.record != nil {
				tt.record(t, cfg.RunDir)
			}

			shedfake.CallOK(t, b)

			assertExcludeLensesText(t, shuttle.GotSpec.Prompt, tt.wantAsk)
			facts, err := os.ReadFile(factsPath(cfg.RunDir, 1))
			if err != nil {
				t.Fatalf("ReadFile(facts) = %v; want nil", err)
			}
			if has := strings.Contains(string(facts), "## Lenses"); has != tt.wantAsk {
				t.Errorf("facts file holds a lens section = %v; want %v\n%s", has, tt.wantAsk, facts)
			}
			if has := strings.Contains(string(facts), "so this round counts as solo for lens exclusions: "); has != tt.wantNote {
				t.Errorf("facts file holds the usage note = %v; want %v\n%s", has, tt.wantNote, facts)
			}
		})
	}
}
