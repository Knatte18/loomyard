// bouncer_clear_test.go covers Bouncer.Call's clear-and-re-seed step.
// It checks the cases excluded from it, its own failure degradation and the re-entry after a failed commit.
// It ends with the Bouncer's broad flow, from the seed to the clear and through escalations to their settles.

package shedadapters

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBouncer_Clear_NonTriggeringCasesLeaveRunDirUntouched pins the states that never archive the run directory.
//
//testtiming:keep pins that none of the non-triggering states archives the run dir, which the outcome assertions of the tests that reach them do not check
func TestBouncer_Clear_NonTriggeringCasesLeaveRunDirUntouched(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("InSegmentBlockingReplay", func(t *testing.T) {
		shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
		b, cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle)).Build()
		layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{
			round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: bouncerLedgerContent(1),
		}})

		shedfake.RequireOutcome(t, b, shedengine.Stuck)
		if shuttle.Called {
			t.Error("Call() invoked the shuttle seam on a CONTINUE replay; want it never called")
		}
		assertNoArchivedRunDirSibling(t, cfg.RunDir)
	})

	t.Run("MidSegmentResumeUnjudgedRound", func(t *testing.T) {
		shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
		b, cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle)).Build()
		layoutBouncerRun(t, cfg, []bouncerJudgeFixture{
			{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONVERGED"), ledger: bouncerLedgerContent(1)},
			{round: 2, report: bouncerReport(2)},
		})

		shedfake.RequireOutcome(t, b, shedengine.Stuck)
		if _, err := os.Stat(verdictPath(cfg.RunDir, 1)); err != nil {
			t.Errorf("round 1's verdict file was removed even though round 2 -- not round 1 -- is the resolved round: %v", err)
		}
		assertNoArchivedRunDirSibling(t, cfg.RunDir)
	})

	t.Run("VerdictWithNoParsableLedger", func(t *testing.T) {
		shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
		b, cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle)).Build()
		layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{
			round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONVERGED"),
		}})

		outcome, ptr, err := b.Call(context.Background())
		assertJudgeDegraded(t, outcome, ptr, err)
		assertNoArchivedRunDirSibling(t, cfg.RunDir)
	})
}

// TestBouncer_Clear_ArchiveFailureDegradesToStuck proves a failed clear degrades to Stuck with an
// empty pointer and a nil error.
// The trigger is a rename failure: the parent directory carries no write permission.
func TestBouncer_Clear_ArchiveFailureDegradesToStuck(t *testing.T) {
	tiergate.Require(t, 0)
	logBuf := logcapture.Capture(t)
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	b, cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle)).Build()
	layoutApprovedGeneration(t, cfg, 1)

	permkit.Chmod(t, filepath.Dir(cfg.RunDir), 0o555)

	ptr := shedfake.RequireOutcome(t, b, shedengine.Stuck)
	if ptr.Path != "" || ptr.GateAttempts != nil {
		t.Errorf("Call() pointer = %+v; want empty Path and no GateAttempts", ptr)
	}
	if shuttle.Called {
		t.Error("Call() invoked the shuttle seam after a failed clear; want it never reached")
	}
	if logBuf.String() == "" {
		t.Error("Call() did not log a warning on the failed clear")
	}
}

// TestBouncer_Clear_AfterCommitFailureSubsequentCallClears pins a known behavior after a Commit failure.
// settle surfaces the Commit failure unchanged.
// It leaves the run directory CONVERGED, since settle never archives on that path.
// The next Call over that still-CONVERGED directory clears and re-seeds instead of retrying the commit.
//
//testtiming:keep pins the commit-failure then re-entry sequence: the failed commit leaves the directory CONVERGED and the next Call clears it instead of retrying the commit
func TestBouncer_Clear_AfterCommitFailureSubsequentCallClears(t *testing.T) {
	tiergate.Require(t, 0)
	sentinel := errors.New("commit failed")
	var log seamLog
	fx := newBouncerFixture(t, withNestedRunDir(), withShuttle(judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(1), true)))
	fx.Config.Commit = log.commit(sentinel)
	b, cfg := fx.Build()
	layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

	if _, _, err := b.Call(context.Background()); !errors.Is(err, sentinel) {
		t.Fatalf("Call() (first) error = %v; want errors.Is(err, sentinel)", err)
	}
	if _, err := os.Stat(verdictPath(cfg.RunDir, 1)); err != nil {
		t.Fatalf("round 1's verdict file must survive a Commit failure (settle never archives on that path): %v", err)
	}

	shedfake.RequireOutcome(t, b, shedengine.Stuck)
	if len(log.calls) != 1 {
		t.Errorf("seam calls = %v; want one commit, the second Call re-seeds rather than retrying it", log.calls)
	}
	if _, err := os.Stat(archivedRunDirPath(cfg.RunDir, bouncerJudgeTestClock, "")); err != nil {
		t.Errorf("expected the second Call to archive the approved generation: %v", err)
	}
}

