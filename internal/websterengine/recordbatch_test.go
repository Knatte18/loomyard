// recordbatch_test.go exercises RecordBatch end to end.
// A temp directory backs WorktreeRoot over a fakeGit for the head, dirty and merge questions.
// The incremental fork audit (shuttleengine.ForkAuditor.AuditForksIncremental) is a local, call-scripted fake.
// SettleRetry's clock seam is a recording fake Sleeper that never blocks.
// The fixtures are package-local: the internal and external test packages do not share a test-helper package.

package websterengine_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/secretpath"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/Knatte18/quarry/quarry"
)

// TestRecordBatch_NoBeginRecord proves the bracket-discipline check:
// a record call with no matching BatchState entry never consults the audit.
// A report present is archived, and the batch is re-driven through begin-batch.
// Begin-batch's pre-existing-report refusal therefore does not fire;
// with no report the error still names begin-batch.
func TestRecordBatch_NoBeginRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("report present is archived", func(t *testing.T) {
		fx := newRecordFixture(t, nil)
		fx.Deps.State.Batches = map[int]*websterengine.BatchState{}
		writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))

		result, err := websterengine.RecordBatch(fx.Deps, 1)
		if !errors.Is(err, websterengine.ErrReportArchived) || !errors.Is(err, websterengine.ErrNoBeginRecord) {
			t.Fatalf("RecordBatch() error = %v; want ErrReportArchived wrapping ErrNoBeginRecord", err)
		}
		if !strings.Contains(err.Error(), "lym webster begin-batch 01") {
			t.Errorf("RecordBatch() error = %q; want it to name `lym webster begin-batch 01`", err.Error())
		}
		if fx.Audit.callCount != 0 {
			t.Errorf("Engine was reached (%d calls) with no begin record; want zero", fx.Audit.callCount)
		}
		archived := archivedReports(t, fx.ReportsDir)
		if len(archived) != 1 || result == nil || result.ArchivedReport == "" {
			t.Errorf("archived reports = %v, result = %+v; want one archived report surfaced on the result", archived, result)
		}
		if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); !os.IsNotExist(statErr) {
			t.Errorf("report path still occupied (stat err = %v); want it free for begin-batch", statErr)
		}
	})

	t.Run("no report names begin-batch", func(t *testing.T) {
		fx := newRecordFixture(t, nil)
		fx.Deps.State.Batches = map[int]*websterengine.BatchState{}

		_, err := websterengine.RecordBatch(fx.Deps, 1)
		if !errors.Is(err, websterengine.ErrNoBeginRecord) {
			t.Fatalf("RecordBatch() error = %v; want errors.Is(err, ErrNoBeginRecord)", err)
		}
		if !strings.Contains(err.Error(), "lym webster begin-batch 01") {
			t.Errorf("RecordBatch() error = %q; want it to name `lym webster begin-batch 01`", err.Error())
		}
	})

	t.Run("terminal done refuses and leaves the report", func(t *testing.T) {
		fx := newRecordFixture(t, nil)
		fx.Deps.State.Batches[1].Terminal = true
		fx.Deps.State.Batches[1].Status = websterengine.DigestStatusDone
		writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))

		_, err := websterengine.RecordBatch(fx.Deps, 1)
		if err == nil || !strings.Contains(err.Error(), "next batch") {
			t.Fatalf("RecordBatch() error = %v; want a refusal naming the next batch", err)
		}
		if errors.Is(err, websterengine.ErrNoBeginRecord) {
			t.Errorf("RecordBatch() error = %v; a terminal batch must not share ErrNoBeginRecord", err)
		}
		if got := archivedReports(t, fx.ReportsDir); len(got) != 0 {
			t.Errorf("archived reports = %v; want none — the report stays in place", got)
		}
	})

	t.Run("terminal failed names recover-batch", func(t *testing.T) {
		fx := newRecordFixture(t, nil)
		fx.Deps.State.Batches[1].Terminal = true
		fx.Deps.State.Batches[1].Status = websterengine.DigestStatusFailed

		_, err := websterengine.RecordBatch(fx.Deps, 1)
		if err == nil || !strings.Contains(err.Error(), "lym webster recover-batch 01") {
			t.Fatalf("RecordBatch() error = %v; want a refusal naming recover-batch", err)
		}
	})
}

// TestRecordBatch_RecoveryBatchRefusedLoud proves the kind guard:
// a recovery batch's report is recover-batch's to classify, never record-batch's.
// The refusal names the correct verb instead of dying later in the fork audit with a misleading "never forked" error.
func TestRecordBatch_RecoveryBatchRefusedLoud(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, nil)
	fx.Deps.State.Batches[1].Kind = "recovery"

	_, err := websterengine.RecordBatch(fx.Deps, 1)
	if err == nil || !strings.Contains(err.Error(), "recover-batch") {
		t.Fatalf("RecordBatch() error = %v; want a refusal naming recover-batch", err)
	}
	if fx.Audit.callCount != 0 {
		t.Errorf("Engine was reached (%d calls) for a recovery batch; want zero", fx.Audit.callCount)
	}
}

// TestRecordBatch_ZeroNewTranscriptsArchivesReport proves the unfakeable-report rule:
// zero new transcripts through the whole settle window never records the report.
// That holds regardless of a batch-report file already sitting on disk.
// A report with no fork behind it means Master wrote it itself.
// The report is archived, the batch record stays begun, and begin-batch re-drives it.
func TestRecordBatch_ZeroNewTranscriptsArchivesReport(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{{}})
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))

	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if !errors.Is(err, websterengine.ErrReportArchived) || !errors.Is(err, websterengine.ErrNoForkTranscripts) {
		t.Fatalf("RecordBatch() error = %v; want ErrReportArchived wrapping ErrNoForkTranscripts", err)
	}
	if !strings.Contains(err.Error(), "lym webster begin-batch 01") {
		t.Errorf("RecordBatch() error = %q; want it to name `lym webster begin-batch 01`", err.Error())
	}
	// A cross-machine resume reproduces this error with no forgery, so the message keeps that diagnosis.
	if !strings.Contains(err.Error(), "machine-local") {
		t.Errorf("RecordBatch() error = %q; want it to name the machine-local transcript caveat", err.Error())
	}
	if len(fx.Sleeper.slept) == 0 {
		t.Errorf("Sleeper.slept is empty; want the settle window's retry ticks recorded")
	}
	if got := archivedReports(t, fx.ReportsDir); len(got) != 1 || result == nil || result.ArchivedReport == "" {
		t.Errorf("archived reports = %v, result = %+v; want one archived report surfaced on the result", got, result)
	}
	bs := fx.Deps.State.Batches[1]
	if bs.Terminal || bs.StartSHA != fx.StartSHA {
		t.Errorf("BatchState = %+v; want it still begun, non-terminal, with StartSHA %q kept", bs, fx.StartSHA)
	}
	if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); !os.IsNotExist(statErr) {
		t.Errorf("report path still occupied (stat err = %v); want it free for begin-batch", statErr)
	}
}

// TestRecordBatch_MultipleNewTranscriptsWarnsNeverErrors proves a call with several new transcripts only warns.
// Several new transcripts are legitimate retry behavior:
// a fork's Agent call errored mid-flight, then a direct re-fork ran with no record-batch call between.
func TestRecordBatch_MultipleNewTranscriptsWarnsNeverErrors(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{
			{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true},
			{TranscriptPath: "subagents/f2.jsonl", ReportReturned: true},
		}},
	})
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))

	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if err != nil {
		t.Fatalf("RecordBatch() error = %v; want nil (multi-new is a warning, never an error)", err)
	}
	if len(result.Warnings) == 0 {
		t.Fatal("RecordResult.Warnings is empty; want the multi-new-transcript warning")
	}
	const want = "2 fork transcripts count toward the batch (subagents/f1.jsonl, subagents/f2.jsonl) — expected exactly one; " +
		"treating as a fork-error-then-re-fork with no intervening record-batch call, which does not change the batch's verdict"
	if !slices.Contains(result.Warnings, want) {
		t.Errorf("RecordResult.Warnings = %q; want %q among them", result.Warnings, want)
	}
}

// fabricMatcher is a RefMatcher that matches any command containing "FABRICREF".
type fabricMatcher struct{}

func (fabricMatcher) Matches(cmd string) bool { return strings.Contains(cmd, "FABRICREF") }

