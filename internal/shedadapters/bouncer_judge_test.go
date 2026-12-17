// bouncer_judge_test.go covers Bouncer.Call's judge mode.
// It covers the verdict paths, the previous-ledger marker and every judge-call degradation.
// It also covers harvest, debris handling and stale-output archival.
// It guards the unconditional OutputFiles declaration, which shedengine.Done depends on.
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

// bouncerJudgeFixture is one round's worth of on-disk state a judge-call test lays out before
// calling b.Call.
type bouncerJudgeFixture struct {
	round   int
	report  string // report content for this round; empty means "do not write"
	verdict string // verdict file content for this round; empty means "do not write"
	ledger  string // ledger file content for this round; empty means "do not write"
	focus   string // focus file content for this round; empty means "do not write"
}

// layoutBouncerRun writes each fixture's report, verdict, ledger and pre-judge focus file into cfg.RunDir.
// A field left empty is not written.
func layoutBouncerRun(t *testing.T, cfg BouncerConfig, fixtures []bouncerJudgeFixture) {
	t.Helper()
	for _, f := range fixtures {
		if f.report != "" {
			path := filepath.Join(cfg.RunDir, cfg.ReportName(f.round))
			if err := os.WriteFile(path, []byte(f.report), 0o644); err != nil {
				t.Fatalf("WriteFile(report round %d) = %v; want nil", f.round, err)
			}
		}
		if f.verdict != "" {
			if err := os.WriteFile(verdictPath(cfg.RunDir, f.round), []byte(f.verdict), 0o644); err != nil {
				t.Fatalf("WriteFile(verdict round %d) = %v; want nil", f.round, err)
			}
		}
		if f.ledger != "" {
			if err := os.WriteFile(ledgerPath(cfg.RunDir, f.round), []byte(f.ledger), 0o644); err != nil {
				t.Fatalf("WriteFile(ledger round %d) = %v; want nil", f.round, err)
			}
		}
		if f.focus != "" {
			if err := os.WriteFile(FocusPath(cfg.RunDir, f.round), []byte(f.focus), 0o644); err != nil {
				t.Fatalf("WriteFile(focus round %d) = %v; want nil", f.round, err)
			}
		}
	}
}

// bouncerReport, bouncerVerdictContent and bouncerLedgerContent return minimal well-formed file bodies.
// They cover the report, verdict and ledger contracts, and the judge-call fixtures share them.
func bouncerReport(round int) string {
	return fmt.Sprintf("---\nround: %d\nverdict: APPROVED\nfindings: []\n---\nfindings for round %d\n", round, round)
}

func bouncerVerdictContent(verdict string) string {
	return fmt.Sprintf("---\nverdict: %s\nrationale: because reasons\n---\n", verdict)
}

func bouncerLedgerContent(round int) string {
	return fmt.Sprintf("---\nround: %d\nledger: []\n---\nno open findings\n", round)
}

// openGatingLedgerContent returns a well-formed ledger for round that holds one gating key open since round 1.
// A CIRCLING verdict over it is earned from round 2 on, and the other rounds' ledgers carry the same key.
func openGatingLedgerContent(round int) string {
	return fmt.Sprintf("---\nround: %d\nledger:\n  - key: alpha\n    status: open\n    rounds: [1]\n    class: design\n    severity: MEDIUM\n---\nprose\n", round)
}

// judgeFakeShuttle returns a shedfake.Shuttle whose DuringRun writes to the spec's declared OutputFiles.
// It writes the verdict and the ledger, and a next-round focus file unless the caller omits it.
// It then reports OutcomeDone.
func judgeFakeShuttle(round int, verdictBody, ledgerBody string, writeFocus bool) *shedfake.Shuttle {
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	shuttle.DuringRun = func() {
		outputs := shuttle.GotSpec.OutputFiles
		if len(outputs) != 3 {
			return
		}
		_ = os.WriteFile(outputs[0], []byte(verdictBody), 0o644)
		_ = os.WriteFile(outputs[1], []byte(ledgerBody), 0o644)
		if writeFocus {
			_ = os.WriteFile(outputs[2], []byte(fmt.Sprintf("---\nround: %d\nexclude_lenses: []\nfocus: []\n---\n", round+1)), 0o644)
		}
	}
	return shuttle
}

