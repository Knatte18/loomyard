// removal_test.go tests the rules of removing a pair: its refusals, its action list, its job and its result.

package fabriccore_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRefuseRemoval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	whole := fabriccore.PairFacts{TaskWorktree: true, SiblingWorktree: true, TaskBranch: true, SiblingBranch: true, WarpBranch: "pair"}
	facts := func(change func(*fabriccore.RemoveFacts)) fabriccore.RemoveFacts {
		f := fabriccore.RemoveFacts{Slug: "pair", PrimeName: "prime", TaskPath: "/hub/pair", Pair: whole}
		if change != nil {
			change(&f)
		}
		return f
	}

	const (
		readPair      = "read pair"
		readOrigin    = "read pair_origin"
		readOwnOrigin = "read pair_own_origin"
		readDirt      = "read remove_dirtiness"
		readMerge     = "read pair_merge"
		notFound      = `nothing of "pair" remains`
		merge         = `a merge is in progress; run "lym fabric merge --continue" or "lym fabric merge --abort" first`
		mergeInHolder = `a merge of this pair's branch is in progress in the pair "holder"; run "lym fabric merge --continue" or "lym fabric merge --abort" in that pair's worktree first`
	)
	tests := []struct {
		name string
		// hub holds what the reads find;
		// originErr fails the origin read.
		hub       fabriccore.RemoveFacts
		originErr string
		wantReads []string
		want      *fabriccore.RemoveRefusal
	}{
		{name: "ACleanPairPasses", hub: facts(nil), wantReads: []string{readPair, readMerge, readDirt}},
		{name: "ThePrimeIsRefused", hub: facts(func(f *fabriccore.RemoveFacts) { f.PrimeName = "pair" }), wantReads: []string{readPair},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalPrime, Text: `refusing to remove "pair": it is this hub's prime worktree — the warp repository itself, not a pair; remove the whole hub directory instead if that is what you meant`}},
		{name: "NothingLeftAnywhereIsNotFound", hub: facts(func(f *fabriccore.RemoveFacts) { f.Pair = fabriccore.PairFacts{} }), wantReads: []string{readPair, readOrigin},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalNotFound, Text: notFound}},
		{name: "APairOnlyOriginHoldsPasses", hub: facts(func(f *fabriccore.RemoveFacts) { f.Pair, f.OnOrigin = fabriccore.PairFacts{}, "pair" }), wantReads: []string{readPair, readOrigin, readMerge, readDirt}},
		{name: "AnUnreadOriginRefusesWithTheReadsError", hub: facts(func(f *fabriccore.RemoveFacts) { f.Pair = fabriccore.PairFacts{} }), originErr: "unreachable", wantReads: []string{readPair, readOrigin},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalOriginUnread, Text: "unreachable"}},
		{name: "ARemoteRemovalOfABranchOwnBySuffixAsksOriginForTheOwnNames", hub: facts(func(f *fabriccore.RemoveFacts) { f.Remote, f.Pair.OwnBySuffix = true, true }),
			wantReads: []string{readPair, readOwnOrigin, readMerge, readDirt}},
		{name: "AnUnreadOwnOriginRefusesWithTheReadsError", hub: facts(func(f *fabriccore.RemoveFacts) { f.Remote, f.Pair.OwnBySuffix = true, true }), originErr: "unreachable",
			wantReads: []string{readPair, readOwnOrigin},
			want:      &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalOriginUnread, Text: "unreachable"}},
		{name: "ABlockedPairIsRefusedUnderForce", hub: facts(func(f *fabriccore.RemoveFacts) { f.Force, f.MergeBlocked = true, true }), wantReads: []string{readPair, readMerge},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalMerge, Text: merge}},
		{name: "AMergeConsumingThePairIsRefusedNamingItsHolder", hub: facts(func(f *fabriccore.RemoveFacts) { f.MergeHolder, f.TaskDirty = "holder", true }), wantReads: []string{readPair, readMerge},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalMerge, Text: mergeInHolder, MergeHolder: "holder"}},
		{name: "ADirtyTaskWorktreeIsRefused", hub: facts(func(f *fabriccore.RemoveFacts) { f.TaskDirty, f.SiblingDirtyPaths = true, []string{"a"} }), wantReads: []string{readPair, readMerge, readDirt},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalTaskDirty, Text: "worktree has uncommitted changes; use --force"}},
		{name: "ADirtySiblingNamesItsPaths", hub: facts(func(f *fabriccore.RemoveFacts) { f.SiblingDirtyPaths = []string{"a", "b"} }), wantReads: []string{readPair, readMerge, readDirt},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalSiblingDirty, Text: "weft worktree has uncommitted changes outside the record pathspec (a, b); commit or remove them, or use --force"}},
		{name: "UnsavedWorkIsRefusedByName", hub: facts(func(f *fabriccore.RemoveFacts) { f.UnsavedWork = "two commits; push them" }), wantReads: []string{readPair, readMerge, readDirt},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalUnsavedWork, Text: "the removal would lose work: two commits; push them, or use --force to discard it"}},
		{name: "UnsavedSiblingWorkIsRefusedAsTheSiblings", hub: facts(func(f *fabriccore.RemoveFacts) { f.SiblingUnsavedWork = "two commits; push them" }), wantReads: []string{readPair, readMerge, readDirt},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalSiblingUnsavedWork, Text: "the removal would lose work: two commits; push them, or use --force to discard it"}},
		{name: "ALockedTaskWorktreeIsRefused", hub: facts(func(f *fabriccore.RemoveFacts) { f.TaskLocked = true }), wantReads: []string{readPair, readMerge, readDirt},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalTaskLocked, Text: `the task worktree is locked; run "git worktree unlock /hub/pair" and run the removal again`}},
		{name: "ForceSkipsOnlyTheDirtinessReads", hub: facts(func(f *fabriccore.RemoveFacts) { f.Force, f.TaskDirty, f.UnsavedWork = true, true, "two commits" }), wantReads: []string{readPair, readMerge}},
		{name: "AGoneTaskWorktreeStillReadsDirtiness", hub: facts(func(f *fabriccore.RemoveFacts) { f.Pair.TaskWorktree, f.SiblingDirtyPaths = false, []string{"a"} }), wantReads: []string{readPair, readMerge, readDirt},
			want: &fabriccore.RemoveRefusal{Kind: fabriccore.RemoveRefusalSiblingDirty, Text: "weft worktree has uncommitted changes outside the record pathspec (a); commit or remove them, or use --force"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			snapshot := fabriccore.Snapshot{Remove: fabriccore.RemoveFacts{
				Slug: tt.hub.Slug, Force: tt.hub.Force, Remote: tt.hub.Remote, TaskPath: tt.hub.TaskPath,
			}}
			var reads []string
			var refusal *fabriccore.RemoveRefusal
			for range 10 {
				var answer fabriccore.Answer
				answer, refusal = fabriccore.RefuseRemoval(snapshot)
				if refusal != nil || answer.Phase == "" {
					break
				}
				got := &snapshot.Remove
				for _, field := range answer.Read {
					reads = append(reads, "read "+string(field))
					switch field {
					case fabriccore.FieldPair:
						got.PairRead, got.Pair, got.PrimeName = true, tt.hub.Pair, tt.hub.PrimeName
					case fabriccore.FieldPairMerge:
						got.MergeRead, got.MergeBlocked, got.MergeHolder = true, tt.hub.MergeBlocked, tt.hub.MergeHolder
					case fabriccore.FieldPairOrigin, fabriccore.FieldPairOwnOrigin:
						if tt.originErr != "" {
							snapshot.ReadFailures = []fabriccore.ReadFailure{{Field: field, Detail: tt.originErr}}
							continue
						}
						if field == fabriccore.FieldPairOrigin {
							got.OriginRead, got.OnOrigin = true, tt.hub.OnOrigin
						} else {
							got.OwnOriginRead, got.OwnOnOrigin = true, tt.hub.OwnOnOrigin
						}
					case fabriccore.FieldRemoveDirtiness:
						got.DirtinessRead, got.TaskDirty, got.SiblingDirtyPaths, got.UnsavedWork = true, tt.hub.TaskDirty, tt.hub.SiblingDirtyPaths, tt.hub.UnsavedWork
						got.TaskLocked, got.SiblingUnsavedWork = tt.hub.TaskLocked, tt.hub.SiblingUnsavedWork
					}
				}
			}
			if !slices.Equal(reads, tt.wantReads) {
				t.Errorf("RefuseRemoval() reads = %q; want %q", reads, tt.wantReads)
			}
			if !reflect.DeepEqual(refusal, tt.want) {
				t.Errorf("RefuseRemoval() = %+v; want %+v", refusal, tt.want)
			}
		})
	}
}

