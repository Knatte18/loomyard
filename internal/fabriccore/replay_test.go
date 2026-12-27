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

	seeds := []struct {
		name    string
		message string
		paths   []string
		want    bool
	}{
		{"LabelledSeedOfBothSubtrees", fabriclayout.SeedCommitMessage("stencils", label), []string{stencil, spec}, true},
		{"BareSeedFromAPreChangeBinary", "lym: seed stencils", []string{stencil}, false},
		{"SyncCommit", fabriclayout.SyncCommitMessage("stencils", label), []string{stencil}, false},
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
		{"NoPaths", nil, dirs, "", false},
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
}

// replaySnapshot returns a snapshot of the facts and outcomes given, with every required seam supplied.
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

	ahead := fabriccore.ReplayFacts{Store: fabriccore.StoreRecords, Dir: "dir", AheadRead: true, Ahead: []string{"c1"}, UpstreamSHA: "up", Start: "start"}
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
	tag := fabriccore.Action{Kind: fabriccore.ActionTag, Local: true, Store: fabriccore.StoreRecords, Path: "dir", Slug: "a", SHA: "c1"}
	// pick returns the pick of commits onto the upstream, refusing a change on any of paths.
	pick := func(store fabriccore.Store, commits []string, paths ...string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionReplayPick, Store: store, Path: "dir", SHA: "up", Before: "start", Commits: commits, Paths: paths}
	}
	weftPick := pick(fabriccore.StoreRecords, []string{"c2"}, "runs/a/x", "notes/y")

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
	lost := fabriccore.ReplayApplied{Replayer: "board", Lost: []fabriclayout.ReplayFinding{{Entry: "x"}}}
	refused := fabriccore.ReplayApplied{Replayer: "heddle", Refused: []fabriclayout.ReplayFinding{{Entry: "y"}}}

	boltPick := pick(fabriccore.StoreBolt, nil, fabriclayout.StencilsSubtreeRel()+"/a.md")
	apply := fabriccore.Action{Kind: fabriccore.ActionByEntryApply, Store: fabriccore.StoreBolt, Path: "dir", SHA: "c1", Paths: []string{"board.json"}}
	asideTag := func(slug string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionTag, Local: true, Store: fabriccore.StoreBolt, Path: "dir", Slug: slug, SHA: "c1"}
	}
	commit := fabriccore.Action{Kind: fabriccore.ActionByEntryCommit, Store: fabriccore.StoreBolt, Path: "dir", SHA: "c1", Message: "msg c1"}
	restore := fabriccore.Action{Kind: fabriccore.ActionReplayRestore, Store: fabriccore.StoreBolt, Path: "dir", SHA: "start"}
	keep := fabriccore.Action{Kind: fabriccore.ActionReplayKeep, Store: fabriccore.StoreBolt, Path: "dir", SHA: "start"}
	release := func(guarded bool) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionReplayRelease, Store: fabriccore.StoreBolt, Path: "dir", SHA: "start", Guarded: guarded}
	}
	picked := ranActions(false, keep, boltPick)
	// appliedWith returns the keep, the pick and the apply, the replayers answering the apply with answers.
	appliedWith := func(answers ...fabriccore.ReplayApplied) []fabriccore.Outcome {
		run := ranActions(false, keep, boltPick, apply)
		run[2].Produced.Applied = answers
		return run
	}
	byEntryPick := pick(fabriccore.StoreBolt, nil, fabriclayout.StencilsSubtreeRel()+"/a.md", "board.json")
	ended := with(baseline, func(f *fabriccore.ReplayFacts) { f.EndRead, f.End = true, "end" })
	restored := slices.Concat(ranActions(true, keep, boltPick, apply), ranActions(false, restore))
	moveFailed := ranActions(true, keep, boltPick)
	moveFailed[1].Produced.MoveFailed = true
	// taggedAs returns the done outcome of the set-aside tag action, which made tag.
	taggedAs := func(action fabriccore.Action, tag string) fabriccore.Outcome {
		return fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone, Produced: fabriccore.Produced{Tag: tag}}
	}

	checkFlow(t, fabriccore.ReplayRule, []flowRow{
		{"NothingAheadEndsTheFlow", replaySnapshot(fabriccore.ReplayFacts{AheadRead: true}), fabriccore.Answer{}},
		{"AnUnsuppliedCodecIsRefused", fabriccore.Snapshot{Seams: map[fabriccore.RequiredSeam]bool{fabriccore.SeamRunRecordPaths: true}, Replay: endedA},
			fabriccore.Answer{Refusal: &fabriccore.Refusal{
				Reason: "fabric's required seams are not supplied: status_codec",
				WayForward: "way forward: build the hub through internal/hubforge, which installs the seams once per test binary, " +
					"or call hubforge.InstallRequiredSeams before the verb",
			}}},
		{"AHandedOverRunAloneIsNotNarrowed", fabriccore.Snapshot{Replay: handedOver}, underLock(fabriccore.FieldReplayCommits)},
		{"APairAtFinalizeAsksItsParent", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{PairFound: true, PairRows: atFinalize})), underLock(fabriccore.FieldFinalizeParent)},
		{"ARunNotYetEnteredAsksThePrime", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{})), underLock(fabriccore.FieldFinalizePrime)},
		{"AParentWithoutTheWorkAsksThePrime", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{PairFound: true, PairRows: atFinalize, ParentRead: true})), underLock(fabriccore.FieldFinalizePrime)},
		{"AFailedReadCountsAsEntered", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{Failed: true})), underLock(fabriccore.FieldReplayCommits)},
		{"AJudgedSetAsksTheCommits", replaySnapshot(checked(fabriccore.ReplayFinalizeCheck{PrimeRead: true})), underLock(fabriccore.FieldReplayCommits)},
		{"AWeftCommitUnderALiveRunIsTaggedBeforeThePick", replaySnapshot(weft), list(tag, weftPick)},
		{"ABoltSeedCommitIsDropped", replaySnapshot(bolt), list(boltPick)},
		{"AClaimedCommitOfEndedRunsIsTagged", replaySnapshot(allEndedRuns), list(asideTag("a"), pick(fabriccore.StoreBolt, nil, "board.json"))},
		{"AFailedPickEndsTheFlow", replaySnapshot(bolt, ranActions(true, boltPick)...), fabriccore.Answer{}},
		{"AByEntryCommitKeepsTheStartBeforeThePick", replaySnapshot(byEntry), list(keep, byEntryPick)},
		{"AReplayOfALeftTipKeepsNoStart", replaySnapshot(with(byEntry, func(f *fabriccore.ReplayFacts) { f.Tip = "left" })), list(byEntryPick)},
		{"ALandedPickIsNotPickedAgain", replaySnapshot(with(byEntry, func(f *fabriccore.ReplayFacts) {
			f.Tip, f.Landed = "left", []string{"p1"}
			f.Commits = slices.Concat(f.Commits, []fabriccore.ReplayCommit{{SHA: "p1", Paths: []string{"notes/y"}}})
		})), list(pick(fabriccore.StoreBolt, nil, fabriclayout.StencilsSubtreeRel()+"/a.md", "board.json", "notes/y"))},
		{"AFailedPickReleasesTheKeptStartGuarded", replaySnapshot(byEntry, ranActions(true, keep, boltPick)...), list(release(true))},
		{"AFailedMoveKeepsTheTagOfTheStart", replaySnapshot(byEntry, moveFailed...), fabriccore.Answer{}},
		{"ARestoreReleasesTheKeptStartGuarded", replaySnapshot(baseline, restored...), list(release(true))},
		{"AnEndedByEntryReplayReleasesTheKeptStart", replaySnapshot(ended, appliedWith()...), list(release(false))},
		{"AReleaseEndsTheFlow", replaySnapshot(ended, slices.Concat(appliedWith(), ranActions(true, release(false)))...), fabriccore.Answer{}},
		{"AByEntryStepAsksTheBaselineFirst", replaySnapshot(byEntry, picked...), underLock(fabriccore.FieldReplayBaseline)},
		{"ThenTheApplyAlone", replaySnapshot(baseline, picked...), list(apply)},
		{"ALossListsTheTagThenTheCommit", replaySnapshot(baseline, appliedWith(lost)...), list(asideTag("x"), commit)},
		{"ARefusalOfAnotherReplayerNamesIt", replaySnapshot(baseline, appliedWith(refused)...), list(asideTag("replayer/heddle"), commit)},
		{"AnAllEmptyApplyListsNoCommit", replaySnapshot(baseline, appliedWith(fabriccore.ReplayApplied{Replayer: "board", Empty: true})...), underLock(fabriccore.FieldReplayEnd)},
		{"AFailedByEntryCommitListsTheRestore", replaySnapshot(baseline, ranActions(true, keep, boltPick, apply, asideTag("x"), commit)...), list(restore)},
		{"AFailedBaselineReadListsTheRestore", replaySnapshot(with(baseline, func(f *fabriccore.ReplayFacts) { f.BaselineErr = errors.New("no tip") }), picked...), list(restore)},
		{"AFailedEndReadListsTheRestore", replaySnapshot(with(baseline, func(f *fabriccore.ReplayFacts) { f.EndRead, f.EndErr = true, errors.New("no tip") }), picked...), list(restore)},
		{"TheEndTipIsAskedLast", replaySnapshot(baseline, slices.Concat(appliedWith(lost), ranActions(false, asideTag("x"), commit))...), underLock(fabriccore.FieldReplayEnd)},
	})

	endedRun := slices.Concat(appliedWith(lost), []fabriccore.Outcome{taggedAs(asideTag("x"), "set-aside/x/c1")}, ranActions(false, commit))
	conflictedPick := ranActions(true, weftPick)
	conflictedPick[0].Produced.Paths = []string{"notes/y"}
	dirtyRun := ranActions(true, tag, weftPick)
	dirtyRun[1].Class = fabriccore.OutcomeReplayDirty
	refusedRestore := ranActions(true, keep, boltPick, apply)
	refusedRestore = append(refusedRestore, ranActions(true, restore)...)

	aside := []fabriccore.ReplaySetAside{{Commit: "c1", Slug: "a", Tag: "set-aside/a/c1"}}
	weftTagged := taggedAs(tag, "set-aside/a/c1")
	checkVerdicts(t, "Verdict_", fabriccore.ReplayVerdict, []flowVerdictRow[fabriccore.ReplayResult]{
		{"DoneWeftReplay", replaySnapshot(weft, slices.Concat([]fabriccore.Outcome{weftTagged}, ranActions(false, weftPick))...),
			fabriccore.ReplayResult{Replayed: []string{"c2"}, SetAside: aside}},
		{"DoneBoltReplayWithASeedAndAByEntryCommit", replaySnapshot(ended, endedRun...),
			fabriccore.ReplayResult{
				Replayed: []string{"c1"}, Dropped: []string{"seed"},
				SetAside: []fabriccore.ReplaySetAside{{Commit: "c1", Slug: "x", Tag: "set-aside/x/c1"}},
				Lost:     []fabriclayout.ReplayFinding{{Replayer: "board", Entry: "x"}}, Moved: true,
			}},
		{"ConflictedPick", replaySnapshot(weft, slices.Concat([]fabriccore.Outcome{weftTagged}, conflictedPick)...),
			fabriccore.ReplayResult{SetAside: aside, Conflicts: []string{"notes/y"}, Stop: fabriccore.OutcomeFailed}},
		{"DirtyPick", replaySnapshot(weft, dirtyRun...),
			fabriccore.ReplayResult{SetAside: []fabriccore.ReplaySetAside{{Commit: "c1", Slug: "a"}}, Stop: fabriccore.OutcomeReplayDirty}},
		{"RefusedRestore", replaySnapshot(baseline, refusedRestore...),
			fabriccore.ReplayResult{Dropped: []string{"seed"}, Stop: fabriccore.OutcomeFailed}},
	})
}
