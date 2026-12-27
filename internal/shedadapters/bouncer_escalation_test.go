// bouncer_escalation_test.go covers the Bouncer escalating a CIRCLING ruling or a spent budget to the run's parent.
// It checks the escalation record it writes, the Awaiting it returns, and how it acts on the recorded decision.

package shedadapters

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the escalation's Awaiting pointer and reason, the record and notice it writes, the cause it picks, the accept-only offer at the hard cap and that a re-call leaves the record untouched
func TestBouncer_Escalation_AwaitsWithTheRecordAndLeavesItUntouched(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		verdict string
		bounces func() (int, int, bool, error)
		hardCap int
		// passBlocking turns BlockingEscalates off, so the soft-cap rule settles the round.
		passBlocking bool
		wantCause    EscalationCause
	}{
		{name: "a spent budget over a CONTINUE", verdict: "CONTINUE", bounces: spentBounces, wantCause: EscalationBudget},
		// An open BLOCKING entry in the soft-cap rule's window escalates budget, even over a CIRCLING verdict.
		{name: "a spent budget over a CIRCLING is budget", verdict: "CIRCLING", bounces: spentBounces, wantCause: EscalationBudget},
		{name: "a guarded CIRCLING below budget is circling", verdict: "CIRCLING", bounces: belowBounces, wantCause: EscalationCircling},
		{name: "a spent budget at the hard cap offers only accept", verdict: "CONTINUE", bounces: spentBounces, hardCap: 2, wantCause: EscalationBudget},
		{name: "a design-wrong finding at the hard cap escalates hard-cap", verdict: "CONTINUE", bounces: spentBounces, hardCap: 2, passBlocking: true, wantCause: EscalationHardCap},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, cfg, shuttle := escalationBouncer(t, tt.verdict, func(c *BouncerConfig) {
				c.Bounces, c.HardCap, c.BlockingEscalates = tt.bounces, tt.hardCap, !tt.passBlocking
			})

			ptr := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
			if want := ledgerPath(cfg.RunDir, 2); ptr.Path != want {
				t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
			}
			atCap := tt.hardCap != 0 && 2 >= tt.hardCap
			requireReasonContains(t, ptr.Reason, "round 2", "cause: "+string(tt.wantCause), escalationPath(cfg.RunDir, 2), "lym loom circling accept my-task", "lym loom resume")
			if strings.Contains(ptr.Reason, "lym loom circling continue") == atCap {
				t.Errorf("Reason = %q; want it to name the continue verb exactly when the round is below the hard cap", ptr.Reason)
			}
			notice := requireEscalation(t, cfg, tt.wantCause)
			requireEscalationState(t, cfg, escalationState{atHardCap: atCap})
			if notice == "" || ptr.ParentNotice != notice {
				t.Errorf("ParentNotice = %q, notice file = %q; want them equal and non-empty", ptr.ParentNotice, notice)
			}
			brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2))
			if err != nil || strings.Contains(string(brief), "lym loom circling continue") == atCap {
				t.Errorf("escalation brief = %q, err = %v; want the continue verb exactly when the round is below the hard cap", brief, err)
			}
			if _, err := os.Stat(FocusPath(cfg.RunDir, 3)); err != nil {
				t.Errorf("round-3 focus file = %v; want ensureFocus to have written it", err)
			}
			if shuttle.Called {
				t.Error("Call() spawned a run; want none")
			}

			second := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
			if !reflect.DeepEqual(second, ptr) {
				t.Errorf("second Call() pointer = %+v; want %+v", second, ptr)
			}
			if got, _ := os.ReadFile(escalationPath(cfg.RunDir, 2)); !bytes.Equal(got, brief) {
				t.Errorf("escalation record changed on the re-call:\n%q\nwant\n%q", got, brief)
			}
		})
	}
}