// warningsContain reports whether any warning contains every one of subs.
func warningsContain(warnings []string, subs ...string) bool {
	for _, w := range warnings {
		ok := true
		for _, s := range subs {
			if !strings.Contains(w, s) {
				ok = false
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// setCardVerify gives fx's only card the verify command cmd, in the batch list RecordBatch reads.
func setCardVerify(fx *recordFixture, cmd string) {
	fx.Deps.Batches[0].Cards[0].Verify = cmd
	fx.Deps.Batches[0].Cards[0].HasVerify = true
}

// forkNestedAgentAudit scripts one fork transcript that attempted an Agent call, a policy finding.
func forkNestedAgentAudit() shuttleengine.ForkAudit {
	return shuttleengine.ForkAudit{Forks: []shuttleengine.ForkReport{{
		TranscriptPath: "subagents/f1.jsonl",
		ReportReturned: true,
		AgentCalls:     1,
	}}}
}

// archivedReports lists the archived copies of batch 1's report.
func archivedReports(t *testing.T, reportsDir string) []string {
	t.Helper()
	archived, err := filepath.Glob(filepath.Join(reportsDir, "01-json-flag-*.yaml"))
	if err != nil {
		t.Fatalf("glob archived reports: %v", err)
	}
	return archived
}

// fabricPathMatcher matches any command that contains the fabric path it holds.
type fabricPathMatcher string

func (m fabricPathMatcher) Matches(cmd string) bool { return strings.Contains(cmd, string(m)) }

// oneForkAudit is the clean audit of one fork whose report was returned.
func oneForkAudit() shuttleengine.ForkAudit {
	return shuttleengine.ForkAudit{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}}
}

// TestRecordBatch_AuditOutcomes asserts how RecordBatch classifies one audit-and-report pair:
// a clean one records the batch done with the digest, attribution and warnings the audit implies;
// a policy finding warns and still records;
// and a correctness finding fails the batch terminally;
// it names recover-batch, archives any report, and records the Uncheckable entries recovery cannot check.
func TestRecordBatch_AuditOutcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	okReport := func(fx *recordFixture) string { return validReport(fx.HeadSHA) }
	failedReport := func(fx *recordFixture) string { return "status: FAILED\nhead_sha: " + fx.HeadSHA + "\n" }
	archived := func(t *testing.T, fx *recordFixture, want int) {
		t.Helper()
		if got := archivedReports(t, fx.ReportsDir); len(got) != want {
			t.Errorf("archived reports = %v; want %d", got, want)
		}
	}
	requireDone := func(t *testing.T, result *websterengine.RecordResult) {
		t.Helper()
		if result.Digest == nil || result.Digest.Status != websterengine.DigestStatusDone {
			t.Fatalf("RecordResult.Digest = %+v; want a done digest", result.Digest)
		}
	}
	requireUncheckableFabricReference := func(t *testing.T, fx *recordFixture) {
		t.Helper()
		got := fx.Deps.State.Batches[1].Uncheckable
		if len(got) != 1 || !strings.HasPrefix(got[0], string(websterengine.ClassFabricReference)+": ") {
			t.Errorf("Uncheckable = %v; want one fabric-reference entry", got)
		}
	}
	forkWithCommand := func(cmd string) func() []shuttleengine.ForkAudit {
		return func() []shuttleengine.ForkAudit {
			return []shuttleengine.ForkAudit{{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true, BashCommands: []string{cmd}}}}}
		}
	}
	parentWrite := func(path func(fx *recordFixture) string) func(t *testing.T, fx *recordFixture) {
		return func(t *testing.T, fx *recordFixture) { fx.Audit.scripted[0].ParentWrites = []string{path(fx)} }
	}
	requireFullHeadSHA := func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
		t.Helper()
		requireDone(t, result)
		if result.Digest.HeadSHA != fx.HeadSHA {
			t.Errorf("Digest.HeadSHA = %q; want the full SHA %q", result.Digest.HeadSHA, fx.HeadSHA)
		}
		if got := fx.Deps.State.Batches[1].CardSHAs; len(got) != 1 || got[0] != fx.HeadSHA {
			t.Errorf("CardSHAs = %v; want [%s]", got, fx.HeadSHA)
		}
	}
	trackedFile := func(fx *recordFixture) string { return filepath.Join(fx.Worktree, "internal", "foo", "impl.go") }
	oneFork := func() []shuttleengine.ForkAudit { return []shuttleengine.ForkAudit{oneForkAudit()} }
	// engineB makes fx's scripted audit the engine named "b" in the set.
	// The default engine "a" fails the test if it is asked to audit.
	engineB := func(t *testing.T, fx *recordFixture) {
		unused := &shuttlefake.Engine{AuditForksIncrementalFn: func(string, string, map[string]bool) (shuttleengine.ForkAudit, error) {
			t.Error("the default engine audited a session whose record names another engine")
			return shuttleengine.ForkAudit{}, nil
		}}
		fx.Deps.Engines = shuttleengine.NewEngineSet("a", map[string]shuttleengine.Engine{"a": unused, "b": fx.Audit.engine()})
	}

	cases := []struct {
		name    string
		audits  func() []shuttleengine.ForkAudit
		prepare func(t *testing.T, fx *recordFixture)
		// report is the batch-report file's content; nil leaves none on disk.
		report func(fx *recordFixture) string
		// wantFailed expects the batch to fail terminally with ErrBatchFailed.
		wantFailed bool
		// wantErr lists what a refusal that is not a failed batch contains; nil expects none.
		wantErr   []string
		wantErrIs error
		check     func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error)
	}{
		{
			name:   "a lowercase abbreviation of HEAD records the full SHA",
			audits: oneFork,
			report: func(fx *recordFixture) string { return validReport(fx.HeadSHA[:9]) },
			check:  requireFullHeadSHA,
		},
		{
			name:   "an uppercase abbreviation of HEAD records the full lowercase SHA",
			audits: oneFork,
			report: func(fx *recordFixture) string { return validReport(strings.ToUpper(fx.HeadSHA[:9])) },
			check:  requireFullHeadSHA,
		},
		{
			name:       "a correctness finding fails with the full SHA when head_sha abbreviates HEAD",
			audits:     forkWithCommand("cat FABRICREF/webster/state.json"),
			prepare:    func(t *testing.T, fx *recordFixture) { fx.Deps.RefMatcher = fabricMatcher{} },
			report:     func(fx *recordFixture) string { return validReport(fx.HeadSHA[:9]) },
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if result.Digest.HeadSHA != fx.HeadSHA {
					t.Errorf("failed Digest.HeadSHA = %q; want the full SHA %q", result.Digest.HeadSHA, fx.HeadSHA)
				}
			},
		},
		{
			name:       "a correctness finding wins over a head_sha naming no commit",
			audits:     forkWithCommand("cat FABRICREF/webster/state.json"),
			prepare:    func(t *testing.T, fx *recordFixture) { fx.Deps.RefMatcher = fabricMatcher{} },
			report:     func(fx *recordFixture) string { return validReport("abcdef123") },
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if result.Digest.HeadSHA != "" {
					t.Errorf("failed Digest.HeadSHA = %q; want empty", result.Digest.HeadSHA)
				}
				if errors.Is(err, websterengine.ErrHeadSHAUnresolved) {
					t.Errorf("error = %v; want the correctness failure, not ErrHeadSHAUnresolved", err)
				}
			},
		},
		{
			// A resumed run's fresh Master must be able to consume a report.
			// The report's fork transcript lives under the crashed session's own subagents directory.
			name: "the audit is keyed on the bracket-opening session",
			audits: func() []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{{Forks: []shuttleengine.ForkReport{{TranscriptPath: "/transcripts/crashed-session/subagents/f1.jsonl", ReportReturned: true}}}}
			},
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.State.MasterSessionID = "session-resumed"
				fx.Deps.State.Batches[1].SessionID = "session-crashed"
			},
			report: okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				requireDone(t, result)
				for i, session := range fx.Audit.sessions {
					if session != "session-crashed" {
						t.Errorf("AuditForksIncremental call %d keyed on session %q; want the bracket-opening \"session-crashed\"", i, session)
					}
				}
			},
		},
		{
			// SettleRetry treats a first miss as inconclusive, and that holds through the whole call.
			name: "a transcript appearing on a later tick resolves clean",
			audits: func() []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{{}, {Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/late.jsonl", ReportReturned: true}}}}
			},
			report: okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if result.Digest == nil {
					t.Fatal("RecordResult.Digest = nil; want a distilled digest")
				}
				if len(result.Warnings) != 0 {
					t.Errorf("RecordResult.Warnings = %v; want none", result.Warnings)
				}
				if len(fx.Sleeper.slept) != 1 {
					t.Errorf("Sleeper.slept = %v; want exactly one tick before the late transcript resolved", fx.Sleeper.slept)
				}
			},
		},
		{
			name:   "one new transcript with a valid report persists the terminal digest",
			audits: oneFork,
			report: okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if result.NoReport {
					t.Fatal("RecordResult.NoReport = true; want false (a valid report was present)")
				}
				requireDone(t, result)
				if result.Digest.Batch != "01-json-flag" {
					t.Errorf("Digest.Batch = %q; want %q", result.Digest.Batch, "01-json-flag")
				}
				if result.Digest.HeadSHA != fx.HeadSHA {
					t.Errorf("Digest.HeadSHA = %q; want %q", result.Digest.HeadSHA, fx.HeadSHA)
				}

				bs := fx.Deps.State.Batches[1]
				if !bs.Terminal {
					t.Error("BatchState.Terminal = false; want true")
				}
				if bs.Status != websterengine.DigestStatusDone {
					t.Errorf("BatchState.Status = %q; want %q", bs.Status, websterengine.DigestStatusDone)
				}
				if bs.Digest == nil {
					t.Error("BatchState.Digest = nil; want the persisted digest")
				}
				if len(bs.CardSHAs) != 1 || bs.CardSHAs[0] != fx.HeadSHA {
					t.Errorf("BatchState.CardSHAs = %v; want [%q]", bs.CardSHAs, fx.HeadSHA)
				}
				if fx.Deps.State.CurrentBatch != 0 {
					t.Errorf("State.CurrentBatch = %d; want 0 (cleared)", fx.Deps.State.CurrentBatch)
				}

				wantTranscript := "subagents/f1.jsonl"
				if len(fx.Deps.State.SeenForkTranscripts) != 1 || fx.Deps.State.SeenForkTranscripts[0] != wantTranscript {
					t.Errorf("State.SeenForkTranscripts = %v; want [%q]", fx.Deps.State.SeenForkTranscripts, wantTranscript)
				}
				if len(bs.ForkTranscripts) != 1 || bs.ForkTranscripts[0] != wantTranscript {
					t.Errorf("BatchState.ForkTranscripts = %v; want [%q]", bs.ForkTranscripts, wantTranscript)
				}
			},
		},
		{
			// The report file is the fork's contract.
			// A transcript that never ended on a final report draws no "never returned" warning if its report file landed.
			name: "a report file present drops the never-returned warning",
			audits: func() []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: false}}}}
			},
			report: okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if result.NoReport {
					t.Fatal("RecordResult.NoReport = true; want false (report file present)")
				}
				if warningsContain(result.Warnings, "never returned a final report") {
					t.Errorf("Warnings = %v; want no \"never returned a final report\" warning with the report present", result.Warnings)
				}
			},
		},
		{
			// On the no-report path the warning explains why Master must re-fork.
			name: "no report file keeps the never-returned warning",
			audits: func() []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: false}}}}
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if !result.NoReport {
					t.Fatal("RecordResult.NoReport = false; want true (no report file)")
				}
				if !warningsContain(result.Warnings, `fork "subagents/f1.jsonl" never returned a final report`) {
					t.Errorf("Warnings = %v; want the \"never returned a final report\" warning naming the fork on the no-report path", result.Warnings)
				}
			},
		},
		{
			name: "a parent write outside the worktree is a policy warning",
			audits: func() []shuttleengine.ForkAudit {
				audit := oneForkAudit()
				audit.ParentWrites = []string{"/some/other/hand-written-file.go"}
				return []shuttleengine.ForkAudit{audit}
			},
			report: okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				requireDone(t, result)
				if !warningsContain(result.Warnings, "audit warning (parent-write)", "hand-written-file.go") {
					t.Errorf("Warnings = %v; want a parent-write audit warning naming the write", result.Warnings)
				}
			},
		},
		{
			name:    "a nested agent warns once when the card verify passes",
			audits:  func() []shuttleengine.ForkAudit { return []shuttleengine.ForkAudit{forkNestedAgentAudit()} },
			prepare: func(t *testing.T, fx *recordFixture) { setCardVerify(fx, "exit 0") },
			report:  okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				requireDone(t, result)
				n := 0
				for _, w := range result.Warnings {
					if strings.Contains(w, "audit warning (nested-agent)") {
						n++
					}
				}
				if n != 1 {
					t.Errorf("Warnings = %v; want exactly one audit warning (nested-agent)", result.Warnings)
				}
				if got := fx.Deps.State.Batches[1].AuditWarnings; len(got) != 1 {
					t.Errorf("AuditWarnings = %v; want one entry", got)
				}
			},
		},
		{
			// A fork that touched the fabric checkout through Bash is correctness whatever its command.
			// The failed record names the command and is the state recover-batch proceeds from.
			// A fabric reference has no path recovery could check.
			name:   "a read-only fabric reference fails the batch",
			audits: forkWithCommand("cat /fabric/sibling/webster/state.json"),
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.RefMatcher = fabricPathMatcher("/fabric/sibling")
				setCardVerify(fx, "exit 0")
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				// The reason quotes the command with %q, so inner quotes come back escaped.
				if !warningsContain(result.Digest.Reasons, fmt.Sprintf("%q", "cat /fabric/sibling/webster/state.json")) {
					t.Errorf("Reasons = %v; want the command named", result.Digest.Reasons)
				}
				requireUncheckableFabricReference(t, fx)
				archived(t, fx, 1)
			},
		},
		{
			name:   "a mutating fabric reference fails the batch",
			audits: forkWithCommand("git -C /fabric/sibling checkout HEAD~1 -- webster/state.json"),
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.RefMatcher = fabricPathMatcher("/fabric/sibling")
				setCardVerify(fx, "exit 0")
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if !warningsContain(result.Digest.Reasons, fmt.Sprintf("%q", "git -C /fabric/sibling checkout HEAD~1 -- webster/state.json")) {
					t.Errorf("Reasons = %v; want the command named", result.Digest.Reasons)
				}
				archived(t, fx, 1)
			},
		},
		{
			name:   "a writer no allowlist names fails the batch",
			audits: forkWithCommand(`python3 -c "open('/fabric/sibling/webster/state.json','w').write('{}')"`),
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.RefMatcher = fabricPathMatcher("/fabric/sibling")
				setCardVerify(fx, "exit 0")
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if !warningsContain(result.Digest.Reasons, fmt.Sprintf("%q", `python3 -c "open('/fabric/sibling/webster/state.json','w').write('{}')"`)) {
					t.Errorf("Reasons = %v; want the command named", result.Digest.Reasons)
				}
				archived(t, fx, 1)
			},
		},
		{
			name:   "a Master write to the scratch pause flag records its path as uncheckable",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.Geom.ScratchDir = t.TempDir()
				fx.Audit.scripted[0].ParentWrites = []string{filepath.Join(fx.Deps.Geom.ScratchDir, "pause")}
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				pause := filepath.Join(fx.Deps.Geom.ScratchDir, "pause")
				if got := fx.Deps.State.Batches[1].Uncheckable; len(got) != 1 || got[0] != pause {
					t.Errorf("Uncheckable = %v; want [%s]", got, pause)
				}
			},
		},
		{
			name:   "a Master write to any saved friction note path, an earlier Master's included, is no finding",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				dir := t.TempDir()
				earlier, latest := filepath.Join(dir, "webster-master.md"), filepath.Join(dir, "webster-master-2.md")
				fx.Deps.State.MasterNotePaths = []string{earlier, latest}
				fx.Audit.scripted[0].ParentWrites = []string{earlier, latest}
			},
			report: okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				requireDone(t, result)
				if len(result.Warnings) != 0 {
					t.Errorf("RecordResult.Warnings = %v; want none", result.Warnings)
				}
			},
		},
		{
			name:   "a done report over an unrendered amendment fails the batch with card_amended",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.State.Batches[1].AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag"}}
			},
			report: func(fx *recordFixture) string {
				return okReport(fx) + "renames:\n  - old: internal/foo#Emit\n    new: internal/foo#EmitJSON\n    reason: Emit is taken\n"
			},
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				var failed *websterengine.BatchFailedError
				if !errors.As(err, &failed) || !failed.CardAmended {
					t.Errorf("err = %v; want a BatchFailedError with CardAmended", err)
				}
				wantRename := websterengine.ReportRename{Old: "internal/foo#Emit", New: "internal/foo#EmitJSON", Reason: "Emit is taken"}
				if got := result.Digest.Renames; !slices.Equal(got, []websterengine.ReportRename{wantRename}) {
					t.Errorf("Digest.Renames = %+v; want %+v", got, wantRename)
				}
				if !warningsContain(result.Digest.Reasons, "card 01-json-flag was amended after this attempt began") {
					t.Errorf("Reasons = %v; want the amended card named", result.Digest.Reasons)
				}
				if got := fx.Deps.State.Batches[1].Uncheckable; len(got) != 0 {
					t.Errorf("Uncheckable = %v; want empty", got)
				}
				archived(t, fx, 1)
			},
		},
		{
			name:       "a Master write to a tracked file fails the batch yet stays checkable by recovery",
			audits:     oneFork,
			prepare:    parentWrite(trackedFile),
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if got := fx.Deps.State.Batches[1].Uncheckable; len(got) != 0 {
					t.Errorf("Uncheckable = %v; want empty", got)
				}
				// A failing finding is dispositioned failed and never also recorded as a warning.
				st := fx.Deps.State
				if len(st.AuditDispositions) != 1 {
					t.Errorf("AuditDispositions = %v; want one entry", st.AuditDispositions)
				}
				for id, disposition := range st.AuditDispositions {
					if disposition != "failed" {
						t.Errorf("AuditDispositions[%q] = %q; want failed", id, disposition)
					}
				}
				if len(st.AuditWarnings) != 0 || len(st.Batches[1].AuditWarnings) != 0 {
					t.Errorf("AuditWarnings = %v, batch AuditWarnings = %v; want none", st.AuditWarnings, st.Batches[1].AuditWarnings)
				}
			},
		},
		{
			name:       "a Master write to a tracked file fails the batch with no report at all",
			audits:     oneFork,
			prepare:    parentWrite(trackedFile),
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if !warningsContain(result.Digest.Reasons, trackedFile(fx)) {
					t.Errorf("Reasons = %v; want the written path named", result.Digest.Reasons)
				}
				archived(t, fx, 0)
			},
		},
		{
			name:       "a correctness finding fails the batch even over a FAILED report",
			audits:     oneFork,
			prepare:    parentWrite(trackedFile),
			report:     failedReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				archived(t, fx, 1)
			},
		},
		{
			name:       "a policy finding with a failing card verify fails on the same call",
			audits:     func() []shuttleengine.ForkAudit { return []shuttleengine.ForkAudit{forkNestedAgentAudit()} },
			prepare:    func(t *testing.T, fx *recordFixture) { setCardVerify(fx, "exit 1") },
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); !os.IsNotExist(statErr) {
					t.Errorf("live report stat = %v; want it archived away", statErr)
				}
				archived(t, fx, 1)
			},
		},
		{
			name:   "a Master write to the run's state.json fails the batch, naming the path",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.Geom.WebsterDir = t.TempDir()
				fx.Audit.scripted[0].ParentWrites = []string{filepath.Join(fx.Deps.Geom.WebsterDir, "state.json")}
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if state := filepath.Join(fx.Deps.Geom.WebsterDir, "state.json"); !warningsContain(result.Digest.Reasons, state) {
					t.Errorf("Reasons = %v; want the state.json path %q named", result.Digest.Reasons, state)
				}
			},
		},
		{
			name:   "a fork writing a Master contract file fails the batch and archives its report",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Audit.scripted[0].Forks[0].WritePaths = []string{fx.Deps.OutcomePath}
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				archived(t, fx, 1)
			},
		},
		{
			// The report is archived, and the card file is named as a suspect path.
			// The failed record is the one recover-batch proceeds from.
			name:   "a fork writing a card file under the plan directory fails the batch",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				card := filepath.Join(fx.Deps.Geom.PlanDir, "03-x.md")
				fx.Audit.scripted[0].Forks[0].WritePaths = []string{card}
				// A plan file is checkable by recovery only against recorded plan hashes.
				fx.Deps.State.PlanFileHashes = map[string]string{"03-x.md": "recorded"}
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if card := filepath.Join(fx.Deps.Geom.PlanDir, "03-x.md"); !warningsContain(result.Digest.Reasons, card) {
					t.Errorf("Reasons = %v; want the card file %q named", result.Digest.Reasons, card)
				}
				archived(t, fx, 1)

				rfx := newRecoverFixture(t)
				failed := *fx.Deps.State.Batches[1]
				rfx.Deps.State.Batches[1] = &failed
				clk := &recoverFakeClock{now: time.Unix(0, 0)}
				if _, spawned, err := websterengine.RecoverSpawnOrAttach(rfx.Deps, 1, clk); err != nil || !spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want a recovery strand spawned", spawned, err)
				}
			},
		},
		{
			// A fork's fabric reference on an otherwise clean batch fails the batch once and does not wedge later retries.
			name:   "a fabric reference on a clean batch fails once and no retry is wedged by an audit refusal",
			audits: forkWithCommand("cat FABRICREF/webster/state.json"),
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.RefMatcher = fabricMatcher{}
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if !strings.Contains(err.Error(), "recover-batch 01") {
					t.Errorf("first RecordBatch() error = %q; want it to name recover-batch 01", err.Error())
				}
				archived(t, fx, 1)

				_, err = websterengine.RecordBatch(fx.Deps, 1)
				if err == nil || !strings.Contains(err.Error(), "already terminal") || strings.Contains(err.Error(), "violation") {
					t.Fatalf("second RecordBatch() error = %v; want only the already-terminal refusal, no audit refusal", err)
				}

				rfx := newRecoverFixture(t)
				failed := *fx.Deps.State.Batches[1]
				rfx.Deps.State.Batches[1] = &failed
				clk := &recoverFakeClock{now: time.Unix(0, 0)}
				// A fabric reference has no path recovery could check.
				// So recover-batch names the reset-to-start route instead of spawning.
				if _, spawned, err := websterengine.RecoverSpawnOrAttach(rfx.Deps, 1, clk); !errors.Is(err, websterengine.ErrRecoveryNeedsFresh) || spawned || !strings.Contains(err.Error(), "1) lym webster reset --to start; 2) lym webster run") {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want ErrRecoveryNeedsFresh naming the reset-to-start route", spawned, err)
				}
			},
		},
		{
			name:   "a read-only fabric reference records done with an audit warning",
			audits: forkWithCommand("cat FABRICREF/webster/state.json"),
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.RefMatcher = fabricMatcher{}
				fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
			},
			report: okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				requireDone(t, result)
				if got := fx.Deps.State.Batches[1].AuditWarnings; len(got) != 1 || got[0].Class != string(websterengine.ClassFabricReference) {
					t.Errorf("AuditWarnings = %v; want one fabric-reference warning", got)
				}
			},
		},
		{
			name:   "a mutating fabric reference still fails the batch under a read-only classifier",
			audits: forkWithCommand("lym fabric add FABRICREF"),
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.RefMatcher = fabricMatcher{}
				fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
			},
			report:     okReport,
			wantFailed: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				requireUncheckableFabricReference(t, fx)
			},
		},
		{
			// record-batch after the webster.master key changed: the batch's own record decides the engine.
			name:   "a batch records an engine other than the default and only that engine audits",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.State.Batches[1].Engine = "b"
				engineB(t, fx)
			},
			report: okReport,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				requireDone(t, result)
				if fx.Audit.callCount == 0 {
					t.Error("the recorded engine's audit was never reached")
				}
			},
		},
		{
			name:   "a batch recording an engine the set does not hold is refused and archives no report",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.State.Batches[1].Engine = "gone"
			},
			report:    okReport,
			wantErr:   []string{`"gone"`, "session-1"},
			wantErrIs: shuttleengine.ErrEngineNotRegistered,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				archived(t, fx, 0)
			},
		},
		{
			name:   "an engine-less batch is refused with the engine: way forward when the default hides its fork audit",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				fx.Deps.Engines = shuttleengine.NewEngineSet(shuttlefake.EngineName, map[string]shuttleengine.Engine{shuttlefake.EngineName: struct{ shuttleengine.Engine }{fx.Audit.engine()}})
			},
			report:  okReport,
			wantErr: []string{"shuttle.engine", "set shuttle.engine in shuttle.yaml back to an engine with fork audit"},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				archived(t, fx, 0)
			},
		},
		{
			name:   "a terminal fork batch recording an engine audits through that engine",
			audits: oneFork,
			prepare: func(t *testing.T, fx *recordFixture) {
				bs := fx.Deps.State.Batches[1]
				bs.Engine = "b"
				bs.Terminal = true
				bs.Status = websterengine.DigestStatusDone
				bs.Digest = &websterengine.Digest{Batch: "01-json-flag", Status: websterengine.DigestStatusDone, HeadSHA: fx.HeadSHA}
				engineB(t, fx)
			},
			wantErr: []string{"already terminal"},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if fx.Audit.callCount == 0 {
					t.Error("the recorded engine's audit was never reached")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecordFixture(t, tc.audits())
			if tc.prepare != nil {
				tc.prepare(t, fx)
			}
			if tc.report != nil {
				writeReport(t, fx.ReportsDir, tc.report(fx))
			}

			result, err := websterengine.RecordBatch(fx.Deps, 1)
			if tc.wantErr != nil {
				if err == nil {
					t.Fatal("RecordBatch() error = nil; want a refusal")
				}
				if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
					t.Errorf("RecordBatch() error = %v; want it to wrap %v", err, tc.wantErrIs)
				}
				for _, want := range tc.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("RecordBatch() error = %q; want it to contain %q", err.Error(), want)
					}
				}
			} else if tc.wantFailed {
				if !errors.Is(err, websterengine.ErrBatchFailed) {
					t.Fatalf("RecordBatch() error = %v; want ErrBatchFailed", err)
				}
				if !strings.Contains(err.Error(), "recover-batch") {
					t.Errorf("error = %q; want it to name recover-batch", err.Error())
				}
				bs := fx.Deps.State.Batches[1]
				if !bs.Terminal || bs.Status != websterengine.DigestStatusFailed || !result.Failed {
					t.Errorf("batch = %+v, result = %+v; want terminal failed", bs, result)
				}
			} else if err != nil {
				t.Fatalf("RecordBatch() error = %v; want nil", err)
			}
			if tc.check != nil {
				tc.check(t, fx, result, err)
			}
		})
	}
}