func TestSiblingDirtPathspec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name, anchorRel string
		want            []string
	}{
		{"RootAnchor", ".", []string{".", ":(exclude)_lym", ":(exclude)notes"}},
		{"SubpathAnchor", "sub", []string{".", ":(exclude)sub/_lym", ":(exclude)sub/notes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.SiblingDirtPathspec(tt.anchorRel, []string{"_lym", "notes"}); !slices.Equal(got, tt.want) {
				t.Errorf("SiblingDirtPathspec(%q) = %q; want %q", tt.anchorRel, got, tt.want)
			}
		})
	}
}

// removalLine returns the line a walk of a removal gives action: its kind, store, path, ref, commit, paths and seam.
func removalLine(action fabriccore.Action) string {
	return strings.Join(strings.Fields(fmt.Sprintf("%s %s %s %s %s %s %s", action.Kind, action.Store, action.Path, action.Ref, action.SHA, strings.Join(action.Paths, ","), action.Seam)), " ")
}

// walkRemoval walks a removal over what hub's reads find and returns one line per read and action, and the last snapshot.
// The first read finds no records tip,
// and the read after the commit finds hub's.
// An action whose line is in fails ends its list failed,
// and one whose line is in produced produces that.
func walkRemoval(t *testing.T, hub fabriccore.RemoveFacts, fails []string, produced map[string]fabriccore.Produced) ([]string, fabriccore.Snapshot) {
	t.Helper()

	var trace []string
	onRead := func(snapshot *fabriccore.Snapshot, fields []fabriccore.Field) {
		got := &snapshot.Remove
		for _, field := range fields {
			trace = append(trace, "read "+string(field))
			switch {
			case field == fabriccore.FieldLocalRefs && len(snapshot.Outcomes) == 0:
				*got = hub
				got.RecordsTip, got.HeldTip, got.OwnRecordsTip = "", "", ""
				got.SiblingPathLeft, got.SiblingBranchLeft = false, false
			case field == fabriccore.FieldLocalRefs:
				got.RecordsTip, got.HeldTip, got.OwnRecordsTip = hub.RecordsTip, hub.HeldTip, hub.OwnRecordsTip
			case field == fabriccore.FieldRemovedPair:
				got.SiblingPathLeft, got.SiblingBranchLeft = hub.SiblingPathLeft, hub.SiblingBranchLeft
			}
		}
	}
	snapshot := walkFlow(t, fabriccore.Removal, fabriccore.Snapshot{}, onRead, func(action fabriccore.Action) fabriccore.Outcome {
		line := removalLine(action)
		trace = append(trace, line)
		outcome := fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone, Produced: produced[line]}
		if slices.Contains(fails, line) {
			outcome.Class, outcome.Detail = fabriccore.OutcomeFailed, "failed"
		}
		return outcome
	})
	return trace, snapshot
}

