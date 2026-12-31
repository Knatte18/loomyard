// mergeflow_test.go tests the flows of a merge-in, a merge and the lifecycle verbs, what they return,
// and the answers of the mid-merge probes.

package fabriccore_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMergeLifecycleFlows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	no := false
	locked := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseUnderLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	done := fabriccore.Answer{}
	record := func(change func(*fabriccore.MergeRecord)) *fabriccore.MergeRecord {
		r := &fabriccore.MergeRecord{
			Verb: fabriclayout.MergeVerbMergeIn, Source: "feature", Message: "recorded", WarpStart: "start",
			WarpSource: "src", WarpOutcome: fabriccore.MergeOutcomeStaged, WeftOutcome: fabriccore.MergeOutcomeAlreadyUpToDate,
		}
		if change != nil {
			change(r)
		}
		return r
	}
	probed := fabriccore.MergePairFacts{RecordRead: true, ForeignRead: true}
	foreign := fabriccore.MergePairFacts{RecordRead: true, ForeignRead: true, Foreign: fabriccore.ForeignProbes{CodeMergeHead: true}}
	snapshot := func(facts fabriccore.MergeFacts, change func(*fabriccore.MergeFacts), outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{Merge: facts, Outcomes: outcomes}
	}
	reset := fabriccore.Action{Kind: fabriccore.ActionMergeReset, SHA: "start"}
	drop := fabriccore.Action{Kind: fabriccore.ActionMergeRecordDelete}
	correspondence := fabriccore.Action{Kind: fabriccore.ActionCorrespondenceCommit, SHA: "head"}
	// goesOn is the verdict of a row whose flow does not end there.
	goesOn := fabriccore.MergeOutcome{}
	noMerge := fabriccore.MergeOutcome{Stop: fabriccore.MergeStopNoMerge}
	foreignStop := fabriccore.MergeOutcome{Stop: fabriccore.MergeStopForeign}
	guard := func(conflicts []string, reasons ...string) fabriccore.MergeOutcome {
		return fabriccore.MergeOutcome{Stop: fabriccore.MergeStopGuard, Reasons: reasons, Conflicts: conflicts}
	}

	t.Run("Continue", func(t *testing.T) {
		t.Parallel()
		// ready holds a recorded merge with no conflict, whose merge is still live.
		ready := fabriccore.MergeFacts{
			Verb:   fabriccore.MergeVerbContinue,
			Locked: fabriccore.MergePairFacts{RecordRead: true, Record: record(nil)}, ConflictsRead: true,
			Recorded: fabriccore.ConcludeSideFacts{MergeHeadsRead: true, MergeHeads: []string{"src"}},
		}
		none := fabriccore.MergeFacts{Verb: fabriccore.MergeVerbContinue}
		conflicted := func(f *fabriccore.MergeFacts) {
			f.CodeConflicts, f.RemainingRead, f.Remaining = []string{"a"}, true, []string{"a"}
		}
		gone := func(f *fabriccore.MergeFacts) {
			f.Recorded = fabriccore.ConcludeSideFacts{MergeHeadsRead: true, MergeHeads: []string{"other"}, Head: "start", SourceInHead: &no}
		}
		incomplete := func(f *fabriccore.MergeFacts) {
			f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WeftOutcome = "" })
		}
		unlanded := func(f *fabriccore.MergeFacts) { f.Conclude = fabriccore.ConcludeSideFacts{Head: "start"} }
		landed := func(f *fabriccore.MergeFacts) {
			f.Conclude = fabriccore.ConcludeSideFacts{Head: "landed", MergeHeadPresent: &no, HeadParentsRead: true, HeadParents: []string{"start", "src"}}
		}
		merged := func(f *fabriccore.MergeFacts) { f.CodeHead = "head" }
		// dropped holds a merge given up with plain git, which left the checkout clean at the merge's start.
		dropped := func(f *fabriccore.MergeFacts) {
			unlanded(f)
			f.Recorded = fabriccore.ConcludeSideFacts{MergeHeadsRead: true, Head: "start", SourceInHead: &no, TrackedDirty: &no}
		}
		squashed := func(f *fabriccore.MergeFacts) {
			f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.Squash = true })
		}
		droppedStop := fabriccore.MergeOutcome{Stop: fabriccore.MergeStopDropped}
		conclude := fabriccore.Answer{
			Actions: []fabriccore.Action{{Kind: fabriccore.ActionMergeConclude, Message: "recorded", Record: record(nil)}},
			Reread:  []fabriccore.Field{fabriccore.FieldMergeConclude},
		}
		write := func(sha string) fabriccore.Action {
			return fabriccore.Action{
				Kind: fabriccore.ActionMergeRecordWrite, Ref: sha,
				Record: record(func(r *fabriccore.MergeRecord) { r.WarpCommitted = sha }),
			}
		}
		checkFlowEnds(t, fabriccore.MergeContinueRule, fabriccore.MergeVerdict, []flowEndRow[fabriccore.MergeOutcome]{
			{"NoMerge", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = probed }), done, noMerge},
			{"Foreign", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = foreign }), done, foreignStop},
			{"BothSidesConflictsAreReadBeforeTheConclude", snapshot(ready, func(f *fabriccore.MergeFacts) { f.ConflictsRead = false }), locked(fabriccore.FieldMergeBothConflicts), goesOn},
			{"TheRecordedMergeIsReadBeforeTheConclude", snapshot(ready, func(f *fabriccore.MergeFacts) { f.Recorded = fabriccore.ConcludeSideFacts{} }), locked(fabriccore.FieldMergeRecorded), goesOn},
			{"Unresolved", snapshot(ready, conflicted), done, guard([]string{"a"}, fabriccore.MergeReasonUnresolvedConflicts)},
			{"Gone", snapshot(ready, gone), done, guard(nil, fabriccore.MergeReasonRecordedMergeGone)},
			{"AttemptIncomplete", snapshot(ready, incomplete), done, guard(nil, fabriccore.MergeReasonAttemptIncomplete)},
			{"TheAdoptionFactsAreReadBeforeTheConclude", snapshot(ready, nil), locked(fabriccore.FieldMergeConclude), goesOn},
			{"AnUnlandedConcludeIsCommitted", snapshot(ready, unlanded), conclude, goesOn},
			{"ALandedConcludeIsAdopted", snapshot(ready, landed), list(write("landed")), goesOn},
			{"ALandedConcludeOverACleanCheckoutIsAdopted", snapshot(ready, func(f *fabriccore.MergeFacts) {
				dropped(f)
				landed(f)
			}), list(write("landed")), goesOn},
			{"ADroppedMergeIsRefused", snapshot(ready, dropped), done, droppedStop},
			{"ASquashIsReadForADroppedMerge", snapshot(ready, func(f *fabriccore.MergeFacts) {
				squashed(f)
				unlanded(f)
				f.Recorded = fabriccore.ConcludeSideFacts{}
			}), locked(fabriccore.FieldMergeRecorded), goesOn},
			{"ADroppedSquashIsRefused", snapshot(ready, func(f *fabriccore.MergeFacts) {
				squashed(f)
				dropped(f)
			}), done, droppedStop},
			{"TheCommitIsSaved", snapshot(ready, nil, fabriccore.Outcome{
				Action: fabriccore.Action{Kind: fabriccore.ActionMergeConclude}, Class: fabriccore.OutcomeDone, Produced: fabriccore.Produced{Commit: "made"},
			}), list(write("made")), goesOn},
			{"AFailedConcludeKeepsTheRecord", snapshot(ready, unlanded, ranActions(true, fabriccore.Action{Kind: fabriccore.ActionMergeConclude})...), done, fabriccore.MergeOutcome{}},
			{"ARecordedCommitIsNotConcludedAgain", snapshot(ready, func(f *fabriccore.MergeFacts) {
				f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WarpCommitted = "made" })
			}), locked(fabriccore.FieldMergeCodeHead), goesOn},
			{"AFastForwardCommitsNothing", snapshot(ready, func(f *fabriccore.MergeFacts) {
				f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WarpOutcome = fabriccore.MergeOutcomeFastForwarded })
			}), locked(fabriccore.FieldMergeCodeHead), goesOn},
			{"TheCorrespondenceIsWrittenBeforeTheDelete", snapshot(ready, merged, ranActions(false, write("made"))...), list(correspondence, drop), goesOn},
			{"Committed", snapshot(ready, merged, ranActions(false, write("made"), correspondence, drop)...), done, fabriccore.MergeOutcome{Committed: true}},
		})
	})

	t.Run("Abort", func(t *testing.T) {
		t.Parallel()
		none := fabriccore.MergeFacts{Verb: fabriccore.MergeVerbAbort}
		// staged holds a record whose code side is staged, with its head not read.
		staged := fabriccore.MergeFacts{
			Verb:   fabriccore.MergeVerbAbort,
			Locked: fabriccore.MergePairFacts{RecordRead: true, Record: record(nil)},
		}
		// unreached holds a record whose records outcome is empty and whose code side is staged at its start.
		unreached := func(f *fabriccore.MergeFacts) {
			f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WeftOutcome = "" })
			f.Conclude.Head = "start"
		}
		// moved holds a fast-forwarded record whose code side has a later commit.
		moved := func(f *fabriccore.MergeFacts) {
			f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WarpOutcome = fabriccore.MergeOutcomeFastForwarded })
			f.Conclude.Head = "later"
		}
		movedFree := func(f *fabriccore.MergeFacts) {
			moved(f)
			f.Locked.ForeignRead = true
		}
		movedLive := func(f *fabriccore.MergeFacts) {
			movedFree(f)
			f.Locked.Foreign.CodeMergeHead = true
		}
		checkFlowEnds(t, fabriccore.MergeAbortRule, fabriccore.MergeVerdict, []flowEndRow[fabriccore.MergeOutcome]{
			{"NoMerge", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = probed }), done, noMerge},
			{"Foreign", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = foreign }), done, foreignStop},
			{"TheCodeSideIsReadBeforeTheReset", snapshot(staged, nil), locked(fabriccore.FieldMergeLanded), goesOn},
			{"CodeSideLanded", snapshot(staged, func(f *fabriccore.MergeFacts) {
				f.Conclude = fabriccore.ConcludeSideFacts{Head: "landed", MergeHeadPresent: &no, HeadParentsRead: true, HeadParents: []string{"start", "src"}}
			}), done, guard(nil, fabriccore.MergeReasonConcludeLanded)},
			{"AnUnreachedRecordsSideIsResetAndDeleted", snapshot(staged, unreached), list(reset, drop), goesOn},
			{"AFailedResetKeepsTheRecord", snapshot(staged, unreached, ranActions(true, reset)...), done, fabriccore.MergeOutcome{}},
			{"Aborted", snapshot(staged, unreached, ranActions(false, reset, drop)...), done, fabriccore.MergeOutcome{}},
			{"TheGitMergeStateIsReadOverALaterCommit", snapshot(staged, moved), locked(fabriccore.FieldMergeForeign), goesOn},
			{"ALaterCommitLosesOnlyTheRecord", snapshot(staged, movedFree), list(drop), goesOn},
			{"AbortedOverALaterCommit", snapshot(staged, movedFree, ranActions(false, drop)...), done, fabriccore.MergeOutcome{}},
			{"ALaterCommitUnderALiveMergeIsRefusedByName", snapshot(staged, func(f *fabriccore.MergeFacts) {
				movedLive(f)
				f.LaterCommitsRead, f.LaterCommits = true, []string{"later"}
			}), done, fabriccore.MergeOutcome{Stop: fabriccore.MergeStopLaterCommits, Commits: []string{"later"}}},
		})
	})

	t.Run("StageResolved", func(t *testing.T) {
		t.Parallel()
		asked := fabriccore.MergeFacts{Verb: fabriccore.MergeVerbStageResolved, Paths: []string{"r", "c"}}
		listed := func(code, records []string) func(*fabriccore.MergeFacts) {
			return func(f *fabriccore.MergeFacts) {
				f.Early = fabriccore.MergePairFacts{RecordRead: true, Record: record(nil)}
				f.ConflictsRead, f.CodeConflicts, f.RecordsConflicts = true, code, records
			}
		}
		stage := func(store fabriccore.Store, paths ...string) fabriccore.Action {
			return fabriccore.Action{Kind: fabriccore.ActionStageResolved, Store: store, Paths: paths}
		}
		both := listed([]string{"c"}, []string{"r"})
		notConflicted := fabriccore.MergeOutcome{Stop: fabriccore.MergeStopNotConflicted, Path: "r"}
		checkFlowEnds(t, fabriccore.MergeStageResolvedRule, fabriccore.MergeVerdict, []flowEndRow[fabriccore.MergeOutcome]{
			{"Foreign", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = foreign }), done, foreignStop},
			{"NoMergeEndsOnTheFirstPath", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early, f.ConflictsRead = probed, true }), done, notConflicted},
			{"AStrayPathStagesNothing", snapshot(asked, listed([]string{"c"}, nil)), done, notConflicted},
			{"EachPathIsStagedOnItsSide", snapshot(asked, both), list(stage(fabriccore.StoreCode, "c"), stage(fabriccore.StoreRecords, "r")), goesOn},
			{"Staged", snapshot(asked, both, ranActions(false, stage(fabriccore.StoreCode, "c"))...), done, fabriccore.MergeOutcome{}},
		})
	})

	t.Run("StageTracked", func(t *testing.T) {
		t.Parallel()
		asked := fabriccore.MergeFacts{Verb: fabriccore.MergeVerbStageTracked}
		recorded := func(f *fabriccore.MergeFacts) {
			f.Early = fabriccore.MergePairFacts{RecordRead: true, Record: record(nil)}
		}
		checkFlowEnds(t, fabriccore.MergeStageTrackedRule, fabriccore.MergeVerdict, []flowEndRow[fabriccore.MergeOutcome]{
			{"NoMerge", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = probed }), done, noMerge},
			{"Foreign", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = foreign }), done, foreignStop},
			{"ARecordStages", snapshot(asked, recorded), list(fabriccore.Action{Kind: fabriccore.ActionStageTracked}), goesOn},
		})
	})
}

