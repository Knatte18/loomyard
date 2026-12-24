// bouncer_amendment_test.go covers the Bouncer's review generation over a changed subject:
// the archive, the generation record, the amendment allowance and the note that scopes an amendment's review.

package shedadapters

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// amendmentRubricBody is a rubric that renders the amendment note, so a seed prompt shows it.
const amendmentRubricBody = "# Rubric\n\nAmendment: {{.amendment}}\n"

// amendmentDesignWrong is a ledger entry that keeps the soft-cap rule from accepting a round.
var amendmentDesignWrong = taggedEntry{"alpha", "open", "design", "MEDIUM", "design-wrong"}

// amendmentChangedSubject is a document subject with its own hash and base, the subject an amendment reviews.
var amendmentChangedSubject = Subject{Kind: SubjectDocument, Hash: "hash-2", Base: "base-2"}

// withAmendConfig returns an option that sets the amendment allowance and the hard cap,
// and the Bounces seam unless bounces is nil.
func withAmendConfig(allowance, hardCap int, bounces func() (int, int, bool, error)) reentryOption {
	return func(h *reentry, cfg *BouncerConfig) {
		cfg.AmendAllowance = allowance
		cfg.HardCap = hardCap
		if bounces != nil {
			cfg.Bounces = bounces
		}
	}
}

// amendmentRoundsRow returns a row that runs an amendment of stuckRounds CONTINUE rounds that return Stuck.
// Each round is budget-exempt exactly when wantExempt is set.
// When escalates is set, a further CONTINUE round escalates to the hard cap, offering accept alone.
func amendmentRoundsRow(name string, allowance, hardCap int, bounces func() (int, int, bool, error), stuckRounds int, wantExempt, escalates bool) amendmentRow {
	return amendmentRow{name, func(t *testing.T) {
		verdict := "CONTINUE"
		ledger := func(round int) string { return taggedLedgerContent(round, amendmentDesignWrong) }
		h := newAmendment(t, &verdict, ledger, withAmendConfig(allowance, hardCap, bounces))
		h.layoutSettledRound1(h.subject, nil)
		h.subject = amendmentChangedSubject
		shedfake.RequireOutcome(t, h.b, shedengine.Stuck)

		for round := 1; round <= stuckRounds; round++ {
			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: round, report: bouncerReport(round)}})
			ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck)
			if ptr.BudgetExempt != wantExempt {
				t.Errorf("round %d BudgetExempt = %v; want %v", round, ptr.BudgetExempt, wantExempt)
			}
		}
		if !escalates {
			return
		}
		round := stuckRounds + 1
		layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: round, report: bouncerReport(round)}})
		ptr := shedfake.RequireOutcome(t, h.b, shedengine.Awaiting)
		requireReasonContains(t, ptr.Reason, "cause: hard-cap", "lym loom circling accept")
		if strings.Contains(ptr.Reason, "lym loom circling continue") {
			t.Errorf("Reason = %q; want no continue verb at the hard cap", ptr.Reason)
		}
	}}
}

