// bouncer_judge_test.go covers Bouncer.Call's judge mode.
// It covers the judge's spec and prompt, the judgments Go refuses and every judge-call degradation.
// It also covers harvest, debris handling and stale-output archival.
// The seed call and the re-bounce are covered by bouncer_seed_test.go.
// Replay, focus synthesis, pointer discipline and cancellation are covered by bouncer_replay_test.go.

package shedadapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// bouncerReport and bouncerVerdictContent return minimal well-formed file bodies.
// They cover the report and verdict contracts, and the judge-call fixtures share them.
func bouncerReport(round int) string {
	return fmt.Sprintf("---\nround: %d\nverdict: APPROVED\nfindings: []\n---\nfindings for round %d\n", round, round)
}

func bouncerVerdictContent(verdict string) string {
	return fmt.Sprintf("---\nverdict: %s\nrationale: because reasons\n---\n", verdict)
}

// patternMarkerLine is a line of the told PATTERN.md overview.
// The judge prompt must carry it verbatim when the directive is active.
const patternMarkerLine = "- PATTERN-judge-probe: a probe entry"

// writeJudgePattern writes a PATTERN.md holding patternMarkerLine into a fresh worktree root and returns the root.
func writeJudgePattern(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "PATTERN.md"), []byte("# PATTERN\n\n"+patternMarkerLine+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(PATTERN.md) = %v; want nil", err)
	}
	return root
}

// TestBouncer_JudgeCall_PatternDirective asserts the judge prompt carries the RoleJudge directive ahead of the rubric.
// It is present when PATTERN.md exists at the configured worktree root and omitted when it is absent.
// It never inlines the overview: the judge reads PATTERN.md only for an entry a finding cites.
func TestBouncer_JudgeCall_PatternDirective(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		root func(t *testing.T) string
		want bool
		// bullet, when set, is the declared PATTERN change the prompt carries after the overview.
		bullet string
	}{
		{"PatternAtRoot", writeJudgePattern, true, ""},
		{"DeclaredChange", writeJudgePattern, true, "- `PATTERN-example-entry` — adds: the new rule text"},
		{"RootWithoutPattern", func(t *testing.T) string { return t.TempDir() }, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shuttle := judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(1), true)
			fx := newBouncerFixture(t, withShuttle(shuttle))
			fx.Config.WorktreeRoot = tt.root(t)
			if tt.bullet != "" {
				fx.Config.PatternRecordPath = writePatternRecord(t, tt.bullet)
			}
			b, cfg := fx.Build()
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

			shedfake.CallOK(t, b)

			prompt := shuttle.GotSpec.Prompt
			if tt.bullet != "" && strings.Index(prompt, tt.bullet) < strings.Index(prompt, "## Constraints") {
				t.Errorf("judge prompt lacks the declared bullet %q after the directive heading", tt.bullet)
			}
			if strings.Contains(prompt, patternMarkerLine) {
				t.Error("judge prompt inlines the PATTERN overview; want the directive to point at PATTERN.md instead")
			}
			if got := strings.Contains(prompt, "## Constraints"); got != tt.want {
				t.Errorf("judge prompt contains the directive heading = %v; want %v", got, tt.want)
			}
			if tt.want && strings.Index(prompt, "## Constraints") > strings.Index(prompt, "## Rubric") {
				t.Error("judge prompt carries the directive after the rubric; want it before the judge's first work instruction")
			}
		})
	}
}

// writePatternRecord writes a decision record whose `## PATTERN changes` section holds body and returns its path.
func writePatternRecord(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "decision-record.md")
	if err := os.WriteFile(path, []byte("# Record\n\n## PATTERN changes\n\n"+body+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(decision record) = %v; want nil", err)
	}
	return path
}

