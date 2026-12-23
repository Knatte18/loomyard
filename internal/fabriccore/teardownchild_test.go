// teardownchild_test.go tests the rules of a teardown child's remote steps and of what they report.

package fabriccore_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The tips the teardown rows name, and the archive tags of the slug "pair" at them.
const (
	localTip   = "aaaaaaaaaaaa"
	originTip  = "bbbbbbbbbbbb"
	taskTip    = "cccccccccccc"
	earlierTip = "dddddddddddd"
	localTag   = "archive/pair/" + localTip
	originTag  = "archive/pair/" + originTip
	earlierTag = "archive/pair/" + earlierTip
)

// walkTeardown drives rule over the facts of hub and returns one line per read and per action,
// and the outcomes of the actions.
// Each field the rule asks for is read from those facts.
// An action named in fails ends its list failed, and a read of readFails is a transport failure.
func walkTeardown(t *testing.T, rule fabriccore.Rule, hub fabriccore.TeardownFacts, fails []string, readFails fabriccore.Field) ([]string, []fabriccore.Outcome) {
	t.Helper()

	var snapshot fabriccore.Snapshot
	var trace []string
	for range 30 {
		answer := rule(snapshot)
		switch {
		case answer.Phase != "":
			for _, field := range answer.Read {
				trace = append(trace, "read "+string(field))
				if field == readFails {
					snapshot.ReadFailures = append(snapshot.ReadFailures, fabriccore.ReadFailure{Field: field, Detail: "unreachable"})
					continue
				}
				readTeardownField(&snapshot.Teardown, hub, field)
				if !slices.Contains(snapshot.Phases, answer.Phase) {
					snapshot.Phases = append(snapshot.Phases, answer.Phase)
				}
			}
		case len(answer.Actions) > 0:
			for _, action := range answer.Actions {
				line := strings.Join(strings.Fields(fmt.Sprintf("%s %s %s%s %s%s %s", action.Kind, action.Store, action.Ref, action.Refspec, action.SHA, action.Expect, action.Seam)), " ")
				trace = append(trace, line)
				outcome := fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone}
				if slices.Contains(fails, line) {
					outcome.Class = fabriccore.OutcomeFailed
				}
				snapshot.Outcomes = append(snapshot.Outcomes, outcome)
				if outcome.Class != fabriccore.OutcomeDone {
					break
				}
			}
		default:
			return trace, snapshot.Outcomes
		}
	}
	t.Fatalf("the rule did not end; trace %q", trace)
	return nil, nil
}

// readTeardownField copies what the field names from hub into facts, as fabric's reader fills it.
func readTeardownField(facts *fabriccore.TeardownFacts, hub fabriccore.TeardownFacts, field fabriccore.Field) {
	switch field {
	case fabriccore.FieldLocalRefs:
		facts.Job, facts.OriginRemote = hub.Job, hub.OriginRemote
		facts.Records = fabriccore.TeardownSide{HasOrigin: hub.Records.HasOrigin, LocalTags: hub.Records.LocalTags}
		facts.Code = fabriccore.TeardownSide{HasOrigin: hub.Code.HasOrigin, LocalTags: hub.Code.LocalTags}
	case fabriccore.FieldArchiveTags:
		switch store, _ := facts.TagsToList(); store {
		case fabriccore.StoreRecords:
			facts.Records.OriginTags, facts.Records.OriginTagsRead = hub.Records.OriginTags, true
		case fabriccore.StoreCode:
			facts.Code.OriginTags, facts.Code.OriginTagsRead = hub.Code.OriginTags, true
		}
	case fabriccore.FieldTeardownOrigin:
		if facts.Job.Kind != fabriccore.TeardownKindDiscard && facts.Records.HasOrigin && !facts.Records.TipRead {
			facts.Records.Tip, facts.Records.OriginTip, facts.Records.OriginHoldsTip = hub.Records.Tip, hub.Records.OriginTip, hub.Records.OriginHoldsTip
			facts.Records.TipRead = true
		} else {
			facts.Code.OriginTip, facts.Code.TipError, facts.Code.TipRead = hub.Code.OriginTip, hub.Code.TipError, true
		}
	case fabriccore.FieldTeardownAncestry:
		facts.Records.OriginBehind, facts.Records.BehindRead = hub.Records.OriginBehind, true
	}
}

