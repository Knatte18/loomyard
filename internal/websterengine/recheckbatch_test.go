// recheckbatch_test.go covers the re-check recover-batch runs on a batch failed on its done-checks alone.
// Tier 0: the record-batch fixture over a fake git and a fake index.

package websterengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestRecheckFailedBatch_DropRecordedAfterTheFailureClearsTheBatch covers a create-not-done failure.
// A drop spelled otherwise than the card re-fails the batch, naming the card's spelling and spending no recovery.
// A drop spelled as the card spells it records the batch done, again spending no recovery.
// It does so even with the batch's recoveries used up.
func TestRecheckFailedBatch_DropRecordedAfterTheFailureClearsTheBatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const target = "plan:internal/foo#NeverLanded"
	fx, bs := failedOnDoneCheck(t, target)
	bs.Recoveries = websterengine.MaxRecoveries
	earlier := websterengine.ReportSignatureChange{Target: "internal/foo#Earlier", Built: "()"}
	bs.EarlierSignatureChanges = []websterengine.ReportSignatureChange{earlier}

	record := filepath.Join(t.TempDir(), "decision.md")
	writeDrop := func(spelling string) {
		t.Helper()
		writeDropRecord(t, record, spelling)
	}
	fx.Deps.Geom.DecisionRecordPath = record
	deps := recheckDeps(fx)

	writeDrop("internal/foo#NeverLanded")
	digest, _, err := websterengine.RecheckFailedBatch(deps, 1)
	if !errors.Is(err, websterengine.ErrBatchFailed) || digest != nil {
		t.Fatalf("RecheckFailedBatch() with a misspelled drop = %v, %v; want the batch failed again", digest, err)
	}
	wantReason := `the closest Create target is "` + target + `" on card 1-json-flag`
	if !strings.Contains(err.Error(), wantReason) {
		t.Errorf("RecheckFailedBatch() error = %q; want it to contain %q", err, wantReason)
	}
	if !bs.Terminal || bs.Status != websterengine.DigestStatusFailed || bs.Recoveries != websterengine.MaxRecoveries {
		t.Errorf("BatchState after the failed re-check = terminal %v status %q recoveries %d; want terminal failed with %d recoveries",
			bs.Terminal, bs.Status, bs.Recoveries, websterengine.MaxRecoveries)
	}

	writeDrop(target)
	digest, warnings, err := websterengine.RecheckFailedBatch(deps, 1)
	if err != nil {
		t.Fatalf("RecheckFailedBatch() with the drop spelled as the card spells it: error = %v; want the batch recorded done", err)
	}
	if digest == nil || digest.Status != websterengine.DigestStatusDone || digest.HeadSHA != fx.HeadSHA || digest.Batch != "01-json-flag" {
		t.Errorf("RecheckFailedBatch() digest = %+v; want done at %s for 01-json-flag", digest, fx.HeadSHA)
	}
	if digest != nil && !slices.Equal(digest.SignatureChanges, []websterengine.ReportSignatureChange{earlier}) {
		t.Errorf("RecheckFailedBatch() digest signature changes = %+v; want the earlier attempt's %+v", digest.SignatureChanges, earlier)
	}
	wantWarning := `Create target "` + target + `" is dropped by the decision "Drop it", so its done-check did not run`
	if !strings.Contains(strings.Join(warnings, "\n"), wantWarning) {
		t.Errorf("RecheckFailedBatch() warnings = %q; want one containing %q", warnings, wantWarning)
	}
	if !bs.Terminal || bs.Status != websterengine.DigestStatusDone || bs.Recoveries != websterengine.MaxRecoveries || bs.DoneCheckReport != "" {
		t.Errorf("BatchState after the re-check = terminal %v status %q recoveries %d report %q; want terminal done, %d recoveries and no report",
			bs.Terminal, bs.Status, bs.Recoveries, bs.DoneCheckReport, websterengine.MaxRecoveries)
	}

	digest, _, err = websterengine.RecheckFailedBatch(deps, 1)
	if digest != nil || err != nil {
		t.Errorf("RecheckFailedBatch() on the done batch = %v, %v; want nil, nil", digest, err)
	}
}

