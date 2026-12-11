// bouncer_escalation_test.go covers the Bouncer escalating a CIRCLING ruling or a spent budget to the run's parent.
// It checks the escalation record it writes, the Awaiting it returns, and how it acts on the recorded decision.

package shedadapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// spentBounces is a Bounces seam reporting a budget of three with all three spent.
func spentBounces() (int, int, bool, error) { return 3, 3, true, nil }

// escalationBouncer builds a Bouncer over a run directory with rounds 1 and 2 judged: round 1 CONTINUE, round 2 verdict.
// A gating key is open in both rounds, so a CIRCLING at round 2 is earned.
// The fixture tells the brief render its slug, worktree root and decision record path.
// It overwrites round 2's report at cfg.ReportName(2) with `not a review`.
// That puts its rounds in the soft-cap rule's window wherever its callers spend the budget,
// and an unparseable report keeps their cause budget through the rule's first step.
func escalationBouncer(t *testing.T, verdict string, tweak func(*BouncerConfig), opts ...bouncerFixtureOpt) (*Bouncer, *BouncerConfig, *shedfake.Shuttle) {
	t.Helper()
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	opts = append([]bouncerFixtureOpt{withNestedRunDir(), withShuttle(shuttle), withEscalationInputs()}, opts...)
	cfg := newBouncerFixture(t, opts...).Config
	cfg.CirclingCheckpoint = 2
	if tweak != nil {
		tweak(&cfg)
	}
	layoutBouncerRun(t, cfg, []bouncerJudgeFixture{
		{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: bouncerLedgerContent(1)},
		{round: 2, report: bouncerReport(2), verdict: bouncerVerdictContent(verdict), ledger: bouncerLedgerContent(2)},
	})
	gating := evidenceEntry{"alpha", "open", "design", "MEDIUM"}
	writeEvidenceLedger(t, cfg.RunDir, 1, gating)
	writeEvidenceLedger(t, cfg.RunDir, 2, gating)
	if err := os.WriteFile(filepath.Join(cfg.RunDir, cfg.ReportName(2)), []byte("not a review\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(report round 2) = %v; want nil", err)
	}
	// RecordCirclingDecision resolves the latest round from the review file, so the test writes one for each round.
	for n := 1; n <= 2; n++ {
		if err := os.WriteFile(roundReviewPath(cfg.RunDir, n), []byte("review\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(review round %d) = %v; want nil", n, err)
		}
	}
	b, err := NewBouncer(cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	return b, &cfg, shuttle
}

// taggedEntry is one ledger entry with the judge's fix tag; an empty fix writes no fix key.
type taggedEntry struct {
	key, status, class, severity, fix string
}

// taggedLedgerContent renders round's ledger from entries, writing a `fix:` key only for an entry with a fix tag.
func taggedLedgerContent(round int, entries ...taggedEntry) string {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "  - key: %s\n    status: %s\n    rounds: [%d]\n", e.key, e.status, round)
		if e.class != "" {
			fmt.Fprintf(&b, "    class: %s\n", e.class)
		}
		if e.severity != "" {
			fmt.Fprintf(&b, "    severity: %s\n", e.severity)
		}
		if e.fix != "" {
			fmt.Fprintf(&b, "    fix: %s\n", e.fix)
		}
	}
	list := "ledger: []\n"
	if len(entries) > 0 {
		list = "ledger:\n" + b.String()
	}
	return fmt.Sprintf("---\nround: %d\n%s---\nprose\n", round, list)
}

// requireEscalation fails the test unless round 2 carries an escalation record of the wanted cause, and returns its notice.
func requireEscalation(t *testing.T, cfg *BouncerConfig, want EscalationCause) string {
	t.Helper()
	cause, notice, exists, err := readEscalation(cfg.RunDir, 2)
	if err != nil || !exists {
		t.Fatalf("readEscalation(round 2) exists = %v, err = %v; want a record", exists, err)
	}
	if cause != want {
		t.Errorf("escalation cause = %q; want %q", cause, want)
	}
	return notice
}

func requireNoEscalation(t *testing.T, cfg *BouncerConfig) {
	t.Helper()
	if _, err := os.Stat(escalationPath(cfg.RunDir, 2)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(escalation record) = %v; want it absent", err)
	}
}

