// boltpull_test.go tests the flow of the Bolt pull and its verdict.

package fabriccore_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBoltPullFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("boom")
	bolt := func(change func(*fabriccore.BoltPullFacts), outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		facts := fabriccore.BoltPullFacts{
			Path: "/bolt", NamespaceRead: true, FetchRead: true, EarlyRead: true,
			UpstreamRead: true, HasUpstream: true, Upstream: "up", LeftoverRead: true,
			SidesRead: true, Head: "head", Behind: []string{"up"}, Ahead: []string{"head"},
			RealignRead: true, EndedRead: true,
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{BoltPull: facts, Outcomes: outcomes}
	}
	unfetched := func(f *fabriccore.BoltPullFacts) { f.FetchErr, f.SidesRead, f.EarlyRead = failure, false, false }
	noUpstream := func(f *fabriccore.BoltPullFacts) { f.HasUpstream, f.Upstream, f.SidesRead = false, "", false }
	onlyBehind := func(f *fabriccore.BoltPullFacts) { f.Ahead = nil }
	// judged returns a change whose local commits change one run, which the early judgment read at the upstream:
	// as ended how, or as not ended when how is empty.
	judged := func(how string) func(*fabriccore.BoltPullFacts) {
		return func(f *fabriccore.BoltPullFacts) {
			f.Candidates = map[string]string{"run": "stamp"}
			f.Early = fabriccore.EndedVerdicts{Tip: "up", Asked: map[string]string{"run": "stamp"}}
			if how != "" {
				f.Early.Ended = map[string]string{"run": how}
			}
		}
	}
	// movedSince returns a change of one run whose early judgment change makes differ from what the locks show.
	movedSince := func(change func(*fabriccore.EndedVerdicts)) func(*fabriccore.BoltPullFacts) {
		return func(f *fabriccore.BoltPullFacts) {
			judged("")(f)
			change(&f.Early)
		}
	}
	upstreamMoved := movedSince(func(e *fabriccore.EndedVerdicts) { e.Tip = "older" })

	fastForward := fabriccore.Action{Kind: fabriccore.ActionUpstreamFastForward, Path: "/bolt", SHA: "up"}
	replay := fabriccore.Action{Kind: fabriccore.ActionRecordsReplay, Store: fabriccore.StoreBolt, Path: "/bolt", Ref: "up"}
	keptAside := replay
	keptAside.Ended = map[string]string{"run": fabriccore.EndedDone}
	// realigned is a board past its last-held tip held, whose twin origin's squashed chain holds.
	realigned := func(f *fabriccore.BoltPullFacts) {
		f.Realign = fabriccore.RealignFacts{Head: "head", OriginTip: "up", LastHeld: "held", Twin: true, Local: []string{"head"}}
	}
	realignReplay := replay
	realignReplay.Base = "held"
	// replayed returns the outcome of a replay that ended as class, failed unless it is done.
	replayed := func(class fabriccore.OutcomeClass) []fabriccore.Outcome {
		outcome := fabriccore.Outcome{Action: replay, Class: class}
		if class != fabriccore.OutcomeDone {
			outcome.Err = failure
		}
		return []fabriccore.Outcome{outcome}
	}
	conflicted := replayed(fabriccore.OutcomeReplayConflict)
	conflicted[0].Produced.Paths = []string{"c"}
	branchRead := func(f *fabriccore.BoltPullFacts) { f.BranchRead, f.Branch = true, "main" }
	fastForwardFailed := []fabriccore.Outcome{{Action: fastForward, Class: fabriccore.OutcomeFailed, Err: failure}}
	// leftover is a board a write left README.md uncommitted in, with its sides not yet read.
	leftover := func(f *fabriccore.BoltPullFacts) { f.Leftover, f.SidesRead = []string{"README.md"}, false }
	leftoverCommit := fabriccore.Action{
		Kind: fabriccore.ActionCommit, Store: fabriccore.StoreBolt, Path: "/bolt", Paths: []string{"README.md"}, Message: fabriccore.BoltLeftoverCommitMessage,
	}
	leftoverCommitFailed := []fabriccore.Outcome{{Action: leftoverCommit, Class: fabriccore.OutcomeFailed, Err: failure}}
	under := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseUnderLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }

	// goesOn is the verdict of a row whose flow does not end there.
	goesOn, end := fabriccore.BoltPullOutcome{}, fabriccore.Answer{}
	failed, stale := fabriccore.BoltPullOutcome{Err: failure}, fabriccore.BoltPullOutcome{Stale: true}
	checkFlowEnds(t, fabriccore.BoltPullRule, fabriccore.BoltPullVerdict, []flowEndRow[fabriccore.BoltPullOutcome]{
		{"TheUpstreamIsReadUnderTheLock", bolt(func(f *fabriccore.BoltPullFacts) { f.UpstreamRead = false }, nil), under(fabriccore.FieldBoltUpstream), goesOn},
		{"AFailedFetchReadsNothingMore", bolt(unfetched, nil), end, fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipFetchFailed, Cause: failure}},
		{"AnUnreadableLeftoverEnds", bolt(func(f *fabriccore.BoltPullFacts) { f.LeftoverErr, f.SidesRead = failure, false }, nil), end, failed},
		{"LeftoverFilesAreCommittedBeforeTheSides", bolt(leftover, nil), list(leftoverCommit), goesOn},
		{"CommittedLeftoverFilesGoOnToTheSides", bolt(leftover, ranActions(false, leftoverCommit)), under(fabriccore.FieldBoltSides), goesOn},
		{"AFailedLeftoverCommitEnds", bolt(leftover, leftoverCommitFailed), end, failed},
		{"NoUpstreamEnds", bolt(noUpstream, nil), end, fabriccore.BoltPullOutcome{}},
		{"NothingBehindEnds", bolt(func(f *fabriccore.BoltPullFacts) { f.Behind = nil }, nil), end, fabriccore.BoltPullOutcome{}},
		{"NothingAheadFastForwards", bolt(onlyBehind, nil), list(fastForward), goesOn},
		{"AFailedFastForwardIsDirty", bolt(onlyBehind, fastForwardFailed), end, fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipDirty, Cause: failure}},
		{"AnUnreadableRealignEnds", bolt(func(f *fabriccore.BoltPullFacts) { f.RealignErr = failure }, nil), end, failed},
		{"ARealignedBoardReplaysFromItsLastHeldTip", bolt(realigned, nil), list(realignReplay), goesOn},
		{"AnUnreadableEndedSetEnds", bolt(func(f *fabriccore.BoltPullFacts) { judged(fabriccore.EndedDone)(f); f.EndedErr = failure }, nil), end, failed},
		{"ARunJudgedLiveIsReplayed", bolt(judged(""), nil), list(replay), goesOn},
		{"ARunJudgedEndedIsKeptAside", bolt(judged(fabriccore.EndedDone), nil), list(keptAside), goesOn},
		{"ARunTheJudgmentMissedStartsAgain", bolt(movedSince(func(e *fabriccore.EndedVerdicts) { e.Asked = nil }), nil), end, stale},
		{"AnUpstreamMovedSinceTheJudgmentStartsAgain", bolt(upstreamMoved, nil), end, stale},
		{"AStampChangedSinceTheJudgmentStartsAgain", bolt(movedSince(func(e *fabriccore.EndedVerdicts) { e.Asked["run"] = "older" }), nil), end, stale},
		// The judgment at the older upstream ended the run;
		// the last attempt replays it as not ended all the same.
		{"OnTheLastAttemptAnUnjudgedRunIsReplayedAsLive", bolt(func(f *fabriccore.BoltPullFacts) {
			upstreamMoved(f)
			f.Early.Ended, f.LastAttempt = map[string]string{"run": fabriccore.EndedDone}, true
		}, nil), list(replay), goesOn},
		{"ADoneReplayIsUpToDate", bolt(nil, replayed(fabriccore.OutcomeDone)), end, fabriccore.BoltPullOutcome{}},
		{"ADirtyReplaySkips", bolt(nil, replayed(fabriccore.OutcomeReplayDirty)), end, fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipDirty, Cause: failure}},
		{"AConflictedReplaySkips", bolt(branchRead, conflicted), end, fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipDiverged, Conflicts: []string{"c"}}},
		{"ARefusedReplaySkips", bolt(branchRead, replayed(fabriccore.OutcomeDestructiveRefusal)), end, fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipDiverged}},
		{"AReplayFailedAnyOtherWayEnds", bolt(nil, replayed(fabriccore.OutcomeFailed)), end, failed},
	})

	t.Run("LocalCommits_ARealignCarriesThoseItsLastHeldTipLacks", func(t *testing.T) {
		t.Parallel()
		facts := bolt(func(f *fabriccore.BoltPullFacts) { realigned(f); f.Ahead = []string{"head", "history"} }, nil).BoltPull
		if got := fabriccore.BoltLocalCommits(facts); !reflect.DeepEqual(got, []string{"head"}) {
			t.Errorf("BoltLocalCommits(realigned) = %v; want [head]", got)
		}
		facts.Realign = fabriccore.RealignFacts{}
		if got := fabriccore.BoltLocalCommits(facts); !reflect.DeepEqual(got, []string{"head", "history"}) {
			t.Errorf("BoltLocalCommits(ordinary) = %v; want [head history]", got)
		}
	})

}