// TestRecordBatch_OneNewTranscriptNoReport_RetrySeesExactlyOneNew proves the no_report ladder:
// a fork transcript with no report yet returns NoReport true and leaves the batch non-terminal;
// it still advances attribution;
// a second record-batch call, after Master's re-fork, sees exactly its own new transcript;
// that second call resolves clean and never re-counts the first one.
//
//testtiming:keep pins attribution advancing across a no-report call and the second call classifying only its own new transcript; the audit-outcome table only covers single calls
func TestRecordBatch_OneNewTranscriptNoReport_RetrySeesExactlyOneNew(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
		{Forks: []shuttleengine.ForkReport{
			{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true},
			{TranscriptPath: "subagents/f2.jsonl", ReportReturned: true},
		}},
	})

	// First call: no report on disk yet.
	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if err != nil {
		t.Fatalf("RecordBatch() first call error = %v; want nil", err)
	}
	if !result.NoReport {
		t.Fatal("RecordResult.NoReport = false; want true (no report file yet)")
	}
	bs := fx.Deps.State.Batches[1]
	if bs.Terminal {
		t.Error("BatchState.Terminal = true after a no_report call; want false")
	}
	if len(fx.Deps.State.SeenForkTranscripts) != 1 || fx.Deps.State.SeenForkTranscripts[0] != "subagents/f1.jsonl" {
		t.Fatalf("State.SeenForkTranscripts after no_report call = %v; want attribution still advanced to [f1]", fx.Deps.State.SeenForkTranscripts)
	}

	// Second call: the re-fork's report has now landed.
	// The fake engine's second script entry still includes f1.
	// The defensive re-filter in SettleRetry runs against the just-updated SeenForkTranscripts;
	// it keeps this call's classification to exactly one new transcript (f2), not two.
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
	result, err = websterengine.RecordBatch(fx.Deps, 1)
	if err != nil {
		t.Fatalf("RecordBatch() second call error = %v; want nil (clean, exactly one new transcript)", err)
	}
	if len(result.Warnings) != 0 {
		t.Errorf("second call Warnings = %v; want none (exactly one new transcript, not two)", result.Warnings)
	}
	if !bs.Terminal {
		t.Error("BatchState.Terminal = false after the second call's valid report; want true")
	}
	wantTranscripts := []string{"subagents/f1.jsonl", "subagents/f2.jsonl"}
	if len(bs.ForkTranscripts) != len(wantTranscripts) {
		t.Errorf("BatchState.ForkTranscripts = %v; want %v", bs.ForkTranscripts, wantTranscripts)
	}
}

// TestRecordBatch_ResumedForkAcrossNoReportCall proves a fork stopped and resumed across a no-report call:
// the bracket's own transcript counts when it wrote the batch's report and is re-audited in full;
// its earlier findings are not reported again;
// and a bracket whose transcripts never wrote the report still meets ErrNoForkTranscripts.
// Every attributed transcript is held once in the seen set: the batch's fork transcripts and its bracket transcripts;
// no other claim path takes it.
func TestRecordBatch_ResumedForkAcrossNoReportCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const f1, f2 = "subagents/f1.jsonl", "subagents/f2.jsonl"
	ownReportWrite := func(fx *recordFixture) []string {
		return []string{filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))}
	}
	// audits builds the scripted audits from fx, so a row can name the batch's report path.
	cases := []struct {
		name   string
		audits func(fx *recordFixture) []shuttleengine.ForkAudit
		// prepare edits the state before the first call.
		prepare func(fx *recordFixture)
		// skipFirst starts at the second call, as after a re-begin.
		skipFirst bool
		check     func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error)
	}{
		{
			name: "a resumed fork's report is recorded and the bracket transcript re-read in full",
			audits: func(fx *recordFixture) []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1}}},
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1, WritePaths: ownReportWrite(fx), ReportReturned: true}}},
				}
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if err != nil || result.Digest == nil || !fx.Deps.State.Batches[1].Terminal {
					t.Fatalf("RecordBatch() = %+v, %v; want the batch recorded", result, err)
				}
				// Call 0 is the first record-batch call; the second call's first fetch is call 1.
				if fx.Audit.seen[0][f1] || fx.Audit.seen[1][f1] {
					t.Errorf("seen sets handed to the engine = %v; want the bracket's transcript excluded", fx.Audit.seen)
				}
				if got := fx.Deps.State.SeenForkTranscripts; !slices.Equal(got, []string{f1}) {
					t.Errorf("SeenForkTranscripts = %v; want [%s] once", got, f1)
				}
			},
		},
		{
			name: "a later policy finding is reported and an earlier dispositioned one is not",
			audits: func(fx *recordFixture) []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1, AgentCalls: 1}}},
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1, AgentCalls: 1, WritePaths: ownReportWrite(fx), ReportReturned: true}}},
				}
			},
			prepare: func(fx *recordFixture) { setCardVerify(fx, "exit 0") },
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if err != nil || result.Digest == nil {
					t.Fatalf("RecordBatch() = %+v, %v; want the batch recorded", result, err)
				}
				if warningsContain(result.Warnings, "nested-agent") {
					t.Errorf("second call Warnings = %v; want the first call's nested-agent finding not reported again", result.Warnings)
				}
				if got := fx.Deps.State.Batches[1].AuditWarnings; len(got) != 1 {
					t.Errorf("AuditWarnings = %v; want the finding held once", got)
				}
			},
		},
		{
			name: "a policy finding from the transcript's later part is reported",
			audits: func(fx *recordFixture) []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1}}},
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1, AgentCalls: 1, WritePaths: ownReportWrite(fx), ReportReturned: true}}},
				}
			},
			prepare: func(fx *recordFixture) { setCardVerify(fx, "exit 0") },
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if err != nil || !warningsContain(result.Warnings, "nested-agent") {
					t.Errorf("RecordBatch() warnings = %v, err = %v; want the later nested-agent finding reported", result.Warnings, err)
				}
			},
		},
		{
			name: "a bracket transcript that never wrote the report is archived as unattributable",
			audits: func(fx *recordFixture) []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1}}},
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1, WritePaths: []string{"/elsewhere/notes.md"}, ReportReturned: true}}},
				}
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if !errors.Is(err, websterengine.ErrNoForkTranscripts) || !errors.Is(err, websterengine.ErrReportArchived) {
					t.Errorf("RecordBatch() error = %v; want ErrReportArchived wrapping ErrNoForkTranscripts", err)
				}
			},
		},
		{
			name: "a bracket transcript of an earlier bracket does not count after a re-begin",
			audits: func(fx *recordFixture) []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1, WritePaths: ownReportWrite(fx), ReportReturned: true}}}}
			},
			prepare: func(fx *recordFixture) {
				fx.Deps.State.SeenForkTranscripts = []string{f1}
				fx.Deps.State.Batches[1].ForkTranscripts = []string{f1}
			},
			skipFirst: true,
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if !errors.Is(err, websterengine.ErrNoForkTranscripts) {
					t.Errorf("RecordBatch() error = %v; want ErrNoForkTranscripts", err)
				}
			},
		},
		{
			name: "a fork re-launched in the open bracket is attributed within the settle window",
			audits: func(fx *recordFixture) []shuttleengine.ForkAudit {
				return []shuttleengine.ForkAudit{
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1}}},
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1}}},
					{Forks: []shuttleengine.ForkReport{{TranscriptPath: f1}, {TranscriptPath: f2, WritePaths: ownReportWrite(fx), ReportReturned: true}}},
				}
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, err error) {
				if err != nil || len(result.Warnings) != 0 || !fx.Deps.State.Batches[1].Terminal {
					t.Fatalf("RecordBatch() = %+v, %v; want the batch recorded cleanly on f2 alone", result, err)
				}
				want := []string{f1, f2}
				bs := fx.Deps.State.Batches[1]
				if !slices.Equal(fx.Deps.State.SeenForkTranscripts, want) || !slices.Equal(bs.ForkTranscripts, want) || !slices.Equal(bs.BracketTranscripts, want) {
					t.Errorf("Seen = %v, ForkTranscripts = %v, BracketTranscripts = %v; want each %v with no duplicate", fx.Deps.State.SeenForkTranscripts, bs.ForkTranscripts, bs.BracketTranscripts, want)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecordFixture(t, nil)
			fx.Audit.scripted = tc.audits(fx)
			if tc.prepare != nil {
				tc.prepare(fx)
			}
			if !tc.skipFirst {
				result, err := websterengine.RecordBatch(fx.Deps, 1)
				if err != nil || !result.NoReport {
					t.Fatalf("first RecordBatch() = %+v, %v; want a no-report call", result, err)
				}
				bs := fx.Deps.State.Batches[1]
				if !slices.Equal(fx.Deps.State.SeenForkTranscripts, []string{f1}) || !slices.Equal(bs.ForkTranscripts, []string{f1}) || !slices.Equal(bs.BracketTranscripts, []string{f1}) {
					t.Fatalf("after the no-report call Seen = %v, ForkTranscripts = %v, BracketTranscripts = %v; want each [%s]", fx.Deps.State.SeenForkTranscripts, bs.ForkTranscripts, bs.BracketTranscripts, f1)
				}
			}
			writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
			result, err := websterengine.RecordBatch(fx.Deps, 1)
			tc.check(t, fx, result, err)
		})
	}
}