// requireEscalationState fails the test unless round 2's escalation record carries the wanted marks.
// The marks are unreadable, live_red and awaits_operator.
func requireEscalationState(t *testing.T, cfg *BouncerConfig, want escalationState) {
	t.Helper()
	header, exists, err := readEscalationHeader(cfg.RunDir, 2)
	if err != nil || !exists {
		t.Fatalf("readEscalationHeader(round 2) exists = %v, err = %v; want a record", exists, err)
	}
	if header.Unreadable == nil || header.LiveRed == nil {
		t.Fatalf("escalation record marks = (unreadable %v, live_red %v); want both keys present", header.Unreadable, header.LiveRed)
	}
	if *header.Unreadable != want.unreadable || *header.LiveRed != want.liveRed || header.AwaitsOperator != want.awaitsOperator || header.AtHardCap != want.atHardCap {
		t.Errorf("escalation record marks = (unreadable %v, live_red %v, awaits_operator %v, at_hard_cap %v); want (%v, %v, %v, %v)",
			*header.Unreadable, *header.LiveRed, header.AwaitsOperator, header.AtHardCap, want.unreadable, want.liveRed, want.awaitsOperator, want.atHardCap)
	}
	facts, found, err := ReadEscalationFacts(cfg.RunDir)
	if err != nil || !found {
		t.Fatalf("ReadEscalationFacts() found = %v, err = %v; want the record's facts", found, err)
	}
	if facts.AtHardCap != want.atHardCap || facts.AwaitsOperator != want.awaitsOperator {
		t.Errorf("ReadEscalationFacts() = (AtHardCap %v, AwaitsOperator %v); want (%v, %v)", facts.AtHardCap, facts.AwaitsOperator, want.atHardCap, want.awaitsOperator)
	}
}

// belowBounces is a Bounces seam reporting a budget of three with one spent.
func belowBounces() (int, int, bool, error) { return 1, 3, true, nil }

// TestBouncer_Escalation_AwaitsWithTheRecordAndLeavesItUntouched covers the escalation itself.
// It pins the Awaiting pointer, the record and notice it writes, and the cause it picks.
// It also pins the accept-only offer at the hard cap.
// A second Call returns the same pointer and leaves the record untouched.
// A round in the soft-cap rule's window whose review does not parse escalates budget, even over a CIRCLING verdict.
//
//testtiming:keep pins the escalation's Awaiting pointer and reason, the record and notice it writes, the cause it picks, the accept-only offer at the hard cap and that a re-call leaves the record untouched
func TestBouncer_Escalation_AwaitsWithTheRecordAndLeavesItUntouched(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		verdict string
		bounces func() (int, int, bool, error)
		hardCap int
		// parseableReport rewrites round 2's report as a review that parses.
		parseableReport bool
		wantCause       EscalationCause
		// wantUnreadable expects the record marked unreadable: a budget escalation with no detail is raised over an unread input.
		wantUnreadable bool
	}{
		{name: "a spent budget over a CONTINUE", verdict: "CONTINUE", bounces: spentBounces, wantCause: EscalationBudget, wantUnreadable: true},
		{name: "a spent budget over a CIRCLING is budget", verdict: "CIRCLING", bounces: spentBounces, wantCause: EscalationBudget, wantUnreadable: true},
		{name: "a guarded CIRCLING below budget is circling", verdict: "CIRCLING", bounces: belowBounces, wantCause: EscalationCircling},
		{name: "a spent budget at the hard cap offers only accept", verdict: "CONTINUE", bounces: spentBounces, hardCap: 2, wantCause: EscalationBudget, wantUnreadable: true},
		{name: "a design-wrong finding at the hard cap escalates hard-cap", verdict: "CONTINUE", bounces: spentBounces, hardCap: 2, parseableReport: true, wantCause: EscalationHardCap},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, cfg, shuttle := escalationBouncer(t, tt.verdict, func(c *BouncerConfig) { c.Bounces = tt.bounces; c.HardCap = tt.hardCap })
			if tt.parseableReport {
				if err := os.WriteFile(filepath.Join(cfg.RunDir, cfg.ReportName(2)), []byte(bouncerReport(2)), 0o644); err != nil {
					t.Fatalf("WriteFile(report round 2) = %v; want nil", err)
				}
			}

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
			requireEscalationState(t, cfg, escalationState{unreadable: tt.wantUnreadable, atHardCap: atCap})
			if notice == "" || ptr.ParentNotice != notice {
				t.Errorf("ParentNotice = %q, notice file = %q; want them equal and non-empty", ptr.ParentNotice, notice)
			}
			requireReasonContains(t, ptr.ParentNotice, "my-task", escalationPath(cfg.RunDir, 2))
			brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2))
			if err != nil || !strings.Contains(string(brief), "round 2") {
				t.Errorf("escalation brief = %q, err = %v; want a rendered brief naming round 2", brief, err)
			}
			if atCap {
				if !strings.Contains(string(brief), "can only be accepted:") || strings.Contains(string(brief), "lym loom circling continue") {
					t.Errorf("escalation brief = %q; want the accept-only offer", brief)
				}
			} else if !strings.Contains(string(brief), "lym loom circling continue my-task") {
				t.Errorf("escalation brief = %q; want it to offer the continue verb", brief)
			}
			if _, err := os.Stat(FocusPath(cfg.RunDir, 3)); err != nil {
				t.Errorf("round-3 focus file = %v; want ensureFocus to have written it", err)
			}
			if shuttle.Called {
				t.Error("Call() spawned a run; want none")
			}
			noticeBytes, err := os.ReadFile(parentNoticePath(cfg.RunDir, 2))
			if err != nil {
				t.Fatalf("ReadFile(parent notice) = %v; want nil", err)
			}

			second := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
			if !reflect.DeepEqual(second, ptr) {
				t.Errorf("second Call() pointer = %+v; want %+v", second, ptr)
			}
			if got, _ := os.ReadFile(escalationPath(cfg.RunDir, 2)); !bytes.Equal(got, brief) {
				t.Errorf("escalation record changed on the re-call:\n%q\nwant\n%q", got, brief)
			}
			if got, _ := os.ReadFile(parentNoticePath(cfg.RunDir, 2)); !bytes.Equal(got, noticeBytes) {
				t.Errorf("parent notice changed on the re-call:\n%q\nwant\n%q", got, noticeBytes)
			}
		})
	}
}