// TestBouncer_PromptComposition covers what both the seed and the judge call put into the spec they spawn:
// the parent directive, the config role, and the told specs directory the composed prompt names.
// The rubric is interpolated as a marker VALUE, never run through the fill itself.
// So the {{.specs_dir}} marker inside the rubric value is invisible to a rubric-bytes-only assertion;
// only a check of the composed prompt can catch a literal marker surviving.
func TestBouncer_PromptComposition(t *testing.T) {
	tiergate.Require(t, 0)
	specsDir := t.TempDir()
	if !filepath.IsAbs(specsDir) {
		t.Fatalf("t.TempDir() = %q; want an absolute path", specsDir)
	}
	tests := []struct {
		name       string
		parentName string
		withSpecs  bool
		// colorSegment is the config's ColorSegment; empty keeps the review segment.
		colorSegment segmentcolor.Segment
		wantPrompt   string
		// engine, when set, puts both models on that engine, whose edit directive copy the prompt must carry.
		engine string
	}{
		{name: "with a parent", parentName: "hub:parent", wantPrompt: "`hub:parent`"},
		{name: "with no parent", wantPrompt: "No parent is recorded"},
		{name: "with a told specs directory", withSpecs: true, wantPrompt: specsDir},
		{name: "with the merge color segment", colorSegment: segmentcolor.Merge, wantPrompt: "No parent is recorded"},
		{name: "with codex models", engine: "codex", wantPrompt: "No parent is recorded"},
	}
	for _, role := range []string{"seed", "judge"} {
		for _, tt := range tests {
			t.Run(role+" "+tt.name, func(t *testing.T) {
				var shuttle *shedfake.Shuttle
				wantConfigRole := agentconfig.RoleBouncerSeed
				wantChoice := func(cfg BouncerConfig) shuttleengine.ModelChoice { return cfg.Models.Seed }
				if role == "judge" {
					wantConfigRole = agentconfig.RoleBouncerJudge
					wantChoice = func(cfg BouncerConfig) shuttleengine.ModelChoice { return cfg.Models.Judge }
					shuttle = judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(1), true)
				} else {
					shuttle = &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
					shuttle.DuringRun = func() {
						path := shuttle.GotSpec.OutputFiles[0]
						content := "---\nround: 1\nexclude_lenses: []\nfocus: []\n---\n"
						if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
							t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
						}
					}
				}
				opts := []bouncerFixtureOpt{withShuttle(shuttle)}
				if tt.withSpecs {
					opts = append(opts, withSpecsMarker(specsDir))
				}
				fx := newBouncerFixture(t, opts...)
				fx.Config.ParentName = tt.parentName
				fx.Config.ColorSegment = tt.colorSegment
				if tt.engine != "" {
					fx.Config.Models.Seed.Engine, fx.Config.Models.Judge.Engine = tt.engine, tt.engine
				}
				b, cfg := fx.Build()
				if role == "judge" {
					layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
				}

				shedfake.CallOK(t, b)

				wantSegment := segmentcolor.Review
				if tt.colorSegment != "" {
					wantSegment = tt.colorSegment
				}
				prompt := shuttle.GotSpec.Prompt
				if !strings.Contains(prompt, tt.wantPrompt) {
					t.Errorf("%s prompt does not contain %q", role, tt.wantPrompt)
				}
				if tt.engine == "" && !strings.Contains(prompt, "Edit or Write") {
					t.Errorf("%s prompt lacks the edit directive's \"Edit or Write\" sentence", role)
				}
				if tt.engine != "" {
					stencilkit.RequireEditDirectiveOf(t, fx.StencilsDir, prompt, tt.engine, "claude")
				}
				if strings.Contains(prompt, "{{.specs_dir}}") {
					t.Errorf("%s prompt contains a literal \"{{.specs_dir}}\" marker; want it rendered", role)
				}
				if shuttle.GotSpec.Segment != wantSegment {
					t.Errorf("%s spec.Segment = %q; want %q", role, shuttle.GotSpec.Segment, wantSegment)
				}
				if wantEngine := shuttle.EngineName(wantChoice(cfg)); shuttle.GotSpec.PromptEngine != wantEngine {
					t.Errorf("%s spec.PromptEngine = %q; want %q", role, shuttle.GotSpec.PromptEngine, wantEngine)
				}
				if shuttle.GotSpec.ConfigRole != wantConfigRole || len(shuttle.GotSpec.Skills) != 0 {
					t.Errorf("%s spec.ConfigRole, Skills = %q, %v; want %q and no skills", role, shuttle.GotSpec.ConfigRole, shuttle.GotSpec.Skills, wantConfigRole)
				}
			})
		}
	}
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
// It is present when PATTERN.md exists at the configured worktree root and omitted when it or the root is absent.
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
		{"EmptyRoot", func(t *testing.T) string { return "" }, false, ""},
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
			if strings.Contains(prompt, "{{.") {
				t.Errorf("judge prompt contains an unrendered marker: %q", prompt)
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

// TestBouncer_JudgeCall_PatternDirectiveFailureDegrades asserts the judge call degrades when the directive fails.
// It covers an unreadable directive stencil and a decision record whose PATTERN changes section is malformed.
// Either case degrades the judge call rather than spawning a judge without the directive.
func TestBouncer_JudgeCall_PatternDirectiveFailureDegrades(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name         string
		missingStenc []string
		malformed    bool
		wantLog      string
	}{
		{name: "StencilUnreadable", missingStenc: []string{"pattern-directive-judge"}, wantLog: "pattern directive unreadable"},
		{name: "MalformedRecord", malformed: true, wantLog: "declared PATTERN changes unreadable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logBuf := logcapture.Capture(t)
			shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
			fx := newBouncerFixture(t, withShuttle(shuttle), withoutStencils(tt.missingStenc...))
			fx.Config.WorktreeRoot = writeJudgePattern(t)
			if tt.malformed {
				fx.Config.PatternRecordPath = writePatternRecord(t, "- `PATTERN-example-entry` — frobnicates: nothing")
			}
			b, cfg := fx.Build()
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

			outcome, ptr, err := b.Call(context.Background())
			assertJudgeDegraded(t, outcome, ptr, err)
			if !strings.Contains(logBuf.String(), tt.wantLog) {
				t.Errorf("Call() log = %q; want it to contain %q", logBuf.String(), tt.wantLog)
			}
			if tt.malformed && !strings.Contains(ptr.Reason, "lym loom start") {
				t.Errorf("Call() Reason = %q; want it to name `lym loom start`", ptr.Reason)
			}
			if shuttle.GotSpec.Prompt != "" {
				t.Error("Call() spawned a judge after a failed directive read; want no spawn")
			}
		})
	}
}