// TestRecordBatch_RetryNeverDuplicatesWarning proves a finding first seen on a no-report call is warned once:
// the later OK report re-runs the verify and records done without a second warning.
//
//testtiming:keep pins the warning staying recorded once across a no-report call and its retry, and the card verify re-running on the later OK report; the audit-outcome table only covers single calls
func TestRecordBatch_RetryNeverDuplicatesWarning(t *testing.T) {
	tiergate.Require(t, 0)
	audit := shuttleengine.ForkAudit{
		Forks:       []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}},
		NamedSpawns: 1,
	}
	audit2 := audit
	audit2.Forks = []shuttleengine.ForkReport{
		{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true},
		{TranscriptPath: "subagents/f2.jsonl", ReportReturned: true},
	}
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{audit, audit2})
	marker := filepath.Join(fx.Worktree, "verify-ran.marker")
	setCardVerify(fx, "touch verify-ran.marker")

	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if err != nil {
		t.Fatalf("first RecordBatch() error = %v; want nil", err)
	}
	if !result.NoReport {
		t.Fatal("first call NoReport = false; want true")
	}
	if got := fx.Deps.State.Batches[1].AuditWarnings; len(got) != 1 {
		t.Fatalf("AuditWarnings after first call = %v; want one", got)
	}

	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
	result, err = websterengine.RecordBatch(fx.Deps, 1)
	if err != nil {
		t.Fatalf("second RecordBatch() error = %v; want nil", err)
	}
	if result.Digest == nil || result.Digest.Status != websterengine.DigestStatusDone {
		t.Fatalf("Digest = %+v; want done", result.Digest)
	}
	if got := fx.Deps.State.Batches[1].AuditWarnings; len(got) != 1 {
		t.Errorf("AuditWarnings after second call = %v; want still exactly one", got)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Errorf("verify marker missing: %v; want the card verify re-run on the OK report", statErr)
	}
}

// TestRecordBatch_RetryFailingVerifyFailsNamingEarlierWarning proves a failing verify on the retry fails the batch,
// and the warning recorded by the earlier call is among the reasons.
func TestRecordBatch_RetryFailingVerifyFailsNamingEarlierWarning(t *testing.T) {
	tiergate.Require(t, 0)
	audit := shuttleengine.ForkAudit{
		Forks:       []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}},
		NamedSpawns: 1,
	}
	audit2 := audit
	audit2.Forks = []shuttleengine.ForkReport{
		{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true},
		{TranscriptPath: "subagents/f2.jsonl", ReportReturned: true},
	}
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{audit, audit2})
	setCardVerify(fx, "exit 1")

	if _, err := websterengine.RecordBatch(fx.Deps, 1); err != nil {
		t.Fatalf("first RecordBatch() error = %v; want nil", err)
	}
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if !errors.Is(err, websterengine.ErrBatchFailed) {
		t.Fatalf("second RecordBatch() error = %v; want ErrBatchFailed", err)
	}
	if !result.Failed || result.Digest.Status != websterengine.DigestStatusFailed {
		t.Fatalf("result = %+v; want a failed digest", result)
	}
	if !warningsContain(result.Digest.Reasons, "audit warning (named-spawn)") {
		t.Errorf("Reasons = %v; want the earlier warning among them", result.Digest.Reasons)
	}
	if !warningsContain(result.Digest.Reasons, "verify exit 1 exited 1") {
		t.Errorf("Reasons = %v; want the verify failure among them", result.Digest.Reasons)
	}
}

// TestRecordBatch_NamedSpawnWarnsOnceAcrossBatches proves a whole-session parent finding is warned once.
// The first batch that reports it records the warning,
// and the next batch in the same session records done with no refusal and no repeated warning.
//
//testtiming:keep pins a session-wide finding dispositioned by the first batch and not re-warned on the second batch; the audit-outcome table only records single batches
func TestRecordBatch_NamedSpawnWarnsOnceAcrossBatches(t *testing.T) {
	tiergate.Require(t, 0)
	f1 := shuttleengine.ForkReport{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}
	f2 := shuttleengine.ForkReport{TranscriptPath: "subagents/f2.jsonl", ReportReturned: true}
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{f1}, NamedSpawns: 1},
		{Forks: []shuttleengine.ForkReport{f1, f2}, NamedSpawns: 1},
	})
	addPendingCard(fx, nil)
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))

	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if err != nil {
		t.Fatalf("batch 1 RecordBatch() error = %v; want nil", err)
	}
	if !warningsContain(result.Warnings, "audit warning (named-spawn)") {
		t.Fatalf("batch 1 Warnings = %v; want a named-spawn audit warning", result.Warnings)
	}

	fx.Deps.State.Batches[2] = &websterengine.BatchState{Slug: "pending", StartSHA: fx.StartSHA, Kind: "fork", SessionID: "session-1"}
	fx.Deps.State.CurrentBatch = 2
	path := filepath.Join(fx.ReportsDir, websterengine.ReportFileName(2, "pending"))
	if err := os.WriteFile(path, []byte(validReport(fx.HeadSHA)), 0o644); err != nil {
		t.Fatalf("write batch 2 report: %v", err)
	}
	result, err = websterengine.RecordBatch(fx.Deps, 2)
	if err != nil {
		t.Fatalf("batch 2 RecordBatch() error = %v; want nil", err)
	}
	if result.Digest == nil || result.Digest.Status != websterengine.DigestStatusDone {
		t.Fatalf("batch 2 Digest = %+v; want done", result.Digest)
	}
	if warningsContain(result.Warnings, "named-spawn") {
		t.Errorf("batch 2 Warnings = %v; want no repeated named-spawn warning", result.Warnings)
	}
}

// TestRecordBatch_ForgedTerminalRecordFails proves a fork's own state.json write is audited before the refusal:
// the batch fails with its reasons naming fork-state-write.
// The failed digest keeps the renames and the batch gate the replaced done digest listed.
// A terminal batch with no new transcript still refuses untouched.
func TestRecordBatch_ForgedTerminalRecordFails(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{{
		Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}},
	}})
	fx.Deps.State.Batches[1].Terminal = true
	fx.Deps.State.Batches[1].Status = websterengine.DigestStatusDone
	applied := []websterengine.ReportRename{{Old: "internal/foo#Emit", New: "internal/foo#EmitJSON", Reason: "Emit is taken"}}
	gate := &websterengine.ReportBatchGate{Result: websterengine.BatchGateResultFailed, Unrelated: []string{"pkg TestX: a timeout"}}
	fx.Deps.State.Batches[1].Digest = &websterengine.Digest{Batch: "01-json-flag", Status: websterengine.DigestStatusDone, HeadSHA: fx.HeadSHA, Renames: applied, BatchGate: gate}

	// No new transcript: the refusal stands and nothing moves.
	fx.Deps.State.SeenForkTranscripts = []string{"subagents/f1.jsonl"}
	_, err := websterengine.RecordBatch(fx.Deps, 1)
	if err == nil || !strings.Contains(err.Error(), "already terminal") {
		t.Fatalf("RecordBatch() with no new transcript error = %v; want the already-terminal refusal", err)
	}
	if got := fx.Deps.State.Batches[1].Status; got != websterengine.DigestStatusDone {
		t.Fatalf("status after the plain refusal = %q; want it unchanged (done)", got)
	}

	// A new transcript holding only a read-only fabric reference is a policy finding: the batch stays done.
	fx.Deps.State.SeenForkTranscripts = nil
	fx.Deps.RefMatcher = fabricMatcher{}
	fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
	fx.Audit.scripted[0].Forks[0].BashCommands = []string{"cat FABRICREF/webster/state.json"}
	_, err = websterengine.RecordBatch(fx.Deps, 1)
	if err == nil || !strings.Contains(err.Error(), "already terminal") {
		t.Fatalf("RecordBatch() over a read-only fabric reference error = %v; want the already-terminal refusal", err)
	}
	if bs := fx.Deps.State.Batches[1]; bs.Status != websterengine.DigestStatusDone || len(bs.Uncheckable) != 0 {
		t.Fatalf("record after a read-only fabric reference = status %q, uncheckable %v; want it still done with none", bs.Status, bs.Uncheckable)
	}

	// A new transcript that wrote state.json fails the batch.
	fx.Deps.State.SeenForkTranscripts = nil
	fx.Audit.scripted[0].Forks[0].BashCommands = nil
	fx.Audit.scripted[0].Forks[0].WritePaths = []string{filepath.Join(fx.Deps.Geom.WebsterDir, "state.json")}
	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if !errors.Is(err, websterengine.ErrBatchFailed) {
		t.Fatalf("RecordBatch() error = %v; want ErrBatchFailed", err)
	}
	bs := fx.Deps.State.Batches[1]
	if !bs.Terminal || bs.Status != websterengine.DigestStatusFailed {
		t.Errorf("record = terminal %v, status %q; want terminal failed", bs.Terminal, bs.Status)
	}
	if !warningsContain(result.Digest.Reasons, "fork-state-write") {
		t.Errorf("Reasons = %v; want fork-state-write named", result.Digest.Reasons)
	}
	if !slices.Equal(result.Digest.Renames, applied) {
		t.Errorf("Digest.Renames = %+v; want %+v", result.Digest.Renames, applied)
	}
	if result.Digest.BatchGate != gate {
		t.Errorf("Digest.BatchGate = %+v; want %+v", result.Digest.BatchGate, gate)
	}
}

// TestRecordBatch_TerminalAuditSkipsAnotherForksTranscript proves a done batch never takes another fork's transcript.
// A repeated record-batch refuses as already terminal and consumes nothing.
// It does so while a later fork batch of the same session is open, or once the verify-gate report exists.
func TestRecordBatch_TerminalAuditSkipsAnotherForksTranscript(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		setup func(t *testing.T, fx *recordFixture)
	}{
		{"later batch open", func(t *testing.T, fx *recordFixture) {
			fx.Deps.State.Batches[2] = &websterengine.BatchState{Slug: "later", Kind: "fork", SessionID: "session-1"}
		}},
		{"verify-gate report present", func(t *testing.T, fx *recordFixture) {
			if err := os.WriteFile(websterengine.VerifyGateReportPath(fx.ReportsDir), []byte("attempt: 1\ncap: 3\n"), 0o644); err != nil {
				t.Fatalf("write verify-gate report: %v", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newRecordFixture(t, []shuttleengine.ForkAudit{{
				Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f2.jsonl", ReportReturned: true}},
			}})
			fx.Deps.State.Batches[1].Terminal = true
			fx.Deps.State.Batches[1].Status = websterengine.DigestStatusDone
			fx.Deps.State.Batches[1].Digest = &websterengine.Digest{Batch: "01-json-flag", Status: websterengine.DigestStatusDone, HeadSHA: fx.HeadSHA}
			fx.Audit.scripted[0].Forks[0].WritePaths = []string{filepath.Join(fx.ReportsDir, websterengine.ReportFileName(2, "later"))}
			tt.setup(t, fx)

			_, err := websterengine.RecordBatch(fx.Deps, 1)
			if err == nil || !strings.Contains(err.Error(), "already terminal") {
				t.Fatalf("RecordBatch() error = %v; want the already-terminal refusal", err)
			}
			if got := fx.Deps.State.Batches[1].Status; got != websterengine.DigestStatusDone {
				t.Errorf("status = %q; want it unchanged (done)", got)
			}
			if len(fx.Deps.State.SeenForkTranscripts) != 0 {
				t.Errorf("SeenForkTranscripts = %v; want the other fork's transcript left unseen", fx.Deps.State.SeenForkTranscripts)
			}
		})
	}
}

// TestRecordBatch_HeadSHAMismatchErrors proves a head_sha that disagrees with the worktree's HEAD is a hard error:
// the error names both commits.
// The fork's report and the repo it left behind must never be trusted to agree silently.
//
//testtiming:keep pins the head_sha mismatch refusal naming the worktree's actual HEAD and the same call recording once the report is corrected; the parent-moved-HEAD table only refuses moved heads that match the report
func TestRecordBatch_HeadSHAMismatchErrors(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
	})
	writeReport(t, fx.ReportsDir, "status: OK\nhead_sha: 0000000000000000000000000000000000000000000000000000000000000000\n")
	restore := snapshotRecordState(fx)

	_, err := websterengine.RecordBatch(fx.Deps, 1)
	if err == nil {
		t.Fatal("RecordBatch() error = nil; want a hard error for a head_sha mismatch")
	}
	if !strings.Contains(err.Error(), fx.HeadSHA) {
		t.Errorf("RecordBatch() error = %q; want it to name the worktree's actual HEAD %q", err.Error(), fx.HeadSHA)
	}

	// A value that is not hex is no abbreviation, so it meets the mismatch refusal too.
	writeReport(t, fx.ReportsDir, validReport("main"))
	restore()
	if _, err := websterengine.RecordBatch(fx.Deps, 1); err == nil || errors.Is(err, websterengine.ErrHeadSHAUnresolved) || !strings.Contains(err.Error(), fx.HeadSHA) {
		t.Errorf("RecordBatch() with head_sha main error = %v; want the mismatch refusal naming %q", err, fx.HeadSHA)
	}

	// Taking the way forward: the report names the worktree's actual HEAD, and the same call records.
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
	restore()
	if _, err := websterengine.RecordBatch(fx.Deps, 1); err != nil {
		t.Fatalf("RecordBatch() with a corrected head_sha error = %v; want nil", err)
	}
}