// TestBouncer_JudgeCall_RefusedJudgment covers the judgments Go refuses and the rounds it leaves as recorded:
// a refused round archives its three judge outputs.
// It returns a counted Stuck whose Reason names the cause, and it runs no seam and escalates nothing.
func TestBouncer_JudgeCall_RefusedJudgment(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	alpha := evidenceEntry{"alpha", "open", "design", "MEDIUM"}
	beta := evidenceEntry{"beta", "open", "design", "MEDIUM"}
	replayAccept := func(t *testing.T, cfg BouncerConfig) {
		for n := 1; n <= 2; n++ {
			if err := os.WriteFile(roundReviewPath(cfg.RunDir, n), []byte("review\n"), 0o644); err != nil {
				t.Fatalf("WriteFile(review round %d) = %v; want nil", n, err)
			}
		}
		recordCirclingDecisionOverEscalation(t, cfg.RunDir, 2, CirclingAccept)
	}
	tests := []struct {
		name        string
		round       int
		verdict     string
		previous    string
		ledger      string
		replay      bool
		record      func(t *testing.T, cfg BouncerConfig)
		wantOutcome shedengine.Outcome
		wantCause   string
		wantSeams   []string
	}{
		{
			name: "CONVERGED over an open BLOCKING ledger entry", round: 1, verdict: "CONVERGED",
			ledger:      evidenceLedgerContent(1, evidenceEntry{"alpha", "open", "scope", "BLOCKING"}),
			wantOutcome: shedengine.Stuck, wantCause: `ledger key "alpha" is open at severity BLOCKING`,
		},
		{
			name: "a round 2 CONVERGED with a lossless ledger settles over a malformed round 1 ledger", round: 2, verdict: "CONVERGED",
			previous: "not a ledger\n", ledger: bouncerLedgerContent(2),
			wantOutcome: shedengine.Done, wantSeams: []string{"approve", "commit"},
		},
		{
			name: "a replayed round 2 CONTINUE with a lossy ledger is re-judged", round: 2, verdict: "CONTINUE", replay: true,
			previous: evidenceLedgerContent(1, alpha), ledger: evidenceLedgerContent(2, beta),
			wantOutcome: shedengine.Stuck, wantCause: `the ledger drops key "alpha" of round 1's ledger`,
		},
		{
			name: "a replayed lossy round with an escalation record stands as recorded", round: 2, verdict: "CONTINUE", replay: true,
			previous: evidenceLedgerContent(1, alpha), ledger: evidenceLedgerContent(2, beta),
			record: func(t *testing.T, cfg BouncerConfig) {
				if err := writeEscalation(cfg.RunDir, 2, EscalationCircling, "brief\n", "notice", escalationState{}); err != nil {
					t.Fatalf("writeEscalation = %v; want nil", err)
				}
			},
			wantOutcome: shedengine.Stuck,
		},
		{
			name: "a replayed lossy round 2 CIRCLING with a pending accept settles", round: 2, verdict: "CIRCLING", replay: true,
			previous: evidenceLedgerContent(1, alpha), ledger: evidenceLedgerContent(2, beta), record: replayAccept,
			wantOutcome: shedengine.Done, wantSeams: []string{"approve", "commit"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shuttle := judgeFakeShuttle(tt.round, bouncerVerdictContent(tt.verdict), tt.ledger, true)
			var seams seamLog
			fx := newBouncerFixture(t, withShuttle(shuttle))
			fx.Config.Approve = seams.approve(nil)
			fx.Config.Commit = seams.commit(nil)
			b, cfg := fx.Build()

			judged := bouncerJudgeFixture{round: tt.round, report: bouncerReport(tt.round)}
			if tt.replay {
				judged.verdict = bouncerVerdictContent(tt.verdict)
				judged.ledger = tt.ledger
			}
			fixtures := []bouncerJudgeFixture{judged}
			if tt.round == 2 {
				fixtures = []bouncerJudgeFixture{{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: tt.previous}, judged}
			}
			layoutBouncerRun(t, cfg, fixtures)
			if tt.record != nil {
				tt.record(t, cfg)
			}

			ptr := shedfake.RequireOutcome(t, b, tt.wantOutcome)
			if tt.replay && shuttle.Called {
				t.Error("Call() spawned a judge on a replay; want none")
			}
			if !slices.Equal(seams.calls, tt.wantSeams) {
				t.Errorf("seam calls = %v; want %v", seams.calls, tt.wantSeams)
			}

			outputs := judgeOutputs(cfg.RunDir, tt.round)
			if tt.wantCause == "" {
				if ptr.Reason != "" {
					t.Errorf("Call() Reason = %q; want none", ptr.Reason)
				}
				for _, path := range outputs[:2] {
					if _, err := os.Stat(path); err != nil {
						t.Errorf("os.Stat(%q) = %v; want the judgment left in place", path, err)
					}
				}
				return
			}

			requireReasonContains(t, ptr.Reason, tt.wantCause)
			if ptr.BudgetExempt {
				t.Error("Call() BudgetExempt = true; want the refusal counted")
			}
			for _, path := range outputs {
				requireFileAbsent(t, path)
			}
			for _, path := range outputs[:2] {
				if _, err := os.Stat(archivedSiblingPath(path, bouncerJudgeTestClock)); err != nil {
					t.Errorf("archived sibling of %q = %v; want it present", path, err)
				}
			}
			if _, _, escalated, _ := readEscalation(cfg.RunDir, tt.round); escalated {
				t.Error("a refusal wrote an escalation record; want none")
			}
		})
	}
}

