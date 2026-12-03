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
	ran := func(class fabriccore.OutcomeClass, action fabriccore.Action) fabriccore.Outcome {
		return fabriccore.Outcome{Action: action, Class: class}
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
	stop := func(f *fabriccore.PullFacts) {
		f.Anchor = &fabriccore.PullAnchorStop{Reason: "moved", WayForward: "anchor"}
	}
	branch := func(f *fabriccore.PullFacts) { f.BranchRead, f.WeftBranch = true, "records" }

	pullAction := fabriccore.Action{Kind: fabriccore.ActionWeftPull, Path: "/weft"}
	pullFailed := failedWith(pullAction)
	failedPull := fetched
	sides := func(behind, ahead []string) []func(*fabriccore.PullFacts) {
		return steps(failedPull, func(f *fabriccore.PullFacts) {
			f.SidesRead, f.HasSides, f.Upstream, f.Behind, f.Ahead = true, true, "up", behind, ahead
		})
	}
	behindOnly := steps(sides([]string{"o"}, nil), branch)
	diverged := steps(sides([]string{"o"}, []string{"l"}), branch)
	ended := steps(diverged, func(f *fabriccore.PullFacts) { f.EndedRead = true })
	dirty := func(paths ...string) func(*fabriccore.PullFacts) {
		return func(f *fabriccore.PullFacts) { f.DirtyRead, f.DirtyPaths = true, paths }
	}
	slugs := func(snapshot fabriccore.Snapshot, set fabriccore.EndedSetFacts) fabriccore.Snapshot {
		snapshot.EndedSet = set
		return snapshot
	}
	replayAction := fabriccore.Action{Kind: fabriccore.ActionRecordsReplay, Store: fabriccore.StoreRecords, Path: "/weft", Ref: "up"}
	replayRan := func(class fabriccore.OutcomeClass) []fabriccore.Outcome {
		return []fabriccore.Outcome{pullFailed, ran(class, replayAction)}
	}
	// replayStopped returns the outcomes of a failed pull and a replay that stopped as class on paths.
	replayStopped := func(class fabriccore.OutcomeClass, produced fabriccore.Produced) []fabriccore.Outcome {
		return []fabriccore.Outcome{pullFailed, {Action: replayAction, Class: class, Err: failure, Produced: produced}}
	}
	unreadPaths := errors.New("unread")

	// The records side is done once a weft without an upstream goes on to warp.
	level := steps(opened, func(f *fabriccore.PullFacts) { f.UpstreamRead = true })
	warp := steps(level, func(f *fabriccore.PullFacts) { f.WarpFetchRead, f.WarpHead, f.WarpUpstream = true, "head", "up" })
	notOwed := steps(warp, func(f *fabriccore.PullFacts) { f.OwedRead = true })
	clean := steps(notOwed, func(f *fabriccore.PullFacts) { f.WarpDirtyRead = true })
	forward := steps(clean, func(f *fabriccore.PullFacts) { f.FastForwardRead, f.FastForward = true, true })
	rewritten := steps(clean, func(f *fabriccore.PullFacts) { f.FastForwardRead = true })
	judged := steps(rewritten, func(f *fabriccore.PullFacts) { f.RewriteRead = true })
	rewound := steps(rewritten, func(f *fabriccore.PullFacts) { f.RewriteRead, f.Rewound = true, true })
	notPrime := steps(rewound, func(f *fabriccore.PullFacts) { f.PrimeRead = true })
	reached := steps(judged, func(f *fabriccore.PullFacts) { f.UnreachedRead = true })
	indexed := func(entries int) []func(*fabriccore.PullFacts) {
		return steps(reached, func(f *fabriccore.PullFacts) { f.IndexRead, f.IndexEntries = true, entries })
	}
	anchored := steps(indexed(1), func(f *fabriccore.PullFacts) {
		f.AnchorRead, f.AnchorFound, f.AnchorWarpSHA, f.AnchorRecordsSHA = true, true, "aw", "ar"
	})

	rebuildAction := fabriccore.Action{Kind: fabriccore.ActionIndexRebuild}
	resetAction := fabriccore.Action{Kind: fabriccore.ActionResetHard, SHA: "up", Expect: "head"}
	reanchorAction := fabriccore.Action{Kind: fabriccore.ActionReanchorCommit, SHA: "up"}
	rebuilt := ran(fabriccore.OutcomeDone, rebuildAction)
	resetDone := ran(fabriccore.OutcomeDone, resetAction)

	ask := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhasePreLock, field) }
	askOrigin := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseOrigin, field) }

	unsupplied := fabriccore.Snapshot{Seams: map[fabriccore.RequiredSeam]bool{}}
	checkFlow(t, fabriccore.PullRule, []flowRow{
		{"SeamsFirst", fabriccore.Snapshot{}, ask(fabriccore.FieldSeams)},
		{"UnsuppliedRefused", unsupplied, fabriccore.Answer{Refusal: fabriccore.RefuseUnsupplied(unsupplied, fabriccore.SeamRunRecordPaths)}},
		{"SkipGit", at([]func(*fabriccore.PullFacts){func(f *fabriccore.PullFacts) { f.SkipGit = true }}), done},
		{"Opening", at(nil), ask(fabriccore.FieldPullOpening)},
		{"MergeRecord", at(steps(opened, func(f *fabriccore.PullFacts) { f.MergeRecord = true })), done},
		{"WeftUpstream", at(opened), ask(fabriccore.FieldWeftUpstream)},
		{"NamespaceUnread", at(steps(tracked, func(f *fabriccore.PullFacts) { f.NamespaceErr = failure })), done},
		{"ProbeFailedGoesOn", at(steps(tracked, func(f *fabriccore.PullFacts) { f.ProbeErr = failure })), askOrigin(fabriccore.FieldWarpFetch)},
		{"NoUpstreamGoesOn", at(level), askOrigin(fabriccore.FieldWarpFetch)},
		{"WeftStops", at(tracked), ask(fabriccore.FieldWeftStops)},
		{"StandingStopAsksTheBranchAndNoFetch", at(steps(unstopped, stop)), ask(fabriccore.FieldWeftBranch)},
		{"WeftFetch", at(unstopped), askOrigin(fabriccore.FieldWeftFetch)},
		{"UpstreamStopAsksTheBranch", at(steps(fetched, stop)), ask(fabriccore.FieldWeftBranch)},
		{"AnchorStopSkipsWarp", at(steps(fetched, stop, branch)), done},
		{"WeftPull", at(fetched), actions(pullAction)},
		{"PulledGoesOn", at(fetched, ran(fabriccore.OutcomeDone, pullAction)), askOrigin(fabriccore.FieldWarpFetch)},
		{"FailedPullAsksTheSides", at(failedPull, pullFailed), ask(fabriccore.FieldWeftSides)},
		{"NothingBehindGoesOn", at(sides(nil, []string{"l"}), pullFailed), askOrigin(fabriccore.FieldWarpFetch)},
		{"BehindAsksTheBranch", at(sides([]string{"o"}, nil), pullFailed), ask(fabriccore.FieldWeftBranch)},
		{"BehindOnlyAsksTheDirtyPaths", at(behindOnly, pullFailed), ask(fabriccore.FieldWeftDirty)},
		{"DirtyStopGoesOn", at(steps(behindOnly, dirty("a")), pullFailed), askOrigin(fabriccore.FieldWarpFetch)},
		{"AheadAsksTheEndedCandidates", at(diverged, pullFailed), ask(fabriccore.FieldWeftEnded)},
		{"SlugAsksTheEndedTip", slugs(at(ended, pullFailed), fabriccore.EndedSetFacts{Slugs: []string{"run"}}), ask(fabriccore.FieldEndedTip)},
		{"AbsentSlugAsksTheHistory", slugs(at(ended, pullFailed), fabriccore.EndedSetFacts{Slugs: []string{"run"}, TipRead: true}), ask(fabriccore.FieldEndedHistory)},
		{"NoSlugReplays", at(ended, pullFailed), actions(replayAction)},
		{"ReplayedGoesOn", at(ended, replayRan(fabriccore.OutcomeDone)...), askOrigin(fabriccore.FieldWarpFetch)},
		{"ReplayConflictGoesOn", at(ended, replayRan(fabriccore.OutcomeReplayConflict)...), askOrigin(fabriccore.FieldWarpFetch)},
		{"ReplayDirtyStopGoesOn", at(ended, replayStopped(fabriccore.OutcomeReplayDirty, fabriccore.Produced{Paths: []string{"a"}})...),
			askOrigin(fabriccore.FieldWarpFetch)},
		{"ReplayDirtyWithUnreadPathsEnds", at(ended, replayStopped(fabriccore.OutcomeReplayDirty, fabriccore.Produced{PathsErr: unreadPaths})...), done},
		{"ReplayFailureEnds", at(ended, replayRan(fabriccore.OutcomeFailed)...), done},
		{"LevelHead", at(steps(warp, func(f *fabriccore.PullFacts) { f.WarpHead = "up" })), done},
		{"WarpOwed", at(warp), ask(fabriccore.FieldWarpOwed)},
		{"OwedLandingsOnly", at(steps(warp, func(f *fabriccore.PullFacts) { f.OwedRead, f.Owed = true, true })), done},
		{"WarpDirtyRead", at(notOwed), ask(fabriccore.FieldWarpDirty)},
		{"DirtyWarp", at(steps(notOwed, func(f *fabriccore.PullFacts) { f.WarpDirtyRead, f.WarpDirty = true, true })), done},
		{"FastForwardRead", at(clean), ask(fabriccore.FieldWarpFastForward)},
		{"FastForwardResets", at(forward), actions(resetAction)},
		{"FastForwardDone", at(forward, resetDone), done},
		{"Rewrite", at(rewritten), ask(fabriccore.FieldWarpRewrite)},
		{"RewoundAsksThePrime", at(rewound), ask(fabriccore.FieldWarpPrime)},
		{"RewoundTaskAsksTheBranch", at(notPrime), ask(fabriccore.FieldWarpBranch)},
		{"RewoundTaskEnds", at(steps(notPrime, func(f *fabriccore.PullFacts) { f.WarpBranchRead = true })), done},
		{"RewoundPrimeReadsOn", at(steps(rewound, func(f *fabriccore.PullFacts) { f.PrimeRead, f.Prime = true, true })), ask(fabriccore.FieldWarpUnreached)},
		{"Unreached", at(judged), ask(fabriccore.FieldWarpUnreached)},
		{"UnreachedCommitEnds", at(steps(judged, func(f *fabriccore.PullFacts) { f.UnreachedRead, f.Unreached = true, "l" })), done},
		{"Rebuild", at(reached), actions(rebuildAction)},
		{"RebuildFailureEnds", at(reached, ran(fabriccore.OutcomeFailed, rebuildAction)), done},
		{"Index", at(reached, rebuilt), ask(fabriccore.FieldWarpIndex)},
		{"EmptyIndexResets", at(indexed(0), rebuilt), actions(resetAction)},
		{"EmptyIndexDone", at(indexed(0), rebuilt, resetDone), done},
		{"AnchorWalk", at(indexed(1), rebuilt), ask(fabriccore.FieldWarpAnchor)},
		{"NoSurvivingAnchor", at(steps(indexed(1), func(f *fabriccore.PullFacts) { f.AnchorRead = true }), rebuilt), done},
		{"ResetThenReanchor", at(anchored, rebuilt), actions(resetAction, reanchorAction)},
		{"Reanchored", at(anchored, rebuilt, resetDone, ran(fabriccore.OutcomeDone, reanchorAction)), done},
	})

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
	checkVerdicts(t, "Verdict_", fabriccore.PullVerdict, []flowVerdictRow[fabriccore.PullOutcome]{
		{"MergeInProgress", at(steps(opened, func(f *fabriccore.PullFacts) { f.MergeRecord = true })), fabriccore.PullOutcome{MergeInProgress: true}},
		{"OpeningFailure", at(steps(opened, func(f *fabriccore.PullFacts) { f.OpeningErr = failure })), fabriccore.PullOutcome{OpeningErr: failure}},
		{"NamespaceFailure", at(steps(tracked, func(f *fabriccore.PullFacts) { f.NamespaceErr = failure })), fabriccore.PullOutcome{WeftErr: failure}},
		{"ProbeFailure", at(steps(opened, func(f *fabriccore.PullFacts) { f.UpstreamRead, f.ProbeErr = true, failure })), fabriccore.PullOutcome{}},
		{"StopsFailure", at(steps(tracked, func(f *fabriccore.PullFacts) { f.StopsErr = failure })), fabriccore.PullOutcome{WeftErr: failure}},
		{"BranchFailure", at(steps(tracked, func(f *fabriccore.PullFacts) { f.BranchErr = failure })), fabriccore.PullOutcome{WeftErr: failure}},
		{"DirtyReadFailure", at(steps(tracked, func(f *fabriccore.PullFacts) { f.DirtyErr = failure })), fabriccore.PullOutcome{WeftErr: failure}},
		{"EndedReadFailure", at(steps(tracked, func(f *fabriccore.PullFacts) { f.EndedErr = failure })), fabriccore.PullOutcome{WeftErr: failure}},
		{"PrimeStage", at(steps(rewound, func(f *fabriccore.PullFacts) { f.PrimeRead, f.PrimeErr = true, failure })), rewrittenStage("reflog")},
		{"WarpBranchStage", at(steps(notPrime, func(f *fabriccore.PullFacts) { f.WarpBranchRead, f.WarpBranchErr = true, failure })), rewrittenStage("reflog")},
		{"UnreachedStage", at(steps(judged, func(f *fabriccore.PullFacts) { f.UnreachedRead, f.UnreachedErr = true, failure })), rewrittenStage("reflog")},
		{"RecordsFailure", at(steps(failedPull, func(f *fabriccore.PullFacts) { f.SidesRead, f.SidesErr = true, failure }), pullFailed), fabriccore.PullOutcome{WeftErr: failure}},
		{"AnchorStop", at(steps(fetched, stop, branch)), fabriccore.PullOutcome{WeftStop: fabriccore.PullStopAnchor}},
		{"WarnedPast", at(sides(nil, nil), pullFailed), fabriccore.PullOutcome{WeftWarned: failure}},
		{"BlockedByDirtyPaths", at(steps(behindOnly, dirty("a")), pullFailed), fabriccore.PullOutcome{WeftStop: fabriccore.PullStopDirty, StopPaths: []string{"a"}, StopCause: failure}},
		{"Conflict", at(ended, replayStopped(fabriccore.OutcomeReplayConflict, fabriccore.Produced{Paths: []string{"c"}})...),
			fabriccore.PullOutcome{WeftStop: fabriccore.PullStopConflict, StopPaths: []string{"c"}, StopCause: failure}},
		{"ReplayDirty", at(ended, replayStopped(fabriccore.OutcomeReplayDirty, fabriccore.Produced{Paths: []string{"d"}})...),
			fabriccore.PullOutcome{WeftStop: fabriccore.PullStopDirty, StopPaths: []string{"d"}, StopCause: failure}},
		{"ReplayDirtyWithUnreadPaths", at(ended, replayStopped(fabriccore.OutcomeReplayDirty, fabriccore.Produced{PathsErr: unreadPaths})...),
			fabriccore.PullOutcome{WeftErr: errors.Join(failure, unreadPaths)}},
		{"ReplayFailed", at(ended, replayStopped(fabriccore.OutcomeFailed, fabriccore.Produced{})...), fabriccore.PullOutcome{WeftErr: failure}},
		{"FetchStage", at(steps(level, func(f *fabriccore.PullFacts) { f.WarpFetchRead, f.FetchErr = true, failure })), fabriccore.PullOutcome{PullResult: fabriclayout.PullResult{WeftPulled: true}, WarpStage: "fetch", WarpErr: failure}},
		{"ResolveStage", at(steps(warp, func(f *fabriccore.PullFacts) { f.ResolveErr = failure })), stage("resolve")},
		{"OwedStage", at(steps(warp, func(f *fabriccore.PullFacts) { f.OwedRead, f.OwedErr = true, failure })), stage("classify")},
		{"DirtyCheckStage", at(steps(notOwed, func(f *fabriccore.PullFacts) { f.WarpDirtyRead, f.WarpDirtyErr = true, failure })), stage("dirty-check")},
		{"FastForwardStage", at(steps(clean, func(f *fabriccore.PullFacts) { f.FastForwardRead, f.FastForwardErr = true, failure })), stage("classify")},
		{"DirtyWarp", at(steps(notOwed, func(f *fabriccore.PullFacts) { f.WarpDirtyRead, f.WarpDirty = true, true })), fetchedWarp(fabriccore.PullOutcome{WarpRefused: fabriccore.PullRefusalDirty})},
		{"FastForwarded", at(forward, resetDone), fetchedWarp(fabriccore.PullOutcome{PullResult: fabriclayout.PullResult{WarpAdvanced: true, NewWarpHEAD: "up"}})},
		{"FastForwardedWithAFailedWorktreeEvent", at(forward, fabriccore.Outcome{Action: resetAction, Class: fabriccore.OutcomeDone, Produced: fabriccore.Produced{Warning: "seam failed"}}),
			fetchedWarp(fabriccore.PullOutcome{PullResult: fabriclayout.PullResult{WarpAdvanced: true, NewWarpHEAD: "up", SeamWarning: "seam failed"}})},
		{"ResetStage", at(forward, failedWith(resetAction)), stage("reset")},
		{"ReflogStage", at(steps(rewritten, func(f *fabriccore.PullFacts) { f.RewriteRead, f.RewriteErr = true, failure })), rewrittenStage("reflog")},
		{"Rewound", at(steps(notPrime, func(f *fabriccore.PullFacts) { f.WarpBranchRead = true })), fetchedWarp(fabriccore.PullOutcome{PullResult: fabriclayout.PullResult{RewriteDetected: true}, WarpRefused: fabriccore.PullRefusalRewound})},
		{"Unreached", at(steps(judged, func(f *fabriccore.PullFacts) { f.UnreachedRead, f.Unreached = true, "l" })), fetchedWarp(fabriccore.PullOutcome{PullResult: fabriclayout.PullResult{RewriteDetected: true}, WarpRefused: fabriccore.PullRefusalUnreached})},
		{"LoadIndexStage", at(reached, failedWith(rebuildAction)), rewrittenStage("load-index")},
		{"IndexReadStage", at(steps(indexed(1), func(f *fabriccore.PullFacts) { f.IndexErr = failure }), rebuilt), rewrittenStage("load-index")},
		{"AnchorWalkStage", at(steps(indexed(1), func(f *fabriccore.PullFacts) { f.AnchorRead, f.AnchorErr = true, failure }), rebuilt), rewrittenStage("anchor-walk")},
		{"NoSurvivingAnchor", at(steps(indexed(1), func(f *fabriccore.PullFacts) { f.AnchorRead = true }), rebuilt), fetchedWarp(fabriccore.PullOutcome{PullResult: fabriclayout.PullResult{RewriteDetected: true}, WarpRefused: fabriccore.PullRefusalNoAnchor})},
		{"ReanchorStage", at(anchored, rebuilt, resetDone, failedWith(reanchorAction)),
			fetchedWarp(fabriccore.PullOutcome{
				PullResult: fabriclayout.PullResult{RewriteDetected: true, WarpAdvanced: true, NewWarpHEAD: "up", AnchorWarpSHA: "aw", AnchorWeftSHA: "ar"},
				WarpStage:  "reanchor", WarpErr: failure,
			})},
		{"Reconciled", at(anchored, rebuilt, resetDone, fabriccore.Outcome{Action: reanchorAction, Class: fabriccore.OutcomeDone, Produced: fabriccore.Produced{Commit: "re"}}),
			fetchedWarp(fabriccore.PullOutcome{PullResult: fabriclayout.PullResult{
				RewriteDetected: true, WarpAdvanced: true, NewWarpHEAD: "up", AnchorWarpSHA: "aw", AnchorWeftSHA: "ar", Reconciled: true, ReanchorWeftSHA: "re",
			}})},
	})
}