// TestBouncer_JudgeCall_Verdicts covers the judge call's outcome for each verdict it writes:
// the ledger as pointer, the three declared outputs, and the next round's focus file.
// The focus file is declared and written whatever the verdict.
// A converged judge's focus file carries no targeting.
//
//testtiming:keep pins the judge call's outcome and ledger pointer per verdict, the three declared outputs and the well-formed empty next-round focus file
func TestBouncer_JudgeCall_Verdicts(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name        string
		verdict     string
		wantOutcome shedengine.Outcome
	}{
		{"CONVERGED is Done", "CONVERGED", shedengine.Done},
		{"CONTINUE is Stuck", "CONTINUE", shedengine.Stuck},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shuttle := judgeFakeShuttle(1, bouncerVerdictContent(tt.verdict), bouncerLedgerContent(1), true)
			b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

			ptr := shedfake.RequireOutcome(t, b, tt.wantOutcome)
			wantPointer := ledgerPath(cfg.RunDir, 1)
			if ptr.Path != wantPointer {
				t.Errorf("Call() pointer = %q; want %q", ptr.Path, wantPointer)
			}

			if len(shuttle.GotSpec.OutputFiles) != 3 {
				t.Errorf("recorded Spec.OutputFiles has %d entries; want 3", len(shuttle.GotSpec.OutputFiles))
			}
			judge := cfg.Models.Judge
			if got := shuttle.GotSpec.ModelChoice; got != judge {
				t.Errorf("recorded spec model choice = %+v; want the judge pair %+v", got, judge)
			}
			if judge == cfg.Models.Seed {
				t.Errorf("fixture judge pair equals the seed pair %+v; want them distinct", judge)
			}
			for _, path := range []string{verdictPath(cfg.RunDir, 1), ledgerPath(cfg.RunDir, 1), FocusPath(cfg.RunDir, 2)} {
				if _, err := os.Stat(path); err != nil {
					t.Errorf("os.Stat(%q) = %v; want nil (all three files exist)", path, err)
				}
			}

			raw, err := os.ReadFile(FocusPath(cfg.RunDir, 2))
			if err != nil {
				t.Fatalf("ReadFile(round-2-focus.md) = %v; want nil", err)
			}
			parsed, err := parseFocus(raw)
			if err != nil {
				t.Fatalf("parseFocus(...) error = %v; want nil", err)
			}
			if len(parsed.ExcludeLenses) != 0 {
				t.Errorf("parsed focus ExcludeLenses = %v; want empty", parsed.ExcludeLenses)
			}
			if len(parsed.Focus) != 0 {
				t.Errorf("parsed focus Focus = %v; want empty", parsed.Focus)
			}
		})
	}
}