// TestBouncer_JudgeCall_PromptReadsFactsNotArtifacts covers the spec the judge call spawns.
// Its prompt names the facts and review paths.
// It never names the artifacts or the fixer report.
// It carries the told parent, specs directory and engine's edit directive.
//
//testtiming:keep pins the judge spawn's spec and prompt inputs: the facts and review paths, never the artifacts or the fixer report
func TestBouncer_JudgeCall_PromptReadsFactsNotArtifacts(t *testing.T) {
	tiergate.Require(t, 0)
	specsDir := t.TempDir()
	shuttle := judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(1), true)
	fx := newBouncerFixture(t, withShuttle(shuttle), withSpecsMarker(specsDir))
	fx.Config.ParentName = "hub:parent"
	fx.Config.ColorSegment = segmentcolor.Merge
	fx.Config.Models.Judge.Engine = "codex"
	b, cfg := fx.Build()
	layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

	shedfake.RequireOutcome(t, b, shedengine.Done)

	spec := shuttle.GotSpec
	for name, want := range map[string]string{
		"facts path":      factsPath(cfg.RunDir, 1),
		"review path":     filepath.Join(cfg.RunDir, cfg.ReportName(1)),
		"previous ledger": "(none)",
		"parent":          "`hub:parent`",
		"specs directory": specsDir,
	} {
		if !strings.Contains(spec.Prompt, want) {
			t.Errorf("judge prompt does not name the %s %q", name, want)
		}
	}
	for _, unwanted := range append(slices.Clone(cfg.ArtifactPaths), roundFixerReportPath(cfg.RunDir, 1), "{{.specs_dir}}") {
		if strings.Contains(spec.Prompt, unwanted) {
			t.Errorf("judge prompt holds %q; want it absent", unwanted)
		}
	}
	stencilkit.RequireEditDirectiveOf(t, fx.StencilsDir, spec.Prompt, "codex", "claude")
	if _, err := os.Stat(factsPath(cfg.RunDir, 1)); err != nil || slices.Contains(spec.OutputFiles, factsPath(cfg.RunDir, 1)) {
		t.Errorf("os.Stat(facts file) = %v, outputs %v; want it written and not a declared output", err, spec.OutputFiles)
	}
	if spec.Segment != segmentcolor.Merge || spec.PromptEngine != shuttle.EngineName(cfg.Models.Judge) {
		t.Errorf("spec.Segment, PromptEngine = %q, %q; want the config's segment and the judge's engine", spec.Segment, spec.PromptEngine)
	}
	if spec.ConfigRole != agentconfig.RoleBouncerJudge || len(spec.Skills) != 0 {
		t.Errorf("spec.ConfigRole, Skills = %q, %v; want %q and no skills", spec.ConfigRole, spec.Skills, agentconfig.RoleBouncerJudge)
	}
	if spec.ModelChoice != cfg.Models.Judge || len(spec.OutputFiles) != 3 {
		t.Errorf("spec model choice, outputs = %+v, %v; want the judge pair and three outputs", spec.ModelChoice, spec.OutputFiles)
	}
}

// bouncerJudgeTestClock is the fixed instant the bouncer fixture resolves cfg.Now to.
// It makes archive-sibling filenames computable rather than discovered by directory scan.
var bouncerJudgeTestClock = time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)