func TestTeardownChild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	remove := fabriccore.TeardownJob{Kind: fabriccore.TeardownKindRemove, Slug: "pair", WeftBranch: "pair-weft", WeftTip: localTip, WarpBranch: "pair"}
	with := func(job fabriccore.TeardownJob, change func(*fabriccore.TeardownJob)) fabriccore.TeardownJob {
		change(&job)
		return job
	}
	bothDeletes := with(remove, func(j *fabriccore.TeardownJob) { j.DeleteWeftOnOrigin, j.DeleteTaskOnOrigin = true, true })
	weftDelete := with(remove, func(j *fabriccore.TeardownJob) { j.DeleteWeftOnOrigin = true })
	cleanup := with(weftDelete, func(j *fabriccore.TeardownJob) { j.Kind = fabriccore.TeardownKindCleanup })
	originOnly := with(cleanup, func(j *fabriccore.TeardownJob) { j.WeftTip, j.OriginOnlyTip = "", localTip })
	discard := fabriccore.TeardownJob{Kind: fabriccore.TeardownKindDiscard, Slug: "pair", WarpBranch: "pair", TaskTip: taskTip}

	records := func(originSide string) fabriccore.TeardownSide {
		return fabriccore.TeardownSide{HasOrigin: true, Tip: localTip, OriginTip: originSide}
	}
	code := fabriccore.TeardownSide{HasOrigin: true, OriginTip: taskTip}
	hub := func(job fabriccore.TeardownJob, recordsSide, codeSide fabriccore.TeardownSide) fabriccore.TeardownFacts {
		return fabriccore.TeardownFacts{Job: job, OriginRemote: "origin", Records: recordsSide, Code: codeSide}
	}
	tagged := func(tag, tip string) []string {
		return []string{"tag records " + tag + " " + tip, "tag_push records " + tag + " " + tip}
	}
	deleteRecords := func(expect string) string { return "ref_delete records pair-weft " + expect }

	const (
		readLocal    = "read local_refs"
		readTags     = "read archive_tags"
		readOrigin   = "read teardown_origin"
		readAncestry = "read teardown_ancestry"
		pushBranch   = "push records " + localTip + ":refs/heads/pair-weft"
		deleteTask   = "ref_delete code pair " + taskTip
		pushEarlier  = "tag_push records " + earlierTag
		seam         = "seam_call discard_origin"
	)
	trace := func(parts ...any) []string {
		var lines []string
		for _, part := range parts {
			switch p := part.(type) {
			case string:
				lines = append(lines, p)
			case []string:
				lines = append(lines, p...)
			}
		}
		return lines
	}
	leftover := records(localTip)
	leftover.LocalTags = []string{localTag, earlierTag}
	ownOnly := records(localTip)
	ownOnly.LocalTags = []string{localTag}
	heldOnOrigin := leftover
	heldOnOrigin.OriginTags = map[string]string{earlierTag: earlierTip}
	ahead := records(originTip)
	ahead.OriginHoldsTip = true
	behind := records(originTip)
	behind.OriginBehind = true
	codeLeftover := code
	codeLeftover.LocalTags = []string{earlierTag}
	// A discard's code store also holds the tag of the task tip the discard itself archives.
	discardLeftover := code
	discardLeftover.LocalTags = []string{"archive/pair/" + taskTip, earlierTag}
	byAncestry := with(bothDeletes, func(j *fabriccore.TeardownJob) { j.ParentBranch, j.LandsByAncestry = "base", true })

	tests := []struct {
		name      string
		rule      fabriccore.Rule
		hub       fabriccore.TeardownFacts
		fails     []string
		readFails fabriccore.Field
		want      []string
		// wantAction, when set, is an action the walk answers, whole with the gate fields its line leaves out.
		wantAction *fabriccore.Action
	}{
		{name: "ALeftoverTagAnEarlierTeardownLeftIsPushedBeforeAnyDeleteOnOrigin", hub: hub(weftDelete, leftover, code),
			want: trace(readLocal, readTags, pushEarlier, readOrigin, tagged(localTag, localTip), deleteRecords(localTip))},
		{name: "ATagOriginHoldsIsNotPushedAgain", hub: hub(remove, heldOnOrigin, code),
			want: trace(readLocal, readTags, readOrigin, tagged(localTag, localTip))},
		{name: "TheOwnTipsTagIsNoOwedTagAndReadsNoOrigin", hub: hub(remove, ownOnly, code),
			want: trace(readLocal, readOrigin, tagged(localTag, localTip))},
		{name: "AFailedOwedPushEndsWithNoDelete", hub: hub(bothDeletes, leftover, code), fails: []string{pushEarlier},
			want: trace(readLocal, readTags, pushEarlier)},
		{name: "UnreadableOriginTagsEndWithNoDelete", hub: hub(bothDeletes, leftover, code), readFails: fabriccore.FieldArchiveTags,
			want: trace(readLocal, readTags)},
		{name: "AnUnreadableRecordsSideEndsWithNoDelete", hub: hub(bothDeletes, records(localTip), code), readFails: fabriccore.FieldTeardownOrigin,
			want: trace(readLocal, readOrigin)},
		{name: "OwedPushesAloneEndOnUnreadableOriginTags", rule: fabriccore.OwedTagPushes, hub: hub(bothDeletes, leftover, code), readFails: fabriccore.FieldArchiveTags,
			want: trace(readLocal, readTags)},
		{name: "OwedPushesAloneReadBothStoresAndStop", rule: fabriccore.OwedTagPushes, hub: hub(bothDeletes, leftover, codeLeftover),
			want: trace(readLocal, readTags, pushEarlier, readTags, "tag_push code "+earlierTag)},
		{name: "NoOriginAnywhereSkipsEverything", hub: hub(bothDeletes, fabriccore.TeardownSide{LocalTags: []string{earlierTag}}, fabriccore.TeardownSide{}),
			want: trace(readLocal)},
		{name: "OriginWithoutTheBranchIsPushedThenDeletedUnderALeaseOnThePushedTip", hub: hub(weftDelete, records(""), code),
			want: trace(readLocal, readOrigin, pushBranch, tagged(localTag, localTip), deleteRecords(localTip))},
		{name: "ALandedBranchPushAsksNoAncestry", hub: hub(weftDelete, records(originTip), code),
			want: trace(readLocal, readOrigin, pushBranch, tagged(localTag, localTip), deleteRecords(localTip))},
		{name: "ARefusedBranchPushStillTagsAndADivergedOriginTipGetsATagOfItsOwn", hub: hub(weftDelete, records(originTip), code), fails: []string{pushBranch},
			want: trace(readLocal, readOrigin, pushBranch, readAncestry, tagged(localTag, localTip), tagged(originTag, originTip), deleteRecords(originTip))},
		{name: "ARefusedPushToAnOriginWithoutTheBranchDeletesNothing", hub: hub(weftDelete, records(""), code), fails: []string{pushBranch},
			want: trace(readLocal, readOrigin, pushBranch, tagged(localTag, localTip))},
		{name: "AnAheadOriginTipGetsATagAndNoBranchIsPushed", hub: hub(weftDelete, ahead, code),
			want: trace(readLocal, readOrigin, readAncestry, tagged(localTag, localTip), tagged(originTag, originTip), deleteRecords(originTip))},
		{name: "ACleanupPushesNothingAndAsksTheBehindAncestryAtOnce", hub: hub(cleanup, behind, code),
			want: trace(readLocal, readOrigin, readAncestry, tagged(localTag, localTip), deleteRecords(originTip))},
		{name: "ABranchOnlyOriginHoldsIsTaggedAndDeletedAtTheListedTip", hub: hub(originOnly, records(localTip), code),
			want: trace(readLocal, readOrigin, tagged(localTag, localTip), deleteRecords(localTip))},
		{name: "ABranchOnlyOriginHoldsThatMovedIsNeitherTaggedNorDeleted", hub: hub(originOnly, fabriccore.TeardownSide{HasOrigin: true, Tip: originTip, OriginTip: originTip}, code),
			want: trace(readLocal, readOrigin)},
		{name: "AFailedTagEndsBeforeAnyDelete", hub: hub(bothDeletes, records(localTip), code), fails: []string{"tag records " + localTag + " " + localTip},
			want: trace(readLocal, readOrigin, "tag records "+localTag+" "+localTip)},
		{name: "AFailedTagPushEndsBeforeAnyDelete", hub: hub(bothDeletes, records(localTip), code), fails: []string{"tag_push records " + localTag + " " + localTip},
			want: trace(readLocal, readOrigin, tagged(localTag, localTip))},
		{name: "BothVerdictsDeleteTheRecordsBranchAndThenTheTaskBranch", hub: hub(bothDeletes, records(localTip), code),
			want: trace(readLocal, readOrigin, tagged(localTag, localTip), deleteRecords(localTip), readOrigin, deleteTask)},
		{name: "WithoutTheVerdictsNothingIsDeleted", hub: hub(remove, records(localTip), code),
			want: trace(readLocal, readOrigin, tagged(localTag, localTip))},
		{name: "ARecordsStoreWithNoOriginStillDeletesTheTaskBranch", hub: hub(bothDeletes, fabriccore.TeardownSide{}, code),
			want: trace(readLocal, readOrigin, deleteTask)},
		{name: "ATaskBranchThatLandsByAncestryIsDeletedOnOriginComparedWithNoParent", hub: hub(byAncestry, fabriccore.TeardownSide{}, code),
			want: trace(readLocal, readOrigin, deleteTask),
			wantAction: &fabriccore.Action{Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreCode, Origin: true, Ref: "pair",
				Expect: taskTip, Owner: fabriccore.OwnedPairCode, Parent: "base", Dirt: fabriccore.DirtyUnlandedRemoteTip}},
		{name: "ARecordsBranchThatIsNowhereStillDeletesTheTaskBranch", hub: hub(bothDeletes, fabriccore.TeardownSide{HasOrigin: true}, code),
			want: trace(readLocal, readOrigin, readOrigin, deleteTask)},
		{name: "ACodeStoreWithNoOriginDeletesNoTaskBranch", hub: hub(bothDeletes, records(localTip), fabriccore.TeardownSide{}),
			want: trace(readLocal, readOrigin, tagged(localTag, localTip), deleteRecords(localTip))},
		{name: "AnOriginLackingTheTaskBranchDeletesNone", hub: hub(bothDeletes, fabriccore.TeardownSide{}, fabriccore.TeardownSide{HasOrigin: true}),
			want: trace(readLocal, readOrigin)},
		{name: "AFailedTaskTipLookupDeletesNoTaskBranch", hub: hub(bothDeletes, fabriccore.TeardownSide{}, fabriccore.TeardownSide{HasOrigin: true, OriginTip: taskTip, TipError: "lookup refused"}),
			want: trace(readLocal, readOrigin)},
		{name: "ADiscardPushesTheOwedTagsAndThenCallsItsSeam", hub: hub(discard, fabriccore.TeardownSide{}, discardLeftover),
			want: trace(readLocal, readTags, "tag_push code "+earlierTag, seam)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rule := tt.rule
			if rule == nil {
				rule = fabriccore.TeardownChild
			}
			got, outcomes := walkTeardown(t, rule, tt.hub, tt.fails, tt.readFails)
			if !slices.Equal(got, tt.want) {
				t.Errorf("TeardownChild() walk = %q; want %q", got, tt.want)
			}
			if tt.wantAction != nil && !slices.ContainsFunc(outcomes, func(outcome fabriccore.Outcome) bool {
				return reflect.DeepEqual(outcome.Action, *tt.wantAction)
			}) {
				t.Errorf("TeardownChild() answered no action %+v; outcomes %+v", *tt.wantAction, outcomes)
			}
		})
	}
}

