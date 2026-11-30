// boltpull_test.go tests the flows of the Bolt pull and the hub pull, their verdicts and the wording of a Bolt skip.

package fabriccore_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBoltAndHubPullFlows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("boom")
	bolt := func(change func(*fabriccore.BoltPullFacts), outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		facts := fabriccore.BoltPullFacts{
			Path: "/bolt", NamespaceRead: true, FetchRead: true,
			UpstreamRead: true, HasUpstream: true, Upstream: "up",
			SidesRead: true, Head: "head", Behind: []string{"up"}, Ahead: []string{"head"},
			EndedRead: true,
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{BoltPull: facts, Outcomes: outcomes}
	}
	unfetched := func(f *fabriccore.BoltPullFacts) { f.FetchErr, f.SidesRead = failure, false }
	noUpstream := func(f *fabriccore.BoltPullFacts) { f.HasUpstream, f.Upstream, f.SidesRead = false, "", false }
	onlyBehind := func(f *fabriccore.BoltPullFacts) { f.Ahead = nil }
	withRuns := func(change func(*fabriccore.BoltPullFacts), ended fabriccore.EndedSetFacts) fabriccore.Snapshot {
		snapshot := bolt(change, nil)
		snapshot.EndedSet = ended
		return snapshot
	}
	run := fabriccore.EndedSetFacts{Slugs: []string{"run"}, Tip: "tip"}
	live := run
	live.TipRead, live.TipRuns = true, []fabriclayout.LedgerRun{{Slug: "run"}}
	ended := run
	ended.TipRead, ended.TipRuns = true, []fabriclayout.LedgerRun{{Slug: "run", Ended: true}}

	fastForward := fabriccore.Action{Kind: fabriccore.ActionUpstreamFastForward, Path: "/bolt"}
	replay := fabriccore.Action{Kind: fabriccore.ActionRecordsReplay, Store: fabriccore.StoreBolt, Path: "/bolt", Ref: "up"}
	replayed := func(class fabriccore.OutcomeClass) []fabriccore.Outcome {
		return []fabriccore.Outcome{{Action: replay, Class: class}}
	}
	replayFailed := func(f *fabriccore.BoltPullFacts) { f.ReplayErr = failure }
	branchRead := func(f *fabriccore.BoltPullFacts) { f.ReplayErr, f.BranchRead, f.Branch = failure, true, "main" }
	under := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseUnderLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }

	checkFlow(t, fabriccore.BoltPullRule, []flowRow{
		{"TheNamespaceIsAskedFirst", fabriccore.Snapshot{}, read(fabriccore.PhasePreLock, fabriccore.FieldBoltNamespace)},
		{"AnUnreadableNamespaceEnds", bolt(func(f *fabriccore.BoltPullFacts) { f.NamespaceErr, f.FetchRead = failure, false }, nil), fabriccore.Answer{}},
		{"ThenTheFetch", bolt(func(f *fabriccore.BoltPullFacts) { f.FetchRead, f.UpstreamRead = false, false }, nil), read(fabriccore.PhaseOrigin, fabriccore.FieldBoltFetch)},
		{"ThenTheUpstreamUnderTheLock", bolt(func(f *fabriccore.BoltPullFacts) { f.UpstreamRead = false }, nil), under(fabriccore.FieldBoltUpstream)},
		{"AFailedFetchWithNoUpstreamReadsNothingMore", bolt(func(f *fabriccore.BoltPullFacts) { noUpstream(f); f.FetchErr = failure }, nil), fabriccore.Answer{}},
		{"AFailedFetchWithAnUpstreamReadsNothingMore", bolt(unfetched, nil), fabriccore.Answer{}},
		{"AFailedFetchWithAnUpstreamReadErrorReadsNothingMore", bolt(func(f *fabriccore.BoltPullFacts) { unfetched(f); f.UpstreamErr = failure }, nil), fabriccore.Answer{}},
		{"TheSidesAreAskedAfterAFetch", bolt(func(f *fabriccore.BoltPullFacts) { f.SidesRead = false }, nil), under(fabriccore.FieldBoltSides)},
		{"NoUpstreamEnds", bolt(noUpstream, nil), fabriccore.Answer{}},
		{"NothingBehindEnds", bolt(func(f *fabriccore.BoltPullFacts) { f.Behind = nil }, nil), fabriccore.Answer{}},
		{"NothingAheadFastForwards", bolt(onlyBehind, nil), list(fastForward)},
		{"ADoneFastForwardEnds", bolt(onlyBehind, ranActions(false, fastForward)), fabriccore.Answer{}},
		{"TheEndedCandidatesAreAsked", bolt(func(f *fabriccore.BoltPullFacts) { f.EndedRead = false }, nil), under(fabriccore.FieldBoltEnded)},
		{"AnUnreadableEndedSetEnds", withRuns(func(f *fabriccore.BoltPullFacts) { f.EndedErr = failure }, run), fabriccore.Answer{}},
		{"NoRunReadsNoLedger", bolt(nil, nil), list(replay)},
		{"ARunAsksTheLedger", withRuns(nil, run), under(fabriccore.FieldEndedTip)},
		{"ALiveRunReadsNoHub", withRuns(nil, live), list(replay)},
		{"AnEndedRunAsksTheHub", withRuns(nil, ended), under(fabriccore.FieldBoltHub)},
		{"ThenTheReplayIsListed", withRuns(func(f *fabriccore.BoltPullFacts) { f.HubRead = true }, ended), list(replay)},
		{"ADoneReplayEnds", bolt(nil, replayed(fabriccore.OutcomeDone)), fabriccore.Answer{}},
		{"ADirtyReplayEnds", bolt(replayFailed, replayed(fabriccore.OutcomeReplayDirty)), fabriccore.Answer{}},
		{"AConflictedReplayAsksTheBranch", bolt(replayFailed, replayed(fabriccore.OutcomeReplayConflict)), under(fabriccore.FieldBoltBranch)},
		{"ARefusedReplayAsksTheBranch", bolt(replayFailed, replayed(fabriccore.OutcomeDestructiveRefusal)), under(fabriccore.FieldBoltBranch)},
		{"AReadBranchEnds", bolt(branchRead, replayed(fabriccore.OutcomeReplayConflict)), fabriccore.Answer{}},
		{"AReplayFailedAnyOtherWayEnds", bolt(replayFailed, replayed(fabriccore.OutcomeFailed)), fabriccore.Answer{}},
	})

	verdicts := []struct {
		name     string
		snapshot fabriccore.Snapshot
		want     fabriccore.BoltPullOutcome
	}{
		{"UpToDate", bolt(nil, replayed(fabriccore.OutcomeDone)), fabriccore.BoltPullOutcome{}},
		{"UnreadableNamespace", bolt(func(f *fabriccore.BoltPullFacts) { f.NamespaceErr = failure }, nil), fabriccore.BoltPullOutcome{Err: failure}},
		{"FailedFetchWithNoUpstream", bolt(func(f *fabriccore.BoltPullFacts) { noUpstream(f); f.FetchErr = failure }, nil), fabriccore.BoltPullOutcome{}},
		{"FailedFetch", bolt(unfetched, nil), fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipFetchFailed, Cause: failure}},
		{"FailedFetchWithAnUpstreamReadError", bolt(func(f *fabriccore.BoltPullFacts) { unfetched(f); f.UpstreamErr = errors.New("unread") }, nil),
			fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipFetchFailed, Cause: failure}},
		{"UpstreamReadError", bolt(func(f *fabriccore.BoltPullFacts) { f.UpstreamErr = failure }, nil), fabriccore.BoltPullOutcome{Err: failure}},
		{"SidesReadError", bolt(func(f *fabriccore.BoltPullFacts) { f.SidesErr = failure }, nil), fabriccore.BoltPullOutcome{Err: failure}},
		{"EndedReadError", bolt(func(f *fabriccore.BoltPullFacts) { f.EndedErr = failure }, nil), fabriccore.BoltPullOutcome{Err: failure}},
		{"FailedFastForward", bolt(func(f *fabriccore.BoltPullFacts) { f.Ahead, f.FastForwardErr = nil, failure }, ranActions(true, fastForward)),
			fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipDirty, Cause: failure}},
		{"DirtyReplay", bolt(replayFailed, replayed(fabriccore.OutcomeReplayDirty)), fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipDirty, Cause: failure}},
		{"ConflictedReplay", bolt(branchRead, replayed(fabriccore.OutcomeReplayConflict)), fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipDiverged}},
		{"RefusedReplay", bolt(branchRead, replayed(fabriccore.OutcomeDestructiveRefusal)), fabriccore.BoltPullOutcome{Skip: fabriclayout.BoltSkipDiverged}},
		{"ReplayFailedAnyOtherWay", bolt(replayFailed, replayed(fabriccore.OutcomeFailed)), fabriccore.BoltPullOutcome{Err: failure}},
	}
	for _, tt := range verdicts {
		t.Run("Verdict_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.BoltPullVerdict(tt.snapshot); got != tt.want {
				t.Errorf("BoltPullVerdict() = %+v; want %+v", got, tt.want)
			}
		})
	}

	details := []struct{ name, got, want string }{
		{"FetchFailed", fabriccore.BoltFetchFailedDetail("origin", "/bolt", "boom"),
			"fetching origin for the board at /bolt failed (boom); re-run the command once the remote is reachable"},
		{"Dirty", fabriccore.BoltDirtyDetail("/bolt", "boom"),
			"an uncommitted change in the board at /bolt blocks bringing it up to date (boom); run `lym board sync` to commit it, then re-run the command"},
	}
	for _, tt := range details {
		t.Run("Detail_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("detail = %q; want %q", tt.got, tt.want)
			}
		})
	}

	const boardPath = "/hub/" + fabriclayout.BoltDirName
	boardPull := fabriccore.Action{Kind: fabriccore.ActionBoardPull, Path: boardPath}
	primePull := fabriccore.Action{Kind: fabriccore.ActionPairPull, Path: "/hub/prime"}
	beamPull := fabriccore.Action{Kind: fabriccore.ActionPairPull, Path: "/hub/beam"}
	hub := func(change func(*fabriccore.HubPullFacts), outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		facts := fabriccore.HubPullFacts{
			BoardPath: boardPath, PrimeName: "prime", PrimePath: "/hub/prime",
			BeamsRead: true,
			Beams:     []fabriccore.HubBeam{{Name: "broken", Err: failure}, {Name: "beam", Path: "/hub/beam"}},
			Upstreams: map[string]fabriccore.HubBeamUpstream{"/hub/beam": {HasUpstream: true}},
			Pulls: map[string]fabriccore.HubSidePull{
				boardPath: {Grew: true}, "/hub/prime": {WeftPulled: true}, "/hub/beam": {WeftPulled: true, Grew: true},
			},
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{HubPull: facts, Outcomes: outcomes}
	}
	unlisted := func(f *fabriccore.HubPullFacts) { f.BeamsRead, f.Beams = false, nil }
	unprobed := func(f *fabriccore.HubPullFacts) { f.Upstreams = nil }
	noBeamUpstream := func(f *fabriccore.HubPullFacts) {
		f.Upstreams = map[string]fabriccore.HubBeamUpstream{"/hub/beam": {}}
	}
	skipGit := func(f *fabriccore.HubPullFacts) { f.SkipGit = true }

	checkFlow(t, fabriccore.HubPullRule, []flowRow{
		{"TheBoardPullIsListedFirst", hub(unlisted, nil), list(boardPull)},
		{"ThenThePrimePull", hub(unlisted, ranActions(false, boardPull)), list(primePull)},
		{"AFailedBoardPullStillListsThePrime", hub(unlisted, ranActions(true, boardPull)), list(primePull)},
		{"SkipGitListsNoPrimePull", hub(func(f *fabriccore.HubPullFacts) { unlisted(f); skipGit(f) }, ranActions(false, boardPull)),
			read(fabriccore.PhasePreLock, fabriccore.FieldHubBeams)},
		{"TheBeamsAreAskedNext", hub(unlisted, ranActions(false, boardPull, primePull)), read(fabriccore.PhasePreLock, fabriccore.FieldHubBeams)},
		{"SkipGitProbesAndPullsNoBeam", hub(func(f *fabriccore.HubPullFacts) { skipGit(f); unprobed(f) }, ranActions(false, boardPull)), fabriccore.Answer{}},
		{"AnUnreadableBeamGetsNoActionAndTheNextIsProbed", hub(unprobed, ranActions(false, boardPull, primePull)),
			read(fabriccore.PhasePreLock, fabriccore.FieldHubBeamUpstream)},
		{"AProbedBeamWithAnUpstreamIsPulled", hub(nil, ranActions(false, boardPull, primePull)), list(beamPull)},
		{"ABeamWithNoUpstreamIsNotPulled", hub(noBeamUpstream, ranActions(false, boardPull, primePull)), fabriccore.Answer{}},
		{"AllPulledEnds", hub(nil, ranActions(false, boardPull, primePull, beamPull)), fabriccore.Answer{}},
		// The beam left in the facts would be pulled if the error did not end the flow.
		{"AnUnreadableBeamListEnds", hub(func(f *fabriccore.HubPullFacts) { f.BeamsErr = failure }, ranActions(false, boardPull, primePull)),
			fabriccore.Answer{}},
	})

	side := func(kind fabriclayout.HubPullSideKind, name string, outcome fabriclayout.HubPullOutcome, detail string) fabriclayout.HubPullSide {
		return fabriclayout.HubPullSide{Kind: kind, Worktree: name, Outcome: outcome, Detail: detail}
	}
	movedBoard := side(fabriclayout.HubPullBoard, fabriclayout.BoltDirName, fabriclayout.HubPullMoved, "")
	currentPrime := side(fabriclayout.HubPullPrime, "prime", fabriclayout.HubPullUpToDate, "")
	brokenBeam := side(fabriclayout.HubPullBeam, "broken", fabriclayout.HubPullStopped, "boom")
	movedBeam := side(fabriclayout.HubPullBeam, "beam", fabriclayout.HubPullMoved, "")
	const skipped = "git is skipped, so nothing was pulled"
	const unreached = "the records side's origin could not be reached; re-run the pull once it is reachable"

	checkVerdicts(t, "HubVerdict_", fabriccore.HubPullVerdict, []flowVerdictRow[[]fabriclayout.HubPullSide]{
		{"EachSideMovedOrCurrent", hub(nil, nil), []fabriclayout.HubPullSide{movedBoard, currentPrime, brokenBeam, movedBeam}},
		{"SkippedGit", hub(func(f *fabriccore.HubPullFacts) { skipGit(f); f.Pulls = map[string]fabriccore.HubSidePull{} }, nil),
			[]fabriclayout.HubPullSide{
				side(fabriclayout.HubPullBoard, fabriclayout.BoltDirName, fabriclayout.HubPullUpToDate, ""),
				side(fabriclayout.HubPullPrime, "prime", fabriclayout.HubPullUpToDate, skipped),
				brokenBeam,
				side(fabriclayout.HubPullBeam, "beam", fabriclayout.HubPullUpToDate, skipped),
			}},
		{"SkippedBoardAndRecordsLeftBehindWithAWarning", hub(func(f *fabriccore.HubPullFacts) {
			f.Beams = nil
			f.Pulls[boardPath] = fabriccore.HubSidePull{Skip: fabriclayout.BoltSkipDirty, SkipDetail: "commit it"}
			f.Pulls["/hub/prime"] = fabriccore.HubSidePull{Warning: "render failed"}
		}, nil), []fabriclayout.HubPullSide{
			side(fabriclayout.HubPullBoard, fabriclayout.BoltDirName, fabriclayout.HubPullStopped, "commit it"),
			side(fabriclayout.HubPullPrime, "prime", fabriclayout.HubPullStopped, unreached+"; render failed"),
		}},
		{"FailedPullsAndAWarningOnACurrentPair", hub(func(f *fabriccore.HubPullFacts) {
			f.Pulls[boardPath] = fabriccore.HubSidePull{Err: failure}
			f.Pulls["/hub/prime"] = fabriccore.HubSidePull{WeftPulled: true, Warning: "render failed"}
			f.Pulls["/hub/beam"] = fabriccore.HubSidePull{Err: failure}
		}, nil), []fabriclayout.HubPullSide{
			side(fabriclayout.HubPullBoard, fabriclayout.BoltDirName, fabriclayout.HubPullStopped, "boom"),
			side(fabriclayout.HubPullPrime, "prime", fabriclayout.HubPullUpToDate, "render failed"),
			brokenBeam,
			side(fabriclayout.HubPullBeam, "beam", fabriclayout.HubPullStopped, "boom"),
		}},
		{"BeamWithNoUpstream", hub(noBeamUpstream, nil), []fabriclayout.HubPullSide{
			movedBoard, currentPrime, brokenBeam,
			side(fabriclayout.HubPullBeam, "beam", fabriclayout.HubPullUpToDate, "the code branch has no upstream to pull from"),
		}},
		{"BeamWithAFailedProbe", hub(func(f *fabriccore.HubPullFacts) {
			f.Upstreams["/hub/beam"] = fabriccore.HubBeamUpstream{Err: failure}
		}, nil), []fabriclayout.HubPullSide{
			movedBoard, currentPrime, brokenBeam,
			side(fabriclayout.HubPullBeam, "beam", fabriclayout.HubPullStopped, "boom"),
		}},
	})
}
