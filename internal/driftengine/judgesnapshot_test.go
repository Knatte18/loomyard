// judgesnapshot_test.go — tier 0 tests for the judge snapshot, over fake checkouts that are temporary directories.

package driftengine

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The records paths written during a row, relative to the records checkout's root.
const (
	testRunDirRel      = "_lym/shed/run1"
	testStatusRel      = testRunDirRel + "/status.json"
	testFrictionRel    = "_lym/loom/friction"
	testFrictionPrefix = testFrictionRel + "-"
	testReviewRel      = "_lym/loom/reviews/review-1.md"
	testJudgementRel   = "_lym/drift/judge/judgement.yaml"
	testRecordRel      = "_lym/discussion/decision-record.md"
	testKeptAsksRel    = "_lym/kept/asks/asks.json"
	testKeptReportRel  = "_lym/kept/asks/ask-1.report.yaml"
	testConfigRel      = "_lym/config/beam.yaml"
)

// testAskedAt is when every test ask is made;
// each stays open for an hour.
var testAskedAt = time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)

// Decision records the parent's decisions and other edits leave behind.
const (
	testRecord      = "## Goal\n\nDo it.\n\n## Decisions\n\n## Constraints\n"
	testRecordEntry = "## Goal\n\nDo it.\n\n## Decisions\n\n### Added after Discussion (parent, 2026-11-18): Retry\n\nDecision: retry.\n\nRationale: flaky.\n\n## Constraints\n"
	testRecordEdit  = "## Goal\n\nDo more.\n\n## Decisions\n\n### Added after Discussion (parent, 2026-11-18): Retry\n\nDecision: retry.\n\nRationale: flaky.\n\n## Constraints\n"
	// testRecordReplaced is the record a `lym loom decision replace` of testRecord wrote;
	// testRecordEdit appends to it.
	testRecordReplaced = "## Goal\n\nDo more.\n\n## Decisions\n\n## Constraints\n"

	testRecordRisks       = "## Goal\n\nDo it.\n\n## Decisions\n\n## Open risks\n\n<!-- lym:carry-over Plan-Review -->\n- Plan-Review, round 1: converged.\n<!-- /lym:carry-over Plan-Review -->\n\n## Constraints\n"
	testRecordRisksEdited = "## Goal\n\nDo it.\n\n## Decisions\n\n## Open risks\n\n<!-- lym:carry-over Plan-Review -->\n- Plan-Review, round 2: converged.\n<!-- /lym:carry-over Plan-Review -->\n\n## Constraints\n"
	testRecordRisksEntry  = "## Goal\n\nDo it.\n\n## Decisions\n\n### Added after Discussion (parent, 2026-11-18): Retry\n\nDecision: retry.\n\nRationale: flaky.\n\n## Open risks\n\n<!-- lym:carry-over Plan-Review -->\n- Plan-Review, round 1: converged.\n<!-- /lym:carry-over Plan-Review -->\n\n## Constraints\n"
)