// TestBouncer_JudgeCall_RefusedJudgment covers the judgments Go refuses and the rounds it leaves as recorded:
// a refused round archives its three judge outputs.
// It returns a counted Stuck whose Reason names the cause and the re-judge,
// and it runs no seam and escalates nothing.
func TestBouncer_JudgeCall_RefusedJudgment(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const blockingReview = "---\nverdict: BLOCKING\nfindings:\n  - id: f1\n    severity: BLOCKING\n    class: design\n    location: plan.md\n    summary: broken\n---\nreview\n"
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
		review      string
		replay      bool
		record      func(t *testing.T, cfg BouncerConfig)
		bounces     func() (int, int, bool, error)
		wantOutcome shedengine.Outcome
		wantCause   string
		wantSeams   []string
	}{
		{
			name: "CONVERGED over an open BLOCKING ledger entry", round: 1, verdict: "CONVERGED",
			ledger:      evidenceLedgerContent(t, 1, evidenceEntry{"alpha", "open", "scope", "BLOCKING"}),
			wantOutcome: shedengine.Stuck, wantCause: `ledger key "alpha" is open at severity BLOCKING`,
		},
		{
			name: "CONVERGED over a review with a BLOCKING finding", round: 1, verdict: "CONVERGED",
			ledger: bouncerLedgerContent(1), review: blockingReview,
			wantOutcome: shedengine.Stuck, wantCause: `review finding "f1" is BLOCKING`,
		},
		{
			name: "CONVERGED over an unparseable review", round: 1, verdict: "CONVERGED",
			ledger: bouncerLedgerContent(1), review: "no frontmatter\n",
			wantOutcome: shedengine.Stuck, wantCause: `the review does not parse: burler: review file must open with a "---" frontmatter delimiter line`,
		},
		{
			name: "a round 2 CONTINUE whose ledger drops a round 1 key", round: 2, verdict: "CONTINUE",
			previous: evidenceLedgerContent(t, 1, alpha), ledger: bouncerLedgerContent(2),
			wantOutcome: shedengine.Stuck, wantCause: `the ledger drops key "alpha" of round 1's ledger`,
		},
		{
			name: "a round 2 CONVERGED with a lossless ledger settles over a malformed round 1 ledger", round: 2, verdict: "CONVERGED",
			previous: "not a ledger\n", ledger: bouncerLedgerContent(2),
			wantOutcome: shedengine.Done, wantSeams: []string{"approve", "commit"},
		},
		{
			name: "a CONTINUE with a BLOCKING finding passes the guard", round: 1, verdict: "CONTINUE",
			ledger: bouncerLedgerContent(1), review: blockingReview,
			wantOutcome: shedengine.Stuck,
		},
		{
			name: "a replayed round 2 CONTINUE with a lossy ledger is re-judged", round: 2, verdict: "CONTINUE", replay: true,
			previous: evidenceLedgerContent(t, 1, alpha), ledger: evidenceLedgerContent(t, 2, beta),
			wantOutcome: shedengine.Stuck, wantCause: `the ledger drops key "alpha" of round 1's ledger`,
		},
		{
			name: "a replayed lossy round with an escalation record stands as recorded", round: 2, verdict: "CONTINUE", replay: true,
			previous: evidenceLedgerContent(t, 1, alpha), ledger: evidenceLedgerContent(t, 2, beta),
			record: func(t *testing.T, cfg BouncerConfig) {
				if err := writeEscalation(cfg.RunDir, 2, EscalationCircling, "brief\n", "notice", escalationState{}); err != nil {
					t.Fatalf("writeEscalation = %v; want nil", err)
				}
			},
			wantOutcome: shedengine.Stuck,
		},
		{
			name: "a replayed lossy round 2 CIRCLING with a pending accept settles", round: 2, verdict: "CIRCLING", replay: true,
			previous: evidenceLedgerContent(t, 1, alpha), ledger: evidenceLedgerContent(t, 2, beta), record: replayAccept,
			wantOutcome: shedengine.Done, wantSeams: []string{"approve", "commit"},
		},
		{
			name: "a refusal at the bounce budget blocks without escalating", round: 1, verdict: "CONVERGED",
			ledger:  evidenceLedgerContent(t, 1, evidenceEntry{"alpha", "open", "scope", "BLOCKING"}),
			bounces: spentBounces, wantOutcome: shedengine.Stuck, wantCause: `ledger key "alpha" is open at severity BLOCKING`,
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
			fx.Config.Bounces = tt.bounces
			b, cfg := fx.Build()

			review := tt.review
			if review == "" {
				review = bouncerReport(tt.round)
			}
			judged := bouncerJudgeFixture{round: tt.round, report: review}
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

			wantReason := fmt.Sprintf("refused round %d's %s judgment: %s; way forward: the round is re-judged", tt.round, tt.verdict, tt.wantCause)
			if !strings.HasSuffix(ptr.Reason, wantReason) {
				t.Errorf("Call() Reason = %q; want it to end in %q", ptr.Reason, wantReason)
			}
			if ptr.BudgetExempt {
				t.Error("Call() BudgetExempt = true; want the refusal counted")
			}
			for _, path := range outputs {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("os.Stat(%q) = %v; want the output archived away", path, err)
				}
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

//testtiming:keep pins the judge prompt's inputs: the facts and review paths, never the artifacts or the fixer report, and the Go-built parse-error decision-rule sentence
func TestBouncer_JudgeCall_PromptReadsFactsNotArtifacts(t *testing.T) {
	tiergate.Require(t, 0)
	shuttle := judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(1), true)
	b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
	layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

	shedfake.RequireOutcome(t, b, shedengine.Done)

	prompt := shuttle.GotSpec.Prompt
	for name, want := range map[string]string{
		"facts path":      factsPath(cfg.RunDir, 1),
		"review path":     filepath.Join(cfg.RunDir, cfg.ReportName(1)),
		"previous ledger": "(none)",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("judge prompt does not name the %s %q", name, want)
		}
	}
	for _, artifact := range cfg.ArtifactPaths {
		if strings.Contains(prompt, artifact) {
			t.Errorf("judge prompt names the artifact path %q; want the judge never pointed at the artifacts", artifact)
		}
	}
	if fixer := roundFixerReportPath(cfg.RunDir, 1); strings.Contains(prompt, fixer) {
		t.Errorf("judge prompt names the fixer-report path %q; want it absent", fixer)
	}
	if sentence := "A parse-error row for the latest round means `CONTINUE`"; !strings.Contains(prompt, sentence) {
		t.Errorf("judge prompt lacks the sentence %q", sentence)
	}
	if _, err := os.Stat(factsPath(cfg.RunDir, 1)); err != nil {
		t.Errorf("os.Stat(facts file) = %v; want nil after a judge call", err)
	}
	for _, out := range shuttle.GotSpec.OutputFiles {
		if out == factsPath(cfg.RunDir, 1) {
			t.Error("the facts file is a declared output file; want it an input only")
		}
	}
}