// TestBouncer_Escalation_RecordedDecision covers how a recorded circling decision settles an escalation of any cause.
// A continue returns Stuck, exempt from the budget for a budget cause or at a spent budget.
// At the hard cap a continue is moved aside and the round re-escalates with cause hard-cap.
// An accept approves, commits and returns Done, and a re-entry afterwards archives the settled generation.
//
//testtiming:keep pins how a recorded decision settles an escalation of any cause: continue is exempt from the budget for a budget cause or at a spent budget, re-escalates at the hard cap, and accept approves, commits and clears
func TestBouncer_Escalation_RecordedDecision(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		verdict   string
		bounces   func() (int, int, bool, error)
		hardCap   int
		preRecord EscalationCause
		decision  CirclingDecision
		// grant records the segment's hard-cap grant before the decision.
		grant          bool
		wantCause      EscalationCause
		wantExempt     bool
		wantReEscalate bool
	}{
		{name: "continue over a budget escalation", verdict: "CONTINUE", bounces: spentBounces, decision: CirclingContinue, wantCause: EscalationBudget, wantExempt: true},
		{name: "continue over a budget escalation at the hard cap in a segment holding a grant runs another round", verdict: "CONTINUE", bounces: spentBounces, hardCap: 2, grant: true, decision: CirclingContinue, wantCause: EscalationBudget, wantExempt: true},
		{name: "continue over a circling escalation", verdict: "CIRCLING", bounces: belowBounces, decision: CirclingContinue, wantCause: EscalationCircling},
		{name: "continue over a circling escalation at a spent budget is exempt", verdict: "CIRCLING", bounces: spentBounces, preRecord: EscalationCircling, decision: CirclingContinue, wantCause: EscalationCircling, wantExempt: true},
		{name: "continue over a budget escalation at the hard cap re-escalates hard-cap", verdict: "CONTINUE", bounces: spentBounces, hardCap: 2, decision: CirclingContinue, wantCause: EscalationBudget, wantReEscalate: true},
		{name: "accept over a budget escalation", verdict: "CONTINUE", bounces: spentBounces, decision: CirclingAccept, wantCause: EscalationBudget},
		{name: "accept over a circling escalation", verdict: "CIRCLING", bounces: belowBounces, decision: CirclingAccept, wantCause: EscalationCircling},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seams := &circlingSeams{}
			b, cfg, shuttle := escalationBouncer(t, tt.verdict, func(c *BouncerConfig) { seams.install(c); c.Bounces = tt.bounces; c.HardCap = tt.hardCap })
			if tt.preRecord != "" {
				if err := writeEscalation(cfg.RunDir, 2, tt.preRecord, "brief\n", "notice", escalationState{}); err != nil {
					t.Fatalf("writeEscalation(%q) = %v; want nil", tt.preRecord, err)
				}
			}
			shedfake.RequireOutcome(t, b, shedengine.Awaiting)
			if tt.grant {
				if round, err := RecordHardCapGrant(cfg.RunDir, time.Now()); err != nil || round != 2 {
					t.Fatalf("RecordHardCapGrant() = %d, %v; want 2, nil", round, err)
				}
			}
			if round, cause, err := RecordCirclingDecision(cfg.RunDir, tt.decision); err != nil || round != 2 || cause != tt.wantCause {
				t.Fatalf("RecordCirclingDecision(%s) = (%d, %q, %v); want (2, %q, nil)", tt.decision, round, cause, err, tt.wantCause)
			}

			if tt.wantReEscalate {
				ptr := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
				requireReasonContains(t, ptr.Reason, "cause: hard-cap", "lym loom circling accept my-task")
				if strings.Contains(ptr.Reason, "lym loom circling continue") {
					t.Errorf("Reason = %q; want no continue verb at the hard cap", ptr.Reason)
				}
				if cause, notice, exists, err := readEscalation(cfg.RunDir, 2); err != nil || !exists || cause != EscalationHardCap || notice == "" {
					t.Errorf("readEscalation = (%q, %q, %v, %v); want a hard-cap record with a notice", cause, notice, exists, err)
				}
				if _, err := os.Stat(circlingDecisionPath(cfg.RunDir, 2)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("Stat(decision file) = %v; want it moved aside", err)
				}
				for _, pattern := range []string{"round-2-escalation-*.md", "round-2-parent-notice-*.md", "round-2-circling-decision-*.md"} {
					if matches, err := filepath.Glob(filepath.Join(cfg.RunDir, pattern)); err != nil || len(matches) != 1 {
						t.Errorf("Glob(%s) = %v, %v; want one retired sibling", pattern, matches, err)
					}
				}
				if round, cause, err := RecordCirclingDecision(cfg.RunDir, CirclingAccept); err != nil || round != 2 || cause != EscalationHardCap {
					t.Fatalf("RecordCirclingDecision(accept) = (%d, %q, %v); want (2, hard-cap, nil)", round, cause, err)
				}
				shedfake.RequireOutcome(t, b, shedengine.Done)
				if _, cause, settled, _, err := readCirclingDecision(cfg.RunDir, 2); err != nil || !settled || cause != EscalationHardCap {
					t.Errorf("readCirclingDecision = (cause %q, settled %v, %v); want settled with cause hard-cap", cause, settled, err)
				}
				if shuttle.Called {
					t.Error("Call() spawned a run; want none")
				}
				return
			}

			if tt.decision == CirclingContinue {
				ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
				if want := ledgerPath(cfg.RunDir, 2); ptr.Path != want {
					t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
				}
				if ptr.BudgetExempt != tt.wantExempt {
					t.Errorf("BudgetExempt = %v; want %v", ptr.BudgetExempt, tt.wantExempt)
				}
				if _, err := os.Stat(FocusPath(cfg.RunDir, 3)); err != nil || len(seams.order) != 0 || shuttle.Called {
					t.Errorf("round-3 focus = %v, seams %v, spawned %v; want the focus file, no seam and no run", err, seams.order, shuttle.Called)
				}
				return
			}

			ptr := shedfake.RequireOutcome(t, b, shedengine.Done)
			if want := ledgerPath(cfg.RunDir, 2); ptr.Path != want {
				t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
			}
			if got := strings.Join(seams.order, ","); got != "approve,commit" {
				t.Errorf("seam order = %q; want approve,commit", got)
			}
			if _, _, settled, automatic, _, err := readCirclingFile(cfg.RunDir, 2); err != nil || !settled || automatic {
				t.Errorf("readCirclingFile settled = %v, automatic = %v, err = %v; want a settled parent accept", settled, automatic, err)
			}

			// A re-entry after the accept clears and re-seeds, whatever the settled round's verdict.
			shedfake.RequireOutcome(t, b, shedengine.Stuck)
			if _, err := os.Stat(archivedRunDirPath(cfg.RunDir, bouncerJudgeTestClock, "")); err != nil {
				t.Errorf("expected the next Call to archive the settled generation: %v", err)
			}
		})
	}
}

