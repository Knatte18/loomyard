// bouncer_reentry_test.go covers the Bouncer's settle record and its re-entry over a settled verdict.
// Those tests check the records an approved settle writes, and the cases that re-settle, harvest or clear.

package shedadapters

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var errReentryCommit = errors.New("commit failed")

// countCalls returns how many of the calls in log equal name.
func countCalls(log seamLog, name string) int {
	count := 0
	for _, call := range log.calls {
		if call == name {
			count++
		}
	}
	return count
}

//testtiming:keep pins the settle record's writes and the re-entry cases over a settled verdict, whose spawn-free and clearing paths no other test reaches
func TestBouncer_Reentry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	codeSubject := Subject{Kind: SubjectCode, MergeBase: "base-1", Head: "head-1", FullHash: "full-1", PatchID: "patch-1", Patch: []byte("diff")}

	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ConvergedSettleWhoseCommitFailedResumesWithNoSpawn", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil))
			if err := h.settleRoundOne(errReentryCommit); !errors.Is(err, errReentryCommit) {
				t.Fatalf("first Call() error = %v; want the commit failure", err)
			}
			first := h.settleRecord()
			if first.Settled {
				t.Error("record settled = true after a failed Commit; want false")
			}

			h.resume()
			ptr := shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if want := ledgerPath(h.cfg.RunDir, 1); ptr.Path != want {
				t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
			}
			h.requireNoSpawn()
			assertNoArchivedRunDirSibling(t, h.cfg.RunDir)
			second := h.settleRecord()
			if !second.Settled || second.SettledAt != first.SettledAt {
				t.Errorf("record = settled %t at %q; want settled at the first write's %q", second.Settled, second.SettledAt, first.SettledAt)
			}
			if got := countCalls(h.log, "commit"); got != 2 {
				t.Errorf("Commit ran %d times; want 2", got)
			}
		}},
		{"OpenFindingsRerunTheCarryOver", func(t *testing.T) {
			var recorder carryOverRecorder
			h := newReentry(t, convergingShuttle(openFindingLedger()), func(h *reentry, cfg *BouncerConfig) { recorder.install(cfg) })
			if err := h.settleRoundOne(errReentryCommit); !errors.Is(err, errReentryCommit) {
				t.Fatalf("first Call() error = %v; want the commit failure", err)
			}

			h.resume()
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if len(recorder.entries) != 2 {
				t.Fatalf("carry-over entries = %d; want 2, one per settle", len(recorder.entries))
			}
			if first, second := recorder.entries[0], recorder.entries[1]; first.Closing != second.Closing || len(second.Findings) != 1 || first.Findings[0].Key != second.Findings[0].Key {
				t.Errorf("carry-over entries = %+v, %+v; want the same converged entry twice", first, second)
			}
			h.requireNoSpawn()
		}},
		{"CirclingAcceptWhoseCommitFailedReSettlesAsAccepted", func(t *testing.T) {
			var recorder carryOverRecorder
			h := newReentry(t, convergingShuttle(nil), func(h *reentry, cfg *BouncerConfig) { recorder.install(cfg) })
			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{
				round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CIRCLING"), ledger: bouncerLedgerContent(1),
			}})
			if err := recordAutoAccept(h.cfg.RunDir, 1); err != nil {
				t.Fatalf("recordAutoAccept() = %v; want nil", err)
			}
			h.commitErr = errReentryCommit
			if _, _, err := h.call(); !errors.Is(err, errReentryCommit) {
				t.Fatalf("first Call() error = %v; want the commit failure", err)
			}

			h.resume()
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			var closings []string
			for _, entry := range recorder.entries {
				closings = append(closings, string(entry.Closing))
			}
			if !slices.Equal(closings, []string{"accepted", "accepted"}) {
				t.Errorf("carry-over closings = %v; want accepted twice", closings)
			}
			h.requireNoSpawn()
			assertNoArchivedRunDirSibling(t, h.cfg.RunDir)
		}},
		{"MalformedCirclingDecisionOnASettledRoundFailsTheReSettle", func(t *testing.T) {
			var recorder carryOverRecorder
			h := newReentry(t, convergingShuttle(nil), func(h *reentry, cfg *BouncerConfig) { recorder.install(cfg) })
			if err := h.settleRoundOne(errReentryCommit); !errors.Is(err, errReentryCommit) {
				t.Fatalf("first Call() error = %v; want the commit failure", err)
			}
			decisionPath := circlingDecisionPath(h.cfg.RunDir, 1)
			if err := os.WriteFile(decisionPath, []byte("not a decision file"), 0o644); err != nil {
				t.Fatalf("write malformed decision: %v", err)
			}

			h.resume()
			if _, _, err := h.call(); err == nil {
				t.Fatal("Call() error = nil; want the malformed decision reported")
			}
			if len(recorder.entries) != 1 {
				t.Errorf("carry-over entries = %d; want 1, the first settle's alone", len(recorder.entries))
			}
			h.requireNoSpawn()
		}},
		{"SkipSeamApprovalReentersWithNoCarryOver", func(t *testing.T) {
			var recorder carryOverRecorder
			h := newReentry(t, convergingShuttle(nil), func(h *reentry, cfg *BouncerConfig) {
				recorder.install(cfg)
				cfg.Skip = func() (bool, error) { return h.skip, nil }
			})
			h.skip = true
			ptr := shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if ptr.Path != "" {
				t.Errorf("Call() pointer = %q; want empty", ptr.Path)
			}
			generation, found, err := readGenerationRecord(h.cfg.RunDir)
			if err != nil || !found || generation.Number != 1 {
				t.Errorf("generation record = %+v, %t, %v; want generation 1", generation, found, err)
			}
			first := h.settleRecord()
			if first.Round != 0 || !first.Settled {
				t.Errorf("record = round %d settled %t; want a settled round-0 record", first.Round, first.Settled)
			}

			h.skip = false
			h.resume()
			ptr = shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if ptr.Path != "" {
				t.Errorf("re-entry pointer = %q; want empty", ptr.Path)
			}
			if len(recorder.entries) != 0 {
				t.Errorf("carry-over entries = %d; want none", len(recorder.entries))
			}
			h.requireNoSpawn()
			if second := h.settleRecord(); !second.Settled || second.SettledAt != first.SettledAt {
				t.Errorf("record = settled %t at %q; want settled at the first write's %q", second.Settled, second.SettledAt, first.SettledAt)
			}
		}},
		{"SkipSeamStillApprovingNeverCarriesOver", func(t *testing.T) {
			var recorder carryOverRecorder
			h := newReentry(t, convergingShuttle(nil), func(h *reentry, cfg *BouncerConfig) {
				recorder.install(cfg)
				cfg.Skip = func() (bool, error) { return true, nil }
			})
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if len(recorder.entries) != 0 {
				t.Errorf("carry-over entries = %d; want none", len(recorder.entries))
			}
			if got := countCalls(h.log, "commit"); got != 2 {
				t.Errorf("Commit ran %d times; want 2", got)
			}
		}},
		{"DocumentSettleMarksTheBaseItReadsAfterCommit", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil), func(h *reentry, cfg *BouncerConfig) {
				cfg.SettledBase = func() (string, error) { return "base-after-commit", nil }
			})
			if err := h.settleRoundOne(errReentryCommit); !errors.Is(err, errReentryCommit) {
				t.Fatalf("first Call() error = %v; want the commit failure", err)
			}
			if record := h.settleRecord(); record.Base != "base-1" || record.Settled {
				t.Errorf("interrupted record = base %q settled %t; want the first base base-1, unsettled", record.Base, record.Settled)
			}

			h.resume()
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if record := h.settleRecord(); record.Base != "base-after-commit" || !record.Settled {
				t.Errorf("settled record = base %q settled %t; want the base read after Commit, settled", record.Base, record.Settled)
			}
		}},
		{"CodeSubjectWithMovedMergeBaseAndMergeInOnlyHistoryReSettles", func(t *testing.T) {
			var sinces []string
			h := newReentry(t, convergingShuttle(nil), func(h *reentry, cfg *BouncerConfig) {
				cfg.MergeInOnly = func(since string) (bool, error) {
					sinces = append(sinces, since)
					return true, nil
				}
			})
			h.subject = codeSubject
			if err := h.settleRoundOne(errReentryCommit); !errors.Is(err, errReentryCommit) {
				t.Fatalf("first Call() error = %v; want the commit failure", err)
			}
			if patch, err := os.ReadFile(filepath.Join(h.cfg.RunDir, settlePatchFile)); err != nil || string(patch) != "diff" {
				t.Errorf("settle patch = %q, %v; want the full diff", patch, err)
			}

			h.subject = Subject{Kind: SubjectCode, MergeBase: "base-2", Head: "head-2", FullHash: "full-2", PatchID: "patch-1"}
			h.resume()
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			h.requireNoSpawn()
			if !slices.Equal(sinces, []string{"head-1"}) {
				t.Errorf("MergeInOnly asked since %v; want the settled head head-1", sinces)
			}
		}},
		{"EqualJudgeSubjectHarvestsTheSettledVerdict", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil))
			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{
				round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONVERGED"), ledger: bouncerLedgerContent(1),
			}})
			if err := writeGenerationRecord(h.cfg.RunDir, generationRecord{Number: 1, JudgeSubject: h.subject}); err != nil {
				t.Fatalf("writeGenerationRecord() = %v; want nil", err)
			}
			h.resume()

			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			h.requireNoSpawn()
			assertNoArchivedRunDirSibling(t, h.cfg.RunDir)
			if record := h.settleRecord(); record.Round != 1 || !record.Settled {
				t.Errorf("record = round %d settled %t; want a settled round-1 record", record.Round, record.Settled)
			}
		}},
		{"LaterRoundJudgedAndSettledAgain", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil))
			if err := h.settleRoundOne(nil); err != nil {
				t.Fatalf("first Call() error = %v; want nil", err)
			}
			first := h.settleRecord()
			h.now = h.now.Add(time.Hour)
			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: 2, report: bouncerReport(2)}})
			reviewStart := time.Date(2026, 10, 23, 7, 30, 15, 0, time.UTC)
			if err := writeRoundUsage(h.cfg.RunDir, 2, roundUsage{Review: &halfUsage{Start: reviewStart}}); err != nil {
				t.Fatalf("writeRoundUsage() = %v; want nil", err)
			}

			ptr := shedfake.RequireOutcome(t, h.b, shedengine.Done)
			if want := ledgerPath(h.cfg.RunDir, 2); ptr.Path != want {
				t.Errorf("Call() pointer = %q; want %q", ptr.Path, want)
			}
			if prev := ledgerPath(h.cfg.RunDir, 1); !strings.Contains(h.shuttle.GotSpec.Prompt, prev) {
				t.Errorf("round 2's judge prompt does not name the previous ledger %q", prev)
			}
			second := h.settleRecord()
			if second.RoundStartedAt != "2026-10-23T07:30:15Z" {
				t.Errorf("record round_started_at = %q; want the review half's start", second.RoundStartedAt)
			}
			if second.Round != 2 || second.SettledAt == first.SettledAt {
				t.Errorf("record = round %d at %q; want round 2 settled later than %q", second.Round, second.SettledAt, first.SettledAt)
			}
		}},
		{"UnharvestedConvergedLaterRoundSettlesWithNoArchiveAndNoSpawn", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil))
			if err := h.settleRoundOne(nil); err != nil {
				t.Fatalf("first Call() error = %v; want nil", err)
			}
			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{
				round: 2, report: bouncerReport(2), verdict: bouncerVerdictContent("CONVERGED"), ledger: bouncerLedgerContent(2),
			}})
			h.resume()

			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			h.requireNoSpawn()
			assertNoArchivedRunDirSibling(t, h.cfg.RunDir)
			if record := h.settleRecord(); record.Round != 2 {
				t.Errorf("record round = %d; want 2", record.Round)
			}
		}},
		{"SubjectSeamAnsweringNoSubjectWritesNoRecordAndClears", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil))
			h.subjectOK = false
			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{
				round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONVERGED"), ledger: bouncerLedgerContent(1),
			}})

			shedfake.RequireOutcome(t, h.b, shedengine.Stuck)
			if _, err := os.Stat(archivedRunDirPath(h.cfg.RunDir, bouncerJudgeTestClock, "")); err != nil {
				t.Errorf("archived run directory missing: %v; want the clear to have fired", err)
			}
			h.requireNoRecords()
		}},
		{"NilSubjectLeavesNoRecordAfterASeedAndAJudge", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil), func(h *reentry, cfg *BouncerConfig) { cfg.Subject = nil })
			shedfake.RequireOutcome(t, h.b, shedengine.Stuck)
			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			h.requireNoRecords()
		}},
		{"ToldSubjectSeedAndJudgeWriteTheGenerationRecord", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil))
			shedfake.RequireOutcome(t, h.b, shedengine.Stuck)
			generation, found, err := readGenerationRecord(h.cfg.RunDir)
			if err != nil || !found || generation.Number != 1 || generation.JudgeSubject.Kind != "" {
				t.Fatalf("generation record after the seed = %+v, %t, %v; want generation 1 with no judge subject", generation, found, err)
			}

			layoutBouncerRun(t, h.cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
			shedfake.RequireOutcome(t, h.b, shedengine.Done)
			generation, _, err = readGenerationRecord(h.cfg.RunDir)
			wantAt := bouncerJudgeTestClock.Format(time.RFC3339)
			if err != nil || generation.JudgeSubject.Kind != SubjectDocument || generation.JudgeSubject.Hash != "hash-1" || generation.JudgeBase != "base-1" || generation.JudgeAt != wantAt {
				t.Errorf("generation record after the judge = %+v, %v; want the live subject, base base-1 and time %s", generation, err, wantAt)
			}
		}},
		{"SubjectReadErrorIsReturned", func(t *testing.T) {
			sentinel := errors.New("subject unreadable")
			h := newReentry(t, convergingShuttle(nil))
			h.subjectErr = sentinel
			if _, _, err := h.call(); !errors.Is(err, sentinel) {
				t.Errorf("Call() error = %v; want it to wrap %v", err, sentinel)
			}
			if len(h.shuttle.Specs) != 0 {
				t.Errorf("shuttle runs = %d; want none", len(h.shuttle.Specs))
			}
		}},
		{"CommitFailingAgainInsideTheReSettleLeavesTheRecordUnsettled", func(t *testing.T) {
			h := newReentry(t, convergingShuttle(nil))
			if err := h.settleRoundOne(errReentryCommit); !errors.Is(err, errReentryCommit) {
				t.Fatalf("first Call() error = %v; want the commit failure", err)
			}

			h.resume()
			h.commitErr = errReentryCommit
			if _, _, err := h.call(); !errors.Is(err, errReentryCommit) {
				t.Errorf("Call() error = %v; want the commit failure", err)
			}
			if record := h.settleRecord(); record.Settled {
				t.Error("record settled = true after Commit failed again; want false")
			}
			h.requireNoSpawn()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t)
		})
	}
}