// TestBouncer_JudgeCall_PreviousLedgerHandling covers the previous ledger the judge prompt names:
// round N's judge reads round N-1's ledger when it parses, and the literal "(none)" when it is malformed or absent.
// The judged round's own report path is named alongside.
func TestBouncer_JudgeCall_PreviousLedgerHandling(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		// round is the round being judged.
		// Rounds below it are laid out with a report, a CONTINUE verdict, and the ledger body in priorLedger.
		round       int
		priorLedger func(round int) string
		// wantLedgerRound is the round whose ledger path the prompt names; zero wants "(none)".
		wantLedgerRound int
	}{
		{
			name:            "a valid prior ledger is named",
			round:           2,
			priorLedger:     bouncerLedgerContent,
			wantLedgerRound: 1,
		},
		{
			name:            "round three names round two's ledger",
			round:           3,
			priorLedger:     bouncerLedgerContent,
			wantLedgerRound: 2,
		},
		{
			name:        "a malformed prior ledger reads as none",
			round:       2,
			priorLedger: func(int) string { return "not frontmatter at all" },
		},
		{
			name:  "no prior ledger reads as none",
			round: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shuttle := judgeFakeShuttle(tt.round, bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(tt.round), true)
			b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
			var fixtures []bouncerJudgeFixture
			for round := 1; round <= tt.round; round++ {
				fixtures = append(fixtures, bouncerJudgeFixture{round: round, report: bouncerReport(round)})
			}
			layoutBouncerRun(t, cfg, fixtures)
			for round := 1; round < tt.round; round++ {
				if err := os.WriteFile(ledgerPath(cfg.RunDir, round), []byte(tt.priorLedger(round)), 0o644); err != nil {
					t.Fatalf("WriteFile(round-%d ledger) = %v; want nil", round, err)
				}
				if err := os.WriteFile(verdictPath(cfg.RunDir, round), []byte(bouncerVerdictContent("CONTINUE")), 0o644); err != nil {
					t.Fatalf("WriteFile(round-%d verdict) = %v; want nil", round, err)
				}
			}

			shedfake.RequireOutcome(t, b, shedengine.Done)

			prompt := shuttle.GotSpec.Prompt
			if wantReport := filepath.Join(cfg.RunDir, cfg.ReportName(tt.round)); !strings.Contains(prompt, wantReport) {
				t.Errorf("recorded Spec.Prompt does not contain round %d's report path %q", tt.round, wantReport)
			}
			if tt.wantLedgerRound == 0 {
				if !strings.Contains(prompt, "(none)") {
					t.Error("recorded Spec.Prompt does not contain the (none) literal for the previous ledger")
				}
				return
			}
			if want := ledgerPath(cfg.RunDir, tt.wantLedgerRound); !strings.Contains(prompt, want) {
				t.Errorf("recorded Spec.Prompt does not contain round %d's ledger path %q (previous_ledger)", tt.wantLedgerRound, want)
			}
		})
	}
}