// TestBouncer_Flow drives a Bouncer call by call through its three ways to an approved segment.
// A judge's CONVERGED clears on re-entry, and a hard-cap or decision escalation settles on the parent's accept.
func TestBouncer_Flow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	flowConvergedThenCleared(t)

	// A settle record is written only over a subject, and a live one keeps a re-entry from clearing,
	// so the escalating rounds carry one and the converged round above does not.
	subject := func() (Subject, bool, error) { return Subject{Kind: SubjectDocument, Hash: "hash-1"}, true, nil }

	seams := &circlingSeams{}
	b, cfg, _ := escalationBouncer(t, "CONTINUE", func(c *BouncerConfig) {
		c.Bounces, c.HardCap, c.Subject = spentBounces, 2, subject
		seams.install(c)
	})
	if err := os.WriteFile(filepath.Join(cfg.RunDir, cfg.ReportName(2)), []byte(bouncerReport(2)), 0o644); err != nil {
		t.Fatalf("WriteFile(report round 2) = %v; want nil", err)
	}
	flowEscalateThenAccept(t, b, cfg, seams, EscalationHardCap)

	seams = &circlingSeams{}
	b, cfg, _ = decisionBouncerFor(t, "CONTINUE", decisionReviewContent(lowDecision), bouncerLedgerContent(2), func(c *BouncerConfig) {
		c.Subject = subject
		seams.install(c)
	})
	flowEscalateThenAccept(t, b, cfg, seams, EscalationDecision)
}

// flowConvergedThenCleared takes one round from the seed through a CONVERGED judgment to the clear on re-entry.
func flowConvergedThenCleared(t *testing.T) {
	t.Helper()
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	shuttle.DuringRun = func() {
		outputs := shuttle.GotSpec.OutputFiles
		if len(outputs) == 1 {
			writeRoundFileWith(t, outputs[0], "---\nround: 1\nexclude_lenses: []\nfocus: []\n---\n")
			return
		}
		writeRoundFileWith(t, outputs[0], bouncerVerdictContent("CONVERGED"))
		writeRoundFileWith(t, outputs[1], bouncerLedgerContent(1))
		writeRoundFileWith(t, outputs[2], "---\nround: 2\nexclude_lenses: []\nfocus: []\n---\n")
	}
	seams := &circlingSeams{}
	fx := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle))
	seams.install(&fx.Config)
	b, cfg := fx.Build()

	seeded := shedfake.RequireOutcome(t, b, shedengine.Stuck)
	if _, err := os.Stat(FocusPath(cfg.RunDir, 1)); err != nil || !reflect.DeepEqual(seeded, shedengine.OutputPointer{}) {
		t.Errorf("seed pointer = %+v, focus = %v; want an empty pointer and round 1's focus", seeded, err)
	}

	writeRoundFileWith(t, filepath.Join(cfg.RunDir, cfg.ReportName(1)), bouncerReport(1))
	approved := shedfake.RequireOutcome(t, b, shedengine.Done)
	if want := ledgerPath(cfg.RunDir, 1); approved.Path != want {
		t.Errorf("approving pointer = %q; want %q", approved.Path, want)
	}
	if _, err := os.Stat(verdictPath(cfg.RunDir, 1)); err != nil {
		t.Errorf("Stat(verdict) = %v; want it written", err)
	}
	if record, found, err := readSettleRecord(cfg.RunDir); err != nil || found {
		t.Errorf("settle record = %+v, %v, %v; want none without a subject", record, found, err)
	}
	if want := []string{"approve", "commit"}; !slices.Equal(seams.order, want) {
		t.Errorf("seam calls = %v; want %v", seams.order, want)
	}

	cleared := shedfake.RequireOutcome(t, b, shedengine.Stuck)
	if !reflect.DeepEqual(cleared, shedengine.OutputPointer{}) {
		t.Errorf("re-entry pointer = %+v; want empty", cleared)
	}
	if _, err := os.Stat(archivedRunDirPath(cfg.RunDir, bouncerJudgeTestClock, "")); err != nil {
		t.Errorf("Stat(archived generation) = %v; want it kept", err)
	}
	if _, err := os.Stat(FocusPath(cfg.RunDir, 1)); err != nil {
		t.Errorf("Stat(fresh focus) = %v; want the re-seed's", err)
	}
	if len(seams.order) != 2 {
		t.Errorf("seam calls after the clear = %v; want no new one", seams.order)
	}
}

// flowEscalateThenAccept takes round 2 of b to its escalation of cause, records the parent's accept and settles it.
func flowEscalateThenAccept(t *testing.T, b *Bouncer, cfg *BouncerConfig, seams *circlingSeams, cause EscalationCause) {
	t.Helper()
	awaiting := shedfake.RequireOutcome(t, b, shedengine.Awaiting)
	if want := ledgerPath(cfg.RunDir, 2); awaiting.Path != want {
		t.Errorf("escalating pointer = %q; want %q", awaiting.Path, want)
	}
	requireEscalation(t, cfg, cause)
	if len(seams.order) != 0 {
		t.Errorf("seam calls at the escalation = %v; want none", seams.order)
	}

	if round, got, err := RecordCirclingDecision(cfg.RunDir, CirclingAccept); err != nil || round != 2 || got != cause {
		t.Fatalf("RecordCirclingDecision(accept) = (%d, %q, %v); want (2, %q, nil)", round, got, err, cause)
	}
	done := shedfake.RequireOutcome(t, b, shedengine.Done)
	if want := ledgerPath(cfg.RunDir, 2); done.Path != want {
		t.Errorf("settling pointer = %q; want %q", done.Path, want)
	}
	decision, recorded, settled, found, err := readCirclingDecision(cfg.RunDir, 2)
	if err != nil || !found || !settled || decision != CirclingAccept || recorded != cause {
		t.Errorf("decision file = %q, %q, settled %v, found %v, %v; want a settled accept of %q", decision, recorded, settled, found, err, cause)
	}
	if record, found, err := readSettleRecord(cfg.RunDir); err != nil || !found || !record.Settled {
		t.Errorf("settle record = %+v, %v, %v; want a settled one", record, found, err)
	}
	if want := []string{"approve", "commit"}; !slices.Equal(seams.order, want) {
		t.Errorf("seam calls = %v; want %v", seams.order, want)
	}
}