// TestRecordBatch_UnresolvableHeadSHARefused proves an abbreviated head_sha that resolves to no commit or several:
// is refused with ErrHeadSHAUnresolved and the git rev-parse way forward, never a reset.
// The batch stays non-terminal with the report in place,
// and the same call records once the report names the full HEAD.
func TestRecordBatch_UnresolvableHeadSHARefused(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		// headSHA is the report's head_sha and prepare registers any extra commit it needs.
		headSHA func(fx *recordFixture) string
		prepare func(fx *recordFixture)
		want    string
	}{
		{
			name:    "no commit",
			headSHA: func(*recordFixture) string { return "abcdef123" },
			want:    "names no commit",
		},
		{
			name:    "two commits",
			headSHA: func(fx *recordFixture) string { return fx.HeadSHA[:9] },
			prepare: func(fx *recordFixture) { fx.Git.parents[fx.HeadSHA[:9]+strings.Repeat("0", 31)] = nil },
			want:    "names 2 commits",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecordFixture(t, []shuttleengine.ForkAudit{oneForkAudit()})
			if tc.prepare != nil {
				tc.prepare(fx)
			}
			writeReport(t, fx.ReportsDir, validReport(tc.headSHA(fx)))
			restore := snapshotRecordState(fx)

			_, err := websterengine.RecordBatch(fx.Deps, 1)
			if !errors.Is(err, websterengine.ErrHeadSHAUnresolved) {
				t.Fatalf("RecordBatch() error = %v; want ErrHeadSHAUnresolved", err)
			}
			for _, want := range []string{tc.want, "`git rev-parse HEAD`"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q missing %q", err.Error(), want)
				}
			}
			if strings.Contains(err.Error(), "reset") {
				t.Errorf("error %q names a reset; want only the git rev-parse way forward", err.Error())
			}
			assertBatchOpen(t, fx)
			if got := archivedReports(t, fx.ReportsDir); len(got) != 0 {
				t.Errorf("archived reports = %v; want the report left in place", got)
			}

			writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
			restore()
			if _, err := websterengine.RecordBatch(fx.Deps, 1); err != nil {
				t.Fatalf("RecordBatch() with the full head_sha error = %v; want nil", err)
			}
		})
	}
}

// TestRecordBatch_NeedsParentWaits proves a NEEDS_PARENT report records the batch waiting with its need:
// the batch stays in flight with its report archived, and its recovery count unchanged.
// A record-batch on the waiting batch then refuses, naming the need and begin-batch.
func TestRecordBatch_NeedsParentWaits(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
	})
	fx.Deps.State.Batches[1].Recoveries = 1
	need := "raise the tier 2 timeout in the hub gate.yaml"
	writeReport(t, fx.ReportsDir, "status: NEEDS_PARENT\nhead_sha: "+fx.HeadSHA+"\nneed: "+need+"\n")

	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if err != nil {
		t.Fatalf("RecordBatch() error = %v; want nil", err)
	}
	if result.Digest == nil || result.Digest.Status != websterengine.DigestStatusWaiting || result.Digest.Need != need || result.Digest.Batch != "01-json-flag" {
		t.Fatalf("RecordBatch() digest = %+v; want waiting on %q for 01-json-flag", result.Digest, need)
	}
	bs := fx.Deps.State.Batches[1]
	if bs.Terminal || bs.Status != websterengine.DigestStatusWaiting || bs.Recoveries != 1 || len(bs.CardSHAs) != 0 {
		t.Errorf("Batches[1] Terminal, Status, Recoveries, CardSHAs = %v, %q, %d, %v; want false, %q, 1, none", bs.Terminal, bs.Status, bs.Recoveries, bs.CardSHAs, websterengine.DigestStatusWaiting)
	}
	if got := fx.Deps.State.CurrentBatch; got != 1 {
		t.Errorf("CurrentBatch = %d; want 1, the waiting batch", got)
	}
	if len(bs.ParentWaits) != 1 || bs.ParentWaits[0].To != "" {
		t.Errorf("Batches[1].ParentWaits = %+v; want exactly one open wait", bs.ParentWaits)
	} else if _, err := time.Parse(time.RFC3339, bs.ParentWaits[0].From); err != nil {
		t.Errorf("Batches[1].ParentWaits[0].From = %q; want an RFC 3339 time: %v", bs.ParentWaits[0].From, err)
	}
	if _, err := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); !os.IsNotExist(err) {
		t.Errorf("stat of the report = %v; want it archived", err)
	}

	_, err = websterengine.RecordBatch(fx.Deps, 1)
	if err == nil {
		t.Fatal("RecordBatch() on a waiting batch error = nil; want the waiting refusal")
	}
	for _, want := range []string{"waits on its parent (" + need + ")", "way forward: once the parent has taken the step, `lym webster begin-batch 1`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("RecordBatch() on a waiting batch error = %q; want it to contain %q", err.Error(), want)
		}
	}
}

// TestRecordBatch_SecretFileFailsBatch proves a batch whose commits add a secret file fails.
// It fails whatever its report says, and ahead of a correctness finding the batch also tripped.
// The failure names each path with its pattern and the run's parent's reset to the batch's start before the recovery.
// A hub's added pattern refuses the same way, and a batch adding no secret file is recorded.
func TestRecordBatch_SecretFileFailsBatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name          string
		added         []string
		hubPatterns   []string
		needsParent   bool
		contractWrite bool
		wantHit       string
	}{
		{"ShippedPattern", []string{"internal/foo/impl.go", "config/.env"}, nil, false, false, "config/.env (pattern .env)"},
		{"HubPattern", []string{"tls/server.key"}, []string{"*.key"}, false, false, "tls/server.key (pattern *.key)"},
		{"NeedsParentReport", []string{"config/.env"}, nil, true, false, "config/.env (pattern .env)"},
		{"CorrectnessFindingToo", []string{"config/.env"}, nil, false, true, "config/.env (pattern .env)"},
		{"NoSecretFile", []string{"internal/foo/impl.go", ".env.example"}, nil, false, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecordFixture(t, []shuttleengine.ForkAudit{
				{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
			})
			if tt.contractWrite {
				fx.Audit.scripted[0].Forks[0].WritePaths = []string{fx.Deps.OutcomePath}
			}
			fx.Git.added = map[addedRange][]string{{base: fx.StartSHA, head: fx.HeadSHA}: tt.added}
			matcher, err := secretpath.New(tt.hubPatterns)
			if err != nil {
				t.Fatalf("secretpath.New(%q) error = %v", tt.hubPatterns, err)
			}
			fx.Deps.SecretPaths = matcher
			report := validReport(fx.HeadSHA)
			if tt.needsParent {
				report = "status: NEEDS_PARENT\nhead_sha: " + fx.HeadSHA + "\nneed: raise the tier 2 timeout\n"
			}
			writeReport(t, fx.ReportsDir, report)

			result, err := websterengine.RecordBatch(fx.Deps, 1)
			if tt.wantHit == "" {
				if err != nil {
					t.Fatalf("RecordBatch() error = %v; want nil", err)
				}
				if result.Failed {
					t.Errorf("RecordBatch() result.Failed = true; want the batch recorded")
				}
				return
			}
			if !errors.Is(err, websterengine.ErrBatchFailed) {
				t.Fatalf("RecordBatch() error = %v; want ErrBatchFailed", err)
			}
			for _, want := range []string{
				tt.wantHit,
				websterengine.SecretFileFailureReason,
				"way forward: for the run's parent, once the run has stopped: 1) lym webster reset --to batch-start --batch 01",
				"2) lym webster recover-batch 01",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("RecordBatch() error = %q; want it to contain %q", err.Error(), want)
				}
			}
			if result == nil || !result.Failed {
				t.Errorf("RecordBatch() result = %+v; want Failed", result)
			}
			if bs := fx.Deps.State.Batches[1]; !bs.Terminal || bs.Status != websterengine.DigestStatusFailed {
				t.Errorf("Batches[1] Terminal, Status = %v, %q; want true, %q", bs.Terminal, bs.Status, websterengine.DigestStatusFailed)
			}
		})
	}
}

// TestRecordBatch_MalformedReportYAMLErrors proves an unparseable batch-report is a hard error:
// here the status value is unrecognized, and the error never yields a guessed digest.
func TestRecordBatch_MalformedReportYAMLErrors(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
	})
	writeReport(t, fx.ReportsDir, "status: bogus\nhead_sha: "+fx.HeadSHA+"\n")

	_, err := websterengine.RecordBatch(fx.Deps, 1)
	if err == nil {
		t.Fatal("RecordBatch() error = nil; want a hard error for an unrecognized status value")
	}
	if !strings.Contains(err.Error(), "way forward: `lym webster recover-batch 1` archives the malformed report") {
		t.Errorf("RecordBatch() error = %q; want the recover-batch way forward", err.Error())
	}
}

// TestRecordBatch_WayForward_UnknownBatch proves a batch number outside the plan names `lym webster status`,
// and that naming a batch the run does have then reaches the ordinary begin-record refusal instead.
func TestRecordBatch_WayForward_UnknownBatch(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
	})
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))

	_, err := websterengine.RecordBatch(fx.Deps, 99)
	if err == nil || !strings.Contains(err.Error(), "way forward: `lym webster status` lists the run's batches") {
		t.Fatalf("RecordBatch(99) error = %v; want the status way forward", err)
	}

	if _, err := websterengine.RecordBatch(fx.Deps, 1); err != nil {
		t.Errorf("RecordBatch(1) error = %v; want the named batch to record", err)
	}
}

// TestRecordBatch_MissingSessionTranscriptArchivesReport proves a missing session transcript archives the report.
// The bracket-opening session's transcript is absent on this machine, so the audit read fails with fs.ErrNotExist.
// The batch stays begun, and the error explains the machine-local transcripts and the begin-batch way forward.
// errors.Is must still see the underlying fs.ErrNotExist.
func TestRecordBatch_MissingSessionTranscriptArchivesReport(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, nil)
	fx.Audit.auditErr = fmt.Errorf("claudeengine: read parent transcript %q: %w", "/nope/session.jsonl", fs.ErrNotExist)
	writeReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+fx.HeadSHA+"\n")

	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if !errors.Is(err, websterengine.ErrReportArchived) {
		t.Fatalf("RecordBatch() error = %v; want ErrReportArchived", err)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("RecordBatch() error = %v; want errors.Is(err, fs.ErrNotExist) preserved through the wrap", err)
	}
	for _, needle := range []string{"machine-local", "lym webster begin-batch 01", "session-1"} {
		if !strings.Contains(err.Error(), needle) {
			t.Errorf("RecordBatch() error = %q; want it to contain %q", err.Error(), needle)
		}
	}
	if got := archivedReports(t, fx.ReportsDir); len(got) != 1 || result == nil || result.ArchivedReport == "" {
		t.Errorf("archived reports = %v, result = %+v; want one archived report surfaced on the result", got, result)
	}
	if bs := fx.Deps.State.Batches[1]; bs.Terminal || bs.StartSHA != fx.StartSHA {
		t.Errorf("BatchState = %+v; want it still begun, non-terminal, with StartSHA %q kept", bs, fx.StartSHA)
	}
}

// laterReferencesIndex is a planindex.Index whose only answer is the later-card references to a deleted symbol.
type laterReferencesIndex struct {
	planindex.Index
	references []planindex.Finding
}

func (i laterReferencesIndex) LaterDeleteReferences(*planparser.Plan, []planparser.Card, []planparser.Card, string) ([]planindex.Finding, error) {
	return i.references, nil
}