func TestJudgeMidMerge(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	record := &fabriccore.MergeRecord{Verb: fabriclayout.MergeVerbMergeIn, Source: "feature", WarpSource: "src", WarpStart: "start"}
	empty := []string{}
	foreign := fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeForeign, Conflicts: empty}
	tests := []struct {
		name       string
		record     *fabriccore.MergeRecord
		probes     fabriccore.ForeignProbes
		unified    []string
		unmappable bool
		want       fabriclayout.MidMergeState
		wantOK     bool
	}{
		{name: "CleanPair", want: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeNone, Conflicts: empty}, wantOK: true},
		{
			name: "ParkedWithItsIdentity", record: record, probes: fabriccore.ForeignProbes{CodeConflicted: []string{"a"}}, unified: []string{"a"},
			want: fabriclayout.MidMergeState{
				Kind: fabriclayout.MidMergeParked, Conflicts: []string{"a"},
				Verb: fabriclayout.MergeVerbMergeIn, Source: "feature", SourceSHA: "src", StartSHA: "start",
			},
			wantOK: true,
		},
		{name: "CodeMergeHead", probes: fabriccore.ForeignProbes{CodeMergeHead: true}, want: foreign, wantOK: true},
		{
			name: "RecordsConflicted", probes: fabriccore.ForeignProbes{RecordsConflicted: []string{"b"}}, unified: []string{"b"},
			want: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeForeign, Conflicts: []string{"b"}}, wantOK: true,
		},
		{name: "Unmappable", record: record, unified: empty, unmappable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := fabriccore.JudgeMidMerge(tt.record, tt.probes, tt.unified, tt.unmappable)
			if ok != tt.wantOK || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("JudgeMidMerge() = %+v, %v; want %+v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
	for _, tt := range []struct {
		name       string
		mergeHead  bool
		conflicted []string
		want       bool
	}{
		{"RecordsClean", false, nil, false},
		{"RecordsMergeHeadAlone", true, nil, true},
		{"RecordsConflictAlone", false, []string{"a"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.RecordsMidMerge(tt.mergeHead, tt.conflicted); got != tt.want {
				t.Errorf("RecordsMidMerge(%v, %v) = %v; want %v", tt.mergeHead, tt.conflicted, got, tt.want)
			}
		})
	}
}

func TestMergeFlows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	no := false
	yes := true
	clean := fabriccore.MergePairFacts{RecordRead: true, ForeignRead: true, DirtyRead: true}
	// ready holds a merge-in that every guard and recheck passed, with its starts read.
	ready := fabriccore.MergeFacts{
		Verb: fabriclayout.MergeVerbMergeIn, Source: "feature", GeometryRead: true, AnchorRel: ".", Separator: '/',
		Early: clean, Locked: clean, GuardsRead: true, SourceFound: true, CodeSource: "src",
		UpToDate: &no, StartsRead: true, CodeStart: "start",
	}
	with := func(from fabriccore.MergeFacts, change func(*fabriccore.MergeFacts)) fabriccore.MergeFacts {
		change(&from)
		return from
	}
	intoTarget := with(ready, func(f *fabriccore.MergeFacts) {
		f.Verb, f.Fetched, f.SyncClass = fabriclayout.MergeVerbMerge, true, fabriccore.SyncEqual
	})
	snapshot := func(facts fabriccore.MergeFacts, outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		return fabriccore.Snapshot{Merge: facts, Outcomes: outcomes}
	}
	record := func(verb, outcome, committed string) *fabriccore.MergeRecord {
		return &fabriccore.MergeRecord{
			Verb: verb, Source: "feature", WarpStart: "start", WarpSource: "src",
			WarpOutcome: outcome, WeftOutcome: fabriccore.MergeOutcomeAlreadyUpToDate, WarpCommitted: committed,
		}
	}
	write := func(verb, outcome, committed string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionMergeRecordWrite, Record: record(verb, outcome, committed), Ref: committed}
	}
	start := func(verb string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionMergeStart, Record: record(verb, "", "")}
	}
	const in, into = fabriclayout.MergeVerbMergeIn, fabriclayout.MergeVerbMerge
	// begun is the outcomes of the record's write and the start, whose attempt ended in outcome.
	begun := func(verb, outcome string) []fabriccore.Outcome {
		run := ranActions(false, write(verb, "", ""), start(verb))
		run[1].Produced.Attempt = outcome
		return run
	}
	// started is the outcomes of an attempt whose outcome was saved, ending in outcome, and of more after it.
	started := func(verb, outcome string, more ...fabriccore.Action) []fabriccore.Outcome {
		return slices.Concat(begun(verb, outcome), ranActions(false, append([]fabriccore.Action{write(verb, outcome, "")}, more...)...))
	}
	locked := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseUnderLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	attempt := func(verb string) fabriccore.Answer {
		return fabriccore.Answer{Actions: []fabriccore.Action{write(verb, "", ""), start(verb)}}
	}
	reset := fabriccore.Action{Kind: fabriccore.ActionMergeReset, SHA: "start"}
	drop := fabriccore.Action{Kind: fabriccore.ActionMergeRecordDelete}
	done := fabriccore.Answer{}

	startFailed := ranActions(true, write(in, "", ""), start(in))
	resetFailed := slices.Concat(startFailed, ranActions(true, reset))
	// adoption is the facts of a head that is an unrecorded conclude commit of the attempt.
	adoption := fabriccore.ConcludeSideFacts{
		Start: "start", Source: "src", Head: "landed", MergeHeadPresent: &no,
		HeadParentsRead: true, HeadParents: []string{"start", "src"},
	}
	unlanded := fabriccore.ConcludeSideFacts{Start: "start", Source: "src", Head: "start"}
	conclude := fabriccore.Answer{
		Actions: []fabriccore.Action{{Kind: fabriccore.ActionMergeConclude, Record: record(in, fabriccore.MergeOutcomeStaged, "")}},
		Reread:  []fabriccore.Field{fabriccore.FieldMergeConclude},
	}
	concludedRun := started(in, fabriccore.MergeOutcomeStaged, fabriccore.Action{Kind: fabriccore.ActionMergeConclude})
	concludedRun[len(concludedRun)-1].Produced.Commit = "made"
	merged := func(f *fabriccore.MergeFacts) { f.CodeHead = "head" }
	correspondence := fabriccore.Action{Kind: fabriccore.ActionCorrespondenceCommit, SHA: "head"}
	unlocked := with(ready, func(f *fabriccore.MergeFacts) {
		f.Locked, f.StartsRead, f.CodeStart = fabriccore.MergePairFacts{}, false, ""
	})
	// relocked is unlocked with what the reads under the lock have found so far.
	relocked := func(found fabriccore.MergePairFacts) fabriccore.Snapshot {
		return snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.Locked = found }))
	}

	// goesOn is the verdict of a row whose flow does not end there.
	goesOn := fabriccore.MergeOutcome{}
	foreign := fabriccore.MergeOutcome{Stop: fabriccore.MergeStopForeign}
	upToDate := fabriccore.MergeOutcome{AlreadyUpToDate: true}
	guard := func(dirty []string, reasons ...string) fabriccore.MergeOutcome {
		return fabriccore.MergeOutcome{Stop: fabriccore.MergeStopGuard, Reasons: reasons, DirtyPaths: dirty}
	}
	dirt := []string{"a"}

	t.Run("MergeIn", func(t *testing.T) {
		t.Parallel()
		checkFlowEnds(t, fabriccore.MergeInRule, fabriccore.MergeVerdict, []flowEndRow[fabriccore.MergeOutcome]{
			{"ForeignStateBeforeTheLock", snapshot(fabriccore.MergeFacts{GeometryRead: true, Early: fabriccore.MergePairFacts{
				RecordRead: true, ForeignRead: true, Foreign: fabriccore.ForeignProbes{CodeMergeHead: true},
			}}), done, foreign},
			{"EveryGuardReasonWithTheDirt", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) {
				f.Early.Record, f.Early.DirtyPaths, f.UpToDate = &fabriccore.MergeRecord{}, dirt, nil
				f.Detached, f.NotSynced, f.SourceFound = true, true, false
			})), done, guard(dirt, fabriccore.MergeReasonNotSynced, fabriccore.MergeReasonDetachedHead, fabriccore.MergeReasonAlreadyInProgress,
				fabriccore.MergeReasonSourceNotFound, fabriccore.MergeReasonWorktreeDirty)},
			{"AToldCommitThatDoesNotResolveIsNotFound", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.ToldSHA, f.UpToDate = "told", nil })), done,
				guard(nil, fabriccore.MergeReasonSourceNotFound)},
			{"UpToDateEndsBeforeTheLock", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.UpToDate = &yes })), done, upToDate},
			{"TheRecordIsReadAgainUnderTheLock", snapshot(unlocked), locked(fabriccore.FieldMergeRecord), goesOn},
			{"ARecordAppearingUnderTheLock", relocked(fabriccore.MergePairFacts{RecordRead: true, Record: &fabriccore.MergeRecord{}}), done,
				guard(nil, fabriccore.MergeReasonAlreadyInProgress)},
			{"TheForeignProbesAreReadAgain", relocked(fabriccore.MergePairFacts{RecordRead: true}), locked(fabriccore.FieldMergeForeign), goesOn},
			{"ForeignStateUnderTheLock", relocked(fabriccore.MergePairFacts{
				RecordRead: true, ForeignRead: true, Foreign: fabriccore.ForeignProbes{RecordsConflicted: dirt},
			}), done, foreign},
			{"TheDirtIsReadAgain", relocked(fabriccore.MergePairFacts{RecordRead: true, ForeignRead: true}), locked(fabriccore.FieldMergeDirty), goesOn},
			{"DirtUnderTheLock", relocked(fabriccore.MergePairFacts{RecordRead: true, ForeignRead: true, DirtyRead: true, DirtyPaths: dirt}), done,
				guard(dirt, fabriccore.MergeReasonWorktreeDirty)},
			{"TheRecordIsWrittenBeforeTheStart", snapshot(ready), attempt(in), goesOn},
			{"AFailedRecordWriteStartsNothing", snapshot(ready, ranActions(true, write(in, "", ""))...), done, fabriccore.MergeOutcome{}},
			{"AFailedStartIsUndone", snapshot(ready, startFailed...), list(reset, drop), goesOn},
			{"AFailedResetKeepsTheRecord", snapshot(ready, resetFailed...), done, fabriccore.MergeOutcome{}},
			{"TheOutcomeIsSaved", snapshot(ready, begun(in, fabriccore.MergeOutcomeStaged)...), list(write(in, fabriccore.MergeOutcomeStaged, "")), goesOn},
			{"AConflictListsItsPaths", snapshot(with(ready, func(f *fabriccore.MergeFacts) { f.ConflictsRead, f.CodeConflicts = true, []string{"b", "a"} }),
				started(in, fabriccore.MergeOutcomeConflicted)...), done, fabriccore.MergeOutcome{Conflicts: []string{"a", "b"}}},
			{"TheAdoptionFactsAreReadBeforeTheConclude", snapshot(ready, started(in, fabriccore.MergeOutcomeStaged)...), locked(fabriccore.FieldMergeConclude), goesOn},
			{"AnUnlandedConcludeIsCommitted", snapshot(with(ready, func(f *fabriccore.MergeFacts) { f.Conclude = unlanded }), started(in, fabriccore.MergeOutcomeStaged)...), conclude, goesOn},
			{"ALandedConcludeIsAdopted", snapshot(with(ready, func(f *fabriccore.MergeFacts) { f.Conclude = adoption }), started(in, fabriccore.MergeOutcomeStaged)...),
				list(write(in, fabriccore.MergeOutcomeStaged, "landed")), goesOn},
			{"TheCommitIsSavedWithItsSHA", snapshot(with(ready, func(f *fabriccore.MergeFacts) { f.Conclude = unlanded }), concludedRun...),
				list(write(in, fabriccore.MergeOutcomeStaged, "made")), goesOn},
			{"AFastForwardCommitsNothing", snapshot(ready, started(in, fabriccore.MergeOutcomeFastForwarded)...), locked(fabriccore.FieldMergeCodeHead), goesOn},
			{"TheCorrespondenceIsWrittenBeforeTheDelete", snapshot(with(ready, merged), started(in, fabriccore.MergeOutcomeFastForwarded)...), list(correspondence, drop), goesOn},
			{"Committed", snapshot(with(ready, merged), started(in, fabriccore.MergeOutcomeStaged, write(in, fabriccore.MergeOutcomeStaged, "made"), correspondence, drop)...), done,
				fabriccore.MergeOutcome{Committed: true}},
		})
	})

	t.Run("Merge", func(t *testing.T) {
		t.Parallel()
		syncing := func(class fabriccore.SyncClass) fabriccore.MergeFacts {
			return with(intoTarget, func(f *fabriccore.MergeFacts) {
				f.SyncClass, f.SyncUpstream, f.StartsRead, f.UpToDate, f.CodeDir = class, "up", false, nil, "code"
			})
		}
		forward := fabriccore.Action{Kind: fabriccore.ActionUpstreamFastForward, Path: "code", SHA: "up"}
		rows := []flowEndRow[fabriccore.MergeOutcome]{
			{"TheTargetIsComparedWithItsUpstreamBeforeTheMerge", snapshot(syncing("")), locked(fabriccore.FieldMergeSync), goesOn},
			{"ABehindSideIsFastForwarded", snapshot(syncing(fabriccore.SyncBehind)), list(forward), goesOn},
			{"AFailedFastForwardMergesNothing", snapshot(syncing(fabriccore.SyncBehind), ranActions(true, forward)...), done, fabriccore.MergeOutcome{}},
			{"ADivergedSideIsRefused", snapshot(syncing(fabriccore.SyncDiverged)), done, guard(nil, fabriccore.MergeReasonNotSynced)},
			{"AnAheadSideReadsItsStarts", snapshot(syncing(fabriccore.SyncAhead)), locked(fabriccore.FieldMergeStarts), goesOn},
			{"UpToDateAfterTheSync", snapshot(with(intoTarget, func(f *fabriccore.MergeFacts) { f.UpToDate = &yes })), done, upToDate},
			{"AnUpToDateStartIsReportedOffTheRecord", snapshot(with(intoTarget, merged), started(into, fabriccore.MergeOutcomeAlreadyUpToDate, correspondence, drop)...), done, upToDate},
			{"AConflictIsUndone", snapshot(intoTarget, started(into, fabriccore.MergeOutcomeConflicted)...), list(reset, drop), goesOn},
			{"AnUndoneConflictRequiresAMergeIn", snapshot(intoTarget, started(into, fabriccore.MergeOutcomeConflicted, reset, drop)...), done,
				fabriccore.MergeOutcome{Stop: fabriccore.MergeStopMergeInRequired}},
		}
		for _, tt := range []struct {
			name   string
			squash bool
		}{
			{"PlainStart", false},
			{"SquashStart", true},
		} {
			facts := with(intoTarget, func(f *fabriccore.MergeFacts) { f.Squash = tt.squash })
			want := attempt(into)
			want.Actions[0].Record.Squash = tt.squash
			want.Actions[1].Record.Squash = tt.squash
			rows = append(rows, flowEndRow[fabriccore.MergeOutcome]{tt.name, snapshot(facts), want, goesOn})
		}
		checkFlowEnds(t, fabriccore.MergeRule, fabriccore.MergeVerdict, rows)
	})
}
