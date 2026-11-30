// replay_test.go tests the classification of a records replay's local commits, its flow and its verdict.

package fabriccore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReplayClassification(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	label := "(0123456789ab production /bin/lym)"
	stencil := fabriclayout.StencilsSubtreeRel() + "/loom/a.md"
	spec := fabriclayout.SpecsSubtreeRel() + "/loom/spec.md"

	if got, want := fabriclayout.SeedCommitMessage("stencils", label), "lym: seed stencils "+label; got != want {
		t.Errorf("SeedCommitMessage() = %q; want %q", got, want)
	}
	if got, want := fabriclayout.SyncCommitMessage("specs", label), "lym: sync specs "+label; got != want {
		t.Errorf("SyncCommitMessage() = %q; want %q", got, want)
	}

	seeds := []struct {
		name    string
		message string
		paths   []string
		want    bool
	}{
		{"LabelledSeedOfStencils", fabriclayout.SeedCommitMessage("stencils", label), []string{stencil}, true},
		{"LabelledSeedWithABody", fabriclayout.SeedCommitMessage("specs", label) + "\n\nbody", []string{stencil, spec}, true},
		{"BareSeedFromAPreChangeBinary", "lym: seed stencils", []string{stencil}, false},
		{"EmptyLabel", "lym: seed stencils ()", []string{stencil}, false},
		{"SyncCommit", fabriclayout.SyncCommitMessage("stencils", label), []string{stencil}, false},
		{"HubWideConfigCommit", "lym: hub config " + label, []string{"_lym/config/x.yaml"}, false},
		{"PathOutsideTheSubtrees", fabriclayout.SeedCommitMessage("stencils", label), []string{stencil, "board.json"}, false},
		{"NoPaths", fabriclayout.SeedCommitMessage("stencils", label), nil, false},
	}
	for _, tt := range seeds {
		t.Run("IsSeedCommit_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.IsSeedCommit(tt.message, tt.paths); got != tt.want {
				t.Errorf("IsSeedCommit(%q, %q) = %v; want %v", tt.message, tt.paths, got, tt.want)
			}
		})
	}

	dirs := map[string]string{"b": "runs/b", "a": "runs/a"}
	slugs := []struct {
		name     string
		paths    []string
		dirs     map[string]string
		want     string
		wantEach bool
	}{
		{"AllUnderOneRun", []string{"runs/b/x", "runs/b/y"}, dirs, "b", true},
		{"OnePathOutsideEveryRun", []string{"runs/b/x", "notes/y"}, dirs, "", false},
		{"UnderTwoRunsNamesTheFirstPathsRun", []string{"runs/a/x", "runs/b/y"}, dirs, "a", true},
		{"NestedDirectoriesNameTheFirstSlugInOrder", []string{"runs/a/x"}, map[string]string{"z": "runs", "a": "runs/a"}, "a", true},
		{"NoPaths", nil, dirs, "", false},
		{"NoEndedRuns", []string{"runs/a/x"}, nil, "", false},
	}
	for _, tt := range slugs {
		t.Run("EndedRunSlug_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got, each := fabriccore.EndedRunSlug(tt.paths, tt.dirs); got != tt.want || each != tt.wantEach {
				t.Errorf("EndedRunSlug(%q) = %q, %v; want %q, %v", tt.paths, got, each, tt.want, tt.wantEach)
			}
		})
	}

	ended := map[string]string{"a": "done", "b": "removed"}
	runs := []struct {
		name string
		runs []string
		want bool
	}{
		{"NoRuns", nil, false},
		{"AllEnded", []string{"a", "b"}, true},
		{"OneLive", []string{"a", "c"}, false},
	}
	for _, tt := range runs {
		t.Run("RunsAllEnded_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.RunsAllEnded(tt.runs, ended); got != tt.want {
				t.Errorf("RunsAllEnded(%q) = %v; want %v", tt.runs, got, tt.want)
			}
		})
	}

	asides := []struct{ name, replayer, entry, want string }{
		{"LedgerEntry", "board", "x", "x"},
		{"LedgerFindingWithNoEntry", "board", "", ""},
		{"OtherReplayer", "heddle", "x", "replayer/heddle"},
	}
	for _, tt := range asides {
		t.Run("ClaimedAsideSlug_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.ClaimedAsideSlug("board", tt.replayer, tt.entry); got != tt.want {
				t.Errorf("ClaimedAsideSlug(board, %q, %q) = %q; want %q", tt.replayer, tt.entry, got, tt.want)
			}
		})
	}
}