// TestFailCardNotDone_WayForward pins the way forward a failed batch names for its done-check findings.
// It covers each Create-target arm: a signature mismatch, a plain missing target, and a Rename pair that did not happen.
// It also covers a target after a recovery, an uncheckable record, and an exhausted batch.
// It covers an exhausted batch whose record holds an amendment no recovery has rendered yet.
// It also covers the precedence of the Delete reference, glyph-rejected and Create ways forward over one another.
func TestFailCardNotDone_WayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		amend         = "amend the card's Create target or Rename new side to the unit, owner or parameter list the finding names the member declared with, run `lym webster rebaseline --card NN` naming each card you edited, then `lym webster recover-batch 01`"
		dropStep      = "when a parent decision drops the Create, the run's parent records it with `lym loom decision add <slug> --by parent … --drops-create <target>`, the target spelled as the card spells it, then `lym webster recover-batch 01` re-runs the done-check over a clean worktree at the commit the batch failed at, without spending a recovery, and skips that target"
		scopeClosed   = "once the task's scope is closed no decision records a drop, so the run's parent files it as a board note for a new task with `lym board upsert` and kind note, and one of the other steps is taken"
		createWays    = amend + "; or, " + dropStep + "; or `lym webster recover-batch 01` to build the target as the card names it; " + scopeClosed
		renameWays    = amend + "; or `lym webster recover-batch 01` to build the target as the card names it"
		amendGlyph    = "amend the card's target to a spelling `lym quarry resolve` answers, run `lym webster rebaseline --card NN` naming each card you edited, then `lym webster recover-batch 01`"
		moveDelete    = "move the delete to a card after the one that still references it, run `lym webster rebaseline --card NN` naming each card you edited, then `lym webster recover-batch 01`"
		freshRestart  = "1) lym webster reset --to start; 2) lym webster run"
		exhausted     = "1) lym webster reset --to batch-start --batch 01; 2) lym webster recover-batch 1; or " + freshRestart
		exhaustedDrop = dropStep + "; or " + exhausted + "; " + scopeClosed
	)
	finding := func(check string) planindex.Finding {
		return planindex.Finding{Check: check, Card: "1-json-flag", Detail: "the target is not done", Severity: planindex.SeverityBlocking}
	}
	signatureMismatch := finding("signature-mismatch")
	createNotDone := finding("create-not-done")
	glyphRejected := finding("glyph-rejected")
	deleteNotDone := finding("delete-not-done")
	renameNotDone := finding("rename-not-done")
	stillReferenced := []planindex.Finding{{Check: "plan-references-deleted-symbol", Card: "2-later", Detail: "the card still references the deleted symbol", Severity: planindex.SeverityBlocking}}

	tests := []struct {
		name        string
		findings    []planindex.Finding
		verb        string
		recoveries  int
		uncheckable []string
		references  []planindex.Finding
		want        string
		amended     []websterengine.AmendedCard
	}{
		{"SignatureMismatchAmendsAlone", []planindex.Finding{signatureMismatch}, "record-batch", 0, nil, nil, amend, nil},
		{"CreateNotDoneOffersAmendDropAndRecover", []planindex.Finding{createNotDone}, "record-batch", 0, nil, nil, createWays, nil},
		{"RenameNotDoneOffersAmendAndRecoverWithoutTheDrop", []planindex.Finding{renameNotDone}, "record-batch", 0, nil, nil, renameWays, nil},
		{"RenameBesideCreateNotDoneOffersTheDrop", []planindex.Finding{renameNotDone, createNotDone}, "record-batch", 0, nil, nil, createWays, nil},
		{"CreateNotDoneAfterARecoveryOffersTheSameWays", []planindex.Finding{createNotDone}, "recover-batch", 0, nil, nil, createWays, nil},
		{"UncheckableRestartsTheRun", []planindex.Finding{createNotDone}, "record-batch", 0, []string{"fabric-reference: Bash command references the fabric"}, nil, freshRestart, nil},
		{"UncheckableSignatureMismatchRestartsTheRun", []planindex.Finding{signatureMismatch}, "record-batch", 0, []string{"fabric-reference: Bash command references the fabric"}, nil, freshRestart, nil},
		{"ExhaustedRecoveriesStillOfferTheDrop", []planindex.Finding{createNotDone}, "recover-batch", websterengine.MaxRecoveries, nil, nil, exhaustedDrop, nil},
		{"ExhaustedSignatureMismatchBesideCreateNotDoneTakesTheExhaustedSteps", []planindex.Finding{createNotDone, signatureMismatch}, "recover-batch", websterengine.MaxRecoveries, nil, nil, exhausted, nil},
		{"ExhaustedRecoveriesBeatRenameNotDone", []planindex.Finding{renameNotDone}, "recover-batch", websterengine.MaxRecoveries, nil, nil, exhausted, nil},
		{"ExhaustedBatchWithAnUnrenderedAmendmentOffersTheSameWays", []planindex.Finding{createNotDone}, "recover-batch", websterengine.MaxRecoveries, nil, nil, createWays,
			[]websterengine.AmendedCard{{Card: "1-json-flag", Rendered: false}}},
		{"ExhaustedRecoveriesBeatSignatureMismatch", []planindex.Finding{signatureMismatch}, "recover-batch", websterengine.MaxRecoveries, nil, nil, exhausted, nil},
		{"ExhaustedRecoveriesBeatGlyphRejected", []planindex.Finding{glyphRejected}, "recover-batch", websterengine.MaxRecoveries, nil, nil, exhausted, nil},
		{"ExhaustedRecoveriesBeatReferencedDelete", []planindex.Finding{deleteNotDone}, "recover-batch", websterengine.MaxRecoveries, nil, stillReferenced, exhausted, nil},
		{"GlyphRejectedBeatsCreateNotDone", []planindex.Finding{createNotDone, glyphRejected}, "record-batch", 0, nil, nil, amendGlyph, nil},
		{"ReferencedDeleteBeatsCreateNotDone", []planindex.Finding{createNotDone, deleteNotDone}, "record-batch", 0, nil, stillReferenced, moveDelete, nil},
		{"UnreferencedDeleteLeavesCreateNotDone", []planindex.Finding{deleteNotDone, createNotDone}, "record-batch", 0, nil, nil, createWays, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			batch := &websterengine.BatchState{Recoveries: tt.recoveries, Uncheckable: tt.uncheckable, AmendedCards: tt.amended}
			in := websterengine.CardNotDoneInputs{
				Plan:   &planparser.Plan{},
				State:  &websterengine.State{State: runplan.State{Batches: map[int]*websterengine.BatchState{1: batch}}},
				Batch:  batch,
				Cards:  []planparser.Card{{Number: 1, Slug: "json-flag"}},
				Number: 1,
				Slug:   "json-flag",
				Geom:   websterengine.Geometry{ReportsDir: t.TempDir(), Index: laterReferencesIndex{references: tt.references}},
				Verb:   tt.verb,
			}

			failed, err := websterengine.FailCardNotDone(in, websterengine.CardNotDoneFor(tt.findings))
			if err != nil {
				t.Fatalf("FailCardNotDone() error = %v; want nil", err)
			}
			if failed.WayForward != tt.want {
				t.Errorf("FailCardNotDone() way forward = %q; want %q", failed.WayForward, tt.want)
			}
		})
	}
}

// TestRecordBatch_DoneChecksBlockOnUnresolvedCreate proves that an unresolved Create target fails the batch.
// The batch fails terminally with its findings as reasons and the report archived;
// recover-batch and the card amendment are the way forward.
// A target that quarry rejects outright names the card amendment alone.
func TestRecordBatch_DoneChecksBlockOnUnresolvedCreate(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
	})
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
	fx.Deps.Plan.Cards[0].TargetGroups = []planparser.TargetGroup{
		{Type: planparser.CardTypeCreate, Refs: []string{"internal/foo#NeverLanded"}},
	}

	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if !errors.Is(err, websterengine.ErrBatchFailed) {
		t.Fatalf("RecordBatch() error = %v; want errors.Is(err, ErrBatchFailed)", err)
	}
	if result == nil || !result.Failed {
		t.Fatalf("RecordBatch() result = %+v; want Failed", result)
	}
	bs := fx.Deps.State.Batches[1]
	if !bs.Terminal || bs.Status != websterengine.DigestStatusFailed {
		t.Errorf("BatchState = terminal %v status %q; want terminal failed", bs.Terminal, bs.Status)
	}
	if bs.Digest == nil || !strings.Contains(strings.Join(bs.Digest.Reasons, "; "), "NeverLanded") {
		t.Errorf("digest = %+v; want the done-check finding in its reasons", bs.Digest)
	}
	if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); !os.IsNotExist(statErr) {
		t.Errorf("report still at its live path (stat err %v); want it archived", statErr)
	}
	for _, want := range []string{"way forward: amend the card's Create target", "lym webster rebaseline --card NN", "--drops-create <target>", "lym webster recover-batch 01` to build the target as the card names it"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("RecordBatch() error = %q; want it to contain %q", err.Error(), want)
		}
	}

	// A decision record that drops the unresolved target lets the batch record, with a warning naming the drop.
	t.Run("DroppedTargetRecordsTheBatchWithAWarning", func(t *testing.T) {
		fx := newRecordFixture(t, []shuttleengine.ForkAudit{
			{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
		})
		writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
		const target = "internal/foo#NeverLanded"
		fx.Deps.Plan.Cards[0].TargetGroups = []planparser.TargetGroup{
			{Type: planparser.CardTypeCreate, Refs: []string{target}},
		}
		record := filepath.Join(t.TempDir(), "decision.md")
		text := "## Decisions\n\n### Added after Discussion (parent, 2026-11-21): Drop it\n\nDecision: drop it.\nRationale: unneeded.\nDrops Create: `" + target + "`\n"
		if err := os.WriteFile(record, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		fx.Deps.Geom.DecisionRecordPath = record

		result, err := websterengine.RecordBatch(fx.Deps, 1)
		if err != nil {
			t.Fatalf("RecordBatch() error = %v; want the batch recorded", err)
		}
		wantWarning := `Create target "` + target + `" is dropped by the decision "Drop it", so its done-check did not run`
		if !strings.Contains(strings.Join(result.Warnings, "\n"), wantWarning) {
			t.Errorf("RecordBatch() warnings = %q; want one containing %q", result.Warnings, wantWarning)
		}
		if bs := fx.Deps.State.Batches[1]; !bs.Terminal || bs.Status == websterengine.DigestStatusFailed {
			t.Errorf("BatchState = terminal %v status %q; want terminal and not failed", bs.Terminal, bs.Status)
		}
	})

	t.Run("ReasonsOpenWithTheBatchAndItsCards", func(t *testing.T) {
		fx := newRecordFixture(t, []shuttleengine.ForkAudit{
			{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
		})
		writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
		creating := func(number int, slug, target string) planparser.Card {
			return planparser.Card{
				Number: number, Slug: slug, Title: slug, Intent: slug,
				TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeCreate, Refs: []string{target}}},
			}
		}
		// Card 3 of the batch never landed its Create, and the unbegun cards 4 and 5 have no work in the tree either.
		batch := []planparser.Card{creating(1, "json-flag", "internal/foo#Landed"), creating(2, "second", "internal/foo#Landed"), creating(3, "proc-group-kill", "internal/foo#NeverLanded")}
		unbegun := []planparser.Card{creating(4, "later-a", "internal/foo#LaterA"), creating(5, "later-b", "internal/foo#LaterB")}
		fx.Deps.Plan.Cards = append(append([]planparser.Card(nil), batch...), unbegun...)
		fx.Deps.Batches = []batcher.Batch{{Cards: batch}, {Cards: unbegun[:1]}, {Cards: unbegun[1:]}}
		writeWorktreeFile(t, fx.Worktree, "internal/foo/impl.go", "package foo\n\nfunc Landed() {}\n")

		if _, err := websterengine.RecordBatch(fx.Deps, 1); !errors.Is(err, websterengine.ErrBatchFailed) {
			t.Fatalf("RecordBatch() error = %v; want errors.Is(err, ErrBatchFailed)", err)
		}
		reasons := fx.Deps.State.Batches[1].Digest.Reasons
		if len(reasons) == 0 || reasons[0] != "batch 01-json-flag holds cards 1-json-flag, 2-second, 3-proc-group-kill" {
			t.Fatalf("reasons = %q; want them to open with the batch and its three cards", reasons)
		}
		joined := strings.Join(reasons, "; ")
		if !strings.Contains(joined, "NeverLanded") {
			t.Errorf("reasons = %q; want the finding on the batch's third card", reasons)
		}
		if strings.Contains(joined, "LaterA") || strings.Contains(joined, "LaterB") {
			t.Errorf("reasons = %q; want no finding on the unbegun cards", reasons)
		}
	})

	// A target that quarry rejects before resolution fails again on every recovery of the same plan,
	// so the way forward amends the card first.
	t.Run("GlyphRejectedNamesThePlanEdit", func(t *testing.T) {
		fx := newRecordFixture(t, []shuttleengine.ForkAudit{
			{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
		})
		writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
		fx.Deps.Plan.Cards[0].TargetGroups = []planparser.TargetGroup{
			{Type: planparser.CardTypeCreate, Refs: []string{"foo.Bar"}},
		}

		_, err := websterengine.RecordBatch(fx.Deps, 1)
		if !errors.Is(err, websterengine.ErrBatchFailed) {
			t.Fatalf("RecordBatch() error = %v; want errors.Is(err, ErrBatchFailed)", err)
		}
		for _, want := range []string{"glyph-rejected", "way forward: amend the card's target", "lym webster rebaseline --card NN", "lym webster recover-batch 01"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("RecordBatch() error = %q; want it to contain %q", err.Error(), want)
			}
		}
	})

	// A record recovery would refuse as uncheckable cannot be recovered, so the way forward restarts the run.
	t.Run("GlyphRejectedWithUncheckableNamesTheFreshRestart", func(t *testing.T) {
		fx := newRecordFixture(t, []shuttleengine.ForkAudit{
			{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
		})
		writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
		fx.Deps.Plan.Cards[0].TargetGroups = []planparser.TargetGroup{
			{Type: planparser.CardTypeCreate, Refs: []string{"foo.Bar"}},
		}
		fx.Deps.State.Batches[1].Uncheckable = []string{"fabric-reference: Bash command references the fabric"}

		_, err := websterengine.RecordBatch(fx.Deps, 1)
		if !errors.Is(err, websterengine.ErrBatchFailed) {
			t.Fatalf("RecordBatch() error = %v; want errors.Is(err, ErrBatchFailed)", err)
		}
		if !strings.Contains(err.Error(), "way forward: 1) lym webster reset --to start; 2) lym webster run") {
			t.Errorf("RecordBatch() error = %q; want it to contain the fresh-restart steps", err.Error())
		}
		if strings.Contains(err.Error(), "recover-batch") {
			t.Errorf("RecordBatch() error = %q; want no recover-batch", err.Error())
		}
	})
}

// The bodies of internal/foo/user.go that deleteReferencedBatches takes:
// the function Gone called on line 4, no call, and the method Thing.Gone called on line 4.
const (
	userCallsGone      = "package foo\n\nfunc user() {\n\tGone()\n}\n"
	userCallsNothing   = "package foo\n\nfunc user() {}\n"
	userCallsThingGone = "package foo\n\nfunc user(t Thing) {\n\tt.Gone()\n}\n"
)

// The Delete targets deleteReferencedBatches takes: the function Gone and the method Thing.Gone.
const (
	deleteGone      = "internal/foo#Gone"
	deleteThingGone = "internal/foo#Thing.Gone"
)

// deleteReferencedBatches returns two batches: card 1 (json-flag) deletes target,
// and the unbegun card 2 (later) edits internal/foo/user.go.
// It writes both files into worktree:
// impl.go still declares the function Gone and the method Thing.Gone, and user.go holds the body user.
func deleteReferencedBatches(t *testing.T, worktree, target, user string) []batcher.Batch {
	t.Helper()
	writeWorktreeFile(t, worktree, "internal/foo/impl.go", "package foo\n\nfunc Gone() {}\n\ntype Thing struct{}\n\nfunc (Thing) Gone() {}\n")
	writeWorktreeFile(t, worktree, "internal/foo/user.go", user)
	deleting := planparser.Card{
		Number: 1, Slug: "json-flag", Title: "json-flag", Intent: "delete Gone",
		TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeDelete, Refs: []string{target}}},
	}
	later := planparser.Card{
		Number: 2, Slug: "later", Title: "later", Intent: "edit the user",
		TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeEdit, Refs: []string{"internal/foo/user.go"}}},
	}
	return []batcher.Batch{{Cards: []planparser.Card{deleting}}, {Cards: []planparser.Card{later}}}
}