func TestJudgeSnapshot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		before func(t *testing.T, f *judgeFixture)
		after  func(t *testing.T, f *judgeFixture)
		want   []string
	}{
		{
			"ModifiedTrackedFile",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.code.Root, "a.go", "one")
				f.code.Changed = []string{"a.go"}
			},
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.code.Root, "a.go", "two") },
			[]string{"code: a.go was changed"},
		},
		{
			"ModifiedUntrackedFile",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.code.Root, "u.txt", "one")
				f.code.Untracked = []string{"u.txt"}
			},
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.code.Root, "u.txt", "two") },
			[]string{"code: u.txt was changed"},
		},
		{
			"DeletedUntrackedFile",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.code.Root, "u.txt", "one")
				f.code.Untracked = []string{"u.txt"}
			},
			func(t *testing.T, f *judgeFixture) { removeTestFile(t, f.code.Root, "u.txt") },
			[]string{"code: u.txt was deleted"},
		},
		{
			"AddedUntrackedFile",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.code.Root, "new.txt", "one")
				f.code.Untracked = []string{"new.txt"}
			},
			[]string{"code: new.txt was added"},
		},
		{
			"MovedCodeHead",
			func(*testing.T, *judgeFixture) {},
			func(_ *testing.T, f *judgeFixture) { f.code.Head = "code-2" },
			[]string{`code: HEAD moved from "code-1" to "code-2"`},
		},
		{
			"RecordsCommitOfAnotherPath",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, "notes.md", "one")
				f.records.Head, f.recordsChanged = "records-2", []string{"notes.md"}
			},
			[]string{"records: notes.md was changed"},
		},
		{
			"ChangedScratchFile",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.scratch, "case.txt", "one") },
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.scratch, "case.txt", "two") },
			[]string{"scratch: case.txt was changed"},
		},
		{
			"ChangeBeforeTheSnapshotIsNotNamed",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.code.Root, "a.go", "one")
				f.code.Changed = []string{"a.go"}
			},
			func(*testing.T, *judgeFixture) {},
			nil,
		},
		{
			"JudgementFileIsExempt",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testJudgementRel, "spawn_id: s")
				f.records.Untracked = []string{testJudgementRel}
			},
			nil,
		},
		{
			"ArchivedJudgementIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				archived := []string{"_lym/drift/judge/judgement-20261106T083132Z.yaml", "_lym/drift/judge/judgement-20261106T083132Z-1.yaml"}
				for _, rel := range archived {
					filekit.WriteIn(t, f.records.Root, rel, "spawn_id: s")
				}
				f.records.Untracked = archived
			},
			nil,
		},
		{
			"ArchivedJudgementOnTheCodeCheckoutIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				archived := "_lym/drift/judge/judgement-20261106T083132Z.yaml"
				filekit.WriteIn(t, f.code.Root, archived, "spawn_id: s")
				f.code.Untracked = []string{archived}
			},
			nil,
		},
		{
			"OtherFileBesideTheJudgementIsNamed",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				others := []string{"_lym/drift/judge/judgement-notes.yaml", "_lym/drift/judge/judgement-20261106T083132Z.txt", "_lym/drift/old/judgement-20261106T083132Z.yaml", "_lym/drift/judge/other-20261106T083132Z.yaml"}
				for _, rel := range others {
					filekit.WriteIn(t, f.records.Root, rel, "spawn_id: s")
				}
				f.records.Untracked = others
			},
			[]string{
				"records: _lym/drift/judge/judgement-20261106T083132Z.txt was added",
				"records: _lym/drift/judge/judgement-notes.yaml was added",
				"records: _lym/drift/judge/other-20261106T083132Z.yaml was added",
				"records: _lym/drift/old/judgement-20261106T083132Z.yaml was added",
			},
		},
		{
			"DriftLogIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, "_lym/drift/logs/compare-1.log", "exit 1")
				f.records.Untracked = []string{"_lym/drift/logs/compare-1.log"}
			},
			nil,
		},
		{
			"GuardedRecordNoRecordsCommitWroteIsNamed",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, "_lym/drift/scope.json", "{}")
				f.records.Changed = []string{"_lym/drift/scope.json"}
			},
			[]string{"records: _lym/drift/scope.json was changed"},
		},
		{
			"StatusCommitIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testStatusRel, "{}")
				f.records.Head, f.recordsChanged = "records-2", []string{testStatusRel}
			},
			nil,
		},
		{
			"FrictionNoteCommittedIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testFrictionRel+"/halt.md", "halt")
				f.records.Head, f.recordsChanged = "records-2", []string{testFrictionRel + "/halt.md"}
			},
			nil,
		},
		{
			"FrictionNoteUntrackedIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testFrictionRel+"/halt.md", "halt")
				f.records.Untracked = []string{testFrictionRel + "/halt.md"}
			},
			nil,
		},
		{
			"FrictionArchiveSiblingIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testFrictionPrefix+"20260101/halt.md", "halt")
				f.records.Untracked = []string{testFrictionPrefix + "20260101/halt.md"}
			},
			nil,
		},
		{
			"CommitAlsoChangingAnotherPathNamesIt",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testStatusRel, "{}")
				filekit.WriteIn(t, f.records.Root, "src/x.go", "one")
				f.records.Head, f.recordsChanged = "records-2", []string{testStatusRel, "src/x.go"}
			},
			[]string{"records: src/x.go was changed"},
		},
		{
			"UntrackedFileCommittedWithTheSameContentIsNoChange",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testReviewRel, "review")
				f.records.Untracked = []string{testReviewRel}
			},
			func(_ *testing.T, f *judgeFixture) {
				f.records.Head, f.records.Untracked, f.recordsChanged = "records-2", nil, []string{testReviewRel}
			},
			nil,
		},
		{
			"UntrackedFileCommittedWithOtherContentIsNamed",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testReviewRel, "review")
				f.records.Untracked = []string{testReviewRel}
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testReviewRel, "edited")
				f.records.Head, f.records.Untracked, f.recordsChanged = "records-2", nil, []string{testReviewRel}
			},
			[]string{"records: " + testReviewRel + " was changed"},
		},
		{
			"NewCommittedPathBesideTheReviewsIsNamed",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, "_lym/loom/reviews/review-2.md", "new")
				f.records.Head, f.recordsChanged = "records-2", []string{"_lym/loom/reviews/review-2.md"}
			},
			[]string{"records: _lym/loom/reviews/review-2.md was changed"},
		},
		{
			"CommittedChangeRestoredToTheSnapshotHeadIsNoChange",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testConfigRel, "autonomy: true\n")
				f.recordsAt = map[string]string{testConfigRel: "autonomy: true\n"}
			},
			func(_ *testing.T, f *judgeFixture) {
				// A commit changed the file,
				// and its content was then written back by hand, uncommitted.
				f.records.Head, f.records.Changed, f.recordsChanged = "records-2", []string{testConfigRel}, []string{testConfigRel}
				f.recordsCommits = []RecordsCommit{{Paths: []string{testConfigRel}}}
			},
			nil,
		},
		{
			"ConfigReconcileCommitIsNoChange",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testConfigRel, "autonomy: true\n")
				f.recordsAt = map[string]string{testConfigRel: "autonomy: true\n"}
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testConfigRel, "autonomy: off\n")
				f.records.Head, f.recordsChanged = "records-2", []string{testConfigRel}
				f.recordsCommits = []RecordsCommit{{Paths: []string{testConfigRel}, LymsOwn: true}}
			},
			nil,
		},
		{
			"PathAnotherCommitChangedBesideTheConfigReconcileIsNamed",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testConfigRel, "autonomy: true\n")
				f.recordsAt = map[string]string{testConfigRel: "autonomy: true\n"}
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testConfigRel, "autonomy: on\n")
				f.records.Head, f.recordsChanged = "records-2", []string{testConfigRel}
				f.recordsCommits = []RecordsCommit{{Paths: []string{testConfigRel}}, {Paths: []string{testConfigRel}, LymsOwn: true}}
			},
			[]string{"records: " + testConfigRel + " was changed"},
		},
		{
			"EditAfterTheConfigReconcileCommitIsNamed",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testConfigRel, "autonomy: true\n")
				f.recordsAt = map[string]string{testConfigRel: "autonomy: true\n"}
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testConfigRel, "autonomy: on\n")
				f.records.Head, f.records.Changed, f.recordsChanged = "records-2", []string{testConfigRel}, []string{testConfigRel}
				f.recordsCommits = []RecordsCommit{{Paths: []string{testConfigRel}, LymsOwn: true}}
			},
			[]string{"records: " + testConfigRel + " was changed"},
		},
		{
			"AgentFileEditedBeforeASettleCommittedItIsNamed",
			func(t *testing.T, f *judgeFixture) {
				const old = "_lym/reviews/plan/round-1-bouncer-verdict.md"
				filekit.WriteIn(t, f.records.Root, old, "one")
				f.recordsAt = map[string]string{old: "one"}
			},
			func(t *testing.T, f *judgeFixture) {
				const old, moved = "_lym/reviews/plan/round-1-bouncer-verdict.md", "_lym/reviews/plan/round-1/judge/round-1-bouncer-verdict.md"
				removeTestFile(t, f.records.Root, old)
				filekit.WriteIn(t, f.records.Root, moved, "two")
				f.records.Head, f.recordsChanged = "records-2", []string{old, moved}
				f.recordsCommits = []RecordsCommit{{Paths: []string{old, moved}, LymsOwn: true}}
			},
			[]string{"records: _lym/reviews/plan/round-1/judge/round-1-bouncer-verdict.md was changed"},
		},
		{
			"DeletionCommittedAfterwardsIsNoChange",
			func(_ *testing.T, f *judgeFixture) { f.records.Changed = []string{testReviewRel} },
			func(_ *testing.T, f *judgeFixture) {
				f.records.Head, f.records.Changed, f.recordsChanged = "records-2", nil, []string{testReviewRel}
			},
			nil,
		},
		{
			"DecisionEntryCommittedIsNoChange",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord) },
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEntry)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			nil,
		},
		{
			"DecisionRecordEditedBesideAnEntryIsNamed",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord) },
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEdit)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionEntryDroppedIsNamed",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEntry)
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord)
				f.records.Changed = []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionEntryUncommittedIsNamed",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord) },
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEntry)
				f.records.Changed = []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionRecordReplacedIsNoChange",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord) },
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordReplaced)
				f.replaced = testRecordReplaced
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			nil,
		},
		{
			"DecisionEntryAfterAReplaceIsNoChange",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord) },
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEdit)
				f.replaced = testRecordReplaced
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			nil,
		},
		{
			"DecisionRecordEditedAfterAReplaceIsNamed",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord) },
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordRisks)
				f.replaced = testRecordReplaced
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionRecordRolledBackToAReplaceBeforeTheSnapshotIsNamed",
			func(t *testing.T, f *judgeFixture) {
				// The replace was committed at the snapshot's records head,
				// and the entry added after it is in the snapshot's copy.
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEdit)
				f.replaced, f.replacedAt = testRecordReplaced, "records-1"
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordReplaced)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionRecordReplacedButUncommittedIsNamed",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord) },
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordReplaced)
				f.replaced = testRecordReplaced
				f.records.Changed = []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionEntryBesideAKeptCarryOverBlockIsNoChange",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordRisks)
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordRisksEntry)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			nil,
		},
		{
			"DecisionCarryOverBlockEditedIsNamed",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordRisks)
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordRisksEdited)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionEntryWithNoDecisionRecordSetIsNamed",
			func(t *testing.T, f *judgeFixture) {
				f.deps.DecisionRecord = ""
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord)
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEntry)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionRecordAbsentAtTheSnapshotIsNamed",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEntry)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"DecisionRecordCopyClearedByALaterSnapshotIsNamed",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord)
				if _, err := TakeJudgeSnapshot(f.deps, f.scratch); err != nil {
					t.Fatalf("first TakeJudgeSnapshot() = _, %v; want nil error", err)
				}
				removeTestFile(t, f.records.Root, testRecordRel)
			},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEntry)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			[]string{"records: " + testRecordRel + " was changed"},
		},
		{
			"JudgeAskAnsweredAndCommittedIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				ask := recordTestAsk(t, f, judgeAskSeed("spawn-1"))
				if _, err := burlerengine.AnswerParentAsk(burlerengine.ParentReviewFilesOf(f.records.Root), ask.Number, testAskedAt.Add(time.Minute), nil); err != nil {
					t.Fatalf("AnswerParentAsk() = _, %v; want nil error", err)
				}
				f.records.Head, f.recordsChanged = "records-2", []string{testKeptReportRel, testKeptAsksRel}
			},
			nil,
		},
		{
			"AskStoreWrittenForOtherSessionsIsNoChange",
			func(t *testing.T, f *judgeFixture) { recordTestAsk(t, f, judgeAskSeed("spawn-1")) },
			func(t *testing.T, f *judgeFixture) {
				recordTestAsk(t, f, "2026-12-03T07:00:00.000000000Z")
				recordTestAsk(t, f, judgeAskSeed("spawn-2"))
				if _, _, err := burlerengine.EndParentAsk(burlerengine.ParentReviewFilesOf(f.records.Root), 1, burlerengine.ParentAskTimeout, "closed"); err != nil {
					t.Fatalf("EndParentAsk() = _, _, %v; want nil error", err)
				}
				f.records.Head, f.recordsChanged = "records-2", []string{testKeptAsksRel}
			},
			nil,
		},
		{
			"AskStoreAddedUncommittedIsNoChange",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				recordTestAsk(t, f, "2026-12-03T07:00:00.000000000Z")
				f.records.Untracked = []string{testKeptAsksRel}
			},
			nil,
		},
		{
			"KeptRecordBesideTheAskStoreIsNamed",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, "_lym/kept/index-row.json", "{}")
				f.records.Untracked = []string{"_lym/kept/index-row.json"}
			},
			[]string{"records: _lym/kept/index-row.json was added"},
		},
		{
			"DeletedScratchDirectoryIsLeftOut",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.scratch, "case.txt", "one") },
			func(t *testing.T, f *judgeFixture) {
				if err := os.RemoveAll(f.scratch); err != nil {
					t.Fatal(err)
				}
			},
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newJudgeFixture(t)
			tt.before(t, f)
			if _, err := TakeJudgeSnapshot(f.deps, f.scratch); err != nil {
				t.Fatalf("TakeJudgeSnapshot() = _, %v; want nil error", err)
			}
			snapshot, found, err := ReadJudgeSnapshot(f.deps)
			if err != nil || !found {
				t.Fatalf("ReadJudgeSnapshot() = _, %v, %v; want the snapshot", found, err)
			}
			tt.after(t, f)

			got, err := snapshot.Changes(f.deps)
			if err != nil {
				t.Fatalf("Changes() = _, %v; want nil error", err)
			}
			texts := make([]string, len(got))
			for i, change := range got {
				texts[i] = change.Text
			}
			if !slices.Equal(texts, tt.want) {
				t.Errorf("Changes() = %q; want %q", texts, tt.want)
			}
			if f.unlockedReads != 0 || f.lockHeld {
				t.Errorf("%d checkout reads without the decision lock, lock still held %v; want every read under the lock and the lock released", f.unlockedReads, f.lockHeld)
			}
			for _, rev := range f.sinceRevs {
				if rev != "records-1" {
					t.Errorf("a records history read asked about %q; want the snapshot's records head records-1", rev)
				}
			}
			for _, since := range f.replacedSince {
				if since != "records-1" {
					t.Errorf("ReplacedDecisionRecord asked about %q; want the snapshot's records head records-1", since)
				}
			}
		})
	}

	pathTests := []struct {
		name   string
		before func(t *testing.T, f *judgeFixture)
		after  func(t *testing.T, f *judgeFixture)
		// want maps each named change's text to the path it carries, which is empty for a moved HEAD or a deleted path.
		want func(f *judgeFixture) map[string]string
	}{
		{
			"CodeCheckoutFile",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.code.Root, "a.go", "one")
				f.code.Changed = []string{"a.go"}
			},
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.code.Root, "a.go", "two") },
			func(f *judgeFixture) map[string]string {
				return map[string]string{"code: a.go was changed": filepath.Join(f.code.Root, "a.go")}
			},
		},
		{
			"RecordsCheckoutDecisionRecord",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.records.Root, testRecordRel, testRecord) },
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, testRecordRel, testRecordEdit)
				f.records.Head, f.recordsChanged = "records-2", []string{testRecordRel}
			},
			func(f *judgeFixture) map[string]string {
				return map[string]string{
					"records: " + testRecordRel + " was changed": filepath.Join(f.records.Root, filepath.FromSlash(testRecordRel)),
				}
			},
		},
		{
			"RecordsCheckoutAddedFile",
			func(*testing.T, *judgeFixture) {},
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.records.Root, "notes.md", "one")
				f.records.Untracked = []string{"notes.md"}
			},
			func(f *judgeFixture) map[string]string {
				return map[string]string{"records: notes.md was added": filepath.Join(f.records.Root, "notes.md")}
			},
		},
		{
			"ScratchFile",
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.scratch, "case.txt", "one") },
			func(t *testing.T, f *judgeFixture) { filekit.WriteIn(t, f.scratch, "case.txt", "two") },
			func(f *judgeFixture) map[string]string {
				return map[string]string{"scratch: case.txt was changed": filepath.Join(f.scratch, "case.txt")}
			},
		},
		{
			"DeletedPathHasNoPath",
			func(t *testing.T, f *judgeFixture) {
				filekit.WriteIn(t, f.code.Root, "u.txt", "one")
				f.code.Untracked = []string{"u.txt"}
			},
			func(t *testing.T, f *judgeFixture) { removeTestFile(t, f.code.Root, "u.txt") },
			func(*judgeFixture) map[string]string { return map[string]string{"code: u.txt was deleted": ""} },
		},
		{
			"MovedHeadHasNoPath",
			func(*testing.T, *judgeFixture) {},
			func(_ *testing.T, f *judgeFixture) { f.code.Head = "code-2" },
			func(*judgeFixture) map[string]string {
				return map[string]string{`code: HEAD moved from "code-1" to "code-2"`: ""}
			},
		},
	}
	for _, tt := range pathTests {
		t.Run("ChangePath_"+tt.name, func(t *testing.T) {
			t.Parallel()
			f := newJudgeFixture(t)
			tt.before(t, f)
			snapshot, err := TakeJudgeSnapshot(f.deps, f.scratch)
			if err != nil {
				t.Fatalf("TakeJudgeSnapshot() = _, %v; want nil error", err)
			}
			tt.after(t, f)

			changes, err := snapshot.Changes(f.deps)
			if err != nil {
				t.Fatalf("Changes() = _, %v; want nil error", err)
			}
			got := map[string]string{}
			for _, change := range changes {
				got[change.Text] = change.Path
			}
			if want := tt.want(f); !maps.Equal(got, want) {
				t.Errorf("Changes() texts and paths = %q; want %q", got, want)
			}
		})
	}

	t.Run("the record keeps a copy of each untracked file and a gone snapshot reads found false", func(t *testing.T) {
		t.Parallel()
		f := newJudgeFixture(t)
		if _, found, err := ReadJudgeSnapshot(f.deps); err != nil || found {
			t.Fatalf("ReadJudgeSnapshot() before any snapshot = _, %v, %v; want found false", found, err)
		}

		filekit.WriteIn(t, f.code.Root, "u.txt", "kept")
		f.code.Untracked = []string{"u.txt"}
		if _, err := TakeJudgeSnapshot(f.deps, f.scratch); err != nil {
			t.Fatalf("TakeJudgeSnapshot() = _, %v; want nil error", err)
		}
		copied, err := os.ReadFile(filepath.Join(f.deps.JudgeSnapshotDir, "untracked", "code", "u.txt"))
		if err != nil || string(copied) != "kept" {
			t.Errorf("the untracked copy = %q, %v; want %q", copied, err, "kept")
		}
		snapshot, found, err := ReadJudgeSnapshot(f.deps)
		if err != nil || !found || snapshot.ScratchDir != f.scratch || snapshot.Code.Head != "code-1" {
			t.Errorf("ReadJudgeSnapshot() = %+v, %v, %v; want the snapshot just taken", snapshot, found, err)
		}

		if err := os.RemoveAll(f.deps.JudgeSnapshotDir); err != nil {
			t.Fatal(err)
		}
		if _, found, err := ReadJudgeSnapshot(f.deps); err != nil || found {
			t.Errorf("ReadJudgeSnapshot() after the directory is gone = _, %v, %v; want found false", found, err)
		}
	})

	t.Run("a new snapshot replaces the record and its copies", func(t *testing.T) {
		t.Parallel()
		f := newJudgeFixture(t)
		filekit.WriteIn(t, f.code.Root, "old.txt", "old")
		f.code.Untracked = []string{"old.txt"}
		if _, err := TakeJudgeSnapshot(f.deps, f.scratch); err != nil {
			t.Fatalf("TakeJudgeSnapshot() = _, %v; want nil error", err)
		}

		f.code.Untracked = nil
		if _, err := TakeJudgeSnapshot(f.deps, f.scratch); err != nil {
			t.Fatalf("second TakeJudgeSnapshot() = _, %v; want nil error", err)
		}

		snapshot, found, err := ReadJudgeSnapshot(f.deps)
		if err != nil || !found || len(snapshot.Code.Untracked) != 0 {
			t.Errorf("ReadJudgeSnapshot() = %+v, %v, %v; want the new snapshot with no untracked path", snapshot, found, err)
		}
		if _, err := os.Stat(filepath.Join(f.deps.JudgeSnapshotDir, "untracked", "code", "old.txt")); !os.IsNotExist(err) {
			t.Errorf("stat of the earlier copy = %v; want it gone", err)
		}
	})

	t.Run("a snapshot that fails partway leaves the earlier record readable", func(t *testing.T) {
		t.Parallel()
		f := newJudgeFixture(t)
		if _, err := TakeJudgeSnapshot(f.deps, f.scratch); err != nil {
			t.Fatalf("TakeJudgeSnapshot() = _, %v; want nil error", err)
		}

		if err := os.Mkdir(filepath.Join(f.code.Root, "unreadable"), 0o755); err != nil {
			t.Fatal(err)
		}
		f.code.Untracked = []string{"unreadable"}
		if _, err := TakeJudgeSnapshot(f.deps, f.scratch); err == nil {
			t.Fatal("TakeJudgeSnapshot() over a path that is no file = _, nil; want an error")
		}

		if _, found, err := ReadJudgeSnapshot(f.deps); err != nil || !found {
			t.Errorf("ReadJudgeSnapshot() = _, %v, %v; want the earlier snapshot still found", found, err)
		}
	})
}