// TestBouncer_JudgeCall_Degradations covers every input, stencil, probe and output failure that degrades a judge call.
func TestBouncer_JudgeCall_Degradations(t *testing.T) {
	tiergate.Require(t, 0)
	done := shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}
	tests := []struct {
		name string
		opts []bouncerFixtureOpt
		// shuttle is the judge's shuttle; nil reports Done and writes nothing.
		shuttle *shedfake.Shuttle
		config  func(t *testing.T, cfg *BouncerConfig)
		// layout replaces the well-formed round 1 report.
		layout func(t *testing.T, cfg BouncerConfig)
		// wantLog is text the warning log must hold; every row must log something.
		wantLog string
	}{
		{name: "UnreadableReportFile", layout: func(t *testing.T, cfg BouncerConfig) {
			if err := os.Mkdir(filepath.Join(cfg.RunDir, cfg.ReportName(1)), 0o755); err != nil {
				t.Fatalf("Mkdir(report path) = %v; want nil", err)
			}
		}},
		{name: "BlankReportFile", layout: func(t *testing.T, cfg BouncerConfig) {
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: "   \n\t  \n"}})
		}},
		{name: "RubricUnreadable", layout: func(t *testing.T, cfg BouncerConfig) {
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
			if err := os.Remove(filepath.Join(cfg.StencilsDir, "bouncer", "bouncer-template-rubric.md")); err != nil {
				t.Fatalf("Remove(rubric) = %v; want nil", err)
			}
		}},
		// The template declares a marker the Go side does not supply.
		{name: "FillFailure", opts: []bouncerFixtureOpt{withStencilOverrides(map[string]string{"bouncer-template-judge": "# Judge\n\n{{.unknown_marker}}\n"})}},
		{name: "UnparseableVerdictFile", shuttle: judgeFakeShuttle(1, "garbage, not frontmatter", bouncerLedgerContent(1), true)},
		{name: "UnparseableLedgerFile", shuttle: judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), "garbage, not frontmatter", true)},
		{name: "PatternStencilUnreadable", opts: []bouncerFixtureOpt{withoutStencils("pattern-directive-judge")}, wantLog: "pattern directive unreadable",
			config: func(t *testing.T, cfg *BouncerConfig) { cfg.WorktreeRoot = writeJudgePattern(t) }},
		{name: "MalformedPatternRecord", wantLog: "declared PATTERN changes unreadable",
			config: func(t *testing.T, cfg *BouncerConfig) {
				cfg.WorktreeRoot = writeJudgePattern(t)
				cfg.PatternRecordPath = writePatternRecord(t, "- `PATTERN-example-entry` — frobnicates: nothing")
			}},
		{name: "AttachProbeError", shuttle: &shedfake.Shuttle{AttachErr: errors.New("reed state unreadable")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logBuf := logcapture.Capture(t)
			shuttle := tt.shuttle
			if shuttle == nil {
				shuttle = &shedfake.Shuttle{Result: done}
			}
			fx := newBouncerFixture(t, append(tt.opts, withShuttle(shuttle))...)
			if tt.config != nil {
				tt.config(t, &fx.Config)
			}
			b, cfg := fx.Build()
			if tt.layout != nil {
				tt.layout(t, cfg)
			} else {
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
			}

			outcome, ptr, err := b.Call(context.Background())
			assertJudgeDegraded(t, outcome, ptr, err)
			if log := logBuf.String(); log == "" || !strings.Contains(log, tt.wantLog) {
				t.Errorf("Call() log = %q; want a warning holding %q", log, tt.wantLog)
			}
		})
	}
}

// TestBouncer_JudgeCall_Harvest covers the harvest, which is keyed on the judged files and not on the run's report.
//
//testtiming:keep pins that the harvest is keyed on judged(N): a written verdict settles the round whatever the run reported, and a non-completion with nothing written degrades
func TestBouncer_JudgeCall_Harvest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("NonCompletionOutcome_CONTINUE", func(t *testing.T) {
		shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}}
		shuttle.DuringRun = func() {
			outputs := shuttle.GotSpec.OutputFiles
			_ = os.WriteFile(outputs[0], []byte(bouncerVerdictContent("CONTINUE")), 0o644)
			_ = os.WriteFile(outputs[1], []byte(bouncerLedgerContent(1)), 0o644)
		}
		b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
		layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

		ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
		if want := ledgerPath(cfg.RunDir, 1); ptr.Path != want {
			t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
		}
		if _, err := os.Stat(FocusPath(cfg.RunDir, 2)); err != nil {
			t.Errorf("os.Stat(round-2-focus.md) = %v; want nil (synthesized on the CONTINUE branch)", err)
		}
	})

	t.Run("RunError_CONVERGED", func(t *testing.T) {
		shuttle := &shedfake.Shuttle{Err: errors.New("run failed after write")}
		shuttle.DuringRun = func() {
			outputs := shuttle.GotSpec.OutputFiles
			_ = os.WriteFile(outputs[0], []byte(bouncerVerdictContent("CONVERGED")), 0o644)
			_ = os.WriteFile(outputs[1], []byte(bouncerLedgerContent(1)), 0o644)
		}
		b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
		layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

		ptr := shedfake.RequireOutcome(t, b, shedengine.Done)
		if want := ledgerPath(cfg.RunDir, 1); ptr.Path != want {
			t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
		}
	})

	t.Run("Contrast_NothingWrittenDegrades", func(t *testing.T) {
		shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}}
		b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
		layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

		outcome, ptr, err := b.Call(context.Background())
		assertJudgeDegraded(t, outcome, ptr, err)
	})
}