// TestRecordBatch_DeleteNotDoneNamesLaterCard proves a delete-not-done failure names its blocker:
// an unbegun later card that still references the target.
// Such a failure moves the way forward to the plan edit;
// the --fresh steps apply when the record also lists uncheckable entries.
// A delete-not-done with no later reference keeps recover-batch;
// so does one whose later card only calls a method of the same name, which is not a blocking reference.
func TestRecordBatch_DeleteNotDoneNamesLaterCard(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		// target and user are deleteReferencedBatches' Delete target and user.go body.
		target      string
		user        string
		uncheckable []string
		wantIn      []string
		wantNotIn   []string
	}{
		{
			name:      "a later card still references the target",
			target:    deleteGone,
			user:      userCallsGone,
			wantIn:    []string{"delete-not-done", "2-later", "internal/foo/user.go:4", "way forward: move the delete to a card after", "lym webster rebaseline --card NN", "lym webster recover-batch 01"},
			wantNotIn: []string{"reset --to start"},
		},
		{
			name:        "an uncheckable record names the fresh restart",
			target:      deleteGone,
			user:        userCallsGone,
			uncheckable: []string{"fabric-reference: Bash command references the fabric"},
			wantIn:      []string{"2-later", "internal/foo/user.go:4", "way forward: 1) lym webster reset --to start; 2) lym webster run"},
			wantNotIn:   []string{"rebaseline"},
		},
		{
			name:      "no later reference keeps recover-batch",
			target:    deleteGone,
			user:      userCallsNothing,
			wantIn:    []string{"delete-not-done", "way forward: lym webster recover-batch 01"},
			wantNotIn: []string{"2-later", "rebaseline"},
		},
		{
			name:      "a later card's call matched by method name alone keeps recover-batch",
			target:    deleteThingGone,
			user:      userCallsThingGone,
			wantIn:    []string{"delete-not-done", "way forward: lym webster recover-batch 01"},
			wantNotIn: []string{"2-later", "rebaseline"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecordFixture(t, []shuttleengine.ForkAudit{
				{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
			})
			writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
			fx.Deps.Batches = deleteReferencedBatches(t, fx.Worktree, tt.target, tt.user)
			fx.Deps.Plan.Cards = []planparser.Card{fx.Deps.Batches[0].Cards[0], fx.Deps.Batches[1].Cards[0]}
			fx.Deps.State.Batches[1].Uncheckable = tt.uncheckable

			result, err := websterengine.RecordBatch(fx.Deps, 1)
			if !errors.Is(err, websterengine.ErrBatchFailed) {
				t.Fatalf("RecordBatch() error = %v; want errors.Is(err, ErrBatchFailed)", err)
			}
			if result == nil || !result.Failed {
				t.Fatalf("RecordBatch() result = %+v; want Failed", result)
			}
			for _, want := range tt.wantIn {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			for _, bad := range tt.wantNotIn {
				if strings.Contains(err.Error(), bad) {
					t.Errorf("error %q contains %q", err, bad)
				}
			}
			if bs := fx.Deps.State.Batches[1]; !bs.Terminal || bs.Status != websterengine.DigestStatusFailed {
				t.Errorf("BatchState = terminal %v status %q; want terminal failed", bs.Terminal, bs.Status)
			}
		})
	}
}

// TestRecordBatch_RefusesPlanEditedSinceBegin proves that a Verify weakened on disk after begin-batch is refused.
// The refusal is ErrFingerprintMismatch, and no Write/Edit audit sees such an edit.
// Attribution does not advance.
// The batch stays open, the transcripts stay unseen, the plan hashes are not re-recorded over the edit,
// and the begun card's recorded hashes stay unchanged.
// The same holds when a canonicalizing planglyph.ValidateDispatch ran after the edit with no restamp:
// validate's path does exactly that when its edit check refuses.
func TestRecordBatch_RefusesPlanEditedSinceBegin(t *testing.T) {
	tiergate.Require(t, 0)
	for _, canonicalize := range []bool{false, true} {
		t.Run(fmt.Sprintf("canonicalize=%v", canonicalize), func(t *testing.T) {
			t.Parallel()
			fx := newRecordFixture(t, []shuttleengine.ForkAudit{
				{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
			})
			planDir, plan := writeRecordPlanDir(t, "**Intent:** x.\n\n**Verify:** go test ./...\n")
			if canonicalize {
				files := plankit.Render(plankit.Plan{
					Approved: true,
					Language: "go",
					Framing:  "framing",
					Cards: []plankit.Card{
						{Number: 1, Slug: "json-flag", Summary: "summary"},
						{
							Number:  2,
							Slug:    "pending",
							Summary: "declares a draft handle",
							Groups:  []plankit.Group{{Label: "Create", Targets: []string{"plan:internal/foo#Barr` -> `func Bar()"}}},
							Intent:  "declare a draft handle.",
						},
					},
				})
				// Card 1 stays as the test wrote it; only the overview and the new card 2 are added.
				for _, name := range []string{"00-overview.md", "02-pending.md"} {
					if err := os.WriteFile(filepath.Join(planDir, name), files[name], 0o644); err != nil {
						t.Fatalf("write %s: %v", name, err)
					}
				}
				var err error
				if plan, err = planparser.ParsePlan(planDir); err != nil {
					t.Fatalf("ParsePlan() error = %v", err)
				}
			}
			fx.Deps.Geom.PlanDir = planDir
			fx.Deps.Plan = plan
			if err := websterengine.RestampPlanBaseline(fx.Deps.State, planDir, fx.Deps.Geom.WebsterDir); err != nil {
				t.Fatalf("RestampPlanBaseline() error = %v", err)
			}
			cardPath := filepath.Join(planDir, "01-json-flag.md")
			original, err := os.ReadFile(cardPath)
			if err != nil {
				t.Fatalf("read card: %v", err)
			}
			sum := sha256.Sum256(original)
			fx.Deps.State.Batches[1].CardHashes = map[string]string{"01-json-flag": hex.EncodeToString(sum[:])}
			cardHashesBefore := fmt.Sprint(fx.Deps.State.Batches[1].CardHashes)
			writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))

			if err := os.WriteFile(cardPath, []byte("# Card 1 — json-flag\n\n**Intent:** x.\n\n**Verify:** true\n"), 0o644); err != nil {
				t.Fatalf("weaken card verify: %v", err)
			}
			if canonicalize {
				edited, err := planparser.ParsePlan(planDir)
				if err != nil {
					t.Fatalf("ParsePlan() error = %v", err)
				}
				if _, err := planglyph.ValidateDispatch(edited, fx.Worktree, nil, nil); err != nil {
					t.Fatalf("ValidateDispatch() error = %v", err)
				}
				rewritten, err := os.ReadFile(filepath.Join(planDir, "02-pending.md"))
				if err != nil {
					t.Fatalf("read card 2: %v", err)
				}
				if !strings.Contains(string(rewritten), "plan:internal/foo#Bar`") {
					t.Fatalf("card 2 = %q; want the handle canonicalized, or the fixture exercises no rewrite", rewritten)
				}
			}
			hashesBefore := fmt.Sprint(fx.Deps.State.PlanFileHashes)
			fingerprintBefore := fx.Deps.State.PlanFingerprint

			result, err := websterengine.RecordBatch(fx.Deps, 1)
			if !errors.Is(err, websterengine.ErrFingerprintMismatch) {
				t.Fatalf("RecordBatch() error = %v; want errors.Is(err, ErrFingerprintMismatch)", err)
			}
			if result != nil {
				t.Errorf("RecordBatch() result = %+v; want nil on a refusal", result)
			}
			if !strings.Contains(err.Error(), "restore-plan") {
				t.Errorf("RecordBatch() error = %q; want the restore-plan way forward", err)
			}
			if bs := fx.Deps.State.Batches[1]; bs.Terminal {
				t.Errorf("BatchState.Terminal = true; want the batch left open")
			}
			if len(fx.Deps.State.SeenForkTranscripts) != 0 {
				t.Errorf("State.SeenForkTranscripts = %v; want none (attribution must not advance)", fx.Deps.State.SeenForkTranscripts)
			}
			if got := fmt.Sprint(fx.Deps.State.PlanFileHashes); got != hashesBefore {
				t.Errorf("State.PlanFileHashes = %s; want %s unchanged", got, hashesBefore)
			}
			if fx.Deps.State.PlanFingerprint != fingerprintBefore {
				t.Errorf("State.PlanFingerprint changed to %q; want %q", fx.Deps.State.PlanFingerprint, fingerprintBefore)
			}
			if got := fmt.Sprint(fx.Deps.State.Batches[1].CardHashes); got != cardHashesBefore {
				t.Errorf("CardHashes = %s; want %s unchanged by the refusal", got, cardHashesBefore)
			}
		})
	}
}

// TestRecordBatch_ScopeGuardDegradesOnDeltaUnavailable proves the scope guard's own degradation path:
// a delta infrastructure error (an unresolvable start SHA) records the guard-could-not-run notice and never panics.
// The batch still terminates: the done-checks use their own Resolve, which is unaffected;
// BindHandles has nothing to block on, since this card declares no Create target.
func TestRecordBatch_ScopeGuardDegradesOnDeltaUnavailable(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
	})
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
	fx.Deps.State.Batches[1].StartSHA = "does-not-exist-rev"
	fx.Git.ensureOnFirstParentLine("does-not-exist-rev", fx.HeadSHA)
	fx.Index.deltaErr = fmt.Errorf("%w: delta does-not-exist-rev..%s: unknown revision", planglyph.ErrQuarryUnavailable, fx.HeadSHA)

	result, err := websterengine.RecordBatch(fx.Deps, 1)
	if err != nil {
		t.Fatalf("RecordBatch() error = %v; want nil (the scope guard alone must degrade, not fail the run)", err)
	}
	if result.Digest == nil || result.Digest.Status != websterengine.DigestStatusDone {
		t.Fatalf("RecordBatch() digest = %+v; want a terminal done digest", result.Digest)
	}
	found := false
	for _, w := range result.Warnings {
		if strings.Contains(w, "could not run") {
			found = true
		}
	}
	if !found {
		t.Errorf("RecordResult.Warnings = %v; want the guard-could-not-run notice", result.Warnings)
	}
	if len(result.Digest.Deviations) != 0 {
		t.Errorf("Digest.Deviations = %v; want empty beside the could-not-run notice", result.Digest.Deviations)
	}
}

// TestRecordBatch_NilStateIsRefusedNotPanicked pins that RecordBatch refuses a nil State with an error, not a panic.
func TestRecordBatch_NilStateIsRefusedNotPanicked(t *testing.T) {
	tiergate.Require(t, 0)
	_, err := websterengine.RecordBatch(websterengine.RecordDeps{Plan: &planparser.Plan{}}, 1)
	if err == nil {
		t.Fatal("websterengine.RecordBatch(nil State) error = nil; want a refusal naming the missing field")
	}
	if !strings.Contains(err.Error(), "State is nil") {
		t.Errorf("websterengine.RecordBatch(nil State) error = %v; want it to name RecordDeps.State", err)
	}
}

// recordParentBranch is the branch that a parent merge-in merges from.
const recordParentBranch = "parent1"

// parentMerge simulates a clean parent merge-in on top of the current head, returning the merge commit's SHA.
func parentMerge(fx *recordFixture) string {
	merge, _ := fx.Git.merge("")
	return merge
}

// snapshotRecordState captures the fork-transcript bookkeeping RecordBatch mutates before it can refuse.
// It returns a restore func that puts that bookkeeping back.
// The CLI never persists a refused call's state, so a retry runs against the state as it stood before that call.
func snapshotRecordState(fx *recordFixture) (restore func()) {
	seen := append([]string(nil), fx.Deps.State.SeenForkTranscripts...)
	forks := append([]string(nil), fx.Deps.State.Batches[1].ForkTranscripts...)
	return func() {
		fx.Deps.State.SeenForkTranscripts = append([]string(nil), seen...)
		fx.Deps.State.Batches[1].ForkTranscripts = append([]string(nil), forks...)
	}
}

func parentMergeFixture(t *testing.T) *recordFixture {
	t.Helper()
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
	})
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
	fx.Deps.ParentBranch = func() (string, error) { return recordParentBranch, nil }
	return fx
}

func assertBatchOpen(t *testing.T, fx *recordFixture) {
	t.Helper()
	if fx.Deps.State.Batches[1].Terminal {
		t.Error("batch is terminal; want it left non-terminal")
	}
	if fx.Deps.State.CurrentBatch != 1 {
		t.Errorf("CurrentBatch = %d; want 1 (unchanged)", fx.Deps.State.CurrentBatch)
	}
}