func TestBouncer_Escalation_NoBudgetEscalationReturnsAPlainStuck(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		bounces func() (int, int, bool, error)
	}{
		{"below budget", belowBounces},
		{"unwired seam", nil},
		{"ok false", func() (int, int, bool, error) { return 3, 3, false, nil }},
		{"erroring seam", func() (int, int, bool, error) { return 3, 3, true, errors.New("status unreadable") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, cfg, _ := escalationBouncer(t, "CONTINUE", func(c *BouncerConfig) { c.Bounces = tt.bounces })

			ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
			if ptr.BudgetExempt || ptr.ParentNotice != "" {
				t.Errorf("pointer = %+v; want a plain counted Stuck", ptr)
			}
			requireNoEscalation(t, cfg)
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
		{name: "continue over a circling escalation at the hard cap re-escalates hard-cap", verdict: "CIRCLING", bounces: belowBounces, hardCap: 2, preRecord: EscalationCircling, decision: CirclingContinue, wantCause: EscalationCircling, wantReEscalate: true},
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
				return
			}

			ptr := shedfake.RequireOutcome(t, b, shedengine.Done)
			if want := ledgerPath(cfg.RunDir, 2); ptr.Path != want {
				t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
			}
			if got := strings.Join(seams.order, ","); got != "approve,commit" {
				t.Errorf("seam order = %q; want approve,commit", got)
			}
			if _, _, settled, _, err := readCirclingDecision(cfg.RunDir, 2); err != nil || !settled {
				t.Errorf("readCirclingDecision settled = %v, err = %v; want settled true", settled, err)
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

// TestBouncer_HaltRunsTheHaltSeam covers BouncerConfig.OnHalt.
// A new circling, budget or hard-cap record calls it once, before the record is written.
// A decision or stalemate record, and a re-step over a recorded escalation, never call it.
// A failing seam still escalates, and the brief names the way forward.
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
		{name: "hard-cap", cause: EscalationHardCap, wantCalls: 1},
		{name: "decision", cause: EscalationDecision},
		{name: "stalemate", cause: EscalationStalemate},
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
// A replay goes to the soft-cap rule.
// A BlockingEscalates round whose ledger holds an open BLOCKING entry escalates to the parent with cause budget.
// The rule's continue rows run over an untagged MEDIUM entry, which pins that a missing `fix` key reads as design-wrong.
func TestBouncer_AutoAccept(t *testing.T) {
	tiergate.Require(t, 0)
	gating := evidenceEntry{"alpha", "open", "design", "MEDIUM"}
	tests := []struct {
		name       string
		verdict    string
		harvest    bool
		autoAccept bool
		// blockingEscalates is BouncerConfig.BlockingEscalates.
		blockingEscalates bool
		// escalateDecisions is BouncerConfig.EscalateDecisions.
		escalateDecisions bool
		// hardCap is BouncerConfig.HardCap; 0 sets none.
		hardCap int
		// report replaces round 2's review report; empty keeps the report with no findings.
		report string
		// ledger is the judged round's ledger; nil holds the one open gating entry.
		ledger      []evidenceEntry
		bounces     func() (int, int, bool, error)
		escalated   bool
		decide      CirclingDecision
		wantOutcome shedengine.Outcome
		// wantCause is the escalation cause an Awaiting row writes.
		wantCause EscalationCause
		// liveRed is BouncerConfig.LiveRed; nil tells none.
		liveRed func(round int) (bool, error)
		// spentBudgetEscalates and hardCapOperatorAlone are BouncerConfig's hooks of those names; nil is absent.
		spentBudgetEscalates, hardCapOperatorAlone func() bool
		// wantUnreadable, wantLiveRed, wantAtHardCap and wantAwaitsOperator are marks of the escalation record.
		// The record of a wantCause row must carry them.
		// A row wanting wantAwaitsOperator also wants its Reason and notice to name the operator's ways forward.
		wantUnreadable, wantLiveRed, wantAtHardCap, wantAwaitsOperator bool
		// wantDetail and wantDetailAlso are text the escalation brief must carry.
		wantDetail, wantDetailAlso string
		// wantSettled expects a settled accept on disk whose automatic value is wantAutomaticValue.
		wantSettled        bool
		wantAutomaticValue bool
		wantExempt         bool
		// wantJudgeKept expects round 2's verdict and ledger files still in place, so no rejudge archived them.
		wantJudgeKept bool
		// wantSnapshot expects round 2's decision snapshot on disk, which a carry-over reads.
		wantSnapshot bool
		// wantContinue expects the rule's pending continue on disk: cause budget, automatic true.
		wantContinue bool
		// wantCarried, when non-nil, is the keys of the findings the accept carries over, sorted.
		wantCarried []string
	}{
		{name: "BlockingEscalates accepts a ledger with no open BLOCKING entry and carries its open findings", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"beta", "open", "design", "MEDIUM"}, {"gone", "resolved", "design", "BLOCKING"}},
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true, wantCarried: []string{"beta"}},
		{name: "BlockingEscalates escalates an open BLOCKING entry to the parent instead of accepting", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)"},
		{name: "both hooks answering true escalate an open BLOCKING entry to the parent instead of accepting", verdict: "CONTINUE", harvest: true, autoAccept: true, spentBudgetEscalates: func() bool { return true }, hardCapOperatorAlone: func() bool { return true }, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)"},
		{name: "both hooks answering true accept a ledger with no open BLOCKING entry", verdict: "CONTINUE", harvest: true, autoAccept: true, spentBudgetEscalates: func() bool { return true }, hardCapOperatorAlone: func() bool { return true }, bounces: spentBounces,
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true},
		{name: "both hooks answering true at the hard cap leave a round with an open BLOCKING entry to the operator", verdict: "CONTINUE", harvest: true, spentBudgetEscalates: func() bool { return true }, hardCapOperatorAlone: func() bool { return true }, hardCap: 2, bounces: belowBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)", wantDetailAlso: "only the operator settles it", wantAtHardCap: true, wantAwaitsOperator: true},
		{name: "at full: a spent budget over an open BLOCKING entry escalates", verdict: "CONTINUE", harvest: true, autoAccept: true, spentBudgetEscalates: func() bool { return true }, hardCapOperatorAlone: func() bool { return false }, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)"},
		{name: "at full: a hard-cap round over an open BLOCKING entry is not the operator's alone", verdict: "CONTINUE", harvest: true, spentBudgetEscalates: func() bool { return true }, hardCapOperatorAlone: func() bool { return false }, hardCap: 2, bounces: belowBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)", wantDetailAlso: "can only be accepted", wantAtHardCap: true},
		{name: "both hooks answering false leave an open BLOCKING entry to the auto-accept", verdict: "CONTINUE", harvest: true, autoAccept: true, spentBudgetEscalates: func() bool { return false }, hardCapOperatorAlone: func() bool { return false }, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true},
		{name: "BlockingEscalates escalates an open BLOCKING entry without auto-accept instead of running the rule", verdict: "CONTINUE", harvest: true, blockingEscalates: true, bounces: spentBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)"},
		{name: "BlockingEscalates below the budget leaves an open BLOCKING entry to the next round", verdict: "CONTINUE", harvest: true, autoAccept: true, blockingEscalates: true, bounces: belowBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Stuck, wantJudgeKept: true},
		{name: "BlockingEscalates escalates with cause budget at the hard cap with the budget unspent", verdict: "CONTINUE", harvest: true, blockingEscalates: true, hardCap: 2, bounces: belowBounces,
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)", wantAtHardCap: true},
		{name: "BlockingEscalates hands a decision finding over an open BLOCKING entry to the parent as a budget escalation", verdict: "CONTINUE", harvest: true, blockingEscalates: true, escalateDecisions: true, bounces: spentBounces,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "BLOCKING findings open (hard)",
			wantDetailAlso: "the review also holds decision findings (D1)", wantSnapshot: true},
		{name: "an accept over a decision finding below the budget leaves an open BLOCKING entry to the next round", verdict: "CONTINUE", harvest: true, escalateDecisions: true, bounces: belowBounces, decide: CirclingAccept,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Stuck, wantJudgeKept: true},
		{name: "an accept over a decision finding at the spent budget escalates an open BLOCKING entry to the parent", verdict: "CONTINUE", harvest: true, escalateDecisions: true, bounces: spentBounces, decide: CirclingAccept,
			report:      decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}),
			ledger:      []evidenceEntry{{"alpha", "resolved", "design", "MEDIUM"}, {"hard", "open", "scope", "BLOCKING"}},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "leaves BLOCKING findings open (hard)"},
		{name: "BlockingEscalates leaves a decision finding over an open BLOCKING decision entry to the decision escalation", verdict: "CONTINUE", harvest: true, blockingEscalates: true, escalateDecisions: true, bounces: spentBounces,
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
		{name: "a harvested CIRCLING at a spent budget settles automatically", verdict: "CIRCLING", harvest: true, autoAccept: true, bounces: spentBounces,
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true},
		{name: "a red live report at a spent budget escalates budget and never accepts", verdict: "CONTINUE", harvest: true, autoAccept: true, bounces: spentBounces,
			liveRed:     func(int) (bool, error) { return true, nil },
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "live report is red", wantLiveRed: true},
		{name: "a live report that cannot be read escalates budget with its text", verdict: "CONTINUE", harvest: true, autoAccept: true, bounces: spentBounces,
			liveRed:     func(int) (bool, error) { return false, errors.New("report file vanished") },
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantDetail: "report file vanished", wantUnreadable: true},
		{name: "a green live report accepts as before", verdict: "CONTINUE", harvest: true, autoAccept: true, bounces: spentBounces,
			liveRed:     func(int) (bool, error) { return false, nil },
			wantOutcome: shedengine.Done, wantSettled: true, wantAutomaticValue: true},
		{name: "the flag false sends the round to the rule, which continues", verdict: "CONTINUE", harvest: true, bounces: spentBounces,
			wantOutcome: shedengine.Stuck, wantExempt: true, wantContinue: true},
		{name: "an escalation already recorded returns its Awaiting", verdict: "CONTINUE", harvest: true, autoAccept: true, bounces: spentBounces, escalated: true,
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget},
		{name: "a replayed CONTINUE goes to the rule, which continues", verdict: "CONTINUE", autoAccept: true, bounces: spentBounces,
			wantOutcome: shedengine.Stuck, wantExempt: true, wantContinue: true},
		{name: "a harvested CIRCLING below the budget escalates with cause circling", verdict: "CIRCLING", harvest: true, autoAccept: true, bounces: belowBounces,
			wantOutcome: shedengine.Awaiting, wantCause: EscalationCircling},
		{name: "an erroring bounce seam returns a plain Stuck", verdict: "CONTINUE", harvest: true, autoAccept: true,
			bounces:     func() (int, int, bool, error) { return 3, 3, true, errors.New("status unreadable") },
			wantOutcome: shedengine.Stuck},
		{name: "a recorded parent continue returns its budget-exempt Stuck", verdict: "CONTINUE", autoAccept: true, bounces: spentBounces, escalated: true, decide: CirclingContinue,
			wantOutcome: shedengine.Stuck, wantExempt: true},
		{name: "a recorded parent accept settles with automatic false", verdict: "CONTINUE", autoAccept: true, bounces: spentBounces, escalated: true, decide: CirclingAccept,
			wantOutcome: shedengine.Done, wantSettled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seams := &circlingSeams{}
			carry := &carryOverRecorder{}
			ledger := tt.ledger
			if ledger == nil {
				ledger = []evidenceEntry{gating}
			}
			shuttle := judgeFakeShuttle(2, bouncerVerdictContent(tt.verdict), evidenceLedgerContent(t, 2, ledger...), true)
			cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle), withEscalationInputs()).Config
			cfg.CirclingCheckpoint = 2
			cfg.Bounces = tt.bounces
			cfg.AutoAccept = tt.autoAccept
			cfg.BlockingEscalates = tt.blockingEscalates
			cfg.EscalateDecisions = tt.escalateDecisions
			if tt.hardCap != 0 {
				cfg.HardCap = tt.hardCap
			}
			cfg.LiveRed = tt.liveRed
			cfg.SpentBudgetEscalates = tt.spentBudgetEscalates
			cfg.HardCapOperatorAlone = tt.hardCapOperatorAlone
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
				requireEscalationState(t, &cfg, escalationState{unreadable: tt.wantUnreadable, liveRed: tt.wantLiveRed, atHardCap: tt.wantAtHardCap, awaitsOperator: tt.wantAwaitsOperator})
			}
			if tt.wantAwaitsOperator {
				for _, got := range []string{ptr.Reason, ptr.ParentNotice} {
					if !strings.Contains(got, "only the operator settles it") || !strings.Contains(got, "beam.autonomy") || strings.Contains(got, "can only be accepted") {
						t.Errorf("escalation text = %q; want the operator's ways forward in place of the accept-only offer", got)
					}
				}
				if again := shedfake.RequireOutcome(t, b, shedengine.Awaiting); again.Reason != ptr.Reason {
					t.Errorf("re-called Reason = %q; want %q, read back from the record", again.Reason, ptr.Reason)
				}
				if brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2)); err != nil || strings.Contains(string(brief), "can only be accepted") || strings.Contains(string(brief), "accept them, or continue") {
					t.Errorf("escalation brief = %q, %v; want no accept-only offer and no offer of both verbs", brief, err)
				}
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
				requireNoEscalation(t, &cfg)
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
			} else if tt.wantContinue {
				if !exists || decision != CirclingContinue || settled || cause != EscalationBudget || !automatic {
					t.Errorf("decision file = (%q, %q, settled %v, automatic %v, exists %v); want a pending automatic continue with cause budget", decision, cause, settled, automatic, exists)
				}
			} else if tt.decide == "" && exists {
				t.Errorf("decision file exists (%q); want none", decision)
			} else if tt.decide == CirclingAccept && settled {
				t.Errorf("decision file = (%q, settled %v); want the held accept not settled", decision, settled)
			}
		})
	}
}