func TestBouncer_Escalation_MissingStencilStillAwaitsWithThePlainReason(t *testing.T) {
	tiergate.Require(t, 0)
	b, cfg, _ := escalationBouncer(t, "CONTINUE", func(c *BouncerConfig) { c.Bounces = spentBounces }, withoutStencils("bouncer-template-escalation"))

	ptr := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
	requireEscalation(t, cfg, EscalationBudget)
	requireReasonContains(t, ptr.Reason, "round 2", "cause: budget", "lym loom circling accept my-task", "lym loom resume")
	if strings.Contains(ptr.Reason, "brief at") {
		t.Errorf("Reason = %q; want no brief path when the render failed", ptr.Reason)
	}
	if ptr.ParentNotice != "" {
		t.Errorf("ParentNotice = %q; want none", ptr.ParentNotice)
	}
	if _, err := os.Stat(parentNoticePath(cfg.RunDir, 2)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(parent notice) = %v; want it absent", err)
	}
}

func TestBouncer_Escalation_FailedRecordWriteErrorsNamingTheWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	b, cfg, _ := escalationBouncer(t, "CONTINUE", func(c *BouncerConfig) { c.Bounces = spentBounces })
	noticePath := parentNoticePath(cfg.RunDir, 2)
	if err := os.Mkdir(noticePath, 0o755); err != nil {
		t.Fatalf("Mkdir(parent notice path) = %v; want nil", err)
	}

	_, _, err := b.Call(context.Background())
	if err == nil {
		t.Fatal("Call() error = nil; want the failed notice write")
	}
	for _, want := range []string{"write parent notice", noticePath, "way forward:", "lym loom start"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Call() error %q lacks %q", err.Error(), want)
		}
	}
}

func TestBouncer_Escalation_MalformedRecordHaltsStuckNamingTheWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	b, cfg, _ := escalationBouncer(t, "CONTINUE", func(c *BouncerConfig) { c.Bounces = spentBounces })
	if err := os.WriteFile(escalationPath(cfg.RunDir, 2), []byte("not frontmatter\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(escalation record) = %v; want nil", err)
	}

	ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
	requireReasonContains(t, ptr.Reason, "round 2", "unreadable", "way forward:", escalationPath(cfg.RunDir, 2), "lym loom start")
	if ptr.ParentNotice != "" {
		t.Errorf("ParentNotice = %q; want none", ptr.ParentNotice)
	}
}

func TestBouncer_HaltRunsTheHaltSeam(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		cause     EscalationCause
		haltErr   error
		restep    bool
		wantCalls int
	}{
		{name: "circling", cause: EscalationCircling, wantCalls: 1},
		{name: "budget", cause: EscalationBudget, wantCalls: 1},
		{name: "decision", cause: EscalationDecision},
		{name: "a re-step over a recorded escalation", cause: EscalationCircling, restep: true, wantCalls: 1},
		{name: "a failing seam", cause: EscalationBudget, haltErr: errors.New("reap refused"), wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			recordExistedAtCall := false
			b, cfg, _ := escalationBouncer(t, "CONTINUE", func(c *BouncerConfig) {
				c.OnHalt = func() error {
					calls++
					if _, err := os.Stat(escalationPath(c.RunDir, 2)); err == nil {
						recordExistedAtCall = true
					}
					return tt.haltErr
				}
			})

			rounds := 1
			if tt.restep {
				rounds = 2
			}
			for range rounds {
				if outcome, _, err := b.escalate(2, tt.cause, shedengine.OutputPointer{}); err != nil || outcome != shedengine.Awaiting {
					t.Fatalf("escalate(2, %s) = %q, %v; want awaiting, nil", tt.cause, outcome, err)
				}
			}
			requireEscalation(t, cfg, tt.cause)
			if calls != tt.wantCalls || recordExistedAtCall {
				t.Errorf("OnHalt calls = %d, record existed at the call = %v; want %d calls before the record", calls, recordExistedAtCall, tt.wantCalls)
			}
			if tt.haltErr != nil {
				brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2))
				if err != nil || !strings.Contains(string(brief), "reap refused") || !strings.Contains(string(brief), "lym harden sandbox clear") {
					t.Errorf("escalation brief = %q, %v; want the failure and `lym harden sandbox clear`", brief, err)
				}
			}
		})
	}
}