func TestTeardownResult(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	job := fabriccore.TeardownJob{Kind: fabriccore.TeardownKindRemove, Slug: "pair", WeftBranch: "pair-weft", WeftTip: localTip}
	originOnly := job
	originOnly.WeftTip = ""
	moved := originOnly
	moved.DeleteWeftOnOrigin, moved.OriginOnlyTip = true, originTip
	records := fabriccore.TeardownSide{HasOrigin: true, Tip: localTip, OriginTip: localTip, TipRead: true}
	snapshot := func(job fabriccore.TeardownJob, recordsSide, codeSide fabriccore.TeardownSide, outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		return fabriccore.Snapshot{
			Teardown: fabriccore.TeardownFacts{Job: job, OriginRemote: "origin", Records: recordsSide, Code: codeSide},
			Outcomes: outcomes,
		}
	}
	done := func(kind fabriccore.ActionKind, tag, tip string) fabriccore.Outcome {
		return fabriccore.Outcome{Action: fabriccore.Action{Kind: kind, Store: fabriccore.StoreRecords, Ref: tag, SHA: tip}, Class: fabriccore.OutcomeDone}
	}
	failed := func(kind fabriccore.ActionKind, tip, detail string) fabriccore.Outcome {
		return fabriccore.Outcome{Action: fabriccore.Action{Kind: kind, SHA: tip}, Class: fabriccore.OutcomeFailed, Detail: detail}
	}
	tagPushed := done(fabriccore.ActionTagPush, localTag, localTip)
	unreadable := snapshot(job, fabriccore.TeardownSide{HasOrigin: true}, fabriccore.TeardownSide{})
	unreadable.ReadFailures = []fabriccore.ReadFailure{{Field: fabriccore.FieldTeardownOrigin,
		Detail: `push archive tag "` + localTag + `" to "origin": read the tip of weft branch "pair-weft" there: unreachable`}}

	const keptReason = "3 commit(s) reachable from no other ref"
	// deleted is the outcome of the delete on origin of store's branch that reached its repository and produced produced.
	deleted := func(store fabriccore.Store, branch, detail string, produced fabriccore.Produced) fabriccore.Outcome {
		produced.Reached = true
		outcome := fabriccore.Outcome{Action: fabriccore.Action{Kind: fabriccore.ActionRefDelete, Store: store, Origin: true, Ref: branch}, Class: fabriccore.OutcomeDone, Produced: produced}
		if detail != "" {
			outcome.Class, outcome.Detail = fabriccore.OutcomeFailed, detail
		}
		return outcome
	}
	tests := []struct {
		name     string
		snapshot fabriccore.Snapshot
		want     fabriccore.TeardownOutcome
	}{
		{"AFailedOwedPushIsTheArchiveError", snapshot(job, records, fabriccore.TeardownSide{}, failed(fabriccore.ActionTagPush, "", "owed refused")),
			fabriccore.TeardownOutcome{ArchiveError: "owed refused"}},
		{"AFailedTagIsTheArchiveError", snapshot(job, records, fabriccore.TeardownSide{}, failed(fabriccore.ActionTag, localTip, "clash")),
			fabriccore.TeardownOutcome{ArchiveError: "clash"}},
		{"AFailedTagPushReportsNoTag", snapshot(job, records, fabriccore.TeardownSide{}, tagPushed, failed(fabriccore.ActionTagPush, originTip, "push refused")),
			fabriccore.TeardownOutcome{ArchiveError: "push refused"}},
		{"AnUnreadableRecordsSideIsTheArchiveErrorInItsReadsText", unreadable,
			fabriccore.TeardownOutcome{ArchiveError: `push archive tag "` + localTag + `" to "origin": read the tip of weft branch "pair-weft" there: unreachable`}},
		{"ARefusedBranchPushIsNoError", snapshot(job, records, fabriccore.TeardownSide{}, failed(fabriccore.ActionPush, "", "refused"), tagPushed),
			fabriccore.TeardownOutcome{LocalTag: localTag}},
		{"TheTagsAreTheTipTagsAndNoOwedOne",
			snapshot(job, records, fabriccore.TeardownSide{}, done(fabriccore.ActionTagPush, earlierTag, ""), tagPushed, done(fabriccore.ActionTagPush, originTag, originTip)),
			fabriccore.TeardownOutcome{LocalTag: localTag, OriginTag: originTag}},
		{"TheDeletesOnOriginAreReported",
			snapshot(job, fabriccore.TeardownSide{}, fabriccore.TeardownSide{},
				deleted(fabriccore.StoreRecords, "pair-weft", "", fabriccore.Produced{Deleted: true}),
				deleted(fabriccore.StoreCode, "pair", "unreachable", fabriccore.Produced{})),
			fabriccore.TeardownOutcome{WeftRemoteDeleted: true, TaskKept: "delete task branch pair on origin: unreachable", TaskFailed: true}},
		{"ARefusalOfEitherDeleteIsReportedAndTheTasksByteForByte",
			snapshot(job, records, fabriccore.TeardownSide{}, tagPushed,
				deleted(fabriccore.StoreRecords, "pair-weft", "refused", fabriccore.Produced{Refusal: "no"}),
				deleted(fabriccore.StoreCode, "pair", "refused", fabriccore.Produced{Refusal: keptReason})),
			fabriccore.TeardownOutcome{LocalTag: localTag, WeftRemoteError: `gate refused remote deletion of "pair-weft": no`, TaskKept: keptReason}},
		{"ALostLeaseKeepsEitherBranchWithNoFailure",
			snapshot(job, fabriccore.TeardownSide{}, fabriccore.TeardownSide{},
				deleted(fabriccore.StoreRecords, "pair-weft", "lease", fabriccore.Produced{LeaseLost: true}),
				deleted(fabriccore.StoreCode, "pair", "lease", fabriccore.Produced{LeaseLost: true})),
			fabriccore.TeardownOutcome{
				WeftRemoteKeptReason: `kept: origin's weft branch "pair-weft" moved during the removal, so it is another process's live branch`,
				TaskKept:             "delete task branch pair on origin: lease"}},
		{"ALostRecordsRepositoryKeepsTheTags",
			snapshot(job, records, fabriccore.TeardownSide{}, tagPushed, failed(fabriccore.ActionRefDelete, "", "resolve weft repo root: gone")),
			fabriccore.TeardownOutcome{ArchiveError: "resolve weft repo root: gone", RecordsRootError: "resolve weft repo root: gone", LocalTag: localTag}},
		{"AFailedTaskTipLookupKeepsTheBranchAndIsNoArchiveError", snapshot(job, records, fabriccore.TeardownSide{TipError: "lookup refused"}, tagPushed),
			fabriccore.TeardownOutcome{LocalTag: localTag, TaskKept: "lookup refused", TaskFailed: true}},
		{"ABranchOnlyOriginHoldsIsNotedAsKept", snapshot(originOnly, records, fabriccore.TeardownSide{}, tagPushed),
			fabriccore.TeardownOutcome{LocalTag: localTag, KeptOnOrigin: `the sibling branch "pair-weft" exists only on "origin" and was kept; pass --remote to delete it`}},
		{"ABranchOnlyOriginHoldsThatMovedIsReportedAsKept", snapshot(moved, records, fabriccore.TeardownSide{}),
			fabriccore.TeardownOutcome{WeftRemoteKeptReason: `kept: origin's weft branch "pair-weft" moved since the sweep listed it, so it is another process's live branch`}},
		{"ARecordsStoreWithNoOriginReportsNothingArchived", snapshot(job, fabriccore.TeardownSide{OriginError: "no such remote"}, fabriccore.TeardownSide{}),
			fabriccore.TeardownOutcome{}},
		{"AFailedDiscardCallIsTheArchiveError",
			snapshot(fabriccore.TeardownJob{Kind: fabriccore.TeardownKindDiscard}, fabriccore.TeardownSide{}, fabriccore.TeardownSide{}, failed(fabriccore.ActionSeamCall, "", "discard refused")),
			fabriccore.TeardownOutcome{ArchiveError: "discard refused"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := fabriccore.TeardownResult(tt.snapshot); got != tt.want {
				t.Errorf("TeardownResult() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