//testtiming:keep pins the new generation a changed subject starts: its archive and records, the allowance and hard cap, the note a seed reads, and the paths that degrade or return an error
func TestBouncer_Amendment(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	codeSubject := Subject{Kind: SubjectCode, MergeBase: "merge-base-1", Base: "merge-base-1", Head: "head-1", FullHash: "full-1", PatchID: "patch-1", Patch: []byte("settled diff")}

	tests := []amendmentRow{
		{"ChangedSubjectArchivesStartsAnAmendmentAndJudgesWithoutASecondArchive", func(t *testing.T) {
			verdict := "CONVERGED"
			h := newAmendment(t, &verdict, nil, withAmendConfig(2, 0, nil))
			h.layoutSettledRound1(h.subject, nil)
			h.subject = amendmentChangedSubject

			if ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck); !ptr.GenerationStart {
				t.Error("seed Stuck GenerationStart = false; want true")
			}
			if _, err := os.Stat(archivedRunDirPath(h.cfg.RunDir, h.now, "")); err != nil {
				t.Errorf("archived run directory missing: %v; want the generation archived", err)
			}
			if generation := h.generation(); generation.Number != 2 || !generation.Amendment || generation.Base != "base-1" {
				t.Errorf("generation record = %+v; want generation 2, an amendment on base base-1", generation)
			}
			h.requireSeedPromptHolds("since commit base-1")

			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if got := archivedSiblings(t, h.cfg.RunDir); got != 1 {
				t.Errorf("archived siblings = %d; want 1, the second Call archives nothing", got)
			}
			if record := h.settleRecord(); record.Generation != 2 {
				t.Errorf("settle record generation = %d; want 2", record.Generation)
			}
		}},
		amendmentRoundsRow("AllowanceOneWithCountOneRunsTheSoftCapRuleAndEscalatesHardCapAtRoundTwo", 1, 0, func() (int, int, bool, error) { return 1, 3, true, nil }, 1, true, true),
		amendmentRoundsRow("AllowanceAboveTheBounceBudgetRunsTheSoftCapRuleAtThePerchBudget", 3, 0, func() (int, int, bool, error) { return 2, 2, true, nil }, 1, true, false),
		amendmentRoundsRow("HardCapClampsTheAllowanceHardCap", 3, 3, func() (int, int, bool, error) { return 0, 5, true, nil }, 2, false, true),
		{"AllowanceZeroSettlesWithoutAReviewAndAnUnchangedReentryIsDone", func(t *testing.T) {
			verdict := "CONVERGED"
			h := newAmendment(t, &verdict, nil, withAmendConfig(0, 0, nil))
			h.layoutSettledRound1(h.subject, nil)
			h.subject = amendmentChangedSubject

			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if record := h.settleRecord(); record.Generation != 2 || record.Round != 0 || !record.Settled {
				t.Errorf("settle record = generation %d round %d settled %t; want a settled round-0 record of generation 2", record.Generation, record.Round, record.Settled)
			}
			if generation := h.generation(); generation.Number != 2 || !generation.Amendment {
				t.Errorf("generation record = %+v; want generation 2 marked amendment", generation)
			}

			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if len(h.shuttle.Specs) != 0 {
				t.Errorf("shuttle runs = %d; want none", len(h.shuttle.Specs))
			}
			if got := archivedSiblings(t, h.cfg.RunDir); got != 1 {
				t.Errorf("archived siblings = %d; want 1, the re-entry archives nothing", got)
			}
		}},
		{"FullGenerationCarriesTheNumberAloneAndKeepsThePerchBudget", func(t *testing.T) {
			verdict := "CONTINUE"
			ledger := func(round int) string { return taggedLedgerContent(round, amendmentDesignWrong) }
			h := newAmendment(t, &verdict, ledger, withAmendConfig(0, 0, func() (int, int, bool, error) { return 1, 3, true, nil }), func(h *reentry, cfg *BouncerConfig) {
				cfg.FullGeneration = true
			})
			h.layoutSettledRound1(h.subject, nil)
			h.subject = amendmentChangedSubject

			if ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck); !ptr.GenerationStart {
				t.Error("seed Stuck GenerationStart = false; want true")
			}
			if generation := h.generation(); generation.Number != 2 || generation.Amendment || generation.Base != "" {
				t.Errorf("generation record = %+v; want generation 2 alone", generation)
			}
			h.requireSeedPromptHolds("Amendment: none")

			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
			if ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck); ptr.BudgetExempt {
				t.Error("round 1 BudgetExempt = true; want the perch's budget, not reached at count 1 of 3")
			}
			if _, _, _, exists, err := readCirclingDecision(h.cfg.RunDir, 1); err != nil || exists {
				t.Errorf("round 1 decision exists = %v, error %v; want none", exists, err)
			}
			if got := archivedSiblings(t, h.cfg.RunDir); got != 1 {
				t.Errorf("archived siblings = %d; want 1, the second Call archives nothing", got)
			}
		}},
		{"CodeAmendmentNamesTheStoredPatchAndTheWorkingTreeDiff", func(t *testing.T) {
			verdict := "CONVERGED"
			h := newAmendment(t, &verdict, nil, withAmendConfig(2, 0, nil))
			h.layoutSettledRound1(codeSubject, codeSubject.Patch)
			h.subject = Subject{Kind: SubjectCode, MergeBase: "merge-base-1", Base: "merge-base-1", Head: "head-2", FullHash: "full-2", PatchID: "patch-2"}

			shedfake.RequireOutcome(t, h.b, shedengine.Stuck)
			h.requireSeedPromptHolds(filepath.Join(h.cfg.RunDir, settlePatchFile), "working-tree diff against the current merge base")
			if patch, err := os.ReadFile(filepath.Join(h.cfg.RunDir, settlePatchFile)); err != nil || string(patch) != "settled diff" {
				t.Errorf("stored patch = %q, %v; want it carried into the new generation", patch, err)
			}
		}},
		{"FailedArchiveDegradesToAStuckWithTheRunDirectoryUntouched", func(t *testing.T) {
			verdict := "CONVERGED"
			h := newAmendment(t, &verdict, nil, withAmendConfig(2, 0, nil))
			h.layoutSettledRound1(h.subject, nil)
			h.subject = amendmentChangedSubject
			parent := filepath.Dir(h.cfg.RunDir)
			permkit.Chmod(t, parent, 0o555)

			if ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck); ptr.GenerationStart {
				t.Error("degraded Stuck GenerationStart = true; want false")
			}
			if len(h.shuttle.Specs) != 0 {
				t.Errorf("shuttle runs = %d; want none", len(h.shuttle.Specs))
			}
			if _, err := os.Stat(verdictPath(h.cfg.RunDir, 1)); err != nil {
				t.Errorf("round 1's verdict is gone: %v; want the run directory untouched", err)
			}
			if generation := h.generation(); generation.Number != 1 {
				t.Errorf("generation record number = %d; want 1", generation.Number)
			}
		}},
		{"SeedAfterAFailedCallCarriesTheMarkAndAReBounceDoesNot", func(t *testing.T) {
			verdict := "CONVERGED"
			h := newAmendment(t, &verdict, nil, withAmendConfig(2, 0, nil))
			// The state a Call leaves when it fails between its archive and its seed.
			settledAt := h.now.UTC().Format(time.RFC3339)
			if err := writeGenerationRecord(h.cfg.RunDir, generationRecord{Number: 2, Amendment: true, Base: "base-1"}); err != nil {
				t.Fatalf("writeGenerationRecord() = %v; want nil", err)
			}
			if err := writeSettleRecord(h.cfg.RunDir, settleRecord{Subject: h.subject, Base: "base-1", Generation: 1, Round: 1, SettledAt: settledAt, Settled: true}, nil); err != nil {
				t.Fatalf("writeSettleRecord() = %v; want nil", err)
			}
			h.subject = amendmentChangedSubject

			if ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck); !ptr.GenerationStart {
				t.Error("seed Stuck GenerationStart = false; want true")
			}
			if ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck); ptr.GenerationStart {
				t.Error("re-bounce Stuck GenerationStart = true; want false")
			}
			if got := len(h.seedPrompts()); got != 1 {
				t.Errorf("seed spawns = %d; want 1", got)
			}
		}},
		{"InterruptedSettleAtASpentBudgetThenAChangedSubjectReturnsTheSeedStuck", func(t *testing.T) {
			verdict := "CONVERGED"
			h := newAmendment(t, &verdict, nil, withAmendConfig(2, 0, func() (int, int, bool, error) { return 3, 3, true, nil }))
			if err := h.settleRoundOne(errReentryCommit); !errors.Is(err, errReentryCommit) {
				t.Fatalf("first Call() error = %v; want the commit failure", err)
			}
			h.commitErr = nil
			h.subject = amendmentChangedSubject

			ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck)
			if !ptr.GenerationStart || ptr.BudgetExempt {
				t.Errorf("pointer = %+v; want the seed's Stuck marked GenerationStart", ptr)
			}
		}},
		{"JudgeSubjectChangeStartsTheAmendmentFromTheJudgeBase", func(t *testing.T) {
			verdict := "CONVERGED"
			h := newAmendment(t, &verdict, nil, withAmendConfig(2, 0, nil))
			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{
				round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONVERGED"), ledger: bouncerLedgerContent(1),
			}})
			judged := generationRecord{Number: 1, JudgeSubject: h.subject, JudgeBase: "judge-base", JudgeAt: h.now.UTC().Format(time.RFC3339)}
			if err := writeGenerationRecord(h.cfg.RunDir, judged); err != nil {
				t.Fatalf("writeGenerationRecord() = %v; want nil", err)
			}
			h.subject = amendmentChangedSubject

			shedfake.RequireOutcome(t, h.b, shedengine.Stuck)
			if generation := h.generation(); generation.Number != 2 || !generation.Amendment || generation.Base != "judge-base" {
				t.Errorf("generation record = %+v; want generation 2, an amendment on judge-base", generation)
			}
			h.requireSeedPromptHolds("since commit judge-base")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t)
		})
	}
}