// bouncerJudgeTestClock is the fixed instant the bouncer fixture resolves cfg.Now to.
// It makes archive-sibling filenames computable rather than discovered by directory scan.
var bouncerJudgeTestClock = time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)

// archivedSiblingPath returns the path original is archived to when the archive time is instant,
// and no same-second collision exists. It uses the timestamp format that archiving uses.
func archivedSiblingPath(original string, instant time.Time) string {
	dir := filepath.Dir(original)
	ext := filepath.Ext(original)
	base := strings.TrimSuffix(filepath.Base(original), ext)
	stamp := instant.UTC().Format(archiveTimestampFormat)
	return filepath.Join(dir, fmt.Sprintf("%s-%s%s", base, stamp, ext))
}

// assertJudgeDegraded asserts the three properties every judge-call degradation shares:
// an empty pointer, a nil error, and shedengine.Stuck (never shedengine.Done) as the outcome.
func assertJudgeDegraded(t *testing.T, outcome shedengine.Outcome, ptr shedengine.OutputPointer, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("Call() error = %v; want nil", err)
	}
	if outcome == shedengine.Done {
		t.Fatalf("Call() outcome = %q; want anything but %q on a degraded path", outcome, shedengine.Done)
	}
	if outcome != shedengine.Stuck {
		t.Errorf("Call() outcome = %q; want %q", outcome, shedengine.Stuck)
	}
	if ptr.Path != "" || ptr.GateAttempts != nil {
		t.Errorf("Call() pointer = %+v; want empty Path and no GateAttempts", ptr)
	}
	if ptr.Reason == "" {
		t.Errorf("Call() pointer = %+v; want the degrade cause on Reason", ptr)
	}
}

