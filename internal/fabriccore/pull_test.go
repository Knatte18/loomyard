// pull_test.go tests the flow of a pull and the verdict on its end.

package fabriccore_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPullFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("failed")
	// at builds a supplied snapshot whose facts are the steps applied in order.
	at := func(steps []func(*fabriccore.PullFacts), outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		facts := fabriccore.PullFacts{WeftPath: "/weft"}
		for _, step := range steps {
			step(&facts)
		}
		return fabriccore.Snapshot{
			Seams: map[fabriccore.RequiredSeam]bool{fabriccore.SeamRunRecordPaths: true},
			Pull:  facts, Outcomes: outcomes,
		}
	}
	steps := func(base []func(*fabriccore.PullFacts), more ...func(*fabriccore.PullFacts)) []func(*fabriccore.PullFacts) {
		return append(append([]func(*fabriccore.PullFacts){}, base...), more...)
	}
	ran := func(action fabriccore.Action) fabriccore.Outcome {
		return fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone}
	}
	failedWith := func(action fabriccore.Action) fabriccore.Outcome {
		return fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeFailed, Err: failure}
	}
	actions := func(list ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: list} }
	done := fabriccore.Answer{}

	opened := []func(*fabriccore.PullFacts){func(f *fabriccore.PullFacts) { f.OpeningRead = true }}
	tracked := steps(opened, func(f *fabriccore.PullFacts) { f.UpstreamRead, f.HasUpstream = true, true })
	unstopped := steps(tracked, func(f *fabriccore.PullFacts) { f.StopsRead = true })
	fetched := steps(unstopped, func(f *fabriccore.PullFacts) { f.FetchRead = true })
	branch := func(f *fabriccore.PullFacts) { f.BranchRead, f.WeftBranch = true, "records" }

	pullAction := fabriccore.Action{Kind: fabriccore.ActionWeftPull, Path: "/weft"}
	pullFailed := failedWith(pullAction)
	sides := func(behind, ahead []string) []func(*fabriccore.PullFacts) {
		return steps(fetched, func(f *fabriccore.PullFacts) {
			f.SidesRead, f.HasSides, f.Upstream, f.Behind, f.Ahead = true, true, "up", behind, ahead
		})
	}
	diverged := steps(sides([]string{"o"}, []string{"l"}), branch)
	ended := steps(diverged, func(f *fabriccore.PullFacts) { f.EndedRead = true })
	slugs := func(snapshot fabriccore.Snapshot, set fabriccore.EndedSetFacts) fabriccore.Snapshot {
		snapshot.EndedSet = set
		return snapshot
	}
	replayAction := fabriccore.Action{Kind: fabriccore.ActionRecordsReplay, Store: fabriccore.StoreRecords, Path: "/weft", Ref: "up"}
	// replayStopped returns the outcomes of a failed pull and a replay that stopped as class on paths.
	replayStopped := func(class fabriccore.OutcomeClass, paths ...string) []fabriccore.Outcome {
		return []fabriccore.Outcome{pullFailed, {Action: replayAction, Class: class, Err: failure, Produced: fabriccore.Produced{Paths: paths}}}
	}
	// levelWarp ends the code side of a pull that goes on past its records side.
	levelWarp := func(f *fabriccore.PullFacts) { f.WarpFetchRead = true }

	// The records side is done once a weft without an upstream goes on to warp.
	level := steps(opened, func(f *fabriccore.PullFacts) { f.UpstreamRead = true })
	warp := steps(level, func(f *fabriccore.PullFacts) { f.WarpFetchRead, f.WarpHead, f.WarpUpstream = true, "head", "up" })
	notAhead := steps(warp, func(f *fabriccore.PullFacts) { f.WarpAheadRead = true })
	ahead := steps(warp, func(f *fabriccore.PullFacts) { f.WarpAheadRead, f.WarpAhead = true, true })
	clean := steps(notAhead, func(f *fabriccore.PullFacts) { f.WarpDirtyRead = true })
	forward := steps(clean, func(f *fabriccore.PullFacts) { f.FastForwardRead, f.FastForward = true, true })
	rewritten := steps(clean, func(f *fabriccore.PullFacts) { f.FastForwardRead = true })
	judged := steps(rewritten, func(f *fabriccore.PullFacts) { f.RewriteRead = true })
	rewound := steps(rewritten, func(f *fabriccore.PullFacts) { f.RewriteRead, f.Rewound, f.PrimeRead = true, true, true })
	reached := steps(judged, func(f *fabriccore.PullFacts) { f.UnreachedRead = true })
	paired := func(pairs int) []func(*fabriccore.PullFacts) {
		return steps(reached, func(f *fabriccore.PullFacts) { f.PairsRead, f.Pairs = true, pairs })
	}
	anchored := steps(paired(1), func(f *fabriccore.PullFacts) {
		f.AnchorRead, f.AnchorFound, f.AnchorWarpSHA, f.AnchorRecordsSHA = true, true, "aw", "ar"
	})

	forwardAction := fabriccore.Action{Kind: fabriccore.ActionCodeFastForward, SHA: "up", Expect: "head"}
	resetAction := fabriccore.Action{Kind: fabriccore.ActionResetHard, SHA: "up", Expect: "head"}
	reanchorAction := fabriccore.Action{Kind: fabriccore.ActionReanchorCommit, SHA: "up"}
	resetDone := ran(resetAction)

	ask := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhasePreLock, field) }
	fetchWarp := read(fabriccore.PhaseOrigin, fabriccore.FieldWarpFetch)

	// goesOn is the verdict of a row whose flow does not end there.
	goesOn := fabriccore.PullOutcome{}
	fetchedWarp := func(want fabriccore.PullOutcome) fabriccore.PullOutcome {
		want.WeftPulled, want.WarpFetched = true, true
		return want
	}
	stage := func(name string) fabriccore.PullOutcome {
		return fetchedWarp(fabriccore.PullOutcome{WarpStage: name, WarpErr: failure})
	}
	rewrittenStage := func(name string) fabriccore.PullOutcome {
		want := stage(name)
		want.RewriteDetected = true
		return want
	}
	refused := func(refusal fabriccore.PullOutcome) fabriccore.PullOutcome {
		refusal.RewriteDetected = true
		return fetchedWarp(refusal)
	}
	reanchored := fabriclayout.PullResult{RewriteDetected: true, WarpAdvanced: true, NewWarpHEAD: "up", AnchorWarpSHA: "aw", AnchorWeftSHA: "ar"}
	reconciled := reanchored
	reconciled.Reconciled, reconciled.ReanchorWeftSHA = true, "re"

	unsupplied := fabriccore.Snapshot{Seams: map[fabriccore.RequiredSeam]bool{}}
	checkFlowEnds(t, fabriccore.PullRule, fabriccore.PullVerdict, []flowEndRow[fabriccore.PullOutcome]{
		{"UnsuppliedRefused", unsupplied, fabriccore.Answer{Refusal: fabriccore.RefuseUnsupplied(unsupplied, fabriccore.SeamRunRecordPaths)}, goesOn},
		{"SkipGit", at([]func(*fabriccore.PullFacts){func(f *fabriccore.PullFacts) { f.SkipGit = true }}), done, fabriccore.PullOutcome{}},
		{"MergeInProgress", at(steps(opened, func(f *fabriccore.PullFacts) { f.MergeRecord = true })), done, fabriccore.PullOutcome{MergeInProgress: true}},
		{"OpeningFailure", at(steps(opened, func(f *fabriccore.PullFacts) { f.OpeningErr = failure })), done, fabriccore.PullOutcome{OpeningErr: failure}},
		{"NoUpstreamGoesOn", at(level), fetchWarp, goesOn},
		{"StopsFailure", at(steps(unstopped, func(f *fabriccore.PullFacts) { f.StopsErr = failure })), done, fabriccore.PullOutcome{WeftErr: failure}},
		{"AnchorStopSkipsWarp", at(steps(fetched, branch, func(f *fabriccore.PullFacts) {
			f.Anchor = &fabriccore.PullAnchorStop{Reason: "moved", WayForward: "anchor"}
		})), done, fabriccore.PullOutcome{WeftStop: fabriccore.PullStopAnchor}},
		{"WeftPull", at(fetched), actions(pullAction), goesOn},
		{"PulledGoesOn", at(fetched, ran(pullAction)), fetchWarp, goesOn},
		{"FailedPullWithNothingBehindIsWarnedPast", at(steps(sides(nil, nil), levelWarp), pullFailed), done,
			fabriccore.PullOutcome{WeftWarned: failure, PullResult: fabriclayout.PullResult{WarpFetched: true}}},
		{"DirtyPathsStopTheRecordsSideAlone", at(steps(sides([]string{"o"}, nil), branch, levelWarp, func(f *fabriccore.PullFacts) {
			f.DirtyRead, f.DirtyPaths = true, []string{"a"}
		}), pullFailed), done, fabriccore.PullOutcome{
			WeftStop: fabriccore.PullStopDirty, StopPaths: []string{"a"}, StopCause: failure, PullResult: fabriclayout.PullResult{WarpFetched: true},
		}},
		{"AheadAsksTheEndedCandidates", at(diverged, pullFailed), ask(fabriccore.FieldWeftEnded), goesOn},
		{"EndedReadFailure", at(steps(ended, func(f *fabriccore.PullFacts) { f.EndedErr = failure }), pullFailed), done, fabriccore.PullOutcome{WeftErr: failure}},
		{"SlugAsksTheEndedTip", slugs(at(ended, pullFailed), fabriccore.EndedSetFacts{Slugs: []string{"run"}}), ask(fabriccore.FieldEndedTip), goesOn},
		{"NoSlugReplays", at(ended, pullFailed), actions(replayAction), goesOn},
		{"ReplayConflictStopsTheRecordsSideAlone", at(steps(ended, levelWarp), replayStopped(fabriccore.OutcomeReplayConflict, "c")...), done, fabriccore.PullOutcome{
			WeftStop: fabriccore.PullStopConflict, StopPaths: []string{"c"}, StopCause: failure, PullResult: fabriclayout.PullResult{WarpFetched: true},
		}},
		{"DirtyReplayStopsTheRecordsSideAlone", at(steps(ended, levelWarp), replayStopped(fabriccore.OutcomeReplayDirty, "d")...), done, fabriccore.PullOutcome{
			WeftStop: fabriccore.PullStopDirty, StopPaths: []string{"d"}, StopCause: failure, PullResult: fabriclayout.PullResult{WarpFetched: true},
		}},
		{"ReplayFailure", at(ended, replayStopped(fabriccore.OutcomeFailed)...), done, fabriccore.PullOutcome{WeftErr: failure}},

		{"AheadAsksWhetherOriginRewound", at(ahead), ask(fabriccore.FieldWarpRewrite), goesOn},
		{"AheadOfOriginKeepsTheHead", at(steps(ahead, func(f *fabriccore.PullFacts) { f.RewriteRead = true })), done, fetchedWarp(fabriccore.PullOutcome{})},
		{"AheadOfARewoundOriginReadsOn", at(steps(ahead, func(f *fabriccore.PullFacts) { f.RewriteRead, f.Rewound = true, true })), ask(fabriccore.FieldWarpDirty), goesOn},
		{"AheadReadFailure", at(steps(warp, func(f *fabriccore.PullFacts) { f.WarpAheadRead, f.WarpAheadErr = true, failure })), done, stage("classify")},
		{"DirtyIsReadBeforeAnyReset", at(notAhead), ask(fabriccore.FieldWarpDirty), goesOn},
		{"DirtyWarp", at(steps(notAhead, func(f *fabriccore.PullFacts) { f.WarpDirtyRead, f.WarpDirty = true, true })), done,
			fetchedWarp(fabriccore.PullOutcome{WarpRefused: fabriccore.PullRefusalDirty})},
		{"DirtyReadFailure", at(steps(notAhead, func(f *fabriccore.PullFacts) { f.WarpDirtyRead, f.WarpDirtyErr = true, failure })), done, stage("dirty-check")},
		{"FastForwardNeverResets", at(forward), actions(forwardAction), goesOn},
		{"FastForwarded", at(forward, ran(forwardAction)), done, fetchedWarp(fabriccore.PullOutcome{PullResult: fabriclayout.PullResult{WarpAdvanced: true, NewWarpHEAD: "up"}})},
		{"FastForwardFailure", at(forward, failedWith(forwardAction)), done, stage("fast-forward")},
		{"ResetFailure", at(paired(0), failedWith(resetAction)), done, rewrittenStage("reset")},
		{"RewriteIsJudgedBeforeAnyReset", at(rewritten), ask(fabriccore.FieldWarpRewrite), goesOn},
		{"RewriteReadFailure", at(steps(judged, func(f *fabriccore.PullFacts) { f.RewriteErr = failure })), done, rewrittenStage("reflog")},
		{"RewoundTask", at(steps(rewound, func(f *fabriccore.PullFacts) { f.WarpBranchRead = true })), done, refused(fabriccore.PullOutcome{WarpRefused: fabriccore.PullRefusalRewound})},
		{"RewoundPrimeReadsOn", at(steps(rewound, func(f *fabriccore.PullFacts) { f.Prime = true })), ask(fabriccore.FieldWarpUnreached), goesOn},
		{"UnreachedCommitsAreReadBeforeAnyReset", at(judged), ask(fabriccore.FieldWarpUnreached), goesOn},
		{"UnreachedCommit", at(steps(reached, func(f *fabriccore.PullFacts) { f.Unreached = "l" })), done, refused(fabriccore.PullOutcome{WarpRefused: fabriccore.PullRefusalUnreached})},
		{"UnreachedReadFailure", at(steps(reached, func(f *fabriccore.PullFacts) { f.UnreachedErr = failure })), done, rewrittenStage("reflog")},
		{"PairsAreReadBeforeAnyReset", at(reached), ask(fabriccore.FieldWarpPairs), goesOn},
		{"PairsReadFailure", at(steps(paired(0), func(f *fabriccore.PullFacts) { f.PairsErr = failure })), done, rewrittenStage("read-pairs")},
		{"NoPairResets", at(paired(0)), actions(resetAction), goesOn},
		{"NoSurvivingAnchor", at(steps(paired(1), func(f *fabriccore.PullFacts) { f.AnchorRead = true })), done, refused(fabriccore.PullOutcome{WarpRefused: fabriccore.PullRefusalNoAnchor})},
		{"AnchorWalkFailure", at(steps(paired(1), func(f *fabriccore.PullFacts) { f.AnchorRead, f.AnchorErr = true, failure })), done, rewrittenStage("anchor-walk")},
		{"ResetThenReanchor", at(anchored), actions(resetAction, reanchorAction), goesOn},
		{"ReanchorFailure", at(anchored, resetDone, failedWith(reanchorAction)), done,
			fetchedWarp(fabriccore.PullOutcome{PullResult: reanchored, WarpStage: "reanchor", WarpErr: failure})},
		{"Reconciled", at(anchored, resetDone, fabriccore.Outcome{Action: reanchorAction, Class: fabriccore.OutcomeDone, Produced: fabriccore.Produced{Commit: "re"}}), done,
			fetchedWarp(fabriccore.PullOutcome{PullResult: reconciled})},
	})
}
