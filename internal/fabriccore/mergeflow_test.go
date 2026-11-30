// mergeflow_test.go tests the flows of a merge-in, a merge and the lifecycle verbs, what they return,
// and the answers of the mid-merge probes.

package fabriccore_test

import (
	"reflect"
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
	before := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhasePreLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	done := fabriccore.Answer{}
	record := func(change func(*fabriccore.MergeRecord)) *fabriccore.MergeRecord {
		r := &fabriccore.MergeRecord{
			Verb: fabriclayout.MergeVerbMergeIn, Source: "feature", Message: "recorded", WarpStart: "start", WeftStart: "rstart",
			WarpSource: "src", WarpOutcome: fabriccore.MergeOutcomeStaged, WeftOutcome: fabriccore.MergeOutcomeAlreadyUpToDate,
		}
		if change != nil {
			change(r)
		}
		return r
	}
	absent := fabriccore.MergePairFacts{RecordRead: true}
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
	correspondence := fabriccore.Action{Kind: fabriccore.ActionCorrespondenceWrite, SHA: "head", RecordsSHA: "rhead"}
	verdicts := func(t *testing.T, rows []verdictRow) {
		t.Helper()
		for _, tt := range rows {
			t.Run("Verdict"+tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.MergeVerdict(tt.snapshot); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("MergeVerdict() = %+v; want %+v", got, tt.want)
				}
			})
		}
	}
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
		conflicted := func(f *fabriccore.MergeFacts) { f.CodeConflicts = []string{"a"} }
		listed := func(f *fabriccore.MergeFacts) {
			conflicted(f)
			f.RemainingRead, f.Remaining = true, []string{"a"}
		}
		unlisted := func(f *fabriccore.MergeFacts) {
			conflicted(f)
			f.RemainingRead = true
		}
		gone := func(f *fabriccore.MergeFacts) {
			clean := false
			f.Recorded = fabriccore.ConcludeSideFacts{MergeHeadsRead: true, MergeHeads: []string{"other"}, Head: "start", SourceInHead: &clean}
		}
		incomplete := func(f *fabriccore.MergeFacts) {
			f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WeftOutcome = "" })
		}
		unlanded := func(f *fabriccore.MergeFacts) { f.Conclude = fabriccore.ConcludeSideFacts{Head: "start"} }
		landed := func(f *fabriccore.MergeFacts) {
			f.Conclude = fabriccore.ConcludeSideFacts{Head: "landed", MergeHeadPresent: &no, HeadParentsRead: true, HeadParents: []string{"start", "src"}}
		}
		heads := func(f *fabriccore.MergeFacts) { f.HeadsRead, f.CodeHead, f.RecordsHead = true, "head", "rhead" }
		conclude := func(message string) fabriccore.Answer {
			return fabriccore.Answer{
				Actions: []fabriccore.Action{{Kind: fabriccore.ActionMergeConclude, Message: message}},
				Reread:  []fabriccore.Field{fabriccore.FieldMergeConclude},
			}
		}
		write := func(sha string) fabriccore.Action {
			return fabriccore.Action{
				Kind: fabriccore.ActionMergeRecordWrite, Ref: sha,
				Record: record(func(r *fabriccore.MergeRecord) { r.WarpCommitted = sha }),
			}
		}
		checkFlow(t, fabriccore.MergeContinueRule, []flowRow{
			{"TheRecordComesFirst", snapshot(none, nil), locked(fabriccore.FieldMergeRecord)},
			{"NoRecordReadsTheForeignProbes", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = absent }), locked(fabriccore.FieldMergeForeign)},
			{"NoRecordEndsAfterTheProbes", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = probed }), done},
			{"ARecordReadsBothSidesConflicts", snapshot(ready, func(f *fabriccore.MergeFacts) { f.ConflictsRead = false }), locked(fabriccore.FieldMergeBothConflicts)},
			{"AStandingConflictReadsTheList", snapshot(ready, conflicted), locked(fabriccore.FieldMergeRemaining)},
			{"ThenTheRecordedMerge", snapshot(ready, func(f *fabriccore.MergeFacts) { f.Recorded = fabriccore.ConcludeSideFacts{} }), locked(fabriccore.FieldMergeRecorded)},
			{"AConflictEndsTheFlow", snapshot(ready, listed), done},
			{"AGoneMergeEndsTheFlow", snapshot(ready, gone), done},
			{"AnIncompleteAttemptEndsTheFlow", snapshot(ready, incomplete), done},
			{"AStagedSideReadsTheAdoptionFacts", snapshot(ready, nil), locked(fabriccore.FieldMergeConclude)},
			{"AnUnlandedConcludeTakesTheRecordsMessage", snapshot(ready, unlanded), conclude("recorded")},
			{"AToldMessageWins", snapshot(ready, func(f *fabriccore.MergeFacts) {
				unlanded(f)
				f.Message = "told"
			}), conclude("told")},
			{"ALandedConcludeIsAdopted", snapshot(ready, landed), list(write("landed"))},
			{"TheCommitIsSaved", snapshot(ready, func(f *fabriccore.MergeFacts) { f.Concluded = "made" }), list(write("made"))},
			{"AFailedConcludeEndsTheFlow", snapshot(ready, unlanded, ranActions(true, fabriccore.Action{Kind: fabriccore.ActionMergeConclude})...), done},
			{"TheSavedCommitIsFollowedByTheHeads", snapshot(ready, nil, ranActions(false, write("made"))...), locked(fabriccore.FieldMergeHeads)},
			{"ARecordedCommitIsNotConcludedAgain", snapshot(ready, func(f *fabriccore.MergeFacts) {
				f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WarpCommitted = "made" })
			}), locked(fabriccore.FieldMergeHeads)},
			{"AFastForwardCommitsNothing", snapshot(ready, func(f *fabriccore.MergeFacts) {
				f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WarpOutcome = fabriccore.MergeOutcomeFastForwarded })
			}), locked(fabriccore.FieldMergeHeads)},
			{"TheCorrespondenceIsWrittenBeforeTheDelete", snapshot(ready, heads, ranActions(false, write("made"))...), list(correspondence, drop)},
			{"TheDeletedRecordEndsTheFlow", snapshot(ready, heads, ranActions(false, write("made"), correspondence, drop)...), done},
		})
		verdicts(t, []verdictRow{
			{"NoMerge", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = probed }), noMerge},
			{"Foreign", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = foreign }), foreignStop},
			{"UnresolvedWithTheList", snapshot(ready, listed), guard([]string{"a"}, fabriccore.MergeReasonUnresolvedConflicts)},
			{"UnresolvedWithNoList", snapshot(ready, unlisted), guard(nil, fabriccore.MergeReasonUnresolvedConflicts)},
			{"Gone", snapshot(ready, gone), guard(nil, fabriccore.MergeReasonRecordedMergeGone)},
			{"AttemptIncomplete", snapshot(ready, incomplete), guard(nil, fabriccore.MergeReasonAttemptIncomplete)},
			{"EveryReasonSorted", snapshot(ready, func(f *fabriccore.MergeFacts) {
				incomplete(f)
				gone(f)
				unlisted(f)
			}), guard(nil, fabriccore.MergeReasonRecordedMergeGone, fabriccore.MergeReasonAttemptIncomplete, fabriccore.MergeReasonUnresolvedConflicts)},
			{"Committed", snapshot(ready, nil, ranActions(false, write("made"), drop)...), fabriccore.MergeOutcome{Committed: true}},
			{"UpToDateOnTheRecordRead", snapshot(ready, func(f *fabriccore.MergeFacts) {
				f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WarpOutcome = fabriccore.MergeOutcomeAlreadyUpToDate })
			}), fabriccore.MergeOutcome{AlreadyUpToDate: true}},
		})
	})

	t.Run("Abort", func(t *testing.T) {
		t.Parallel()
		none := fabriccore.MergeFacts{Verb: fabriccore.MergeVerbAbort}
		// staged holds a record staged on both sides, with neither head read.
		staged := fabriccore.MergeFacts{Verb: fabriccore.MergeVerbAbort, Locked: fabriccore.MergePairFacts{
			RecordRead: true,
			Record:     record(func(r *fabriccore.MergeRecord) { r.WeftOutcome = fabriccore.MergeOutcomeStaged }),
		}}
		codeAt := func(head string) func(*fabriccore.MergeFacts) {
			return func(f *fabriccore.MergeFacts) { f.Conclude.Head = head }
		}
		bothAt := func(code, records string) func(*fabriccore.MergeFacts) {
			return func(f *fabriccore.MergeFacts) { f.Conclude.Head, f.RecordsConclude.Head = code, records }
		}
		// unreached holds a record whose records outcome is empty and whose code side is staged at its start.
		unreached := func(f *fabriccore.MergeFacts) {
			f.Locked.Record = record(func(r *fabriccore.MergeRecord) { r.WeftOutcome = "" })
			f.Conclude.Head = "start"
		}
		checkFlow(t, fabriccore.MergeAbortRule, []flowRow{
			{"TheRecordComesFirst", snapshot(none, nil), locked(fabriccore.FieldMergeRecord)},
			{"NoRecordReadsTheForeignProbes", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = absent }), locked(fabriccore.FieldMergeForeign)},
			{"NoRecordEndsAfterTheProbes", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = probed }), done},
			{"TheCodeSideIsReadFirst", snapshot(staged, nil), locked(fabriccore.FieldMergeLanded)},
			{"ThenTheRecordsSideEvenAfterALandedCodeSide", snapshot(staged, codeAt("landed")), locked(fabriccore.FieldMergeRecordsLanded)},
			{"ALandedCodeSideEndsTheFlow", snapshot(staged, bothAt("landed", "rstart")), done},
			{"ALandedRecordsSideEndsTheFlow", snapshot(staged, bothAt("start", "landed")), done},
			{"AnUnreachedRecordsSideIsResetAndDeleted", snapshot(staged, unreached), list(reset, drop)},
			{"AFailedResetKeepsTheRecord", snapshot(staged, unreached, ranActions(true, reset)...), done},
			{"TheResetEndsTheFlow", snapshot(staged, unreached, ranActions(false, reset, drop)...), done},
		})
		verdicts(t, []verdictRow{
			{"NoMerge", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = probed }), noMerge},
			{"Foreign", snapshot(none, func(f *fabriccore.MergeFacts) { f.Locked = foreign }), foreignStop},
			{"CodeSideLanded", snapshot(staged, bothAt("landed", "rstart")), guard(nil, fabriccore.MergeReasonConcludeLanded)},
			{"RecordsSideLanded", snapshot(staged, bothAt("start", "landed")), guard(nil, fabriccore.MergeReasonConcludeLanded)},
			{"Aborted", snapshot(staged, unreached, ranActions(false, reset, drop)...), fabriccore.MergeOutcome{}},
		})
	})

	t.Run("StageResolved", func(t *testing.T) {
		t.Parallel()
		asked := fabriccore.MergeFacts{Verb: fabriccore.MergeVerbStageResolved, Paths: []string{"r", "c"}}
		recorded := fabriccore.MergePairFacts{RecordRead: true, Record: record(nil)}
		listed := func(code, records []string) func(*fabriccore.MergeFacts) {
			return func(f *fabriccore.MergeFacts) {
				f.Early, f.ConflictsRead, f.CodeConflicts, f.RecordsConflicts = recorded, true, code, records
			}
		}
		unrecorded := func(f *fabriccore.MergeFacts) { f.Early, f.ConflictsRead = probed, true }
		stage := func(store fabriccore.Store, paths ...string) fabriccore.Action {
			return fabriccore.Action{Kind: fabriccore.ActionStageResolved, Store: store, Paths: paths}
		}
		both := listed([]string{"c"}, []string{"r"})
		stray := listed([]string{"c"}, nil)
		checkFlow(t, fabriccore.MergeStageResolvedRule, []flowRow{
			{"NoPathsAskForNothing", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Paths = nil }), done},
			{"TheRecordComesFirst", snapshot(asked, nil), before(fabriccore.FieldMergeRecord)},
			{"NoRecordReadsTheForeignProbes", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = absent }), before(fabriccore.FieldMergeForeign)},
			{"ForeignStateEndsTheFlow", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = foreign }), done},
			{"NoRecordStillReadsTheConflicts", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = probed }), before(fabriccore.FieldMergeBothConflicts)},
			{"BothBatchesInSideOrder", snapshot(asked, both), list(stage(fabriccore.StoreCode, "c"), stage(fabriccore.StoreRecords, "r"))},
			{"OneSidesBatchAlone", snapshot(asked, listed([]string{"r", "c"}, nil)), list(stage(fabriccore.StoreCode, "r", "c"))},
			{"AStrayPathStagesNothing", snapshot(asked, stray), done},
			{"AStagedCallEndsTheFlow", snapshot(asked, both, ranActions(false, stage(fabriccore.StoreCode, "c"))...), done},
		})
		verdicts(t, []verdictRow{
			{"NoPaths", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Paths = nil }), fabriccore.MergeOutcome{}},
			{"Foreign", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = foreign }), foreignStop},
			{"StrayPath", snapshot(asked, stray), fabriccore.MergeOutcome{Stop: fabriccore.MergeStopNotConflicted, Path: "r"}},
			{"NoRecordEndsOnTheFirstPath", snapshot(asked, unrecorded), fabriccore.MergeOutcome{Stop: fabriccore.MergeStopNotConflicted, Path: "r"}},
			{"Staged", snapshot(asked, both), fabriccore.MergeOutcome{}},
		})
		const wantText = "r is not a conflicted path in this merge; pass paths exactly as the conflicts list reported them"
		if got := fabriccore.NotConflictedText("r"); got != wantText {
			t.Errorf("NotConflictedText(r) = %q; want %q", got, wantText)
		}
	})

	t.Run("StageTracked", func(t *testing.T) {
		t.Parallel()
		asked := fabriccore.MergeFacts{Verb: fabriccore.MergeVerbStageTracked}
		recorded := func(f *fabriccore.MergeFacts) {
			f.Early = fabriccore.MergePairFacts{RecordRead: true, Record: record(nil)}
		}
		tracked := fabriccore.Action{Kind: fabriccore.ActionStageTracked}
		checkFlow(t, fabriccore.MergeStageTrackedRule, []flowRow{
			{"TheRecordComesFirst", snapshot(asked, nil), before(fabriccore.FieldMergeRecord)},
			{"NoRecordReadsTheForeignProbes", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = absent }), before(fabriccore.FieldMergeForeign)},
			{"NoRecordStagesNothing", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = probed }), done},
			{"ARecordStages", snapshot(asked, recorded), list(tracked)},
			{"AStagedCallEndsTheFlow", snapshot(asked, recorded, ranActions(false, tracked)...), done},
		})
		verdicts(t, []verdictRow{
			{"NoMerge", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = probed }), noMerge},
			{"Foreign", snapshot(asked, func(f *fabriccore.MergeFacts) { f.Early = foreign }), foreignStop},
			{"Staged", snapshot(asked, recorded), fabriccore.MergeOutcome{}},
		})
	})
}