// TestBouncer_AutoAccept covers BouncerConfig.AutoAccept.
// A spent budget over a verdict this call's judge just wrote settles as an automatic accept.
// A BlockingEscalates round whose ledger holds an open BLOCKING entry escalates to the parent with cause budget.
// A ledger that loses a BLOCKING finding of the round's review is refused instead of accepted.
func TestBouncer_AutoAccept(t *testing.T) {
	tiergate.Require(t, 0)
	gating := evidenceEntry{"alpha", "open", "design", "MEDIUM"}
	tests := []struct {
		name              string
		verdict           string
		harvest           bool
		autoAccept        bool
		blockingEscalates bool
		escalateDecisions bool
		operatorSettles   bool
		// A hardCap of 0 sets none.
		hardCap int
		// report replaces round 2's review report; empty keeps the report with no findings.
		report string
		// fixerReport is round 2's fixer report; empty writes none.
		fixerReport string
		// ledger is the judged round's ledger; nil holds the one open gating entry.
		ledger []evidenceEntry
		// hardNames is the review finding ids the ledger's `hard` entry names; empty names none.
		hardNames string
		// rationale is the judge's rationale; empty keeps one that names no finding.
		rationale   string
		bounces     func() (int, int, bool, error)
		escalated   bool
		decide      CirclingDecision
		wantOutcome shedengine.Outcome
		// wantCause is the escalation cause an Awaiting or an operatorSettles row writes.
		wantCause EscalationCause
		// A nil liveRed tells none.
		liveRed func(round int) (bool, error)
		// wantUnreadable, wantLiveRed and wantAtHardCap are marks the record of a wantCause row must carry.
		wantUnreadable, wantLiveRed, wantAtHardCap bool
		// wantDetail and wantDetailAlso are text the escalation brief must carry.
		wantDetail, wantDetailAlso string
		// wantReason is text the pointer's Reason must carry.
		wantReason string
		// wantSettled expects a settled accept on disk whose automatic value is wantAutomaticValue.
		wantSettled        bool
		wantAutomaticValue bool
		wantExempt         bool
		// wantJudgeKept expects round 2's verdict and ledger files still in place, so no rejudge archived them.
		wantJudgeKept bool
		// wantSnapshot expects round 2's decision snapshot on disk.
		wantSnapshot bool
		// wantCarried, when non-nil, is the keys of the findings the accept carries over, sorted.
		wantCarried []string
	}{
		{name: "BlockingEscalates accepts a ledger with no open BLOCKING entry and carries its open findings", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"beta", "open", "design", "MEDIUM"}, {"gone", "resolved", "design", "BLOCKING"}},
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true, wantCarried: []string{"beta"}},
		{name: "BlockingEscalates escalates an open BLOCKING entry to the parent instead of accepting", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)"},
		{name: "a BLOCKING review finding the ledger omits is refused", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			report:      decisionReviewContent(blockingDesign),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}},
			wantOutcome: shedengine.Stuck, wantReason: `review finding "F1" is BLOCKING`},
		{name: "a BLOCKING review finding the ledger downgrades is refused when the rationale names only another id", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			report:    decisionReviewContent(blockingDesign),
			ledger:    []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "design", "MEDIUM"}},
			hardNames: "F1", rationale: "F10 is mislabelled",
			wantOutcome: shedengine.Stuck, wantReason: `review finding "F1" is BLOCKING`},
		{name: "a BLOCKING review finding the ledger wrongly closes is refused", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			report:      decisionReviewContent(blockingDesign),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "resolved", "design", "BLOCKING"}},
			hardNames:   "F1",
			wantOutcome: shedengine.Stuck, wantReason: `review finding "F1" is BLOCKING`},
		{name: "a BLOCKING review finding ruled down with its id in the rationale is accepted and carried over", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			report:    decisionReviewContent(blockingDesign),
			ledger:    []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "design", "MEDIUM"}},
			hardNames: "F1", rationale: "F1 is mislabelled",
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true, wantCarried: []string{"hard"}},
		{name: "a BLOCKING review finding closed as fixed escalates while no verification confirms the fix", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			report:      decisionReviewContent(blockingDesign),
			fixerReport: fixedF1Report,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "resolved", "design", "BLOCKING"}},
			hardNames:   "F1", rationale: "F1 is fixed",
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)"},
		{name: "a decision escalation at the spent budget names the BLOCKING review finding the ledger omits", verdict: "CONTINUE", harvest: true, blockingEscalates: true, escalateDecisions: true, bounces: spentBounces,
			report:      decisionReviewContent(lowDecision, blockingDesign),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationDecision, wantDetail: `review finding "F1" is BLOCKING and no ledger entry names it`},
		{name: "a BLOCKING review finding the ledger gives class decision is refused on the decision route", verdict: "CONTINUE", harvest: true, blockingEscalates: true, escalateDecisions: true, bounces: spentBounces,
			report:      decisionReviewContent(lowDecision, blockingDesign),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "decision", "BLOCKING"}},
			hardNames:   "F1",
			wantOutcome: shedengine.Awaiting, wantCause: EscalationDecision, wantDetail: `the ledger closes it, downgrades it or gives it class decision`},
		{name: "a BLOCKING review finding closed as fixed under class decision is reopened under its own class", verdict: "CONTINUE", harvest: true, blockingEscalates: true, escalateDecisions: true, bounces: spentBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"D2", "BLOCKING", "decision"}, blockingDesign),
			fixerReport: "---\ndispositions:\n  - id: D2\n    disposition: fixed\n  - id: F1\n    disposition: fixed\n---\n",
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "resolved", "decision", "BLOCKING"}},
			hardNames:   "D2, F1", rationale: "D2 and F1 are fixed",
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)"},
		{name: "BlockingEscalates off leaves an open BLOCKING entry to the auto-accept", verdict: "CONTINUE", harvest: true, autoAccept: true, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true},
		{name: "BlockingEscalates below the budget leaves an open BLOCKING entry to the next round", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: belowBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Stuck, wantJudgeKept: true},
		{name: "BlockingEscalates escalates with cause budget at the hard cap with the budget unspent", verdict: "CONTINUE", harvest: true, blockingEscalates: true, hardCap: 2, bounces: belowBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)", wantDetailAlso: "can only be accepted", wantAtHardCap: true},
		{name: "BlockingEscalates hands a decision finding over an open BLOCKING entry to the parent as a budget escalation", verdict: "CONTINUE", harvest: true, blockingEscalates: true, escalateDecisions: true, bounces: spentBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)",
			wantDetailAlso: "the review also holds findings the parent rules on (D1)", wantSnapshot: true},
		{name: "an accept over a decision finding below the budget leaves an open BLOCKING entry to the next round", verdict: "CONTINUE", harvest: true, escalateDecisions: true, bounces: belowBounces, decide: CirclingAccept,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Stuck, wantJudgeKept: true},
		{name: "an accept over a decision finding at the spent budget escalates an open BLOCKING entry to the parent", verdict: "CONTINUE", harvest: true, escalateDecisions: true, bounces: spentBounces, decide: CirclingAccept,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "leaves BLOCKING findings open (hard)"},
		{name: "BlockingEscalates leaves a decision finding over an open BLOCKING decision entry to the decision escalation", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, escalateDecisions: true, bounces: spentBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "decision", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationDecision},
		{name: "a CONVERGED verdict over an open BLOCKING entry and a decision finding keeps the decision escalation", verdict: "CONVERGED", harvest: true, blockingEscalates: true, escalateDecisions: true, bounces: spentBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationDecision},
		{name: "a recorded parent continue over a BlockingEscalates escalation runs another round", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces, decide: CirclingContinue,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Stuck, wantExempt: true},
		{name: "a harvested CONTINUE at a spent budget settles automatically", verdict: "CONTINUE", harvest: true, autoAccept: true, bounces: spentBounces,
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true},
		{name: "a red live report at a spent budget escalates budget and never accepts", verdict: "CONTINUE", harvest: true, autoAccept: true, bounces: spentBounces,
			liveRed:     func(int) (bool, error) { return true, nil },
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "live report is red", wantLiveRed: true},
		{name: "a live report that cannot be read escalates budget with its text", verdict: "CONTINUE", harvest: true, autoAccept: true, bounces: spentBounces,
			liveRed:     func(int) (bool, error) { return false, errors.New("report file vanished") },
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "report file vanished", wantUnreadable: true},
		{name: "an erroring bounce seam returns a plain Stuck", verdict: "CONTINUE", harvest: true, autoAccept: true,
			bounces:     func() (int, int, bool, error) { return 3, 3, true, errors.New("status unreadable") },
			wantOutcome: shedengine.Stuck},
		{name: "a recorded parent accept settles with automatic false", verdict: "CONTINUE", autoAccept: true, bounces: spentBounces, escalated: true, decide: CirclingAccept,
			wantOutcome: shedengine.Done, wantSettled: true},
		{name: "OperatorSettles passes a decision finding on and carries it over", verdict: "CONVERGED", harvest: true, escalateDecisions: true, operatorSettles: true, bounces: belowBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}},
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true, wantCause: EscalationDecision, wantCarried: []string{"D1"}},
		{name: "OperatorSettles passes an open BLOCKING entry at a spent budget on and carries it over", verdict: "CONTINUE", harvest: true, blockingEscalates: true, operatorSettles: true, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true, wantCause: EscalationBudget, wantCarried: []string{"hard"}},
		{name: "OperatorSettles leaves a decision finding over an open BLOCKING entry to the next round below the budget", verdict: "CONTINUE", harvest: true, escalateDecisions: true, operatorSettles: true, bounces: belowBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Stuck, wantJudgeKept: true},
		{name: "OperatorSettles re-judges a decision round whose ledger drops a key", verdict: "CONTINUE", harvest: true, escalateDecisions: true, operatorSettles: true, bounces: belowBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"beta", "open", "design", "MEDIUM"}},
			wantOutcome: shedengine.Stuck},
		{name: "OperatorSettles re-judges a refused decision round at a spent budget", verdict: "CONTINUE", harvest: true, blockingEscalates: true, escalateDecisions: true, operatorSettles: true, bounces: spentBounces,
			report:      decisionReviewContent(lowDecision, blockingDesign),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}},
			wantOutcome: shedengine.Stuck, wantReason: `review finding "F1" is BLOCKING`},
		{name: "OperatorSettles carries over a LOW design finding the fixer handed over", verdict: "CONTINUE", harvest: true, escalateDecisions: true, operatorSettles: true, bounces: belowBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"P1", "LOW", "design"}),
			fixerReport: "---\ndispositions:\n  - id: P1\n    disposition: to-parent\n    reason: no fix round builds it\n---\n",
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}},
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true, wantCause: EscalationDecision, wantCarried: []string{"P1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seams := &circlingSeams{}
			carry := &carryOverRecorder{}
			ledger := tt.ledger
			if ledger == nil {
				ledger = []evidenceEntry{gating}
			}
			judgedVerdict, judgedLedger := bouncerVerdictContent(tt.verdict), evidenceLedgerContent(2, ledger...)
			if tt.rationale != "" {
				judgedVerdict = verdictWithRationale(tt.verdict, tt.rationale)
			}
			if tt.hardNames != "" {
				judgedLedger = ledgerNaming(judgedLedger, "hard", tt.hardNames)
			}
			shuttle := judgeFakeShuttle(2, judgedVerdict, judgedLedger, true)
			cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle), withEscalationInputs()).Config
			cfg.CirclingCheckpoint = 2
			cfg.Bounces = tt.bounces
			cfg.AutoAccept = tt.autoAccept
			cfg.BlockingEscalates = tt.blockingEscalates
			cfg.EscalateDecisions = tt.escalateDecisions
			cfg.OperatorSettles = tt.operatorSettles
			if tt.hardCap != 0 {
				cfg.HardCap = tt.hardCap
			}
			cfg.LiveRed = tt.liveRed
			seams.install(&cfg)
			carry.install(&cfg)
			rounds := []bouncerJudgeFixture{
				{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: bouncerLedgerContent(1)},
				{round: 2, report: bouncerReport(2)},
			}
			if tt.report != "" {
				rounds[1].report = tt.report
			}
			if !tt.harvest {
				rounds[1].verdict = bouncerVerdictContent(tt.verdict)
				rounds[1].ledger = bouncerLedgerContent(2)
			}
			layoutBouncerRun(t, cfg, rounds)
			writeEvidenceLedger(t, cfg.RunDir, 1, gating)
			if !tt.harvest {
				writeEvidenceLedger(t, cfg.RunDir, 2, ledger...)
			}
			for n := 1; n <= 2; n++ {
				if err := os.WriteFile(roundReviewPath(cfg.RunDir, n), []byte("review\n"), 0o644); err != nil {
					t.Fatalf("WriteFile(review round %d) = %v; want nil", n, err)
				}
			}
			if tt.fixerReport != "" {
				if err := os.WriteFile(roundFixerReportPath(cfg.RunDir, 2), []byte(tt.fixerReport), 0o644); err != nil {
					t.Fatalf("WriteFile(fixer report round 2) = %v; want nil", err)
				}
			}
			if tt.escalated {
				if err := writeEscalation(cfg.RunDir, 2, EscalationBudget, "brief\n", "notice", escalationState{}); err != nil {
					t.Fatalf("writeEscalation = %v; want nil", err)
				}
			}
			b, err := NewBouncer(cfg)
			if err != nil {
				t.Fatalf("NewBouncer(...) error = %v; want nil", err)
			}

			firstOutcome := tt.wantOutcome
			if tt.decide != "" {
				firstOutcome = shedengine.Awaiting
			}
			ptr := shedfake.RequireOutcome(t, b, firstOutcome)
			if tt.decide != "" {
				if _, _, err := RecordCirclingDecision(cfg.RunDir, tt.decide); err != nil {
					t.Fatalf("RecordCirclingDecision(%s) = %v; want nil", tt.decide, err)
				}
				seams.order, carry.entries = nil, nil
				ptr = shedfake.RequireOutcome(t, b, tt.wantOutcome)
			}

			if ptr.BudgetExempt != tt.wantExempt {
				t.Errorf("BudgetExempt = %v; want %v", ptr.BudgetExempt, tt.wantExempt)
			}
			if !strings.Contains(ptr.Reason, tt.wantReason) {
				t.Errorf("Reason = %q; want it to contain %q", ptr.Reason, tt.wantReason)
			}
			if tt.wantJudgeKept {
				for _, path := range []string{verdictPath(cfg.RunDir, 2), ledgerPath(cfg.RunDir, 2)} {
					if _, err := os.Stat(path); err != nil {
						t.Errorf("Stat(%s) = %v; want the judge output in place, not archived by a rejudge", path, err)
					}
				}
			}
			if tt.wantSnapshot {
				if _, err := os.Stat(decisionSnapshotPath(cfg.RunDir, 2)); err != nil {
					t.Errorf("Stat(decision snapshot) = %v; want the snapshot written before the escalation", err)
				}
			}
			if tt.wantCause != "" {
				requireEscalation(t, &cfg, tt.wantCause)
				requireEscalationState(t, &cfg, escalationState{unreadable: tt.wantUnreadable, liveRed: tt.wantLiveRed, atHardCap: tt.wantAtHardCap})
			}
			if tt.wantDetail != "" {
				if brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2)); err != nil || !strings.Contains(string(brief), tt.wantDetail) {
					t.Errorf("escalation brief = %q, %v; want it to carry %q", brief, err, tt.wantDetail)
				}
			}
			if tt.wantDetailAlso != "" {
				if brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2)); err != nil || !strings.Contains(string(brief), tt.wantDetailAlso) {
					t.Errorf("escalation brief = %q, %v; want it to carry %q", brief, err, tt.wantDetailAlso)
				}
			}
			if tt.wantOutcome != shedengine.Awaiting && tt.decide == "" {
				if tt.wantCause == "" {
					requireNoEscalation(t, &cfg)
				}
				if ptr.ParentNotice != "" {
					t.Errorf("ParentNotice = %q; want none", ptr.ParentNotice)
				}
			}

			decision, cause, settled, automatic, exists, err := readCirclingFile(cfg.RunDir, 2)
			if err != nil {
				t.Fatalf("readCirclingFile(round 2) = %v; want nil", err)
			}
			if tt.wantSettled {
				if !exists || decision != CirclingAccept || !settled || automatic != tt.wantAutomaticValue {
					t.Errorf("decision file = (%q, %q, settled %v, automatic %v, exists %v); want a settled accept with automatic %v", decision, cause, settled, automatic, exists, tt.wantAutomaticValue)
				}
				if got := strings.Join(seams.order, ","); got != "approve,commit" {
					t.Errorf("seam order = %q; want approve,commit", got)
				}
				if len(carry.entries) != 1 || carry.entries[0].Closing != discussionparser.CarryOverAccepted {
					t.Errorf("carry-over entries = %+v; want one with closing %q", carry.entries, discussionparser.CarryOverAccepted)
				} else if tt.wantCarried != nil {
					var keys []string
					for _, finding := range carry.entries[0].Findings {
						keys = append(keys, finding.Key)
					}
					if got, want := strings.Join(keys, ","), strings.Join(tt.wantCarried, ","); got != want {
						t.Errorf("carried finding keys = %q; want %q", got, want)
					}
				}
			} else if tt.decide == "" && exists {
				t.Errorf("decision file exists (%q); want none", decision)
			} else if tt.decide == CirclingAccept && settled {
				t.Errorf("decision file = (%q, settled %v); want the held accept not settled", decision, settled)
			}
		})
	}
}