func TestBouncer_JudgeCall_Degradations(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name         string
		buildBouncer func(t *testing.T) (*Bouncer, BouncerConfig)
	}{
		{
			name: "UnreadableReportFile",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				b, cfg := newBouncerFixture(t, withShuttle(&shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}})).Build()
				reportPath := filepath.Join(cfg.RunDir, cfg.ReportName(1))
				if err := os.Mkdir(reportPath, 0o755); err != nil {
					t.Fatalf("Mkdir(report path) = %v; want nil", err)
				}
				return b, cfg
			},
		},
		{
			name: "EmptyReportFile",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				b, cfg := newBouncerFixture(t, withShuttle(&shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}})).Build()
				if err := os.WriteFile(filepath.Join(cfg.RunDir, cfg.ReportName(1)), []byte(""), 0o644); err != nil {
					t.Fatalf("WriteFile(empty report) = %v; want nil", err)
				}
				return b, cfg
			},
		},
		{
			name: "WhitespaceOnlyReportFile",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				b, cfg := newBouncerFixture(t, withShuttle(&shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}})).Build()
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: "   \n\t  \n"}})
				return b, cfg
			},
		},
		{
			name: "JudgeTemplateUnreadable",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				b, cfg := newBouncerFixture(t,
					withBareConfig(),
					withoutStencils("bouncer-template-judge"),
					withShuttle(&shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}),
					withClock(fixedClock(bouncerJudgeTestClock)),
				).Build()
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
				return b, cfg
			},
		},
		{
			name: "RubricUnreadable",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				b, cfg := newBouncerFixture(t, withShuttle(&shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}})).Build()
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
				if err := os.Remove(filepath.Join(cfg.StencilsDir, "bouncer", "bouncer-template-rubric.md")); err != nil {
					t.Fatalf("Remove(rubric) = %v; want nil", err)
				}
				return b, cfg
			},
		},
		{
			name: "FillFailure",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				b, cfg := newBouncerFixture(t,
					withBareConfig(),
					withStencilOverrides(map[string]string{
						// The template declares a marker the Go side does not supply.
						"bouncer-template-judge": "# Judge\n\n{{.unknown_marker}}\n",
					}),
					withShuttle(&shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}),
					withClock(fixedClock(bouncerJudgeTestClock)),
				).Build()
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
				return b, cfg
			},
		},
		{
			name: "UnreadableVerdictFile",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
				shuttle.DuringRun = func() {
					outputs := shuttle.GotSpec.OutputFiles
					// A directory in place of the verdict file makes os.ReadFile fail without relying on filesystem permission bits.
					// Those bits are unreliable to flip portably in a test.
					_ = os.Mkdir(outputs[0], 0o755)
					_ = os.WriteFile(outputs[1], []byte(bouncerLedgerContent(1)), 0o644)
				}
				b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
				return b, cfg
			},
		},
		{
			name: "UnparseableVerdictFile",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				shuttle := judgeFakeShuttle(1, "garbage, not frontmatter", bouncerLedgerContent(1), true)
				b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
				return b, cfg
			},
		},
		{
			name: "UnparseableLedgerFile",
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				shuttle := judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), "garbage, not frontmatter", true)
				b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
				return b, cfg
			},
		},
	}

	// A non-completion outcome that wrote nothing is one the harvest cannot rescue.
	for _, oc := range []shuttleengine.Outcome{shuttleengine.OutcomeTimeout} {
		tests = append(tests, struct {
			name         string
			buildBouncer func(t *testing.T) (*Bouncer, BouncerConfig)
		}{
			name: "NonCompletionOutcome_" + string(oc),
			buildBouncer: func(t *testing.T) (*Bouncer, BouncerConfig) {
				b, cfg := newBouncerFixture(t, withShuttle(&shedfake.Shuttle{Result: shuttleengine.Result{Outcome: oc}})).Build()
				layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
				return b, cfg
			},
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logBuf := logcapture.Capture(t)
			b, _ := tt.buildBouncer(t)

			outcome, ptr, err := b.Call(context.Background())
			assertJudgeDegraded(t, outcome, ptr, err)
			if logBuf.String() == "" {
				t.Error("Call() did not log a warning on a degraded path")
			}
		})
	}
}