// TestRecordBatch_ParentMovedHead asserts what record-batch does when HEAD moved past the report's head_sha.
// Parent merge-ins that land after the fork's commit record the batch at the report's own head_sha.
// The record carries one warning naming each merge.
// The delta is the fork's own StartSHA..head_sha range.
// Any other movement is refused: a non-merge commit, or a merge carrying an extra edit.
// That refusal gives the reset way forward and leaves the batch open.
// The same call records once HEAD is moved back.
//
//testtiming:keep pins each moved-HEAD shape's record or refusal, the warning naming every merge, the fork's own delta range and the retry once HEAD is moved back; each covering test reaches one shape
func TestRecordBatch_ParentMovedHead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	resetWayForward := func(fx *recordFixture) string {
		return "way forward: 1) lym webster reset --to report-head --batch 01"
	}
	cases := []struct {
		name string
		// move changes HEAD (and the plan, when the case needs it) and returns the merge commits it made.
		move func(fx *recordFixture) (merges []string)
		// wantRefusal lists what the refusal contains; nil means the call records.
		wantRefusal func(fx *recordFixture, newHead string) []string
		check       func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, merges []string)
		// heal undoes a refusal's cause beyond HEAD before the retry.
		heal func(fx *recordFixture)
	}{
		{
			// The merge commit is both the new HEAD and the one walked merge.
			name: "a parent merge after the fork commit records at the report's head_sha",
			move: func(fx *recordFixture) []string { return []string{parentMerge(fx)} },
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, merges []string) {
				if result.Digest == nil || !fx.Deps.State.Batches[1].Terminal {
					t.Fatalf("RecordBatch() digest = %+v; want a terminal batch", result.Digest)
				}
				if got := fx.Deps.State.Batches[1].CardSHAs; len(got) != 1 || got[0] != fx.HeadSHA {
					t.Errorf("CardSHAs = %v; want [%s]", got, fx.HeadSHA)
				}
				if len(result.Warnings) != 1 {
					t.Fatalf("Warnings = %v; want exactly one", result.Warnings)
				}
				for _, want := range []string{fx.HeadSHA, "HEAD \"" + merges[0] + "\"", "(" + merges[0] + ")"} {
					if !strings.Contains(result.Warnings[0], want) {
						t.Errorf("warning %q missing %q", result.Warnings[0], want)
					}
				}
			},
		},
		{
			name: "an abbreviation a parent merge sits above is accepted with the full SHA in the warning",
			move: func(fx *recordFixture) []string {
				path := filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))
				if err := os.WriteFile(path, []byte(validReport(fx.HeadSHA[:9])), 0o644); err != nil {
					panic(err)
				}
				return []string{parentMerge(fx)}
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, merges []string) {
				if !fx.Deps.State.Batches[1].Terminal || len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], `head_sha "`+fx.HeadSHA+`"`) {
					t.Errorf("Warnings = %v, terminal = %v; want a recorded batch with one warning naming the full SHA %s", result.Warnings, fx.Deps.State.Batches[1].Terminal, fx.HeadSHA)
				}
			},
		},
		{
			name: "two parent merges after the fork commit name both in one warning",
			move: func(fx *recordFixture) []string { return []string{parentMerge(fx), parentMerge(fx)} },
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, merges []string) {
				if !fx.Deps.State.Batches[1].Terminal {
					t.Fatal("batch is not terminal")
				}
				if len(result.Warnings) != 1 {
					t.Fatalf("Warnings = %v; want exactly one", result.Warnings)
				}
				for _, want := range merges {
					if !strings.Contains(result.Warnings[0], want) {
						t.Errorf("warning %q missing merge %q", result.Warnings[0], want)
					}
				}
			},
		},
		{
			// What the parent side brought in raises no scope, drift or bind finding.
			name: "the parent merge's symbols are not the batch's own",
			move: func(fx *recordFixture) []string {
				fx.Deps.Plan.Cards[0].Targets = []string{"unrelated/thing#Nothing"}
				return []string{parentMerge(fx)}
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, merges []string) {
				if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "only merge commits") {
					t.Errorf("Warnings = %v; want only the moved-HEAD warning", result.Warnings)
				}
				for _, w := range result.Warnings {
					if strings.Contains(w, "FromParent") || strings.Contains(w, "scope-outside-plan") {
						t.Errorf("warning %q names the parent side's symbol", w)
					}
				}
				if len(result.Digest.Deviations) != 0 {
					t.Errorf("Digest.Deviations = %v; want empty, since the guard skipped the parent side", result.Digest.Deviations)
				}
				if want := []deltaRange{{from: fx.StartSHA, to: fx.HeadSHA}}; !slices.Equal(fx.Index.deltaRanges, want) {
					t.Errorf("delta ranges asked = %v; want %v", fx.Index.deltaRanges, want)
				}
			},
		},
		{
			name: "a non-merge commit alone is refused",
			move: func(fx *recordFixture) []string {
				fx.Git.commit()
				return nil
			},
			wantRefusal: func(fx *recordFixture, newHead string) []string {
				return []string{fx.HeadSHA, newHead, "only merge commits", resetWayForward(fx)}
			},
		},
		{
			name: "a non-merge commit after a merge is refused",
			move: func(fx *recordFixture) []string {
				parentMerge(fx)
				fx.Git.commit()
				return nil
			},
			wantRefusal: func(fx *recordFixture, newHead string) []string {
				return []string{fx.HeadSHA, newHead, "only merge commits", resetWayForward(fx)}
			},
		},
		{
			name: "several non-merge commits are refused",
			move: func(fx *recordFixture) []string {
				fx.Git.commit()
				fx.Git.commit()
				return nil
			},
			wantRefusal: func(fx *recordFixture, newHead string) []string {
				return []string{fx.HeadSHA, newHead, "only merge commits", resetWayForward(fx)}
			},
		},
		{
			name: "a trailer before StartSHA and one on a parent merge-in's side commit are not recorded",
			move: func(fx *recordFixture) []string {
				fx.Git.prependCommitWith("earlier work", "predates the batch")
				merge, tip := fx.Git.merge("")
				fx.Git.logs[tip] = websterengine.CommitLogEntry{SHA: tip, Subject: "parent side", Departures: []string{"from the parent branch"}}
				return []string{merge}
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, merges []string) {
				if len(result.Digest.Departures) != 0 {
					t.Errorf("Digest.Departures = %v; want none", result.Digest.Departures)
				}
				persisted, err := json.Marshal(fx.Deps.State.Batches[1].Digest)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(persisted), "departures") {
					t.Errorf("persisted digest %s holds a departures key; want none for a batch without trailers", persisted)
				}
			},
		},
		{
			name: "a batch commit's trailers are recorded as subject and value",
			move: func(fx *recordFixture) []string {
				fx.Git.logs[fx.HeadSHA] = websterengine.CommitLogEntry{SHA: fx.HeadSHA, Subject: "1: json-flag", Departures: []string{"first", "second: with a colon"}}
				return nil
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, merges []string) {
				want := []string{"1: json-flag: first", "1: json-flag: second: with a colon"}
				if !slices.Equal(result.Digest.Departures, want) {
					t.Errorf("Digest.Departures = %v; want %v", result.Digest.Departures, want)
				}
			},
		},
		{
			name: "a record with an empty StartSHA records none without reading the log",
			move: func(fx *recordFixture) []string {
				fx.Git.logs[fx.HeadSHA] = websterengine.CommitLogEntry{SHA: fx.HeadSHA, Subject: "1: json-flag", Departures: []string{"unread"}}
				fx.Deps.State.Batches[1].StartSHA = ""
				return nil
			},
			check: func(t *testing.T, fx *recordFixture, result *websterengine.RecordResult, merges []string) {
				if len(result.Digest.Departures) != 0 || fx.Git.commitLogCalls != 0 {
					t.Errorf("Departures = %v after %d CommitLog calls; want none after none", result.Digest.Departures, fx.Git.commitLogCalls)
				}
			},
		},
		{
			name: "a StartSHA the repository does not hold is a transient refusal",
			move: func(fx *recordFixture) []string {
				fx.Deps.State.Batches[1].StartSHA = strings.Repeat("0", 40)
				return nil
			},
			wantRefusal: func(fx *recordFixture, newHead string) []string {
				return []string{"departures", "way forward: transient, re-run the verb"}
			},
			heal: func(fx *recordFixture) { fx.Deps.State.Batches[1].StartSHA = fx.StartSHA },
		},
		{
			// Content outside the audited StartSHA..head_sha delta can never ride in on a merge commit.
			name: "a parent merge carrying an extra edit is refused",
			move: func(fx *recordFixture) []string {
				fx.Git.merge("its tree differs from the clean merge of its parents, so it carries changes beyond a clean merge")
				return nil
			},
			wantRefusal: func(fx *recordFixture, newHead string) []string {
				return []string{fx.HeadSHA, "carries changes beyond a clean merge", resetWayForward(fx), "2) re-run this verb"}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := parentMergeFixture(t)
			restore := snapshotRecordState(fx)
			merges := tc.move(fx)
			newHead := fx.Git.head

			result, err := websterengine.RecordBatch(fx.Deps, 1)
			if tc.wantRefusal == nil {
				if err != nil {
					t.Fatalf("RecordBatch() error = %v; want nil", err)
				}
				tc.check(t, fx, result, merges)
				return
			}

			if err == nil {
				t.Fatal("RecordBatch() error = nil; want a refusal")
			}
			for _, want := range tc.wantRefusal(fx, newHead) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q missing %q", err.Error(), want)
				}
			}
			assertBatchOpen(t, fx)

			// Taking the way forward: HEAD goes back to the report's head_sha and the same call records.
			fx.Git.head = fx.HeadSHA
			restore()
			if tc.heal != nil {
				tc.heal(fx)
			}
			if _, err := websterengine.RecordBatch(fx.Deps, 1); err != nil {
				t.Fatalf("retry RecordBatch() error = %v; want nil", err)
			}
		})
	}
}

// TestRecordBatch_MergeInProgressRefusedThenSucceeds proves a conflicting parent merge left in progress is refused.
// Concluding it by hand is still refused, because a conflict resolution is not a clean parent merge.
// The same call succeeds once HEAD is moved back to the report's head_sha, as the refusal's remedy says.
func TestRecordBatch_MergeInProgressRefusedThenSucceeds(t *testing.T) {
	tiergate.Require(t, 0)
	fx := parentMergeFixture(t)
	restore := snapshotRecordState(fx)

	fx.Git.merging = true

	_, err := websterengine.RecordBatch(fx.Deps, 1)
	if err == nil {
		t.Fatal("RecordBatch() error = nil; want a refusal while a merge is in progress")
	}
	if !strings.Contains(err.Error(), "merge --continue") || !strings.Contains(err.Error(), "merge --abort") {
		t.Errorf("error %q; want the merge --continue/--abort pointer", err.Error())
	}
	assertBatchOpen(t, fx)

	fx.Git.merging = false
	fx.Git.merge("its parents do not merge cleanly, so it carries a hand-made conflict resolution")

	restore()
	_, err = websterengine.RecordBatch(fx.Deps, 1)
	if err == nil {
		t.Fatal("RecordBatch() after a hand-resolved merge: error = nil; want a refusal")
	}
	for _, want := range []string{"do not merge cleanly", "way forward: 1) lym webster reset --to report-head --batch 01"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err.Error(), want)
		}
	}
	assertBatchOpen(t, fx)

	fx.Git.head = fx.HeadSHA
	restore()
	if _, err := websterengine.RecordBatch(fx.Deps, 1); err != nil {
		t.Fatalf("retry RecordBatch() error = %v; want nil", err)
	}
	if got := fx.Deps.State.Batches[1].CardSHAs; len(got) != 1 || got[0] != fx.HeadSHA {
		t.Errorf("CardSHAs = %v; want [%s]", got, fx.HeadSHA)
	}
}

// TestRecordBatch_BindTrace asserts the exact set of `webster: handle bind` lines a terminal pass writes.
// It writes one line per plan that the batch's cards own, with the outcome and the glyph or reason.
// It writes none when the verb fails before binding.
// It lowers the process-global log threshold to Info, so it does not call t.Parallel.
func TestRecordBatch_BindTrace(t *testing.T) {
	tiergate.Require(t, 0)
	logger.SetVerbosity(1)
	t.Cleanup(func() { logger.SetVerbosity(0) })

	handleCard := func(number int, slug string, members ...string) plankit.Card {
		targets := make([]string, len(members))
		for i, member := range members {
			targets[i] = "plan:internal/foo#" + member + "` -> `func " + member + "()"
		}
		return plankit.Card{Number: number, Slug: slug, Groups: []plankit.Group{{Label: "Create", Targets: targets}}}
	}
	bound := func(card int, member string) string {
		return fmt.Sprintf("batch=1 card=%d handle=plan:internal/foo#%s outcome=bound glyph=internal/foo#%s", card, member, member)
	}
	failed := func(card int, member string, reason planindex.BindReason) string {
		return fmt.Sprintf("batch=1 card=%d handle=plan:internal/foo#%s outcome=failed reason=%s", card, member, reason)
	}

	cases := []struct {
		name     string
		language string
		cards    []plankit.Card
		// batchSize is how many leading cards batch 1 holds.
		batchSize int
		// created are the members the delta created.
		created []string
		prepare func(fx *recordFixture)
		want    []string
	}{
		{
			name:      "all handles bound",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar", "Baz")},
			batchSize: 1,
			created:   []string{"Bar", "Baz"},
			want:      []string{bound(1, "Bar"), bound(1, "Baz")},
		},
		{
			name:      "a card whose only handle is unmatched",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar")},
			batchSize: 1,
			want:      []string{failed(1, "Bar", planindex.BindNoDeltaMatch)},
		},
		{
			name:      "an unmatched handle fails its matched sibling",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar", "Baz")},
			batchSize: 1,
			created:   []string{"Bar"},
			want:      []string{failed(1, "Bar", planindex.BindSiblingUnmatched), failed(1, "Baz", planindex.BindNoDeltaMatch)},
		},
		{
			name:      "a not-done card and its done batch-mate",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar"), handleCard(2, "second", "Missing")},
			batchSize: 2,
			created:   []string{"Bar"},
			want:      []string{failed(1, "Bar", "batch-not-done"), failed(2, "Missing", "card-not-done")},
		},
		{
			name:      "an unavailable delta fails every handle once",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar", "Baz")},
			batchSize: 1,
			prepare: func(fx *recordFixture) {
				fx.Index.deltaErr = fmt.Errorf("%w: delta is unavailable", planglyph.ErrQuarryUnavailable)
			},
			want: []string{failed(1, "Bar", "delta-unavailable"), failed(1, "Baz", "delta-unavailable")},
		},
		{
			name:      "a plan without a glyph language",
			language:  "none",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar", "Baz")},
			batchSize: 1,
			want:      []string{failed(1, "Bar", "language-none"), failed(1, "Baz", "language-none")},
		},
		{
			name:      "a card with no handles",
			cards:     []plankit.Card{{Number: 1, Slug: "json-flag"}},
			batchSize: 1,
		},
		{
			name:      "no index wired",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar")},
			batchSize: 1,
			prepare:   func(fx *recordFixture) { fx.Deps.Geom.Index = nil },
		},
		{
			name:      "a done-checks error",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar")},
			batchSize: 1,
			prepare:   func(fx *recordFixture) { fx.Index.doneErr = errors.New("done-checks exploded") },
		},
		{
			name:      "a delta error that is not quarry being unavailable",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar")},
			batchSize: 1,
			prepare:   func(fx *recordFixture) { fx.Index.deltaErr = errors.New("git exploded") },
		},
		{
			name:      "a bind error",
			cards:     []plankit.Card{handleCard(1, "json-flag", "Bar")},
			batchSize: 1,
			created:   []string{"Bar"},
			prepare:   func(fx *recordFixture) { fx.Index.bindErr = errors.New("bind exploded") },
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLogs(t)
			fx := newRecordFixture(t, []shuttleengine.ForkAudit{oneForkAudit()})
			writeWorktreeFile(t, fx.Worktree, "internal/foo/impl.go", "package foo\n\nfunc Bar() {}\n\nfunc Baz() {}\n")

			language := tt.language
			if language == "" {
				language = "go"
			}
			planDir := t.TempDir()
			plankit.Write(t, planDir, plankit.Plan{Approved: true, Language: language, Framing: "framing", Cards: tt.cards})
			plan, err := planparser.ParsePlan(planDir)
			if err != nil {
				t.Fatalf("ParsePlan() error = %v", err)
			}
			fx.Deps.Geom.PlanDir = planDir
			fx.Deps.Plan = plan
			fx.Deps.Batches = []batcher.Batch{{Cards: plan.Cards[:tt.batchSize]}}
			if err := websterengine.RestampPlanBaseline(fx.Deps.State, planDir, fx.Deps.Geom.WebsterDir); err != nil {
				t.Fatalf("RestampPlanBaseline() error = %v", err)
			}
			for _, member := range tt.created {
				fx.Index.delta.Created = append(fx.Index.delta.Created, quarry.Symbol{ID: "internal/foo#" + member})
			}
			if tt.prepare != nil {
				tt.prepare(fx)
			}
			writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))

			// Whether the verb records or refuses is other tests' subject; only the trace is asserted here.
			_, _ = websterengine.RecordBatch(fx.Deps, 1)

			var got []string
			for _, line := range strings.Split(logs.String(), "\n") {
				if _, fields, found := strings.Cut(line, `msg="webster: handle bind" `); found {
					got = append(got, fields[strings.Index(fields, "batch="):])
				}
			}
			slices.Sort(got)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("handle bind lines = %q; want %q", got, want)
			}
		})
	}
}