func TestBouncer_BlockingEscalatesAnUnreadableLedger(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	b, cfg, _ := escalationBouncer(t, "CONTINUE", func(c *BouncerConfig) {
		c.BlockingEscalates = true
		c.Bounces = spentBounces
	})
	if err := os.WriteFile(ledgerPath(cfg.RunDir, 2), []byte("not a ledger\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(ledger round 2) = %v; want nil", err)
	}

	outcome, _, err := b.settleUndecided(2, verdictContinue, true, shedengine.OutputPointer{})

	if err != nil || outcome != shedengine.Awaiting {
		t.Fatalf("settleUndecided() = %q, %v; want awaiting, nil", outcome, err)
	}
	requireEscalation(t, cfg, EscalationBudget)
	requireEscalationState(t, cfg, escalationState{unreadable: true})
	if brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2)); err != nil || !strings.Contains(string(brief), "could not be read") {
		t.Errorf("escalation brief = %q, %v; want it to carry %q", brief, err, "could not be read")
	}
}

// softCapPath is one of the two ways a round reaches the soft-cap rule.
// A harvest with no auto-accept reaches it, and so does a replay on an auto-accept perch.
type softCapPath struct {
	name                string
	harvest, autoAccept bool
}

// softCapRuleRow is one case of the soft-cap rule.
// Its expectations hold on both the harvest and the replay path.
type softCapRuleRow struct {
	name string
	// verdict is round 2's verdict; empty is CONTINUE.
	verdict string
	// A nil bounces is spentBounces.
	bounces    func() (int, int, bool, error)
	hardCap    int
	prevLedger []taggedEntry
	ledger     []taggedEntry
	// prevDecision writes round 1's decision as an automatic budget-cause continue.
	prevDecision bool
	// badPrevLedger overwrites round 1's ledger with one that does not parse.
	badPrevLedger bool
	// A nil liveRed tells none.
	liveRed func(round int) (bool, error)
	// preRecord writes round 2's escalation record with this cause before the first Call.
	preRecord EscalationCause
	// wantUnreadable and wantLiveRed are the marks an Awaiting row's escalation record must carry.
	wantUnreadable, wantLiveRed bool
	wantOutcome                 shedengine.Outcome
	wantCause                   EscalationCause
	wantExempt                  bool
	// wantDecision is the rule's decision file for round 2: accept, continue, or empty for none.
	wantDecision CirclingDecision
	wantCarried  []string
}