//testtiming:keep pins that the harvest is keyed on judged(N): a written verdict settles the round whatever the run reported, and a non-completion with nothing written degrades
func TestBouncer_JudgeCall_Harvest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("NonCompletionOutcome_CONTINUE", func(t *testing.T) {
		shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}}
		shuttle.DuringRun = func() {
			outputs := shuttle.GotSpec.OutputFiles
			_ = os.WriteFile(outputs[0], []byte(bouncerVerdictContent("CONTINUE")), 0o644)
			_ = os.WriteFile(outputs[1], []byte(bouncerLedgerContent(1)), 0o644)
			// The focus file is not written: harvest is keyed on judged(n), not on whether the run reported completion.
		}
		b, cfg := newBouncerFixture(t, withShuttle(shuttle)).Build()
		layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

		ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
		wantPointer := ledgerPath(cfg.RunDir, 1)
		if ptr.Path != wantPointer {
			t.Errorf("Call() pointer = %q; want %q", ptr.Path, wantPointer)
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
		wantPointer := ledgerPath(cfg.RunDir, 1)
		if ptr.Path != wantPointer {
			t.Errorf("Call() pointer = %q; want %q", ptr.Path, wantPointer)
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
// It covers a judge that died, and one whose run errored, whether the call spawned that run or attached to it.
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
		// attached makes runErr the error of a live judge the call attached to.
		attached bool
	}{
		{"NeverStarted", shuttleengine.Result{Outcome: shuttleengine.OutcomeDied, NotStarted: true, StartError: "provider never became ready"}, nil, shuttleengine.ErrNotStarted, shuttleengine.ErrAgentDied, "provider never became ready", false},
		{"NeverStartedWithNoStartError", shuttleengine.Result{Outcome: shuttleengine.OutcomeDied, NotStarted: true}, nil, shuttleengine.ErrNotStarted, shuttleengine.ErrAgentDied, "", false},
		{"DiedAfterStarting", shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}, nil, shuttleengine.ErrAgentDied, shuttleengine.ErrNotStarted, "", false},
		{"EndedOnAPIErrorStall", shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded"}, nil, shuttleengine.ErrAgentDiedOnAPIError, shuttleengine.ErrNotStarted, "overloaded", false},
		{"RejectedModelBeforeTheStart", shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, NotStarted: true, StartError: "model rejected"}, nil, shuttleengine.ErrAgentDied, shuttleengine.ErrNotStarted, "api-error", false},
		{"RunErrored", shuttleengine.Result{}, startRefused, startRefused, shuttleengine.ErrAgentDied, "resource temporarily unavailable", false},
		{"AttachedRunErrored", shuttleengine.Result{}, startRefused, startRefused, shuttleengine.ErrAgentDied, "resource temporarily unavailable", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logcapture.Capture(t)
			shuttle := &shedfake.Shuttle{Result: tt.result, Err: tt.runErr}
			if tt.attached {
				shuttle = &shedfake.Shuttle{AttachFound: true, AttachErr: tt.runErr}
			}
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
			name: "LedgerPresentVerdictAbsent",
			debris: func(cfg BouncerConfig) map[string]string {
				return map[string]string{ledgerPath(cfg.RunDir, 1): bouncerLedgerContent(1)}
			},
		},
		{
			name: "BothPresentVerdictUnparseable",
			debris: func(cfg BouncerConfig) map[string]string {
				return map[string]string{
					verdictPath(cfg.RunDir, 1): "garbage, not frontmatter",
					ledgerPath(cfg.RunDir, 1):  bouncerLedgerContent(1),
				}
			},
		},
		{
			name: "BothPresentLedgerUnparseable",
			debris: func(cfg BouncerConfig) map[string]string {
				return map[string]string{
					verdictPath(cfg.RunDir, 1): bouncerVerdictContent("CONVERGED"),
					ledgerPath(cfg.RunDir, 1):  "garbage, not frontmatter",
				}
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

			ptr := shedfake.RequireOutcome(t, b, shedengine.Done)
			if !shuttle.Called {
				t.Error("Call() did not invoke the shuttle seam; debris must not be mistaken for judged(N)")
			}
			if wantPointer := ledgerPath(cfg.RunDir, 1); ptr.Path != wantPointer {
				t.Errorf("Call() pointer = %q; want %q", ptr.Path, wantPointer)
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