// replaySnapshot is a snapshot of the facts and outcomes given, with every required seam supplied.
func replaySnapshot(facts fabriccore.ReplayFacts, outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
	return fabriccore.Snapshot{
		Seams:    map[fabriccore.RequiredSeam]bool{fabriccore.SeamRunRecordPaths: true, fabriccore.SeamStatusCodec: true},
		Replay:   facts,
		Outcomes: outcomes,
	}
}

func TestReplayFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	underLock := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseUnderLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }

	ahead := fabriccore.ReplayFacts{Store: fabriccore.StoreRecords, AheadRead: true, Ahead: []string{"c1"}, UpstreamSHA: "up", Start: "start"}
	with := func(base fabriccore.ReplayFacts, change func(*fabriccore.ReplayFacts)) fabriccore.ReplayFacts {
		change(&base)
		return base
	}

	endedA := with(ahead, func(f *fabriccore.ReplayFacts) { f.Ended = map[string]string{"a": "done"} })
	handedOver := with(ahead, func(f *fabriccore.ReplayFacts) { f.Ended = map[string]string{"a": fabriccore.EndedHandedOver} })
	checked := func(check fabriccore.ReplayFinalizeCheck) fabriccore.ReplayFacts {
		check.Slug = "a"
		return with(endedA, func(f *fabriccore.ReplayFacts) { f.Narrowed = []fabriccore.ReplayFinalizeCheck{check} })
	}
	atFinalize := fabriclayout.RunStatusRows{CurrentProducer: "Finalize"}

	weft := with(ahead, func(f *fabriccore.ReplayFacts) {
		f.Ahead = []string{"c1", "c2"}
		f.CommitsRead = true
		f.Ended = map[string]string{"a": fabriccore.EndedHandedOver}
		f.RunDirs = map[string]string{"a": "runs/a"}
		f.Commits = []fabriccore.ReplayCommit{{SHA: "c1", Paths: []string{"runs/a/x"}}, {SHA: "c2", Paths: []string{"notes/y"}}}
	})
	tag := fabriccore.Action{Kind: fabriccore.ActionSetAsideTag, Store: fabriccore.StoreRecords, Ref: "a", SHA: "c1"}
	weftPick := fabriccore.Action{Kind: fabriccore.ActionReplayPick, Store: fabriccore.StoreRecords, SHA: "up"}

	claimed := func(sha string, runs ...string) fabriccore.ReplayCommit {
		return fabriccore.ReplayCommit{SHA: sha, Message: "msg " + sha, Paths: []string{"board.json"}, Claimants: map[string]string{"board.json": "board"}, Runs: runs}
	}
	seedMessage := fabriclayout.SeedCommitMessage("stencils", "(x)")
	bolt := with(ahead, func(f *fabriccore.ReplayFacts) {
		f.Store, f.LedgerName, f.CommitsRead = fabriccore.StoreBolt, "board", true
		f.Commits = []fabriccore.ReplayCommit{{SHA: "seed", Message: seedMessage, Paths: []string{fabriclayout.StencilsSubtreeRel() + "/a.md"}}}
	})
	allEndedRuns := with(bolt, func(f *fabriccore.ReplayFacts) {
		f.Ended = map[string]string{"a": fabriccore.EndedHandedOver}
		f.Commits = []fabriccore.ReplayCommit{claimed("c1", "a")}
	})
	byEntry := with(bolt, func(f *fabriccore.ReplayFacts) { f.Commits = append(f.Commits, claimed("c1", "b")) })
	baseline := with(byEntry, func(f *fabriccore.ReplayFacts) { f.BaselineRead, f.AfterPicks = true, "picked" })
	applied := func(answers ...fabriccore.ReplayApplied) fabriccore.ReplayFacts {
		return with(baseline, func(f *fabriccore.ReplayFacts) { f.Applied = map[string][]fabriccore.ReplayApplied{"c1": answers} })
	}
	lost := fabriccore.ReplayApplied{Replayer: "board", Lost: []fabriclayout.ReplayFinding{{Entry: "x"}}}
	refused := fabriccore.ReplayApplied{Replayer: "heddle", Refused: []fabriclayout.ReplayFinding{{Entry: "y"}}}

	boltPick := fabriccore.Action{Kind: fabriccore.ActionReplayPick, Store: fabriccore.StoreBolt, SHA: "up"}
	apply := fabriccore.Action{Kind: fabriccore.ActionByEntryApply, Store: fabriccore.StoreBolt, SHA: "c1"}
	asideTag := func(slug string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionSetAsideTag, Store: fabriccore.StoreBolt, Ref: slug, SHA: "c1"}
	}
	commit := fabriccore.Action{Kind: fabriccore.ActionByEntryCommit, Store: fabriccore.StoreBolt, SHA: "c1", Message: "msg c1"}
	restore := fabriccore.Action{Kind: fabriccore.ActionReplayRestore, Store: fabriccore.StoreBolt, SHA: "start"}
	picked := ranActions(false, boltPick)
	appliedRun := ranActions(false, boltPick, apply)

	checkFlow(t, fabriccore.ReplayRule, []flowRow{
		{"TheCommitsAheadAreAskedFirst", fabriccore.Snapshot{}, underLock(fabriccore.FieldReplayAhead)},
		{"NothingAheadEndsTheFlow", replaySnapshot(fabriccore.ReplayFacts{AheadRead: true}), fabriccore.Answer{}},
		{"TheSeamsAreAskedForAnEndedRun", fabriccore.Snapshot{Replay: endedA}, underLock(fabriccore.FieldSeams)},
		{"AnUnsuppliedCodecIsRefused", fabriccore.Snapshot{Seams: map[fabriccore.RequiredSeam]bool{fabriccore.SeamRunRecordPaths: true}, Replay: endedA},
			fabriccore.Answer{Refusal: &fabriccore.Refusal{
				Reason: "fabric's required seams are not supplied: status_codec",
				WayForward: "way forward: build the hub through internal/hubforge, which installs the seams once per test binary, " +
					"or call hubforge.InstallRequiredSeams before the verb",
			}}},
		{"AHandedOverRunAloneIsNotNarrowed", fabriccore.Snapshot{Replay: handedOver}, underLock(fabriccore.FieldReplayCommits)},
		{"ThePairsStatusIsAsked", replaySnapshot(endedA), underLock(fabriccore.FieldFinalizePair)},
		{"APairAtFinalizeAsksItsParent", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{PairFound: true, PairRows: atFinalize})), underLock(fabriccore.FieldFinalizeParent)},
		{"ARunNotYetEnteredAsksThePrime", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{})), underLock(fabriccore.FieldFinalizePrime)},
		{"AParentWithoutTheWorkAsksThePrime", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{PairFound: true, PairRows: atFinalize, ParentRead: true})), underLock(fabriccore.FieldFinalizePrime)},
		{"AFailedReadCountsAsEntered", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{Failed: true})), underLock(fabriccore.FieldReplayCommits)},
		{"AJudgedSetAsksTheCommits", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{PrimeRead: true})), underLock(fabriccore.FieldReplayCommits)},
		{"AWeftCommitUnderALiveRunIsTaggedBeforeThePick", replaySnapshot(weft), list(tag, weftPick)},
		{"ABoltSeedCommitIsDropped", replaySnapshot(bolt), list(boltPick)},
		{"AClaimedCommitOfEndedRunsIsTagged", replaySnapshot(allEndedRuns), list(asideTag("a"), boltPick)},
		{"AFailedPickEndsTheFlow", replaySnapshot(bolt, ranActions(true, boltPick)...), fabriccore.Answer{}},
		{"AWeftReplayReadsNothingAfterThePick", replaySnapshot(weft, ranActions(false, tag, weftPick)...), fabriccore.Answer{}},
		{"ABoltReplayAsksTheBaselineAfterThePick", replaySnapshot(bolt, picked...), underLock(fabriccore.FieldReplayBaseline)},
		{"AByEntryStepAsksTheBaselineFirst", replaySnapshot(byEntry, picked...), underLock(fabriccore.FieldReplayBaseline)},
		{"ThenTheApplyAlone", replaySnapshot(baseline, picked...), list(apply)},
		{"ALossListsTheTagThenTheCommit", replaySnapshot(applied(lost), appliedRun...), list(asideTag("x"), commit)},
		{"ARefusalOfAnotherReplayerNamesIt", replaySnapshot(applied(refused), appliedRun...), list(asideTag("replayer/heddle"), commit)},
		{"AnAllEmptyApplyListsNoCommit", replaySnapshot(applied(fabriccore.ReplayApplied{Replayer: "board", Empty: true}), appliedRun...), underLock(fabriccore.FieldReplayEnd)},
		{"AFailedByEntryCommitListsTheRestore", replaySnapshot(applied(lost), ranActions(true, boltPick, apply, asideTag("x"), commit)...), list(restore)},
		{"AFailedBaselineReadListsTheRestore", replaySnapshot(with(baseline, func(f *fabriccore.ReplayFacts) { f.BaselineErr = errors.New("no tip") }), picked...), list(restore)},
		{"AFailedEndReadListsTheRestore", replaySnapshot(with(applied(), func(f *fabriccore.ReplayFacts) { f.EndRead, f.EndErr = true, errors.New("no tip") }), picked...), list(restore)},
		{"ARunRestoreEndsTheFlow", replaySnapshot(applied(lost), ranActions(false, boltPick, restore)...), fabriccore.Answer{}},
		{"TheEndTipIsAskedLast", replaySnapshot(applied(lost), ranActions(false, boltPick, apply, asideTag("x"), commit)...), underLock(fabriccore.FieldReplayEnd)},
	})

	ended := with(applied(lost), func(f *fabriccore.ReplayFacts) {
		f.EndRead, f.End, f.Tags = true, "end", map[string]string{"c1": "set-aside/x/c1"}
	})
	conflicted := with(weft, func(f *fabriccore.ReplayFacts) {
		f.Conflicts, f.Tags = []string{"notes/y"}, map[string]string{"c1": "set-aside/a/c1"}
	})
	dirtyRun := ranActions(true, tag, weftPick)
	dirtyRun[1].Class = fabriccore.OutcomeReplayDirty
	refusedRestore := ranActions(true, boltPick, apply)
	refusedRestore = append(refusedRestore, ranActions(true, restore)...)

	aside := []fabriccore.ReplaySetAside{{Commit: "c1", Slug: "a", Tag: "set-aside/a/c1"}}
	checkVerdicts(t, "Verdict_", fabriccore.ReplayVerdict, []flowVerdictRow[fabriccore.ReplayResult]{
		{"DoneWeftReplay", replaySnapshot(with(weft, func(f *fabriccore.ReplayFacts) { f.Tags = map[string]string{"c1": "set-aside/a/c1"} }), ranActions(false, tag, weftPick)...),
			fabriccore.ReplayResult{Replayed: []string{"c2"}, SetAside: aside}},
		{"DoneBoltReplayWithASeedAndAByEntryCommit", replaySnapshot(ended, ranActions(false, boltPick, apply, asideTag("x"), commit)...),
			fabriccore.ReplayResult{
				Replayed: []string{"c1"}, Dropped: []string{"seed"}, SeedDropped: []string{"seed"},
				SetAside: []fabriccore.ReplaySetAside{{Commit: "c1", Slug: "x", Tag: "set-aside/x/c1"}},
				Lost:     lost.Lost, Moved: true,
			}},
		{"ConflictedPick", replaySnapshot(conflicted, slices.Concat(ranActions(false, tag), ranActions(true, weftPick))...),
			fabriccore.ReplayResult{SetAside: aside, Conflicts: []string{"notes/y"}, Stop: fabriccore.OutcomeFailed}},
		{"DirtyPick", replaySnapshot(weft, dirtyRun...),
			fabriccore.ReplayResult{SetAside: []fabriccore.ReplaySetAside{{Commit: "c1", Slug: "a"}}, Stop: fabriccore.OutcomeReplayDirty}},
		{"RefusedRestore", replaySnapshot(applied(), refusedRestore...),
			fabriccore.ReplayResult{Dropped: []string{"seed"}, SeedDropped: []string{"seed"}, Stop: fabriccore.OutcomeFailed}},
	})
}
