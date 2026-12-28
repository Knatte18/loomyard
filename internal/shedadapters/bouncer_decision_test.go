// bouncer_decision_test.go covers the Bouncer escalating a judged round with a decision-class finding to the run's parent:
// the cause-decision record, the parent's recorded accept and continue, the refusal check they meet,
// and the carry-over a decision accept writes.

package shedadapters

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// judgeAnswer is the verdict file and ledger file one judge run writes.
type judgeAnswer struct{ verdict, ledger string }

// writeAddedDecisions writes the decision record at cfg.DecisionRecordPath.
// It holds one `Added after Discussion` entry per title.
func writeAddedDecisions(t *testing.T, cfg *BouncerConfig, titles ...string) {
	t.Helper()
	var record strings.Builder
	record.WriteString("# Decision record\n\n")
	for _, title := range titles {
		fmt.Fprintf(&record, "### Added after Discussion (parent, 2026-10-01): %s\n\nthe answer\n\n", title)
	}
	if err := os.WriteFile(cfg.DecisionRecordPath, []byte(record.String()), 0o644); err != nil {
		t.Fatalf("WriteFile(decision record) = %v; want nil", err)
	}
}

// carryOverFindingKeys returns the keys of an entry's findings, in order.
func carryOverFindingKeys(entry discussionparser.CarryOver) []string {
	var keys []string
	for _, finding := range entry.Findings {
		keys = append(keys, finding.Key)
	}
	return keys
}

var (
	lowDecision      = reviewFixtureFinding{"D1", "LOW", "decision"}
	blockingDecision = reviewFixtureFinding{"D1", "BLOCKING", "decision"}
	blockingDesign   = reviewFixtureFinding{"F1", "BLOCKING", "design"}

	// closingF1 is a judge answer that rules the BLOCKING F1 closed with the rationale such a ruling needs.
	closingF1 = judgeAnswer{
		verdictWithRationale("CONTINUE", "F1 no longer applies"),
		ledgerNaming(taggedLedgerContent(2, taggedEntry{key: "F1", status: "resolved", class: "design", severity: "BLOCKING"}), "F1", "F1"),
	}
)