// TestBouncer_SoftCapRule covers the soft-cap rule's five steps over a spent budget.
// It also covers the hard cap and a new generation's count, on every path that reaches the rule.
// Every row Calls a second time to replay the rule-settled round.
// The replay must give the same result with no further judge run.
func TestBouncer_SoftCapRule(t *testing.T) {
	tiergate.Require(t, 0)
	design := taggedEntry{"alpha", "open", "design", "MEDIUM", "design-wrong"}
	mechanical := taggedEntry{"mech", "open", "design", "MEDIUM", "mechanical"}
	paths := []softCapPath{
		{name: "harvest", harvest: true},
		{name: "replay with auto-accept", autoAccept: true},
	}
	rows := []softCapRuleRow{
		{name: "no design-wrong entry accepts and carries the open MEDIUM mechanical key", ledger: []taggedEntry{{"low", "open", "design", "LOW", "design-wrong"}, mechanical},
			wantOutcome: shedengine.Done, wantDecision: CirclingAccept, wantCarried: []string{"mech"}},
		{name: "a design-wrong entry continues", ledger: []taggedEntry{design},
			wantOutcome: shedengine.Stuck, wantExempt: true, wantDecision: CirclingContinue},
		{name: "an earned CIRCLING escalates circling", verdict: "CIRCLING", prevLedger: []taggedEntry{design}, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationCircling},
		{name: "a previous continue and the same design-wrong key escalates circling", prevDecision: true, prevLedger: []taggedEntry{design}, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationCircling},
		{name: "a previous continue and a key that was LOW continues", prevDecision: true, prevLedger: []taggedEntry{{"alpha", "open", "design", "LOW", "design-wrong"}}, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Stuck, wantExempt: true, wantDecision: CirclingContinue},
		{name: "no design-wrong entry over a red live report escalates budget instead of accepting", ledger: []taggedEntry{mechanical},
			liveRed:     func(int) (bool, error) { return true, nil },
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantLiveRed: true},
		{name: "a design-wrong entry at the hard cap escalates hard-cap", hardCap: 2, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationHardCap},
		{name: "no design-wrong entry at the hard cap accepts", hardCap: 2, ledger: []taggedEntry{mechanical},
			wantOutcome: shedengine.Done, wantDecision: CirclingAccept, wantCarried: []string{"mech"}},
		{name: "a recorded circling escalation at the hard cap keeps its record", hardCap: 2, ledger: []taggedEntry{design}, preRecord: EscalationCircling,
			wantOutcome: shedengine.Awaiting, wantCause: EscalationCircling},
		{name: "a new generation's count at the hard cap escalates hard-cap over a design-wrong entry", bounces: belowBounces, hardCap: 2, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationHardCap},
		{name: "an unreadable previous ledger escalates budget", prevDecision: true, prevLedger: []taggedEntry{design}, badPrevLedger: true, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantUnreadable: true},
		{name: "below the window a CONTINUE stays a counted plain Stuck", bounces: belowBounces, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Stuck},
	}
	for _, row := range rows {
		for _, path := range paths {
			t.Run(row.name+"/"+path.name, func(t *testing.T) {
				runSoftCapRuleRow(t, row, path)
			})
		}
	}
}