// verdictRow is one made-up snapshot and what the verb of it returns.
type verdictRow struct {
	name     string
	snapshot fabriccore.Snapshot
	want     fabriccore.MergeOutcome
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
		{name: "RecordsMergeHead", probes: fabriccore.ForeignProbes{RecordsMergeHead: true}, want: foreign, wantOK: true},
		{
			name: "CodeConflicted", probes: fabriccore.ForeignProbes{CodeConflicted: []string{"a"}}, unified: []string{"a"},
			want: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeForeign, Conflicts: []string{"a"}}, wantOK: true,
		},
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
		Early: clean, Locked: clean, GuardsRead: true, SourceFound: true, CodeSource: "src", RecordsSource: "rsrc",
		UpToDate: &no, StartsRead: true, CodeStart: "start", RecordsStart: "rstart",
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
			Verb: verb, Source: "feature", WarpStart: "start", WeftStart: "rstart", WarpSource: "src", WeftSource: "rsrc",
			WarpOutcome: outcome, WeftOutcome: fabriccore.MergeOutcomeAlreadyUpToDate, WarpCommitted: committed,
		}
	}
	write := func(verb, outcome, committed string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionMergeRecordWrite, Record: record(verb, outcome, committed), Ref: committed}
	}
	start := func(verb string, noFastForward bool) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionMergeStart, Record: record(verb, "", ""), NoFastForward: noFastForward}
	}
	const in, into = fabriclayout.MergeVerbMergeIn, fabriclayout.MergeVerbMerge
	// started is the outcomes of an attempt whose outcome was saved, ending in outcome.
	started := func(verb, outcome string, more ...fabriccore.Action) []fabriccore.Outcome {
		actions := []fabriccore.Action{write(verb, "", ""), start(verb, false), write(verb, outcome, "")}
		return ranActions(false, append(actions, more...)...)
	}
	attempted := func(from fabriccore.MergeFacts, outcome string, change func(*fabriccore.MergeFacts)) fabriccore.MergeFacts {
		from.Attempt = outcome
		if change != nil {
			change(&from)
		}
		return from
	}
	pre := func(fields ...fabriccore.Field) fabriccore.Answer {
		return fabriccore.Answer{Phase: fabriccore.PhasePreLock, Read: fields}
	}
	locked := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseUnderLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	attempt := func(verb string, noFastForward bool) fabriccore.Answer {
		return fabriccore.Answer{
			Actions: []fabriccore.Action{write(verb, "", ""), start(verb, noFastForward)},
			Reread:  []fabriccore.Field{fabriccore.FieldMergeAttempt},
		}
	}
	reset := fabriccore.Action{Kind: fabriccore.ActionMergeReset, SHA: "start"}
	drop := fabriccore.Action{Kind: fabriccore.ActionMergeRecordDelete}
	done := fabriccore.Answer{}

	startFailed := []fabriccore.Outcome{
		{Action: write(in, "", ""), Class: fabriccore.OutcomeDone},
		{Action: start(in, false), Class: fabriccore.OutcomeFailed},
	}
	resetFailed := append(append([]fabriccore.Outcome{}, startFailed...), ranActions(true, reset)...)
	// adoption is the facts of a head that is an unrecorded conclude commit of the attempt.
	adoption := fabriccore.ConcludeSideFacts{
		Start: "start", Source: "src", Head: "landed", MergeHeadPresent: &no,
		HeadParentsRead: true, HeadParents: []string{"start", "src"},
	}
	unlanded := fabriccore.ConcludeSideFacts{Start: "start", Source: "src", Head: "start"}
	conclude := fabriccore.Answer{
		Actions: []fabriccore.Action{{Kind: fabriccore.ActionMergeConclude}},
		Reread:  []fabriccore.Field{fabriccore.FieldMergeConclude},
	}
	staged := attempted(ready, fabriccore.MergeOutcomeStaged, nil)
	heads := func(f *fabriccore.MergeFacts) { f.HeadsRead, f.CodeHead, f.RecordsHead = true, "head", "rstart" }
	correspondence := fabriccore.Action{Kind: fabriccore.ActionCorrespondenceWrite, SHA: "head", RecordsSHA: "rstart"}
	unlocked := with(ready, func(f *fabriccore.MergeFacts) {
		f.Locked, f.StartsRead, f.CodeStart, f.RecordsStart = fabriccore.MergePairFacts{}, false, "", ""
	})

	t.Run("MergeIn", func(t *testing.T) {
		t.Parallel()
		checkFlow(t, fabriccore.MergeInRule, []flowRow{
			{"TheGeometryComesFirst", fabriccore.Snapshot{}, pre(fabriccore.FieldMergeGeometry)},
			{"ThenTheRecord", snapshot(fabriccore.MergeFacts{GeometryRead: true}), pre(fabriccore.FieldMergeRecord)},
			{"NoRecordReadsTheForeignProbes", snapshot(fabriccore.MergeFacts{GeometryRead: true, Early: fabriccore.MergePairFacts{RecordRead: true}}), pre(fabriccore.FieldMergeForeign)},
			{"ARecordSkipsTheForeignProbes", snapshot(fabriccore.MergeFacts{GeometryRead: true, Early: fabriccore.MergePairFacts{RecordRead: true, Record: &fabriccore.MergeRecord{}}}), pre(fabriccore.FieldMergeDirty, fabriccore.FieldMergeGuards)},
			{"ForeignStateEndsTheFlow", snapshot(fabriccore.MergeFacts{GeometryRead: true, Early: fabriccore.MergePairFacts{RecordRead: true, ForeignRead: true, Foreign: fabriccore.ForeignProbes{CodeMergeHead: true}}}), done},
			{"AFailedGuardEndsTheFlow", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.Detached, f.UpToDate = true, nil })), done},
			{"PassedGuardsProbeUpToDate", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.UpToDate = nil })), pre(fabriccore.FieldMergeUpToDate)},
			{"UpToDateEndsBeforeTheLock", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.UpToDate = &yes })), done},
			{"TheRecordIsReadAgainUnderTheLock", snapshot(unlocked), locked(fabriccore.FieldMergeRecord)},
			{"ARecordAppearingUnderTheLockEndsTheFlow", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) {
				f.Locked = fabriccore.MergePairFacts{RecordRead: true, Record: &fabriccore.MergeRecord{}}
			})), done},
			{"TheForeignProbesAreReadAgain", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.Locked = fabriccore.MergePairFacts{RecordRead: true} })), locked(fabriccore.FieldMergeForeign)},
			{"ForeignStateUnderTheLockEndsTheFlow", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) {
				f.Locked = fabriccore.MergePairFacts{RecordRead: true, ForeignRead: true, Foreign: fabriccore.ForeignProbes{RecordsConflicted: []string{"a"}}}
			})), done},
			{"TheDirtIsReadAgain", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) {
				f.Locked = fabriccore.MergePairFacts{RecordRead: true, ForeignRead: true}
			})), locked(fabriccore.FieldMergeDirty)},
			{"DirtUnderTheLockEndsTheFlow", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) {
				f.Locked.DirtyRead, f.Locked.RecordRead, f.Locked.ForeignRead, f.Locked.DirtyPaths = true, true, true, []string{"a"}
			})), done},
			{"ThenTheStarts", snapshot(with(ready, func(f *fabriccore.MergeFacts) { f.StartsRead = false })), locked(fabriccore.FieldMergeStarts)},
			{"TheRecordIsWrittenBeforeTheStart", snapshot(ready), attempt(in, false)},
			{"AFailedRecordWriteEndsTheFlow", snapshot(ready, ranActions(true, write(in, "", ""))...), done},
			{"AFailedStartIsUndone", snapshot(ready, startFailed...), list(reset, drop)},
			{"AFailedResetKeepsTheRecord", snapshot(ready, resetFailed...), done},
			{"TheOutcomeIsSaved", snapshot(attempted(ready, fabriccore.MergeOutcomeStaged, nil), ranActions(false, write(in, "", ""), start(in, false))...), list(write(in, fabriccore.MergeOutcomeStaged, ""))},
			{"AConflictReadsTheConflictedPaths", snapshot(attempted(ready, fabriccore.MergeOutcomeConflicted, nil), started(in, fabriccore.MergeOutcomeConflicted)...), locked(fabriccore.FieldMergeConflicts)},
			{"AReadConflictEndsTheFlow", snapshot(attempted(ready, fabriccore.MergeOutcomeConflicted, func(f *fabriccore.MergeFacts) { f.ConflictsRead = true }), started(in, fabriccore.MergeOutcomeConflicted)...), done},
			{"AStagedAttemptReadsTheAdoptionFacts", snapshot(staged, started(in, fabriccore.MergeOutcomeStaged)...), locked(fabriccore.FieldMergeConclude)},
			{"AnUnlandedConcludeIsCommitted", snapshot(attempted(staged, fabriccore.MergeOutcomeStaged, func(f *fabriccore.MergeFacts) { f.Conclude = unlanded }), started(in, fabriccore.MergeOutcomeStaged)...), conclude},
			{"ALandedConcludeIsAdopted", snapshot(attempted(staged, fabriccore.MergeOutcomeStaged, func(f *fabriccore.MergeFacts) { f.Conclude = adoption }), started(in, fabriccore.MergeOutcomeStaged)...), list(write(in, fabriccore.MergeOutcomeStaged, "landed"))},
			{"TheCommitIsSavedWithItsSHA", snapshot(attempted(staged, fabriccore.MergeOutcomeStaged, func(f *fabriccore.MergeFacts) { f.Conclude, f.Concluded = unlanded, "made" }), started(in, fabriccore.MergeOutcomeStaged, fabriccore.Action{Kind: fabriccore.ActionMergeConclude})...), list(write(in, fabriccore.MergeOutcomeStaged, "made"))},
			{"AFailedConcludeEndsTheFlow", snapshot(staged, ranActions(true, write(in, "", ""), start(in, false), write(in, fabriccore.MergeOutcomeStaged, ""), fabriccore.Action{Kind: fabriccore.ActionMergeConclude})...), done},
			{"TheSavedCommitIsFollowedByTheHeads", snapshot(staged, started(in, fabriccore.MergeOutcomeStaged, write(in, fabriccore.MergeOutcomeStaged, "made"))...), locked(fabriccore.FieldMergeHeads)},
			{"AFastForwardCommitsNothing", snapshot(attempted(ready, fabriccore.MergeOutcomeFastForwarded, nil), started(in, fabriccore.MergeOutcomeFastForwarded)...), locked(fabriccore.FieldMergeHeads)},
			{"TheCorrespondenceIsWrittenBeforeTheDelete", snapshot(attempted(ready, fabriccore.MergeOutcomeFastForwarded, heads), started(in, fabriccore.MergeOutcomeFastForwarded)...), list(correspondence, drop)},
			{"TheDeletedRecordEndsTheFlow", snapshot(attempted(ready, fabriccore.MergeOutcomeFastForwarded, heads), started(in, fabriccore.MergeOutcomeFastForwarded, correspondence, drop)...), done},
		})
	})

	t.Run("Merge", func(t *testing.T) {
		t.Parallel()
		syncing := func(class fabriccore.SyncClass) fabriccore.MergeFacts {
			return with(intoTarget, func(f *fabriccore.MergeFacts) {
				f.SyncClass, f.SyncUpstream, f.StartsRead, f.UpToDate = class, "up", false, nil
			})
		}
		forward := fabriccore.Action{Kind: fabriccore.ActionFastForward, SHA: "up"}
		rows := []flowRow{
			{"TheRecordComesFirst", fabriccore.Snapshot{}, pre(fabriccore.FieldMergeRecord)},
			{"TheFetchPrecedesTheLock", snapshot(with(syncing(""), func(f *fabriccore.MergeFacts) {
				f.Locked, f.Fetched = fabriccore.MergePairFacts{}, false
			})), pre(fabriccore.FieldMergeFetch)},
			{"TheFetchedSideIsReadUnderTheLock", snapshot(with(syncing(""), func(f *fabriccore.MergeFacts) {
				f.Locked = fabriccore.MergePairFacts{}
			})), locked(fabriccore.FieldMergeRecord)},
			{"TheSyncFollowsTheRechecks", snapshot(syncing("")), locked(fabriccore.FieldMergeSync)},
			{"ABehindSideIsFastForwarded", snapshot(syncing(fabriccore.SyncBehind)), list(forward)},
			{"AFailedFastForwardEndsTheFlow", snapshot(syncing(fabriccore.SyncBehind), ranActions(true, forward)...), done},
			{"AFastForwardedSideReadsItsStarts", snapshot(syncing(fabriccore.SyncBehind), ranActions(false, forward)...), locked(fabriccore.FieldMergeStarts)},
			{"ADivergedSideEndsTheFlow", snapshot(syncing(fabriccore.SyncDiverged)), done},
			{"AnAheadSideReadsItsStarts", snapshot(syncing(fabriccore.SyncAhead)), locked(fabriccore.FieldMergeStarts)},
			{"UpToDateIsProbedAfterTheSync", snapshot(with(intoTarget, func(f *fabriccore.MergeFacts) { f.UpToDate = nil })), locked(fabriccore.FieldMergeUpToDate)},
			{"UpToDateAfterTheSyncEndsTheFlow", snapshot(with(intoTarget, func(f *fabriccore.MergeFacts) { f.UpToDate = &yes })), done},
			{"AConflictIsUndone", snapshot(attempted(intoTarget, fabriccore.MergeOutcomeConflicted, nil), started(into, fabriccore.MergeOutcomeConflicted)...), list(reset, drop)},
			{"AnUndoneConflictEndsTheFlow", snapshot(attempted(intoTarget, fabriccore.MergeOutcomeConflicted, nil), started(into, fabriccore.MergeOutcomeConflicted, reset, drop)...), done},
		}
		for _, tt := range []struct {
			name                  string
			squash, noFastForward bool
			want                  bool
		}{
			{"PlainStart", false, false, false},
			{"NoFastForwardStart", false, true, true},
			{"SquashStart", true, false, false},
			{"SquashOverridesNoFastForward", true, true, false},
		} {
			facts := with(intoTarget, func(f *fabriccore.MergeFacts) { f.Squash, f.NoFastForward = tt.squash, tt.noFastForward })
			want := attempt(into, tt.want)
			want.Actions[0].Record.Squash = tt.squash
			want.Actions[1].Record.Squash = tt.squash
			rows = append(rows, flowRow{tt.name, snapshot(facts), want})
		}
		checkFlow(t, fabriccore.MergeRule, rows)
	})

	t.Run("Verdict", func(t *testing.T) {
		t.Parallel()
		guard := func(dirty []string, reasons ...string) fabriccore.MergeOutcome {
			return fabriccore.MergeOutcome{Stop: fabriccore.MergeStopGuard, Reasons: reasons, DirtyPaths: dirty}
		}
		foreign := fabriccore.MergeOutcome{Stop: fabriccore.MergeStopForeign}
		dirt := []string{"a"}
		bothUpToDate := write(in, fabriccore.MergeOutcomeAlreadyUpToDate, "")
		tests := []struct {
			name     string
			snapshot fabriccore.Snapshot
			want     fabriccore.MergeOutcome
		}{
			{"ForeignBeforeTheLock", snapshot(fabriccore.MergeFacts{Early: fabriccore.MergePairFacts{Foreign: fabriccore.ForeignProbes{CodeConflicted: dirt}}}), foreign},
			{"EveryGuardReasonSortedWithTheDirt", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) {
				f.Early.Record, f.Early.DirtyPaths = &fabriccore.MergeRecord{}, dirt
				f.Detached, f.NotSynced, f.SourceFound = true, true, false
			})), guard(dirt, fabriccore.MergeReasonNotSynced, fabriccore.MergeReasonDetachedHead, fabriccore.MergeReasonAlreadyInProgress, fabriccore.MergeReasonSourceNotFound, fabriccore.MergeReasonWorktreeDirty)},
			{"AToldCommitThatDoesNotResolveIsNotFound", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.ToldSHA = "told" })), guard(nil, fabriccore.MergeReasonSourceNotFound)},
			{"AToldCommitThatResolvesIsFound", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) {
				f.ToldSHA, f.ToldResolved, f.SourceFound, f.UpToDate = "told", true, false, &yes
			})), fabriccore.MergeOutcome{AlreadyUpToDate: true}},
			{"ASourceWithNoRecordsCounterpartHasNoReason", snapshot(with(unlocked, func(f *fabriccore.MergeFacts) { f.RecordsSource, f.UpToDate = "", &yes })), fabriccore.MergeOutcome{AlreadyUpToDate: true}},
			{"ARecordUnderTheLock", snapshot(with(ready, func(f *fabriccore.MergeFacts) { f.Locked.Record = &fabriccore.MergeRecord{} })), guard(nil, fabriccore.MergeReasonAlreadyInProgress)},
			{"ForeignUnderTheLock", snapshot(with(ready, func(f *fabriccore.MergeFacts) { f.Locked.Foreign.RecordsMergeHead = true })), foreign},
			{"DirtUnderTheLock", snapshot(with(ready, func(f *fabriccore.MergeFacts) { f.Locked.DirtyPaths = dirt })), guard(dirt, fabriccore.MergeReasonWorktreeDirty)},
			{"DivergedAfterTheFetch", snapshot(with(intoTarget, func(f *fabriccore.MergeFacts) { f.SyncClass = fabriccore.SyncDiverged })), guard(nil, fabriccore.MergeReasonNotSynced)},
			{"AMergeInConflictListsItsPaths", snapshot(attempted(ready, fabriccore.MergeOutcomeConflicted, func(f *fabriccore.MergeFacts) { f.CodeConflicts = []string{"b", "a"} })), fabriccore.MergeOutcome{Conflicts: []string{"a", "b"}}},
			{"AMergeConflictRequiresAMergeIn", snapshot(attempted(intoTarget, fabriccore.MergeOutcomeConflicted, nil)), fabriccore.MergeOutcome{Stop: fabriccore.MergeStopMergeInRequired}},
			{"ACommitOnTheRecordIsCommitted", snapshot(staged, started(in, fabriccore.MergeOutcomeStaged, write(in, fabriccore.MergeOutcomeStaged, "made"), drop)...), fabriccore.MergeOutcome{Committed: true}},
			{"BothSidesUpToDateOnTheRecord", snapshot(attempted(ready, fabriccore.MergeOutcomeAlreadyUpToDate, nil), ranActions(false, bothUpToDate, drop)...), fabriccore.MergeOutcome{AlreadyUpToDate: true}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.MergeVerdict(tt.snapshot); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("MergeVerdict() = %+v; want %+v", got, tt.want)
				}
			})
		}
	})
}