// TestBouncer_JudgeCall_ADiedJudgeIsAnInfrastructureFailure pins that a judge with no verdict fails the call.
// It covers a judge that died and one whose run errored.
// The call returns no outcome, so the round spends no bounce budget,
// and the error names a judge that never came up apart from one that died after it started.
func TestBouncer_JudgeCall_ADiedJudgeIsAnInfrastructureFailure(t *testing.T) {
	tiergate.Require(t, 0)
	startRefused := errors.New("spawn refused: resource temporarily unavailable")
	tests := []struct {
		name      string
		result    shuttleengine.Result
		runErr    error
		wantIs    error
		wantNotIs error
		wantText  string
	}{
		{"NeverStarted", shuttleengine.Result{Outcome: shuttleengine.OutcomeDied, NotStarted: true, StartError: "provider never became ready"}, nil, shuttleengine.ErrNotStarted, shuttleengine.ErrAgentDied, "provider never became ready"},
		{"DiedAfterStarting", shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}, nil, shuttleengine.ErrAgentDied, shuttleengine.ErrNotStarted, ""},
		{"EndedOnAPIErrorStall", shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded"}, nil, shuttleengine.ErrAgentDiedOnAPIError, shuttleengine.ErrNotStarted, "overloaded"},
		{"RejectedModelBeforeTheStart", shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, NotStarted: true, StartError: "model rejected"}, nil, shuttleengine.ErrAgentDied, shuttleengine.ErrNotStarted, "api-error"},
		{"RunErrored", shuttleengine.Result{}, startRefused, startRefused, shuttleengine.ErrAgentDied, "resource temporarily unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logcapture.Capture(t)
			shuttle := &shedfake.Shuttle{Result: tt.result, Err: tt.runErr}
			b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

			outcome, ptr, err := b.Call(context.Background())
			if outcome != "" || !reflect.DeepEqual(ptr, shedengine.OutputPointer{}) {
				t.Errorf("Call() = %q, %+v; want no outcome and an empty pointer", outcome, ptr)
			}
			if !errors.Is(err, tt.wantIs) || errors.Is(err, tt.wantNotIs) || !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("Call() error = %v; want one wrapping %v, not %v, containing %q", err, tt.wantIs, tt.wantNotIs, tt.wantText)
			}
		})
	}
}

// TestBouncer_JudgeCall_DebrisIsNotJudged covers stale or half-written judge outputs in the run dir before the spawn.
// They are never mistaken for judged(N), and they are archived byte-identical beside the original on the way in,
// and the spawn recreates each path.
//
//testtiming:keep pins that stale or half-written judge outputs are archived byte-identical before the spawn and never mistaken for a judged round
func TestBouncer_JudgeCall_DebrisIsNotJudged(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		// debris maps each path standing in the run dir before the call to its content.
		debris func(cfg BouncerConfig) map[string]string
	}{
		{
			name: "VerdictPresentLedgerAbsent",
			debris: func(cfg BouncerConfig) map[string]string {
				return map[string]string{verdictPath(cfg.RunDir, 1): bouncerVerdictContent("CONVERGED")}
			},
		},
		{
			name: "AllThreeOutputsStale",
			debris: func(cfg BouncerConfig) map[string]string {
				return map[string]string{
					verdictPath(cfg.RunDir, 1): "garbage, not frontmatter (stale verdict)",
					ledgerPath(cfg.RunDir, 1):  "garbage, not frontmatter (stale ledger)",
					FocusPath(cfg.RunDir, 2):   "garbage, not frontmatter (stale focus)",
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shuttle := judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(1), true)
			b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
			debris := tt.debris(cfg)
			for path, content := range debris {
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(debris %q) = %v; want nil", path, err)
				}
			}

			shedfake.RequireOutcome(t, b, shedengine.Done)
			if !shuttle.Called {
				t.Error("Call() did not invoke the shuttle seam; debris must not be mistaken for judged(N)")
			}

			for debrisPath, content := range debris {
				archived := archivedSiblingPath(debrisPath, bouncerJudgeTestClock)
				got, err := os.ReadFile(archived)
				if err != nil {
					t.Fatalf("ReadFile(archived sibling %q) = %v; want nil (debris archived on the way in)", archived, err)
				}
				if string(got) != content {
					t.Errorf("archived sibling %q content = %q; want %q (byte-identical to what stood there before)", archived, got, content)
				}
				if _, err := os.Stat(debrisPath); err != nil {
					t.Errorf("os.Stat(%q) = %v; want nil (debris path recreated by the spawn)", debrisPath, err)
				}
			}
		})
	}
}