// failedOnDoneCheck returns a record fixture whose batch 1 record-batch failed on the Create target.
// That target never landed.
// It also returns the batch's record.
func failedOnDoneCheck(t *testing.T, target string) (*recordFixture, *websterengine.BatchState) {
	t.Helper()
	fx := newRecordFixture(t, []shuttleengine.ForkAudit{
		{Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/f1.jsonl", ReportReturned: true}}},
	})
	writeReport(t, fx.ReportsDir, validReport(fx.HeadSHA))
	fx.Deps.Plan.Cards[0].TargetGroups = []planparser.TargetGroup{{Type: planparser.CardTypeCreate, Refs: []string{target}}}
	if _, err := websterengine.RecordBatch(fx.Deps, 1); !errors.Is(err, websterengine.ErrBatchFailed) {
		t.Fatalf("RecordBatch() error = %v; want the batch failed on its done-check", err)
	}
	bs := fx.Deps.State.Batches[1]
	if bs.DoneCheckReport == "" {
		t.Fatalf("BatchState.DoneCheckReport is empty; want the archived report's name")
	}
	return fx, bs
}

// recheckDeps returns the recover-batch dependencies a re-check reads, over fx's run.
func recheckDeps(fx *recordFixture) websterengine.RecoverDeps {
	return websterengine.RecoverDeps{Plan: fx.Deps.Plan, Batches: fx.Deps.Batches, State: fx.Deps.State, Geom: fx.Deps.Geom}
}

// writeDropRecord writes a decision record at path whose one entry drops the Create target spelled spelling.
func writeDropRecord(t *testing.T, path, spelling string) {
	t.Helper()
	text := "## Decisions\n\n### Added after Discussion (parent, 2026-11-21): Drop it\n\nDecision: drop it.\nRationale: unneeded.\nDrops Create: `" + spelling + "`\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestRecheckFailedBatch_AppliesAfterAParentMergeIn re-checks a batch whose HEAD moved by a clean parent merge alone.
// The batch is recorded done at the commit it failed at.
func TestRecheckFailedBatch_AppliesAfterAParentMergeIn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const target = "internal/foo#NeverLanded"
	fx, _ := failedOnDoneCheck(t, target)
	record := filepath.Join(t.TempDir(), "decision.md")
	writeDropRecord(t, record, target)
	fx.Deps.Geom.DecisionRecordPath = record
	fx.Git.merge("")
	deps := recheckDeps(fx)
	deps.ParentBranch = func() (string, error) { return "main", nil }

	digest, warnings, err := websterengine.RecheckFailedBatch(deps, 1)
	if err != nil || digest == nil || digest.Status != websterengine.DigestStatusDone || digest.HeadSHA != fx.HeadSHA {
		t.Fatalf("RecheckFailedBatch() = %+v, %v; want done at %s", digest, err, fx.HeadSHA)
	}
	if got := strings.Join(warnings, "\n"); !strings.Contains(got, "only merge commits") {
		t.Errorf("RecheckFailedBatch() warnings = %q; want one naming the merge commits", got)
	}
}

// TestRecheckFailedBatch_OtherFailuresAreLeftToTheRecovery pins which failures are re-checked.
// Only a done-check failure over a clean worktree at the recorded head is.
func TestRecheckFailedBatch_OtherFailuresAreLeftToTheRecovery(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		alter func(t *testing.T, fx *recordFixture, bs *websterengine.BatchState)
		// wantWarning is text the call's one warning holds; empty means no warning.
		wantWarning string
	}{
		{"FailedOnAnotherFinding", func(t *testing.T, fx *recordFixture, bs *websterengine.BatchState) {
			const path = "internal/foo/impl.go"
			// The head still holds the flagged content, which the recovery's suspect check fails on.
			bs.SuspectPaths = []websterengine.SuspectPath{{Path: path, Blob: "flagged"}}
			fx.Git.treeBlobPaths[fx.HeadSHA+":flagged"] = []string{path}
			_, err := websterengine.PersistRecoveryTerminal(recheckDeps(fx), fx.Deps.State, 1, &websterengine.Digest{Status: websterengine.DigestStatusDone, HeadSHA: fx.HeadSHA})
			if !errors.Is(err, websterengine.ErrBatchFailed) {
				t.Fatalf("PersistRecoveryTerminal() error = %v; want the batch failed on its suspect path", err)
			}
			if bs.DoneCheckReport != "" {
				t.Errorf("BatchState.DoneCheckReport = %q after another failure; want it cleared", bs.DoneCheckReport)
			}
			bs.SuspectPaths = nil
		}, ""},
		{"HeadMovedSinceTheFailure", func(_ *testing.T, fx *recordFixture, _ *websterengine.BatchState) { fx.Git.commit() },
			"HEAD holds commits above the commit it failed at"},
		{"DirtyWorktree", func(_ *testing.T, fx *recordFixture, _ *websterengine.BatchState) { fx.Git.isDirty = true },
			"the worktree holds uncommitted or untracked changes"},
		{"SuspectPathToReDerive", func(_ *testing.T, _ *recordFixture, bs *websterengine.BatchState) {
			bs.SuspectPaths = []websterengine.SuspectPath{{Path: "internal/foo/impl.go"}}
		}, ""},
		{"UncheckableFinding", func(_ *testing.T, _ *recordFixture, bs *websterengine.BatchState) {
			bs.Uncheckable = []string{"fabric-reference: a command"}
		}, ""},
		{"AmendmentToRender", func(_ *testing.T, _ *recordFixture, bs *websterengine.BatchState) {
			bs.AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag"}}
		}, ""},
		{"ArchivedReportGone", func(_ *testing.T, _ *recordFixture, bs *websterengine.BatchState) {
			bs.DoneCheckReport = "missing.yaml"
		}, ""},
		{"ArchivedReportNotOK", func(t *testing.T, fx *recordFixture, bs *websterengine.BatchState) {
			path := filepath.Join(fx.ReportsDir, bs.DoneCheckReport)
			if err := os.WriteFile(path, []byte("status: FAILED\nhead_sha: "+fx.HeadSHA+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			const target = "internal/foo#NeverLanded"
			fx, bs := failedOnDoneCheck(t, target)
			// A drop of the failed target lets the checks pass, so only the row's exclusion keeps the re-check out.
			record := filepath.Join(t.TempDir(), "decision.md")
			writeDropRecord(t, record, target)
			fx.Deps.Geom.DecisionRecordPath = record
			tt.alter(t, fx, bs)

			digest, warnings, err := websterengine.RecheckFailedBatch(recheckDeps(fx), 1)
			if digest != nil || err != nil {
				t.Errorf("RecheckFailedBatch() = %v, %q, %v; want a nil digest and a nil error", digest, warnings, err)
			}
			if got := strings.Join(warnings, "\n"); (tt.wantWarning == "") != (got == "") || !strings.Contains(got, tt.wantWarning) {
				t.Errorf("RecheckFailedBatch() warnings = %q; want %q, or none when that is empty", warnings, tt.wantWarning)
			}
			if bs.Status != websterengine.DigestStatusFailed {
				t.Errorf("BatchState status = %q; want it left failed", bs.Status)
			}
		})
	}
}