// runSoftCapRuleRow runs row on path,
// and checks the pointer, the records, the decision file and the replay of the round.
func runSoftCapRuleRow(t *testing.T, row softCapRuleRow, path softCapPath) {
	t.Helper()
	verdict := row.verdict
	if verdict == "" {
		verdict = "CONTINUE"
	}
	bounces := row.bounces
	if bounces == nil {
		bounces = spentBounces
	}
	ledger := row.ledger

	seams := &circlingSeams{}
	carry := &carryOverRecorder{}
	shuttle := judgeFakeShuttle(2, bouncerVerdictContent(verdict), taggedLedgerContent(2, ledger...), true)
	cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle), withEscalationInputs()).Config
	cfg.CirclingCheckpoint = 2
	cfg.Bounces = bounces
	cfg.HardCap = row.hardCap
	cfg.AutoAccept = path.autoAccept
	cfg.LiveRed = row.liveRed
	seams.install(&cfg)
	carry.install(&cfg)
	rounds := []bouncerJudgeFixture{
		{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: taggedLedgerContent(1, row.prevLedger...)},
		{round: 2, report: bouncerReport(2)},
	}
	if !path.harvest {
		rounds[1].verdict = bouncerVerdictContent(verdict)
		rounds[1].ledger = taggedLedgerContent(2, ledger...)
	}
	layoutBouncerRun(t, cfg, rounds)
	for n := 1; n <= 2; n++ {
		if err := os.WriteFile(roundReviewPath(cfg.RunDir, n), []byte("review\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(review round %d) = %v; want nil", n, err)
		}
	}
	if row.prevDecision {
		if err := createCirclingDecision(cfg.RunDir, 1, CirclingContinue, EscalationBudget, true, nil); err != nil {
			t.Fatalf("createCirclingDecision(round 1) = %v; want nil", err)
		}
	}
	if row.badPrevLedger {
		if err := os.WriteFile(ledgerPath(cfg.RunDir, 1), []byte("not a ledger\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(ledger round 1) = %v; want nil", err)
		}
	}
	if row.preRecord != "" {
		if err := writeEscalation(cfg.RunDir, 2, row.preRecord, "brief\n", "notice", escalationState{}); err != nil {
			t.Fatalf("writeEscalation(%q) = %v; want nil", row.preRecord, err)
		}
	}
	b, err := NewBouncer(cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	judgeRuns := func() int {
		runs := 0
		for _, spec := range shuttle.Specs {
			if spec.Role == bouncerJudgeRole {
				runs++
			}
		}
		return runs
	}

	ptr := shedfake.RequireOutcome(t, b, row.wantOutcome)
	if ptr.BudgetExempt != row.wantExempt {
		t.Errorf("BudgetExempt = %v; want %v", ptr.BudgetExempt, row.wantExempt)
	}
	if row.wantOutcome == shedengine.Awaiting {
		requireReasonContains(t, ptr.Reason, "cause: "+string(row.wantCause))
		requireEscalation(t, &cfg, row.wantCause)
		requireEscalationState(t, &cfg, escalationState{unreadable: row.wantUnreadable, liveRed: row.wantLiveRed, atHardCap: row.hardCap != 0 && row.preRecord == ""})
	} else {
		requireNoEscalation(t, &cfg)
		if ptr.ParentNotice != "" {
			t.Errorf("ParentNotice = %q; want none", ptr.ParentNotice)
		}
	}

	decision, cause, settled, automatic, exists, err := readCirclingFile(cfg.RunDir, 2)
	if err != nil {
		t.Fatalf("readCirclingFile(round 2) = %v; want nil", err)
	}
	switch row.wantDecision {
	case CirclingAccept:
		if !exists || decision != CirclingAccept || !settled || !automatic || cause != EscalationBudget {
			t.Errorf("decision file = (%q, %q, settled %v, automatic %v, exists %v); want a settled automatic accept with cause budget", decision, cause, settled, automatic, exists)
		}
		if got := strings.Join(seams.order, ","); got != "approve,commit" {
			t.Errorf("seam order = %q; want approve,commit", got)
		}
		var keys []string
		for _, entry := range carry.entries {
			for _, finding := range entry.Findings {
				keys = append(keys, finding.Key)
			}
		}
		if len(carry.entries) != 1 || carry.entries[0].Closing != discussionparser.CarryOverAccepted || strings.Join(keys, ",") != strings.Join(row.wantCarried, ",") {
			t.Errorf("carry-over entries = %+v; want one accepted entry carrying %v", carry.entries, row.wantCarried)
		}
	case CirclingContinue:
		if !exists || decision != CirclingContinue || settled || !automatic || cause != EscalationBudget {
			t.Errorf("decision file = (%q, %q, settled %v, automatic %v, exists %v); want a pending automatic continue with cause budget", decision, cause, settled, automatic, exists)
		}
	default:
		if exists {
			t.Errorf("decision file exists (%q); want none", decision)
		}
	}

	recordBefore, _ := os.ReadFile(escalationPath(cfg.RunDir, 2))
	runsBefore := judgeRuns()
	switch row.wantOutcome {
	case shedengine.Done:
		shedfake.RequireOutcome(t, b, shedengine.Stuck)
		if _, err := os.Stat(archivedRunDirPath(cfg.RunDir, bouncerJudgeTestClock, "")); err != nil {
			t.Errorf("expected the replay to clear the settled generation: %v", err)
		}
		if got := strings.Join(seams.order, ","); got != "approve,commit" {
			t.Errorf("seam order after the replay = %q; want the accept settled once", got)
		}
	default:
		if second := shedfake.RequireOutcome(t, b, row.wantOutcome); !reflect.DeepEqual(second, ptr) {
			t.Errorf("replay pointer = %+v; want %+v", second, ptr)
		}
		if recordAfter, _ := os.ReadFile(escalationPath(cfg.RunDir, 2)); !bytes.Equal(recordAfter, recordBefore) {
			t.Errorf("escalation record changed on the replay:\n%q\nwant\n%q", recordAfter, recordBefore)
		}
	}
	if runsAfter := judgeRuns(); runsAfter != runsBefore {
		t.Errorf("judge runs after the replay = %d; want %d", runsAfter, runsBefore)
	}
}
