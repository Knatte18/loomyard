// teardownjob_test.go tests the wording of a teardown's failed remote steps and of a pending teardown.
// It also tests when a gone pair's pending record is dropped.

package fabriccore_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFailedTeardownSteps(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		recordsArchive = "the archive of its records"
		taskArchive    = "the archive and origin delete of its task branch"
		recordsDelete  = "the delete of its records branch on origin"
		taskDelete     = "the delete of its task branch on origin"
		removeAgain    = "run `lym fabric remove pair --remote` again"
		cleanupAgain   = "run `lym fabric cleanup --apply --remote` again"
		discardAgain   = "run the command that discarded the task branch again"
		recordsPush    = "push the archive tag with `git -C /weft push origin refs/tags/archive/pair/aaa:refs/lym/tags/archive/pair/aaa`, then "
		taskPush       = "push the archive tag with `git -C /code push origin refs/tags/archive/pair/bbb:refs/lym/code-tags/archive/pair/bbb`, then "
		line           = "the remote teardown of pair failed at "
	)
	recordsTag := &fabriccore.ArchiveTagPush{Dir: "/weft", Tag: "archive/pair/aaa", Destination: "refs/lym/tags/archive/pair/aaa", Remote: "origin"}
	taskTag := &fabriccore.ArchiveTagPush{Dir: "/code", Tag: "archive/pair/bbb", Destination: "refs/lym/code-tags/archive/pair/bbb", Remote: "origin"}
	removeJob := fabriccore.TeardownJob{Kind: fabriccore.TeardownKindRemove, Slug: "pair"}
	cleanupJob := fabriccore.TeardownJob{Kind: fabriccore.TeardownKindCleanup, Slug: "pair"}
	discardJob := fabriccore.TeardownJob{Kind: fabriccore.TeardownKindDiscard, Slug: "pair"}
	archiveFailure := fabriccore.TeardownOutcome{ArchiveError: "tag push refused"}
	weftDeleteFailure := fabriccore.TeardownOutcome{WeftRemoteError: "lease lost"}

	tests := []struct {
		name string
		job  fabriccore.TeardownJob
		out  fabriccore.TeardownOutcome
		push *fabriccore.ArchiveTagPush
		want []fabriccore.TeardownStepFailure
		// wantLine and wantWayForwards are empty when the job has no failed step.
		wantLine        string
		wantWayForwards string
	}{
		{
			"RemoveArchiveFailureWithHandPush", removeJob, archiveFailure, recordsTag,
			[]fabriccore.TeardownStepFailure{{recordsArchive, "tag push refused", recordsPush + removeAgain}},
			line + recordsArchive + ": tag push refused; way forward: " + recordsPush + removeAgain,
			recordsPush + removeAgain,
		},
		{
			"RemoveArchiveFailureWithoutHandPush", removeJob, archiveFailure, nil,
			[]fabriccore.TeardownStepFailure{{recordsArchive, "tag push refused", removeAgain}},
			line + recordsArchive + ": tag push refused; way forward: " + removeAgain,
			removeAgain,
		},
		{
			"RecordsRepositoryLookupFailureNamesNoHandPush", removeJob,
			fabriccore.TeardownOutcome{ArchiveError: "no records repository", RecordsRootError: "no records repository"}, recordsTag,
			[]fabriccore.TeardownStepFailure{{"the lookup of its records repository", "no records repository", removeAgain}},
			line + "the lookup of its records repository: no records repository; way forward: " + removeAgain,
			removeAgain,
		},
		{
			"DiscardFailureWithHandPush", discardJob, archiveFailure, taskTag,
			[]fabriccore.TeardownStepFailure{{taskArchive, "tag push refused", taskPush + discardAgain}},
			line + taskArchive + ": tag push refused; way forward: " + taskPush + discardAgain,
			taskPush + discardAgain,
		},
		{
			"CleanupWeftDeleteFailure", cleanupJob, weftDeleteFailure, nil,
			[]fabriccore.TeardownStepFailure{{recordsDelete, "lease lost", cleanupAgain}},
			line + recordsDelete + ": lease lost; way forward: " + cleanupAgain,
			cleanupAgain,
		},
		{
			"WeftAndTaskDeleteFailuresShareOneNoticeAndOneWayForward", removeJob,
			fabriccore.TeardownOutcome{WeftRemoteError: "lease lost", TaskKept: "ls-remote refused", TaskFailed: true}, nil,
			[]fabriccore.TeardownStepFailure{{recordsDelete, "lease lost", removeAgain}, {taskDelete, "ls-remote refused", removeAgain}},
			line + recordsDelete + ": lease lost; way forward: " + removeAgain + "; and at " + taskDelete + ": ls-remote refused; way forward: " + removeAgain,
			removeAgain,
		},
		{
			"RemoveTaskDiscardFailureNamesTheJobsRerun",
			fabriccore.TeardownJob{Kind: fabriccore.TeardownKindRemove, Slug: "pair", Rerun: "lym batten cancel pair --remove"},
			fabriccore.TeardownOutcome{TaskDiscardError: "tag push refused"}, nil,
			[]fabriccore.TeardownStepFailure{{"the discard of its task branch", "tag push refused", "run `lym batten cancel pair --remove` again"}},
			line + "the discard of its task branch: tag push refused; way forward: run `lym batten cancel pair --remove` again",
			"run `lym batten cancel pair --remove` again",
		},
		{"TaskBranchKeptIsNoFailure", removeJob, fabriccore.TeardownOutcome{TaskKept: "3 commit(s) not landed"}, nil, nil, "", ""},
		{"CleanOutcome", removeJob, fabriccore.TeardownOutcome{}, nil, nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := fabriccore.FailedTeardownSteps(tt.job, tt.out, tt.push)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("FailedTeardownSteps() = %q; want %q", got, tt.want)
			}
			if len(got) == 0 {
				return
			}
			if line := fabriccore.TeardownNotice(tt.job.Slug, got); line != tt.wantLine {
				t.Errorf("TeardownNotice() = %q; want %q", line, tt.wantLine)
			}
			if ways := fabriccore.TeardownWayForwards(got); ways != tt.wantWayForwards {
				t.Errorf("TeardownWayForwards() = %q; want %q", ways, tt.wantWayForwards)
			}
		})
	}
}