// TestBouncer_HardCapAwaitsOperator covers the operator-only mark of new escalations at the hard cap.
// Every row runs under full autonomy.
// A marked round's brief offers no accept, and its Reason names the cap the operator raises.
func TestBouncer_HardCapAwaitsOperator(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const perchCap = "or raise the perch's hard cap and run"
	openBlocking := []evidenceEntry{{"hard", "open", "scope", "BLOCKING"}}
	tests := []struct {
		name    string
		cause   EscalationCause
		hardCap int
		// amendAllowance, when positive, makes the generation an amendment with that allowance.
		amendAllowance int
		// ledger is round 2's ledger; nil holds one open MEDIUM entry.
		ledger  []evidenceEntry
		liveRed func(round int) (bool, error)
		// badLedger, badReview and badEarlierDecision each make one of the round's inputs unparseable.
		badLedger, badReview, badEarlierDecision bool
		want                                     escalationState
		// wantRaise is the way forward over the cap a marked round's Reason names.
		wantRaise string
	}{
		{name: "a clean ledger and a green live gate settle without the mark", cause: EscalationCircling, hardCap: 2,
			liveRed: func(int) (bool, error) { return false, nil }, want: escalationState{atHardCap: true}},
		{name: "an escalation raised over an unread input", cause: EscalationBudget, hardCap: 2,
			want: escalationState{unreadable: true, atHardCap: true, awaitsOperator: true}, wantRaise: perchCap},
		{name: "a red live gate", cause: EscalationCircling, hardCap: 2,
			liveRed: func(int) (bool, error) { return true, nil },
			want:    escalationState{liveRed: true, atHardCap: true, awaitsOperator: true}, wantRaise: perchCap},
		{name: "a live gate that cannot be read", cause: EscalationCircling, hardCap: 2,
			liveRed: func(int) (bool, error) { return false, errors.New("report file vanished") },
			want:    escalationState{unreadable: true, atHardCap: true, awaitsOperator: true}, wantRaise: perchCap},
		{name: "an unparseable ledger", cause: EscalationCircling, hardCap: 2, badLedger: true,
			want: escalationState{atHardCap: true, awaitsOperator: true}, wantRaise: perchCap},
		{name: "an unparseable review", cause: EscalationCircling, hardCap: 2, badReview: true,
			want: escalationState{atHardCap: true, awaitsOperator: true}, wantRaise: perchCap},
		{name: "an unparseable earlier decision", cause: EscalationCircling, hardCap: 2, badEarlierDecision: true,
			want: escalationState{atHardCap: true, awaitsOperator: true}, wantRaise: perchCap},
		{name: "a decision escalation over an open BLOCKING entry", cause: EscalationDecision, hardCap: 2, ledger: openBlocking,
			want: escalationState{atHardCap: true, awaitsOperator: true}, wantRaise: perchCap},
		{name: "an amendment whose allowance holds the cap", cause: EscalationCircling, amendAllowance: 1, ledger: openBlocking,
			want: escalationState{atHardCap: true, awaitsOperator: true}, wantRaise: "or raise loom.review.amend_max_bounces and run"},
		{name: "an amendment whose allowance equals the perch's cap", cause: EscalationCircling, hardCap: 2, amendAllowance: 1, ledger: openBlocking,
			want: escalationState{atHardCap: true, awaitsOperator: true}, wantRaise: "or raise both the perch's hard cap and loom.review.amend_max_bounces and run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(&shedfake.Shuttle{}), withEscalationInputs()).Config
			cfg.CirclingCheckpoint = 2
			cfg.SpentBudgetEscalates = func() bool { return true }
			cfg.HardCapOperatorAlone = func() bool { return true }
			cfg.HardCap = tt.hardCap
			cfg.AmendAllowance = tt.amendAllowance
			cfg.LiveRed = tt.liveRed
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{
				{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: bouncerLedgerContent(1)},
				{round: 2, report: bouncerReport(2), verdict: bouncerVerdictContent("CONTINUE"), ledger: bouncerLedgerContent(2)},
			})
			ledger := tt.ledger
			if ledger == nil {
				ledger = []evidenceEntry{{"alpha", "open", "design", "MEDIUM"}}
			}
			writeEvidenceLedger(t, cfg.RunDir, 2, ledger...)
			files := map[string]string{roundReviewPath(cfg.RunDir, 1): bouncerReport(1), roundReviewPath(cfg.RunDir, 2): bouncerReport(2)}
			if tt.cause == EscalationDecision {
				files[filepath.Join(cfg.RunDir, cfg.ReportName(2))] = decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"})
			}
			if tt.badLedger {
				files[ledgerPath(cfg.RunDir, 2)] = "not a ledger\n"
			}
			if tt.badReview {
				files[roundReviewPath(cfg.RunDir, 2)] = "not a review\n"
			}
			if tt.badEarlierDecision {
				files[circlingDecisionPath(cfg.RunDir, 1)] = "accept\n"
			}
			for path, content := range files {
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
				}
			}
			if tt.amendAllowance > 0 {
				if err := writeGenerationRecord(cfg.RunDir, generationRecord{Number: 2, Amendment: true, Base: "base-1"}); err != nil {
					t.Fatalf("writeGenerationRecord() = %v; want nil", err)
				}
			}
			b, err := NewBouncer(cfg)
			if err != nil {
				t.Fatalf("NewBouncer(...) error = %v; want nil", err)
			}

			escalate := func() (shedengine.Outcome, shedengine.OutputPointer, error) {
				if tt.cause == EscalationDecision {
					return b.escalateDecision(2, "", false, shedengine.OutputPointer{})
				}
				return b.escalate(2, tt.cause, shedengine.OutputPointer{})
			}
			outcome, ptr, err := escalate()
			if err != nil || outcome != shedengine.Awaiting {
				t.Fatalf("escalation = %q, %v; want awaiting, nil", outcome, err)
			}

			requireEscalationState(t, &cfg, tt.want)
			brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2))
			if err != nil {
				t.Fatalf("ReadFile(escalation brief) = %v; want nil", err)
			}
			if !tt.want.awaitsOperator {
				if !strings.Contains(string(brief), "can only be accepted") || strings.Contains(ptr.Reason, "only the operator settles it") {
					t.Errorf("brief = %q, Reason = %q; want the accept-only offer", brief, ptr.Reason)
				}
				return
			}
			if strings.Contains(string(brief), "can only be accepted") || strings.Contains(string(brief), "to proceed") {
				t.Errorf("escalation brief = %q; want no accept offered", brief)
			}
			if tt.cause == EscalationDecision && (!strings.Contains(string(brief), "- none while the settlement table's `accept-held` cell for this run reads held") || strings.Contains(string(brief), "Then resume the run")) {
				t.Errorf("escalation brief = %q; want the decision detail to offer no verb at full autonomy and no unconditional resume", brief)
			}
			if !strings.Contains(ptr.Reason, tt.wantRaise) {
				t.Errorf("Reason = %q; want it to contain %q", ptr.Reason, tt.wantRaise)
			}
			if !strings.Contains(ptr.Reason, "beam.autonomy value that does not read") {
				t.Errorf("Reason = %q; want it to name an unread beam.autonomy value as a cause", ptr.Reason)
			}
		})
	}
}