func TestRemoval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		after = "222222222222"
		held  = "333333333333"
		tag   = "archive/pair/" + after
		kept  = `gate refused deletion of "pair": 2 commit(s) reachable from no other ref`
	)
	weftBranch := fabriclayout.RecordsBranchName("pair")
	hub := func(change func(*fabriccore.RemoveFacts)) fabriccore.RemoveFacts {
		f := fabriccore.RemoveFacts{
			Slug: "pair", Remote: true, Worktree: "/hub/prime", TaskPath: "/hub/pair", Rerun: "again", OriginRemote: "origin",
			Pair:         fabriccore.PairFacts{TaskWorktree: true, SiblingWorktree: true, TaskBranch: true, SiblingBranch: true, WarpBranch: "pair"},
			ParentBranch: "base", RecordPaths: []string{"_a", "_b"}, RecordsHasOrigin: true, RecordsTip: after,
		}
		if change != nil {
			change(&f)
		}
		return f
	}

	const (
		readFirst   = "read local_refs"
		commit      = "commit records pair _a,_b"
		tagArchive  = "tag records " + tag + " " + after
		removeTask  = "worktree_remove code /hub/pair"
		pruneTask   = "worktree_prune code"
		leftover    = "leftover_remove code /hub/pair"
		deleteTask  = "ref_delete code pair"
		readRemoved = "read removed_pair"
		seam        = "seam_call pair_hand_over"
	)
	removeSibling := "worktree_remove records " + weftBranch
	trace := func(tagLine string) []string {
		lines := []string{readFirst, commit, readFirst}
		if tagLine != "" {
			lines = append(lines, tagLine)
		}
		return append(lines, removeTask, removeSibling, readRemoved, leftover, deleteTask, seam)
	}
	// produced is what the actions produce: a commit made and two links swept, as change leaves it.
	produced := func(change map[string]fabriccore.Produced) map[string]fabriccore.Produced {
		p := map[string]fabriccore.Produced{commit: {Committed: true}, removeTask: {LinksRemoved: 2}}
		for line, out := range change {
			p[line] = out
		}
		return p
	}
	allSteps := []string{"record_commit", "archive", "task_worktree", "sibling_worktree", "sibling_branch", "task_branch"}
	job := func(change func(*fabriccore.TeardownJob)) fabriccore.TeardownJob {
		j := fabriccore.TeardownJob{
			Kind: fabriccore.TeardownKindRemove, Slug: "pair", Worktree: "/hub/prime", WeftBranch: weftBranch, WeftTip: after,
			DeleteWeftOnOrigin: true, WarpBranch: "pair", ParentBranch: "base", DeleteTaskOnOrigin: true, Rerun: "again",
		}
		if change != nil {
			change(&j)
		}
		return j
	}
	result := func(change func(*fabriclayout.RemoveResult)) fabriclayout.RemoveResult {
		r := fabriclayout.RemoveResult{
			Slug: "pair", Path: "/hub/pair", LinksRemoved: 2, Steps: allSteps, CodeBranchDeleted: true,
			ArchiveTag: tag, SiblingBranch: weftBranch,
		}
		if change != nil {
			change(&r)
		}
		return r
	}
	without := func(step string) []string {
		return slices.DeleteFunc(slices.Clone(allSteps), func(s string) bool { return s == step })
	}
	noOrigin := `no archive tag pushed: the weft repo has no "origin" remote configured: no such remote`

	// checkedOut is a pair a checkout left on a colleague's branch, with the slug's own branches still standing.
	const (
		colleague = "knut/other-work"
		ownTip    = "444444444444"
	)
	colleagueWeft := fabriclayout.RecordsBranchName(colleague)
	colleagueCommit := "commit records " + colleague + " _a,_b"
	colleagueProduced := map[string]fabriccore.Produced{colleagueCommit: {Committed: true}}
	checkedOut := func(ownRecordsTip string) fabriccore.RemoveFacts {
		return hub(func(f *fabriccore.RemoveFacts) {
			f.Pair.WarpBranch, f.Pair.OwnBranch, f.Pair.OwnTaskBranch, f.Pair.OwnSiblingBranch = colleague, "pair", true, true
			f.OwnRecordsTip = ownRecordsTip
		})
	}
	tagOwn := "tag records archive/pair/" + ownTip + " " + ownTip
	deleteOwnRecords := "ref_delete records " + weftBranch
	const deleteOwnCode = "ref_delete code pair"
	checkedOutTrace := func(ownTag ...string) []string {
		lines := []string{readFirst, colleagueCommit, readFirst, tagArchive}
		lines = append(lines, ownTag...)
		return append(lines, removeTask, "worktree_remove records "+colleagueWeft, readRemoved, leftover,
			"ref_delete code "+colleague, deleteOwnRecords, deleteOwnCode, seam)
	}
	checkedOutJob := func(ownWeftTip string) fabriccore.TeardownJob {
		return job(func(j *fabriccore.TeardownJob) {
			j.WeftBranch, j.WarpBranch, j.DeleteTaskOnOrigin = colleagueWeft, colleague, false
			j.Then = &fabriccore.TeardownJob{
				Kind: fabriccore.TeardownKindRemove, Slug: "pair", Worktree: "/hub/prime", WeftBranch: weftBranch, WeftTip: ownWeftTip,
				DeleteWeftOnOrigin: true, WarpBranch: "pair", ParentBranch: "base", DeleteTaskOnOrigin: true, Rerun: "again",
			}
		})
	}
	checkedOutResult := func(ownSteps ...string) fabriclayout.RemoveResult {
		return result(func(r *fabriclayout.RemoveResult) {
			r.SiblingBranch, r.OwnBranch = colleagueWeft, "pair"
			r.Steps = append(slices.Clone(allSteps), ownSteps...)
		})
	}
	bothOwnDeleted := checkedOutResult("own_sibling_branch", "own_task_branch")
	ownRecordsKept := checkedOutResult("own_task_branch")
	ownRecordsKept.OwnSiblingBranchKeptReason = "failed"
	ownRecordsKeptJob := checkedOutJob(ownTip)
	ownRecordsKeptJob.Then.DeleteWeftOnOrigin = false
	ownCodeKept := checkedOutResult("own_sibling_branch")
	ownCodeKept.OwnBranchKeptReason = kept
	discarding := checkedOut(ownTip)
	discarding.DiscardTask = true
	discardingJob := checkedOutJob(ownTip)
	discardingJob.DiscardTask, discardingJob.DiscardFollows, discardingJob.Then.DiscardFollows = true, true, true
	discardingContained := discarding
	discardingContained.TaskTipInParent = true
	withoutLine := func(lines []string, line string) []string {
		return slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return l == line })
	}

	tests := []struct {
		name     string
		hub      fabriccore.RemoveFacts
		fails    []string
		produced map[string]fabriccore.Produced
		want     []string
		// wantEnded is the line of the failed action that ended the removal, empty when none did.
		wantEnded string
		// wantAction, when set, is an action the walk answers, whole with the gate fields its line leaves out.
		wantAction *fabriccore.Action
		// wantJob and wantResult are checked only when the result is set.
		wantJob    fabriccore.TeardownJob
		wantResult fabriclayout.RemoveResult
	}{
		{name: "TagsTheTipReadAfterTheCommit", hub: hub(nil), want: trace(tagArchive), wantJob: job(nil), wantResult: result(nil)},
		{name: "APairOnAColleaguesBranchAlsoArchivesAndDeletesItsOwnBranches", hub: checkedOut(ownTip), produced: colleagueProduced,
			want:    checkedOutTrace(tagOwn),
			wantJob: checkedOutJob(ownTip), wantResult: bothOwnDeleted},
		{name: "ADiscardIsOnTheOuterJobAloneAndGetsTheOwnCodeBranch", hub: discarding, produced: colleagueProduced,
			want: withoutLine(checkedOutTrace(tagOwn), deleteOwnCode), wantJob: discardingJob, wantResult: checkedOutResult("own_sibling_branch")},
		{name: "AnOwnCodeBranchTheParentContainsIsDeletedBeforeTheDiscard", hub: discardingContained, produced: colleagueProduced,
			want: checkedOutTrace(tagOwn), wantJob: discardingJob, wantResult: bothOwnDeleted},
		{name: "ATaskBranchTheParentDoesNotContainIsLeftToTheDiscard", hub: hub(func(f *fabriccore.RemoveFacts) { f.DiscardTask = true }),
			want:    withoutLine(trace(tagArchive), deleteTask),
			wantJob: job(func(j *fabriccore.TeardownJob) { j.DiscardTask, j.DiscardFollows = true, true }),
			wantResult: result(func(r *fabriclayout.RemoveResult) {
				r.CodeBranchDeleted, r.Steps = false, without("task_branch")
			})},
		{name: "ADiscardWithoutRemoteIsNotOnTheJob", hub: hub(func(f *fabriccore.RemoveFacts) { f.Remote, f.DiscardTask = false, true }),
			want:       trace(tagArchive),
			wantJob:    job(func(j *fabriccore.TeardownJob) { j.DeleteWeftOnOrigin, j.DeleteTaskOnOrigin = false, false }),
			wantResult: result(nil)},
		{name: "ABranchOwnBySuffixBesideOwnBranchesOnlyOnOriginKeepsThatBranchOnOrigin", hub: hub(func(f *fabriccore.RemoveFacts) {
			f.Pair.WarpBranch, f.Pair.OwnBySuffix, f.OwnOriginRead, f.OwnOnOrigin = colleague, true, true, "pair"
		}), produced: colleagueProduced,
			want: []string{readFirst, colleagueCommit, readFirst, tagArchive, removeTask, "worktree_remove records " + colleagueWeft, readRemoved, leftover,
				"ref_delete code " + colleague, seam},
			wantJob: checkedOutJob(""), wantResult: checkedOutResult()},
		{name: "AnOwnRecordsTipTheArchiveTookIsNotTaggedTwice", hub: checkedOut(after), produced: colleagueProduced,
			want: checkedOutTrace(), wantJob: checkedOutJob(after), wantResult: bothOwnDeleted},
		{name: "AFailedOwnTagEndsBeforeAnyRemoval", hub: checkedOut(ownTip), produced: colleagueProduced, fails: []string{tagOwn},
			want: []string{readFirst, colleagueCommit, readFirst, tagArchive, tagOwn, readRemoved}, wantEnded: tagOwn},
		{name: "AKeptOwnRecordsBranchStillTriesTheOwnCodeBranch", hub: checkedOut(ownTip), produced: colleagueProduced, fails: []string{deleteOwnRecords},
			want: checkedOutTrace(tagOwn), wantJob: ownRecordsKeptJob, wantResult: ownRecordsKept},
		{name: "ARefusedOwnCodeBranchIsKeptWithItsReason", hub: checkedOut(ownTip), fails: []string{deleteOwnCode},
			produced: map[string]fabriccore.Produced{colleagueCommit: {Committed: true}, deleteOwnCode: {Refusal: kept}},
			want:     checkedOutTrace(tagOwn), wantJob: checkedOutJob(ownTip), wantResult: ownCodeKept,
			wantAction: &fabriccore.Action{Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreCode, Ref: "pair",
				Owner: fabriccore.OwnedPairCode, Parent: "base", Dirt: fabriccore.DirtyUnlandedWork, LandedOn: "base"}},
		{name: "ATaskBranchThatLandsByAncestryIsComparedWithNoParent", hub: hub(func(f *fabriccore.RemoveFacts) { f.LandsByAncestry = true }),
			want: trace(tagArchive), wantJob: job(func(j *fabriccore.TeardownJob) { j.LandsByAncestry = true }), wantResult: result(nil),
			wantAction: &fabriccore.Action{Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreCode, Ref: "pair",
				Owner: fabriccore.OwnedPairCode, Parent: "base", Dirt: fabriccore.DirtyUnlandedWork}},
		{name: "AHeldRecordsCommitIsTaggedAtItsCeiling", hub: hub(func(f *fabriccore.RemoveFacts) { f.RecordsHold, f.HeldTip = "hold", held }),
			want:       trace("tag records archive/pair/" + held + " " + held),
			wantJob:    job(func(j *fabriccore.TeardownJob) { j.WeftTip, j.RecordsHold = held, "hold" }),
			wantResult: result(func(r *fabriclayout.RemoveResult) { r.ArchiveTag = "archive/pair/" + held })},
		{name: "ALocalRemovalTagsAsideAndCallsNoSeam", hub: hub(func(f *fabriccore.RemoveFacts) {
			f.LocalMode, f.Remote, f.RecordsHold = true, false, "hold"
		}), produced: map[string]fabriccore.Produced{"tag records " + after: {Tag: "set-aside/pair/x"}},
			want: []string{readFirst, commit, readFirst, "tag records " + after, removeTask, removeSibling, readRemoved, leftover, deleteTask},
			wantJob: job(func(j *fabriccore.TeardownJob) {
				j.WeftTip, j.RecordsHold, j.DeleteWeftOnOrigin, j.DeleteTaskOnOrigin = "", "hold", false, false
			}),
			wantResult: result(func(r *fabriclayout.RemoveResult) {
				r.ArchiveTag, r.SetAsideTag, r.Steps = "", "set-aside/pair/x", without("archive")
			})},
		{name: "NoOriginSkipsTheArchiveWithItsReason", hub: hub(func(f *fabriccore.RemoveFacts) { f.RecordsHasOrigin, f.RecordsOriginError = false, "no such remote" }),
			want: trace(""), wantJob: job(func(j *fabriccore.TeardownJob) { j.WeftTip = "" }),
			wantResult: result(func(r *fabriclayout.RemoveResult) {
				r.ArchiveTag, r.Steps, r.ArchiveSkippedReason = "", without("archive"), noOrigin
				r.RemoteSkippedReason = `no remote deletion attempted: the weft repo has no "origin" remote configured: no such remote`
			})},
		{name: "ARefusedTaskBranchIsKeptAndTheSeamStillCalled", hub: hub(nil), fails: []string{deleteTask},
			produced: map[string]fabriccore.Produced{deleteTask: {Refusal: kept}},
			want:     trace(tagArchive), wantJob: job(nil),
			wantResult: result(func(r *fabriclayout.RemoveResult) {
				r.CodeBranchDeleted, r.CodeBranchKeptReason, r.Steps = false, kept, without("task_branch")
			})},
		{name: "AFailedSiblingRemovalWithTheWorktreeGoneGoesOn", hub: hub(func(f *fabriccore.RemoveFacts) { f.SiblingBranchLeft = true }), fails: []string{removeSibling},
			want:    trace(tagArchive),
			wantJob: job(func(j *fabriccore.TeardownJob) { j.DeleteWeftOnOrigin = false }),
			wantResult: result(func(r *fabriclayout.RemoveResult) {
				r.Steps = without("sibling_branch")
			})},
		{name: "AFailedSiblingRemovalWithTheWorktreeLeftEnds", hub: hub(func(f *fabriccore.RemoveFacts) { f.SiblingPathLeft = true }), fails: []string{removeSibling},
			want: []string{readFirst, commit, readFirst, tagArchive, removeTask, removeSibling, readRemoved}, wantEnded: removeSibling},
		{name: "AFailedCommitEnds", hub: hub(nil), fails: []string{commit}, want: []string{readFirst, commit, readFirst}, wantEnded: commit},
		{name: "AFailedTagEndsBeforeAnyRemoval", hub: hub(nil), fails: []string{tagArchive},
			want: []string{readFirst, commit, readFirst, tagArchive, readRemoved}, wantEnded: tagArchive},
		{name: "AFailedTaskWorktreeRemovalEnds", hub: hub(nil), fails: []string{removeTask},
			want: []string{readFirst, commit, readFirst, tagArchive, removeTask, readRemoved}, wantEnded: removeTask},
		{name: "ARefilledTaskPathStillCountsAsRemoved", hub: hub(nil), fails: []string{leftover},
			want: trace(tagArchive), wantJob: job(nil),
			wantResult: result(func(r *fabriclayout.RemoveResult) { r.StrayPath = "/hub/pair" })},
		{name: "ATaskWorktreeRemovedByHandIsPrunedAndGivesNoStep", hub: hub(func(f *fabriccore.RemoveFacts) { f.Pair.TaskWorktree = false }),
			want: []string{readFirst, commit, readFirst, tagArchive, pruneTask, removeSibling, readRemoved, deleteTask, seam}, wantJob: job(nil),
			wantResult: result(func(r *fabriclayout.RemoveResult) {
				r.Finished, r.LinksRemoved, r.Steps = true, 0, without("task_worktree")
			})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, snapshot := walkRemoval(t, tt.hub, tt.fails, produced(tt.produced))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Removal() walk = %q; want %q", got, tt.want)
			}
			ended := ""
			if failure, ok := fabriccore.RemovalFailure(snapshot); ok {
				ended = removalLine(failure.Action)
			}
			if ended != tt.wantEnded {
				t.Errorf("RemovalFailure() = %q; want %q", ended, tt.wantEnded)
			}
			if tt.wantAction != nil && !slices.ContainsFunc(snapshot.Outcomes, func(outcome fabriccore.Outcome) bool {
				return reflect.DeepEqual(outcome.Action, *tt.wantAction)
			}) {
				t.Errorf("Removal() answered no action %+v; outcomes %+v", *tt.wantAction, snapshot.Outcomes)
			}
			if tt.wantResult.Slug == "" {
				return
			}
			if gotJob := fabriccore.RemovalJob(snapshot); !reflect.DeepEqual(gotJob, tt.wantJob) {
				t.Errorf("RemovalJob() = %+v; want %+v", gotJob, tt.wantJob)
			}
			if gotResult := fabriccore.RemovalResult(snapshot); !reflect.DeepEqual(gotResult, tt.wantResult) {
				t.Errorf("RemovalResult() = %+v; want %+v", gotResult, tt.wantResult)
			}
		})
	}
}