func TestSettleGonePair(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	facts := func(change func(*fabriccore.SettleFacts)) fabriccore.SettleFacts {
		f := fabriccore.SettleFacts{Slug: "pair", TaskPath: "/hub/pair", RecordPath: "/hub/pair.pending.json", RecordPresent: true}
		if change != nil {
			change(&f)
		}
		return f
	}
	const readRecord, readPair = "read settle_record", "read settle"
	push, clear := "seam_call "+fabriccore.SeamOwedTagPushes, "pending_clear /hub/pair.pending.json"
	settled := fabriclayout.RemoveResult{Slug: "pair", Steps: []string{fabriclayout.RemoveStepPendingTeardown}}
	stray := settled
	stray.StrayPath = "/hub/pair"

	tests := []struct {
		name      string
		facts     fabriccore.SettleFacts
		failPush  bool
		wantTrace []string
		// want is the zero result when the record is not dropped.
		want fabriclayout.RemoveResult
	}{
		{name: "NoRecordTakesNoLock", facts: facts(func(f *fabriccore.SettleFacts) { f.RecordPresent = false }), wantTrace: []string{readRecord}},
		{name: "APartLeftKeepsTheRecord", facts: facts(func(f *fabriccore.SettleFacts) { f.Pair.TaskBranch = true }), wantTrace: []string{readRecord, readPair}},
		{name: "APairOriginHoldsKeepsTheRecord", facts: facts(func(f *fabriccore.SettleFacts) { f.OnOrigin = "pair" }), wantTrace: []string{readRecord, readPair}},
		{name: "AGonePairPushesTheOwedTagsThenClears", facts: facts(nil), wantTrace: []string{readRecord, readPair, push, clear}, want: settled},
		{name: "AStrayPathIsReported", facts: facts(func(f *fabriccore.SettleFacts) { f.Pair.StrayPath = true }), wantTrace: []string{readRecord, readPair, push, clear}, want: stray},
		{name: "AFailedPushClearsNothing", facts: facts(nil), failPush: true, wantTrace: []string{readRecord, readPair, push}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var snapshot fabriccore.Snapshot
			var trace []string
			for range 5 {
				answer := fabriccore.SettleGonePair(snapshot)
				if answer.Phase == "" && len(answer.Actions) == 0 {
					break
				}
				for _, field := range answer.Read {
					trace = append(trace, "read "+string(field))
					snapshot.Settle = tt.facts
					snapshot.Phases = append(snapshot.Phases, answer.Phase)
				}
				for _, action := range answer.Actions {
					trace = append(trace, strings.TrimSpace(string(action.Kind)+" "+action.Seam+action.Path))
					outcome := fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone}
					if tt.failPush && action.Kind == fabriccore.ActionSeamCall {
						outcome.Class = fabriccore.OutcomeFailed
					}
					snapshot.Outcomes = append(snapshot.Outcomes, outcome)
					if outcome.Class != fabriccore.OutcomeDone {
						break
					}
				}
			}
			if !slices.Equal(trace, tt.wantTrace) {
				t.Errorf("SettleGonePair() walk = %q; want %q", trace, tt.wantTrace)
			}
			got, dropped := fabriccore.SettleResult(snapshot)
			if dropped != (tt.want.Slug != "") || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("SettleResult() = %+v, %v; want %+v", got, dropped, tt.want)
			}
		})
	}
}

func TestPendingWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	push := &fabriccore.ArchiveTagPush{Dir: "/code", Tag: "archive/tipped/bbb", Destination: "refs/tags/archive/tipped/bbb", Remote: "origin"}
	tests := []struct {
		name   string
		record fabriclayout.PendingTeardown
		push   *fabriccore.ArchiveTagPush
		want   string
	}{
		{"Removal", fabriclayout.PendingTeardown{Slug: "ended", Kind: "remove"}, nil, "run `lym fabric remove ended --remote` again"},
		{"RemovalNamingItsCommand", fabriclayout.PendingTeardown{Slug: "cancelled", Kind: "remove", Rerun: "lym batten cancel cancelled --remove"}, nil,
			"run `lym batten cancel cancelled --remove` again"},
		{"Discard", fabriclayout.PendingTeardown{Slug: "discarded", Kind: "discard"}, nil, "run the command that discarded the task branch again"},
		{"DiscardWithHandPush", fabriclayout.PendingTeardown{Slug: "tipped", Kind: "discard"}, push,
			"push the archive tag with `git -C /code push origin refs/tags/archive/tipped/bbb:refs/tags/archive/tipped/bbb`, then run the command that discarded the task branch again"},
		{"UnknownKind", fabriclayout.PendingTeardown{Slug: "odd", Kind: "future"}, push,
			"run `lym fabric remove odd --remote` again, `lym fabric cleanup --apply --remote` when a cleanup sweep started it, or the command that discarded the task branch when a discard started it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.PendingWayForward(tt.record, tt.push); got != tt.want {
				t.Errorf("PendingWayForward() = %q; want %q", got, tt.want)
			}
		})
	}
}