// TestBouncer_BlockingEscalatesAnUnreadableLedger pins the escalation of a spent budget over an unreadable ledger.
// The round escalates to the parent with cause budget, and the detail says the ledger could not be read.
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

// softCapRuleRow is one case of TestBouncer_SoftCapRule, run once on each softCapPath.
type softCapRuleRow struct {
	name string
	// verdict is round 2's verdict; empty is CONTINUE.
	verdict string
	// bounces is the Bounces seam; nil is spentBounces.
	bounces    func() (int, int, bool, error)
	hardCap    int
	prevLedger []taggedEntry
	ledger     []taggedEntry
	// prevDecision writes round 1's decision as an automatic budget-cause continue.
	prevDecision bool
	// badReport overwrites round 2's report; badPrevLedger round 1's ledger; badPrevDecision round 1's decision as accept.
	badReport, badPrevLedger, badPrevDecision bool
	// liveRed is BouncerConfig.LiveRed; nil tells none.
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
	atFourOfThree := func() (int, int, bool, error) { return 4, 3, true, nil }
	paths := []softCapPath{
		{name: "harvest", harvest: true},
		{name: "replay with auto-accept", autoAccept: true},
	}
	rows := []softCapRuleRow{
		{name: "no design-wrong entry accepts and carries the open MEDIUM mechanical key", ledger: []taggedEntry{{"low", "open", "design", "LOW", "design-wrong"}, mechanical},
			wantOutcome: shedengine.Done, wantDecision: CirclingAccept, wantCarried: []string{"mech"}},
		{name: "a design-wrong entry continues", ledger: []taggedEntry{design},
			wantOutcome: shedengine.Stuck, wantExempt: true, wantDecision: CirclingContinue},
		{name: "an unknown fix tag continues", ledger: []taggedEntry{{"alpha", "open", "design", "MEDIUM", "sideways"}},
			wantOutcome: shedengine.Stuck, wantExempt: true, wantDecision: CirclingContinue},
		{name: "an earned CIRCLING escalates circling", verdict: "CIRCLING", prevLedger: []taggedEntry{design}, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationCircling},
		{name: "an earned CIRCLING past the soft cap escalates circling", verdict: "CIRCLING", bounces: atFourOfThree, prevLedger: []taggedEntry{design}, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationCircling},
		{name: "a previous continue and the same design-wrong key escalates circling", prevDecision: true, prevLedger: []taggedEntry{design}, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationCircling},
		{name: "a previous continue and a key that was LOW continues", prevDecision: true, prevLedger: []taggedEntry{{"alpha", "open", "design", "LOW", "design-wrong"}}, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Stuck, wantExempt: true, wantDecision: CirclingContinue},
		{name: "a previous continue and a key that was mechanical continues", prevDecision: true, prevLedger: []taggedEntry{{"alpha", "open", "design", "MEDIUM", "mechanical"}}, ledger: []taggedEntry{design},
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
		{name: "a new generation's count at the hard cap accepts without one", bounces: belowBounces, hardCap: 2, ledger: []taggedEntry{mechanical},
			wantOutcome: shedengine.Done, wantDecision: CirclingAccept, wantCarried: []string{"mech"}},
		{name: "an unparseable review escalates budget", ledger: []taggedEntry{design}, badReport: true,
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantUnreadable: true},
		{name: "an unreadable previous ledger escalates budget", prevDecision: true, prevLedger: []taggedEntry{design}, badPrevLedger: true, ledger: []taggedEntry{design},
			wantOutcome: shedengine.Awaiting, wantCause: EscalationBudget, wantUnreadable: true},
		{name: "an unreadable previous decision escalates budget", prevLedger: []taggedEntry{design}, badPrevDecision: true, ledger: []taggedEntry{design},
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

// runSoftCapRuleRow runs one TestBouncer_SoftCapRule row on one path.
// It Calls twice and checks the pointer, the records and the decision file.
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
	if row.badReport {
		if err := os.WriteFile(filepath.Join(cfg.RunDir, cfg.ReportName(2)), []byte("not a review\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(report round 2) = %v; want nil", err)
		}
	}
	if row.badPrevLedger {
		if err := os.WriteFile(ledgerPath(cfg.RunDir, 1), []byte("not a ledger\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(ledger round 1) = %v; want nil", err)
		}
	}
	if row.badPrevDecision {
		if err := os.WriteFile(circlingDecisionPath(cfg.RunDir, 1), []byte("accept\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(decision round 1) = %v; want nil", err)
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
		if row.wantCause == EscalationHardCap && strings.Contains(ptr.Reason, "lym loom circling continue") {
			t.Errorf("Reason = %q; want no continue verb at the hard cap", ptr.Reason)
		}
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