//testtiming:keep pins the decision cause's routing, snapshot, refusal and carry-over contract across the verdicts, the budget and the hard cap, which no other test reaches
func TestBouncer_DecisionEscalation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("EveryVerdictOverADecisionFindingEscalatesWithTheRecordAndNoSettle", func(t *testing.T) {
		t.Parallel()
		for _, verdict := range []string{"CONVERGED", "CONTINUE", "CIRCLING"} {
			t.Run(verdict, func(t *testing.T) {
				t.Parallel()
				withRecord := verdict != "CONTINUE"
				seams := &circlingSeams{}
				b, cfg, shuttle := decisionBouncerFor(t, verdict, decisionReviewContent(lowDecision), bouncerLedgerContent(2), seams.install)
				if withRecord {
					writeAddedDecisions(t, cfg, "Earlier answer")
				}

				ptr := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
				if want := ledgerPath(cfg.RunDir, 2); ptr.Path != want {
					t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
				}
				requireReasonContains(t, ptr.Reason, "round 2", "cause: decision", "lym loom decision add my-task", "lym loom circling accept my-task", "lym loom circling continue my-task")
				if brief := requireDecisionEscalation(t, cfg); !strings.Contains(brief, "D1") {
					t.Errorf("escalation brief = %q; want it to name D1", brief)
				}
				wantSnapshot := "titles: []\n"
				if withRecord {
					wantSnapshot = "titles:\n    - Earlier answer\n"
				}
				if got, err := os.ReadFile(decisionSnapshotPath(cfg.RunDir, 2)); err != nil || string(got) != wantSnapshot {
					t.Errorf("decision snapshot = %q, %v; want %q", got, err, wantSnapshot)
				}
				if len(seams.order) != 0 {
					t.Errorf("seam calls = %v; want no Approve or Commit", seams.order)
				}
				wantSpawns := 0
				if verdict == "CONVERGED" {
					wantSpawns = 1
				}
				requireSpawns(t, shuttle, wantSpawns)
				for _, path := range []string{verdictPath(cfg.RunDir, 2), ledgerPath(cfg.RunDir, 2)} {
					if _, err := os.Stat(path); err != nil {
						t.Errorf("Stat(%s) = %v; want the judge output left in place", path, err)
					}
				}
			})
		}
	})

	t.Run("ADesignFindingTheFixerHandedToTheParentEscalatesWithTheFixersReason", func(t *testing.T) {
		t.Parallel()
		const reason = "the reference's limit lives in solver cells this codebase lacks"
		for _, tt := range []struct {
			name   string
			ledger string
			tweak  func(*BouncerConfig)
		}{
			{"outside the soft-cap window", bouncerLedgerContent(2), nil},
			{
				"inside the soft-cap window over an open BLOCKING entry",
				taggedLedgerContent(2, taggedEntry{key: "F1", status: "open", class: "design", severity: "BLOCKING"}),
				func(c *BouncerConfig) { c.Bounces = spentBounces },
			},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				b, cfg, _ := decisionBouncerFor(t, "CONTINUE", decisionReviewContent(blockingDesign), tt.ledger, tt.tweak)
				report := "---\ndispositions:\n  - id: F1\n    disposition: to-parent\n    reason: " + reason + "\n---\n"
				if err := os.WriteFile(roundFixerReportPath(cfg.RunDir, 2), []byte(report), 0o644); err != nil {
					t.Fatalf("WriteFile(fixer report) = %v; want nil", err)
				}

				shedfake.RequireOutcome(t, b, shedengine.Awaiting)
				brief := requireDecisionEscalation(t, cfg)

				want := "- `F1` (BLOCKING): question F1 is open Fix: settle F1 Handed to you by the round's fixer, which found that no fix round can build it: " + reason
				if !strings.Contains(brief, want) {
					t.Errorf("escalation brief = %q; want it to hold %q", brief, want)
				}
			})
		}
	})

	t.Run("ADecisionRoundRecordsItsPostFixTargetID", func(t *testing.T) {
		t.Parallel()
		b, cfg, _ := decisionBouncerFor(t, "CONVERGED", decisionReviewContent(lowDecision), bouncerLedgerContent(2), func(c *BouncerConfig) {
			c.Snapshot = &TargetSnapshot{Scope: burlerengine.FixScopeSource, SourceTreeID: func() (string, error) { return "tree-after-fix", nil }}
		})
		routed := false
		if err := updateRoundSnapshot(cfg.RunDir, 2, func(rec *roundSnapshot, _ bool) {
			*rec = roundSnapshot{FixScope: string(burlerengine.FixScopeSource), TargetID: "tree-at-start", DecisionsRouted: &routed}
		}); err != nil {
			t.Fatalf("updateRoundSnapshot() = %v; want nil", err)
		}

		shedfake.RequireOutcome(t, b, shedengine.Awaiting)
		requireDecisionEscalation(t, cfg)

		if rec, found, err := readRoundSnapshot(cfg.RunDir, 2); err != nil || !found || rec.PostFixTargetID != "tree-after-fix" {
			t.Errorf("round 2's record = %+v, %v, %v; want the post-fix target id tree-after-fix", rec, found, err)
		}
	})

	t.Run("AClosedScopeNamesTheInScopeRulingAndABoardNoteInPlaceOfADecisionEntry", func(t *testing.T) {
		t.Parallel()
		b, cfg, _ := decisionBouncerFor(t, "CONTINUE", decisionReviewContent(lowDecision), bouncerLedgerContent(2), func(c *BouncerConfig) { c.ScopeClosed = true })

		ptr := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
		requireReasonContains(t, ptr.Reason, "cause: decision", "lym loom decision rule my-task --by parent", "lym loom circling continue my-task")
		brief := requireDecisionEscalation(t, cfg)
		for _, want := range []string{"D1", "lym loom circling continue my-task --in-scope <finding-id>", "lym loom decision rule my-task --by parent"} {
			if !strings.Contains(brief, want) {
				t.Errorf("escalation brief = %q; want it to contain %q", brief, want)
			}
		}
	})

	t.Run("AHeldFindingCarriedByTheReviewIsTheOnlyOneTheDetailNames", func(t *testing.T) {
		t.Parallel()
		review := "---\nverdict: APPROVED\nprior:\n  - id: H1\n    status: resolved\n    answer: settled by the added entry\n  - id: H2\n    status: open\n" +
			"findings:\n  - id: D2\n    severity: LOW\n    class: decision\n    location: plan.md:4\n    summary: question is still open\n    fix: settle it\n    carries: H2\n---\nreview prose\n"
		b, cfg, _ := decisionBouncerFor(t, "CONVERGED", review, bouncerLedgerContent(2), nil)

		shedfake.RequireOutcome(t, b, shedengine.Awaiting)
		brief := requireDecisionEscalation(t, cfg)

		if !strings.Contains(brief, "D2") || strings.Contains(brief, "H1") {
			t.Errorf("escalation brief = %q; want it to name D2 and not the resolved finding H1", brief)
		}
	})

	t.Run("ABlockingDecisionFindingEscalatesWithoutAReJudgeAndItsAcceptIsNotRefused", func(t *testing.T) {
		t.Parallel()
		seams := &circlingSeams{}
		carry := &carryOverRecorder{}
		ledger := ledgerNaming(taggedLedgerContent(2, taggedEntry{key: "D1", status: "open", class: "decision", severity: "BLOCKING"}), "D1", "D1")
		b, cfg, shuttle := decisionBouncerFor(t, "CONVERGED", decisionReviewContent(blockingDecision), ledger, func(c *BouncerConfig) { seams.install(c); carry.install(c) })

		shedfake.RequireOutcome(t, b, shedengine.Awaiting)
		requireDecisionEscalation(t, cfg)
		requireSpawns(t, shuttle, 1)

		recordDecision(t, cfg, CirclingAccept)
		shedfake.RequireOutcome(t, b, shedengine.Done)
		requireSpawns(t, shuttle, 1)
		if got := strings.Join(seams.order, ","); got != "approve,commit" {
			t.Errorf("seam order = %q; want approve,commit", got)
		}
		if len(carry.entries) != 1 || !slices.Equal(carryOverFindingKeys(carry.entries[0]), []string{"D1"}) {
			t.Errorf("carry-over entries = %+v; want one entry holding D1 once", carry.entries)
		}
	})

	t.Run("AReCallReturnsTheSameAwaitingWithOrWithoutAChangedSubject", func(t *testing.T) {
		t.Parallel()
		shuttle := convergingShuttle(nil)
		h := newReentry(t, shuttle, func(h *reentry, cfg *BouncerConfig) {
			cfg.EscalateDecisions = true
			cfg.Slug = "my-task"
			cfg.WorktreeRoot = t.TempDir()
			cfg.DecisionRecordPath = filepath.Join(t.TempDir(), "decision-record.md")
		})
		layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: 1, report: decisionReviewContent(lowDecision)}})

		first := shedfake.RequireOutcome(t, h.b, shedengine.Awaiting)
		again := shedfake.RequireOutcome(t, h.b, shedengine.Awaiting)
		if !reflect.DeepEqual(again, first) {
			t.Errorf("second Call() pointer = %+v; want %+v", again, first)
		}

		h.subject = Subject{Kind: SubjectDocument, Hash: "hash-2", Base: "base-2"}
		changed := shedfake.RequireOutcome(t, h.b, shedengine.Awaiting)
		if !reflect.DeepEqual(changed, first) {
			t.Errorf("Call() over a changed subject pointer = %+v; want %+v", changed, first)
		}
		requireSpawns(t, shuttle, 1)
		assertNoArchivedRunDirSibling(t, h.cfg.RunDir)
	})

	t.Run("ARecordedContinueRunsAnotherRoundExemptOnlyAtASpentBudget", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name       string
			bounces    func() (int, int, bool, error)
			wantExempt bool
		}{
			{"below the budget", belowBounces, false},
			{"at a spent budget", spentBounces, true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				b, cfg, _ := decisionBouncerFor(t, "CONVERGED", decisionReviewContent(lowDecision), bouncerLedgerContent(2), func(c *BouncerConfig) { c.Bounces = tt.bounces })
				shedfake.RequireOutcome(t, b, shedengine.Awaiting)
				recordDecision(t, cfg, CirclingContinue)

				ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
				if ptr.BudgetExempt != tt.wantExempt {
					t.Errorf("BudgetExempt = %v; want %v", ptr.BudgetExempt, tt.wantExempt)
				}
				if _, err := os.Stat(FocusPath(cfg.RunDir, 3)); err != nil {
					t.Errorf("round-3 focus file = %v; want it present", err)
				}
				assertNoArchivedRunDirSibling(t, cfg.RunDir)
			})
		}
	})

	t.Run("ARecordedAcceptCarriesEveryDecisionFindingWithTheTitlesRecordedSinceTheEscalation", func(t *testing.T) {
		t.Parallel()
		seams := &circlingSeams{}
		carry := &carryOverRecorder{}
		review := decisionReviewContent(lowDecision, reviewFixtureFinding{"D2", "MEDIUM", "decision"}, reviewFixtureFinding{"D3", "LOW", "decision"})
		// The entry keyed D2 names the review's D2; the one keyed D3 is about another matter.
		ledger := ledgerNaming(taggedLedgerContent(2,
			taggedEntry{key: "D2", status: "open", class: "design", severity: "MEDIUM"},
			taggedEntry{key: "D3", status: "open", class: "design", severity: "MEDIUM"},
		), "D2", "D2")
		b, cfg, _ := decisionBouncerFor(t, "CONVERGED", review, ledger, func(c *BouncerConfig) { seams.install(c); carry.install(c) })
		writeAddedDecisions(t, cfg, "Earlier answer")

		shedfake.RequireOutcome(t, b, shedengine.Awaiting)
		writeAddedDecisions(t, cfg, "Earlier answer", "Cache scope", "Second answer")
		recordDecision(t, cfg, CirclingAccept)
		shedfake.RequireOutcome(t, b, shedengine.Done)

		if got := strings.Join(seams.order, ","); got != "approve,commit" {
			t.Errorf("seam order = %q; want approve,commit", got)
		}
		if len(carry.entries) != 1 {
			t.Fatalf("carry-over entries = %d; want 1", len(carry.entries))
		}
		entry := carry.entries[0]
		if entry.Closing != discussionparser.CarryOverAccepted || !slices.Equal(carryOverFindingKeys(entry), []string{"D1", "D2", "D3", "D3"}) {
			t.Fatalf("carry-over entry = %+v; want an accepted entry holding D1 and D2 once each and D3 twice", entry)
		}
		since := []string{"Cache scope", "Second answer"}
		// The third finding is the unrelated ledger entry, which takes no titles.
		for i, wantSince := range [][]string{since, since, nil, since} {
			if finding := entry.Findings[i]; !slices.Equal(finding.AddedSince, wantSince) {
				t.Errorf("finding %d (%s) AddedSince = %v; want %v", i, finding.Key, finding.AddedSince, wantSince)
			}
		}
		if d3 := entry.Findings[3]; d3.Class != "decision" || d3.Severity != "LOW" {
			t.Errorf("review's D3 = %+v; want class decision and severity LOW", d3)
		}
		if d1 := entry.Findings[0]; d1.Class != "decision" || d1.Severity != "LOW" {
			t.Errorf("D1 = %+v; want class decision and the review's severity LOW", d1)
		}
	})

	t.Run("ABlockingDesignFindingRefusesTheAcceptUntilAReJudgedRoundAdmitsIt", func(t *testing.T) {
		t.Parallel()
		seams := &circlingSeams{}
		carry := &carryOverRecorder{}
		review := decisionReviewContent(lowDecision, blockingDesign)
		// The entry keyed K closes the review's F1; the one keyed F1 is about another matter.
		closingF1BesideItsKey := judgeAnswer{closingF1.verdict, ledgerNaming(taggedLedgerContent(2,
			taggedEntry{key: "K", status: "resolved", class: "design", severity: "BLOCKING"},
			taggedEntry{key: "F1", status: "open", class: "design", severity: "MEDIUM"},
		), "K", "F1")}
		b, cfg, shuttle := judgedDecisionBouncer(t, review, func(c *BouncerConfig) {
			seams.install(c)
			carry.install(c)
			c.Bounces = belowBounces
		}, judgeAnswer{bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(2)}, closingF1BesideItsKey)

		shedfake.RequireOutcome(t, b, shedengine.Awaiting)
		brief := requireDecisionEscalation(t, cfg)
		for _, want := range []string{"F1", `review finding "F1" is BLOCKING`} {
			if !strings.Contains(brief, want) {
				t.Errorf("escalation brief = %q; want it to contain %q", brief, want)
			}
		}

		recordDecision(t, cfg, CirclingAccept)
		ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
		if ptr.BudgetExempt {
			t.Error("the re-judge Stuck is BudgetExempt; want a counted bounce unit")
		}
		requireReasonContains(t, ptr.Reason, `review finding "F1" is BLOCKING`)
		for _, path := range []string{verdictPath(cfg.RunDir, 2), ledgerPath(cfg.RunDir, 2), FocusPath(cfg.RunDir, 3)} {
			requireFileAbsent(t, path)
		}
		for _, path := range []string{escalationPath(cfg.RunDir, 2), circlingDecisionPath(cfg.RunDir, 2)} {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("Stat(%s) = %v; want the record kept", path, err)
			}
		}
		if len(seams.order) != 0 {
			t.Errorf("seam calls = %v; want none before the accept is admitted", seams.order)
		}
		requireSpawns(t, shuttle, 1)

		shedfake.RequireOutcome(t, b, shedengine.Done)
		requireSpawns(t, shuttle, 2)
		if len(carry.entries) != 1 || !slices.Equal(carryOverFindingKeys(carry.entries[0]), []string{"D1", "F1", "F1"}) {
			t.Fatalf("carry-over entries = %+v; want one entry holding D1, the entry keyed F1 and the BLOCKING F1 the ledger closed", carry.entries)
		}
		if f1 := carry.entries[0].Findings[2]; f1.Class != "design" || f1.Severity != "BLOCKING" || len(f1.AddedSince) != 0 {
			t.Errorf("F1 = %+v; want class design, severity BLOCKING and no answered-since titles", f1)
		}
	})

	t.Run("AHeldRefusalAtTheBudgetRetiresTheAcceptAndEscalatesAgainKeepingTheFirstSnapshot", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			prevLedger string
			review     string
			wantBrief  []string
		}{
			{
				name:      "a BLOCKING design finding",
				review:    decisionReviewContent(lowDecision, blockingDesign),
				wantBrief: []string{`review finding "F1" is BLOCKING`},
			},
			{
				name:       "a dropped ledger key",
				prevLedger: taggedLedgerContent(1, taggedEntry{key: "K", status: "open", class: "design", severity: "MEDIUM"}),
				review:     decisionReviewContent(lowDecision),
				wantBrief:  []string{`the ledger drops key "K"`},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				b, cfg, _ := decisionBouncerFor(t, "CONVERGED", tt.review, bouncerLedgerContent(2), func(c *BouncerConfig) { c.Bounces = spentBounces })
				if tt.prevLedger != "" {
					if err := os.WriteFile(ledgerPath(cfg.RunDir, 1), []byte(tt.prevLedger), 0o644); err != nil {
						t.Fatalf("WriteFile(ledger round 1) = %v; want nil", err)
					}
				}
				writeAddedDecisions(t, cfg, "Earlier answer")
				shedfake.RequireOutcome(t, b, shedengine.Awaiting)
				snapshot, err := os.ReadFile(decisionSnapshotPath(cfg.RunDir, 2))
				if err != nil {
					t.Fatalf("ReadFile(decision snapshot) = %v; want nil", err)
				}

				writeAddedDecisions(t, cfg, "Earlier answer", "Later answer")
				recordDecision(t, cfg, CirclingAccept)
				ptr := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
				requireReasonContains(t, ptr.Reason, "cause: decision", "lym loom decision add my-task")
				brief := requireDecisionEscalation(t, cfg)
				for _, want := range tt.wantBrief {
					if !strings.Contains(brief, want) {
						t.Errorf("escalation brief = %q; want it to contain %q", brief, want)
					}
				}
				if got, err := os.ReadFile(decisionSnapshotPath(cfg.RunDir, 2)); err != nil || string(got) != string(snapshot) {
					t.Errorf("decision snapshot = %q, %v; want the first one, %q", got, err, snapshot)
				}
				requireMatches(t, cfg.RunDir, "round-2-circling-decision-*.md", 1)
				requireFileAbsent(t, circlingDecisionPath(cfg.RunDir, 2))

				recordDecision(t, cfg, CirclingContinue)
				if tt.prevLedger != "" {
					// The same dropped key refuses the continue, which re-judges the round.
					ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
					requireReasonContains(t, ptr.Reason, `the ledger drops key "K"`)
					return
				}
				shedfake.RequireOutcome(t, b, shedengine.Stuck)
				focus, err := os.ReadFile(FocusPath(cfg.RunDir, 3))
				if err != nil {
					t.Fatalf("ReadFile(round-3 focus) = %v; want nil", err)
				}
				if parsed, err := parseFocus(focus); err != nil || len(parsed.Focus) != 0 {
					t.Errorf("round-3 focus = %+v, %v; want an empty one", parsed, err)
				}
			})
		}
	})

	t.Run("ARecordedAcceptAtTheHardCapOverAHeldRefusalHaltsAndAResumeReJudges", func(t *testing.T) {
		t.Parallel()
		review := decisionReviewContent(lowDecision, blockingDesign)
		b, cfg, shuttle := judgedDecisionBouncer(t, review, func(c *BouncerConfig) {
			c.HardCap = 2
			c.Bounces = spentBounces
		}, judgeAnswer{bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(2)}, closingF1)
		shedfake.RequireOutcome(t, b, shedengine.Awaiting)
		recordDecision(t, cfg, CirclingAccept)
		brief := requireDecisionEscalation(t, cfg)

		ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
		if !ptr.Halt || !strings.HasPrefix(ptr.Reason, DecisionHaltPrefix) {
			t.Fatalf("pointer = %+v; want a Halt whose Reason opens with %q", ptr, DecisionHaltPrefix)
		}
		requireReasonContains(t, ptr.Reason, "gate", "round 2", `review finding "F1" is BLOCKING`, "lym loom resume")
		if got := requireDecisionEscalation(t, cfg); got != brief {
			t.Errorf("escalation brief changed across the halt:\n%q\nwant\n%q", got, brief)
		}
		requireMatches(t, cfg.RunDir, "round-2-escalation-*.md", 0)
		requireFileAbsent(t, verdictPath(cfg.RunDir, 2))
		requireFileAbsent(t, ledgerPath(cfg.RunDir, 2))
		requireSpawns(t, shuttle, 1)

		shedfake.RequireOutcome(t, b, shedengine.Done)
		requireSpawns(t, shuttle, 2)
	})

	t.Run("AnEscalationAtTheHardCapOffersAcceptOnlyAndALoweredCapReEscalatesAContinue", func(t *testing.T) {
		t.Parallel()
		t.Run("at the cap", func(t *testing.T) {
			t.Parallel()
			b, cfg, _ := decisionBouncerFor(t, "CONVERGED", decisionReviewContent(lowDecision), bouncerLedgerContent(2), func(c *BouncerConfig) { c.HardCap = 2 })
			ptr := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
			requireReasonContains(t, ptr.Reason, "lym loom decision add my-task", "lym loom circling accept my-task")
			brief := requireDecisionEscalation(t, cfg)
			if strings.Contains(ptr.Reason, "lym loom circling continue") || strings.Contains(brief, "lym loom circling continue") {
				t.Errorf("Reason = %q, brief = %q; want the accept verb alone", ptr.Reason, brief)
			}
			if !strings.Contains(brief, "lym loom circling accept my-task") {
				t.Errorf("escalation brief = %q; want the accept verb", brief)
			}
		})
		t.Run("a continue settled after the cap is lowered", func(t *testing.T) {
			t.Parallel()
			b, cfg, _ := decisionBouncerFor(t, "CONVERGED", decisionReviewContent(lowDecision), bouncerLedgerContent(2), nil)
			writeAddedDecisions(t, cfg, "Earlier answer")
			shedfake.RequireOutcome(t, b, shedengine.Awaiting)
			snapshot, err := os.ReadFile(decisionSnapshotPath(cfg.RunDir, 2))
			if err != nil {
				t.Fatalf("ReadFile(decision snapshot) = %v; want nil", err)
			}
			recordDecision(t, cfg, CirclingContinue)

			lowered := *cfg
			lowered.HardCap = 2
			b, err = NewBouncer(lowered)
			if err != nil {
				t.Fatalf("NewBouncer(lowered) error = %v; want nil", err)
			}
			writeAddedDecisions(t, cfg, "Earlier answer", "Later answer")
			ptr := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
			requireReasonContains(t, ptr.Reason, "cause: decision", "lym loom circling accept my-task")
			if strings.Contains(ptr.Reason, "lym loom circling continue") {
				t.Errorf("Reason = %q; want the accept verb alone at the lowered cap", ptr.Reason)
			}
			requireDecisionEscalation(t, cfg)
			if got, err := os.ReadFile(decisionSnapshotPath(cfg.RunDir, 2)); err != nil || string(got) != string(snapshot) {
				t.Errorf("decision snapshot = %q, %v; want the first one, %q", got, err, snapshot)
			}
			requireMatches(t, cfg.RunDir, "round-2-circling-decision-*.md", 1)
		})
	})

	t.Run("ASettledDecisionAcceptReSettlesOverAnUnchangedSubjectAndStartsAGenerationOverAChangedOne", func(t *testing.T) {
		t.Parallel()
		shuttle := convergingShuttle(nil)
		h := newReentry(t, shuttle, func(h *reentry, cfg *BouncerConfig) {
			cfg.EscalateDecisions = true
			cfg.FullGeneration = true
			cfg.Slug = "my-task"
			cfg.WorktreeRoot = t.TempDir()
			cfg.DecisionRecordPath = filepath.Join(t.TempDir(), "decision-record.md")
		})
		layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: 1, report: decisionReviewContent(lowDecision)}})
		shedfake.RequireOutcome(t, h.b, shedengine.Awaiting)
		if round, cause, err := RecordCirclingDecision(h.cfg.RunDir, CirclingAccept); err != nil || round != 1 || cause != EscalationDecision {
			t.Fatalf("RecordCirclingDecision(accept) = (%d, %q, %v); want (1, decision, nil)", round, cause, err)
		}
		shedfake.RequireOutcome(t, h.b, shedengine.Done)

		h.resume()
		shedfake.RequireOutcome(t, h.b, shedengine.Done)
		h.requireNoSpawn()
		assertNoArchivedRunDirSibling(t, h.cfg.RunDir)

		h.noSpawn = false
		h.subject = Subject{Kind: SubjectDocument, Hash: "hash-2", Base: "base-2"}
		ptr := shedfake.RequireOutcome(t, h.b, shedengine.Stuck)
		if !ptr.GenerationStart {
			t.Errorf("pointer = %+v; want the new generation's start mark", ptr)
		}
		if generation := h.generation(); generation.Number != 2 {
			t.Errorf("generation record = %+v; want generation 2", generation)
		}
	})

	t.Run("AReplayOverASettledDecisionAcceptSettlesWithoutAReJudgeOverABlockingDecisionFinding", func(t *testing.T) {
		t.Parallel()
		shuttle := convergingShuttle(nil)
		h := newReentry(t, shuttle, func(h *reentry, cfg *BouncerConfig) {
			cfg.EscalateDecisions = true
			cfg.Slug = "my-task"
			cfg.WorktreeRoot = t.TempDir()
			cfg.DecisionRecordPath = filepath.Join(t.TempDir(), "decision-record.md")
		})
		layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: 1, report: decisionReviewContent(blockingDecision)}})
		shedfake.RequireOutcome(t, h.b, shedengine.Awaiting)
		if _, _, err := RecordCirclingDecision(h.cfg.RunDir, CirclingAccept); err != nil {
			t.Fatalf("RecordCirclingDecision(accept) error = %v; want nil", err)
		}
		shedfake.RequireOutcome(t, h.b, shedengine.Done)

		// A settle record of an earlier generation is not live, which sends the Call through the round-by-round replay.
		if err := writeGenerationRecord(h.cfg.RunDir, generationRecord{Number: 2}); err != nil {
			t.Fatalf("writeGenerationRecord() = %v; want nil", err)
		}
		h.resume()
		shedfake.RequireOutcome(t, h.b, shedengine.Done)
		h.requireNoSpawn()
		if _, err := os.Stat(verdictPath(h.cfg.RunDir, 1)); err != nil {
			t.Errorf("Stat(verdict) = %v; want the judgment left in place", err)
		}
	})

	t.Run("APathThatIsNotAnEscalationTakesTodaysRoute", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			verdict string
			review  string
			// tweak edits the config before the Bouncer is built, and prepare lays out state on disk after it.
			tweak     func(cfg *BouncerConfig)
			prepare   func(t *testing.T, cfg *BouncerConfig)
			wantState func(t *testing.T, cfg *BouncerConfig, outcome shedengine.Outcome, ptr shedengine.OutputPointer)
		}{
			{
				name:    "a review that does not parse is refused and re-judged",
				verdict: "CONVERGED",
				review:  "not a review\n",
				wantState: func(t *testing.T, cfg *BouncerConfig, outcome shedengine.Outcome, ptr shedengine.OutputPointer) {
					if outcome != shedengine.Stuck {
						t.Errorf("Call() outcome = %q; want Stuck", outcome)
					}
					requireReasonContains(t, ptr.Reason, "the review does not parse")
					requireNoEscalation(t, cfg)
				},
			},
			{
				name:    "a round already escalated circling keeps its cause",
				verdict: "CONTINUE",
				review:  decisionReviewContent(lowDecision),
				tweak:   func(cfg *BouncerConfig) { cfg.Bounces = spentBounces },
				prepare: func(t *testing.T, cfg *BouncerConfig) {
					if err := writeEscalation(cfg.RunDir, 2, EscalationCircling, "brief\n", "notice", escalationState{}); err != nil {
						t.Fatalf("writeEscalation() = %v; want nil", err)
					}
				},
				wantState: func(t *testing.T, cfg *BouncerConfig, outcome shedengine.Outcome, ptr shedengine.OutputPointer) {
					if outcome != shedengine.Awaiting {
						t.Errorf("Call() outcome = %q; want Awaiting", outcome)
					}
					requireReasonContains(t, ptr.Reason, "cause: circling")
					requireEscalation(t, cfg, EscalationCircling)
					requireFileAbsent(t, decisionSnapshotPath(cfg.RunDir, 2))
				},
			},
			{
				name:    "an automatic budget continue settles as a continue",
				verdict: "CONTINUE",
				review:  decisionReviewContent(lowDecision),
				prepare: func(t *testing.T, cfg *BouncerConfig) {
					if err := recordAutoContinue(cfg.RunDir, 2); err != nil {
						t.Fatalf("recordAutoContinue() = %v; want nil", err)
					}
				},
				wantState: func(t *testing.T, cfg *BouncerConfig, outcome shedengine.Outcome, ptr shedengine.OutputPointer) {
					if outcome != shedengine.Stuck || !ptr.BudgetExempt {
						t.Errorf("Call() = %q, %+v; want a budget-exempt Stuck", outcome, ptr)
					}
					requireNoEscalation(t, cfg)
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				b, cfg, _ := decisionBouncerFor(t, tt.verdict, tt.review, bouncerLedgerContent(2), tt.tweak)
				if tt.prepare != nil {
					tt.prepare(t, cfg)
				}
				outcome, ptr := shedfake.CallOK(t, b)
				tt.wantState(t, cfg, outcome, ptr)
			})
		}
	})
}
