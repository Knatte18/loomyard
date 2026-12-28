// reconcile_test.go tests the reconcile sweep's verdict on the warp binding, and the sweep's flow with a pair's result.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWarpBindingVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const transportOnly = "recorded warp binding git@host:a does not match warp origin https://host/a" +
		"; the two spellings differ only by transport, which is advisory: the record does not describe the transport in use"
	tests := []struct {
		name       string
		facts      fabriccore.WarpBindingFacts
		want       fabriclayout.WarpBindingOutcome
		wantDetail string
	}{
		{"UnreadOrigin", fabriccore.WarpBindingFacts{Origin: "b", OriginError: "boom", Recorded: "a", RecordedFound: true},
			fabriclayout.WarpBindingOutcomeSkipped, ""},
		{"NoRecord", fabriccore.WarpBindingFacts{Origin: "b"}, fabriclayout.WarpBindingOutcomeSkipped, "no warp binding is recorded"},
		{"PresentAfterNormalizing", fabriccore.WarpBindingFacts{Origin: "https://Host/a.git", Recorded: "https://host/a", RecordedFound: true},
			fabriclayout.WarpBindingOutcomePresent, ""},
		{"DivergedByTransport", fabriccore.WarpBindingFacts{Origin: "https://host/a", Recorded: "git@host:a", RecordedFound: true},
			fabriclayout.WarpBindingOutcomeDiverged, transportOnly},
	}
	for _, tt := range tests {
		if got, detail := fabriccore.WarpBindingVerdict(tt.facts); got != tt.want || detail != tt.wantDetail {
			t.Errorf("%s: WarpBindingVerdict() = %q, %q; want %q, %q", tt.name, got, detail, tt.want, tt.wantDetail)
		}
	}
}

func TestReconcileSweepFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	ask := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhasePreLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	finished := fabriccore.Answer{}
	// at is a sweep of one worktree that is walking pair and has nothing else left to do.
	at := func(pair fabriccore.ReconcilePairFacts, outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		pair.CodeWorktree, pair.RecordsWorktree, pair.Slug, pair.Branch = "/hub/a", "/hub/a-weft", "a", "a"
		return fabriccore.Snapshot{Sweep: fabriccore.ReconcileSweepFacts{
			OriginRemote: "origin", AnchorFile: ".anchor", WorktreesRead: true, BindingRead: true,
			Worktrees: []fabriclayout.WorktreeEntry{{Path: "/hub/a"}},
			Pairs:     []fabriccore.ReconcilePairFacts{pair},
		}, Outcomes: outcomes}
	}
	// standing is at, once a pair that failed was looked up again and found standing.
	standing := func(pair fabriccore.ReconcilePairFacts, outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		pair.VanishedRead = true
		return at(pair, outcomes...)
	}
	done := func(actions ...fabriccore.Action) []fabriccore.Outcome { return ranActions(false, actions...) }
	failed := func(actions ...fabriccore.Action) []fabriccore.Outcome {
		outcomes := ranActions(true, actions...)
		outcomes[len(outcomes)-1].Detail = "boom"
		return outcomes
	}

	resolve := fabriccore.Action{Kind: fabriccore.ActionWeftBranchResolve, Store: fabriccore.StoreRecords, Ref: "a-weft", Path: "/hub/a"}
	prune := fabriccore.Action{Kind: fabriccore.ActionWorktreePrune, Store: fabriccore.StoreRecords}
	add := fabriccore.Action{Kind: fabriccore.ActionWorktreeAdd, Store: fabriccore.StoreRecords, Path: "/hub/a-weft", Ref: "a-weft"}
	branchDelete := fabriccore.Action{
		Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreRecords, Ref: "a-weft",
		Owner: fabriccore.OwnedManaged, Dirt: fabriccore.DirtyCheckedOut, Undo: true,
	}
	dormant := fabriccore.Action{Kind: fabriccore.ActionDormantWeftCreate, Store: fabriccore.StoreRecords, Path: "/hub/a", Slug: "a", Ref: "a-weft"}
	restore := fabriccore.Action{Kind: fabriccore.ActionLockDirRestore, Path: "/hub/a-weft"}
	commit := fabriccore.Action{Kind: fabriccore.ActionAnchorMarkerCommit, Path: "/hub/a-weft", Paths: []string{"sub"}, Message: "fabric reconcile: record anchor sub"}
	push := fabriccore.Action{Kind: fabriccore.ActionPairPushSpawn, Path: "/hub/a", Slug: "a"}
	wire := fabriccore.Action{Kind: fabriccore.ActionJunctionWire, Path: "/hub/a", Slug: "a", Paths: []string{"_lym"}}
	scratch := fabriccore.Action{Kind: fabriccore.ActionScratchLink, Path: "/hub/a", Slug: "a"}
	remove := func(name string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionJunctionRemove, Path: "/hub/a", Slug: "a", Ref: name}
	}
	// fromOrigin and fromLocal are a resolve that found the branch on origin, and one that found it locally.
	fromOrigin, fromLocal := done(resolve), done(resolve)
	fromOrigin[0].Produced = fabriccore.Produced{BranchExists: true, BranchFromOrigin: true}
	fromLocal[0].Produced = fabriccore.Produced{BranchExists: true}

	missing := fabriccore.ReconcilePairFacts{}
	raw := fabriccore.ReconcilePairFacts{RawRead: true, Raw: true}
	unmarked := fabriccore.ReconcilePairFacts{RecordsExists: true, MarkerRead: true}
	blank, unread, treeless, implied := unmarked, unmarked, unmarked, unmarked
	blank.MarkerError, unread.CommittedMarkerError = "blank", "boom"
	treeless.TreeAnchorRead, treeless.TreeAnchorError = true, "boom"
	implied.TreeAnchorRead, implied.Anchor = true, "sub"
	unnamed, unlaid := unmarked, unmarked
	unnamed.TreeAnchorRead, unnamed.NamesError = true, "boom"
	unlaid.MarkerLayoutError = "boom"
	migrated := implied
	migrated.MigratedRead = true
	broken := fabriccore.ReconcilePairFacts{
		RecordsExists: true, MarkerRead: true, MarkerFound: true,
		JunctionsRead: true, UnhealthyReason: "missing", WiredNames: []string{"_lym"}, StaleRead: true,
	}
	stale := fabriccore.ReconcilePairFacts{
		RecordsExists: true, MarkerRead: true, MarkerFound: true,
		JunctionsRead: true, Healthy: true, StaleRead: true, Desired: []string{"_lym"}, OnDisk: []string{"_a", "_lym", "_b"},
	}
	undesired := stale
	undesired.DesiredError = "boom"
	recreated := stale
	recreated.RecordsExists, recreated.OnDisk = false, nil
	unmigrated, unwirable := migrated, broken
	unmigrated.MigratedError, unwirable.WiredNamesError = "boom", "boom"
	firstRemovalFailed := slices.Concat(done(restore, scratch), failed(remove("_a")))
	alone := standing(raw, done(resolve)...)
	alone.Sweep.Only = "a"

	type pairResult = fabriclayout.ReconcilePairResult
	result := func(action fabriclayout.ReconcileAction, detail, pairError string) pairResult {
		return pairResult{CodeWorktree: "/hub/a", RecordsWorktree: "/hub/a-weft", Action: action, Detail: detail, Error: pairError}
	}
	resultOf := func(snapshot fabriccore.Snapshot) pairResult {
		return fabriccore.ReconcileSweepVerdict(snapshot).Pairs[0]
	}
	unmanaged := fabriclayout.ReconcileActionUnmanagedReported

	checkFlowEnds(t, fabriccore.ReconcileSweepRule, resultOf, []flowEndRow[pairResult]{
		{"AGonePairIsLookedUpAgain", at(fabriccore.ReconcilePairFacts{Gone: true}), ask(fabriccore.FieldSweepVanished), pairResult{}},
		{"Vanished", at(fabriccore.ReconcilePairFacts{Gone: true, VanishedRead: true, Vanished: true}), finished,
			result(fabriclayout.ReconcileActionVanishedMidWalk, "warp worktree removed by a concurrent remove or prune after this pass enumerated it", "")},
		{"UnreadableLayout", standing(fabriccore.ReconcilePairFacts{LayoutError: "boom"}), finished, result(unmanaged, "", "resolve layout: boom")},
		{"MissingRepo", standing(fabriccore.ReconcilePairFacts{RepoMissing: true, RepoRoot: "/hub/prime-weft"}), finished,
			result(unmanaged, "", "weft repo missing at /hub/prime-weft; restore it or re-clone the hub")},

		{"FoundBranchIsAdded", at(missing, fromOrigin...), list(prune, add), pairResult{}},
		{"Recreated", at(recreated, slices.Concat(fromOrigin, done(prune, add, scratch))...), finished,
			result(fabriclayout.ReconcileActionWeftRecreated, "recreated weft worktree at /hub/a-weft (branch a-weft adopted from origin)", "")},
		{"FailedAdoptFromOriginDeletesTheBranch", at(missing, slices.Concat(fromOrigin, done(prune), failed(add))...), list(branchDelete), pairResult{}},
		{"FailedAddOfALocalBranchDeletesNothing", standing(missing, slices.Concat(fromLocal, done(prune), failed(add))...), finished,
			result(fabriclayout.ReconcileActionWeftRecreated, "", "recreate weft worktree: boom")},
		{"FailedPrune", standing(missing, slices.Concat(fromOrigin, failed(prune))...), finished,
			result(fabriclayout.ReconcileActionWeftRecreated, "", "recreate weft worktree: boom")},
		{"RawGetsADormantWeft", at(raw, done(resolve)...), list(dormant), pairResult{}},
		{"DormantWeftIsNotWired", at(raw, done(resolve, dormant)...), finished, result(fabriclayout.ReconcileActionRawAdopted,
			"adopted raw warp worktree at /hub/a; weft branch a-weft created dormant (re-run lym fabric reconcile to wire it)", "")},
		{"ARawPairSweptAloneGetsNoDormantWeft", alone, finished,
			result(unmanaged, "", "weft branch a-weft exists neither locally nor on origin, so no weft worktree was made")},
		{"Unmanaged", at(fabriccore.ReconcilePairFacts{RawRead: true}, done(resolve)...), finished, result(unmanaged,
			"warp worktree /hub/a is on branch a with no weft sibling; run `lym fabric add` or `lym fabric reconcile`", "")},

		{"MoveRecordTouchesNothing", standing(fabriccore.ReconcilePairFacts{RecordsExists: true, MoveStanding: true, MoveWayForward: "wait"}), finished,
			result(unmanaged, "", "wait")},
		{"UnreadMoveRecordTouchesNothing", standing(fabriccore.ReconcilePairFacts{RecordsExists: true, MoveError: "boom"}), finished,
			result(unmanaged, "", "boom")},
		{"UnreadRecordedAnchorIsNeitherPushedNorWired", standing(unmigrated, done(restore, commit)...), finished,
			result(unmanaged, "recorded anchor sub in .anchor", "read the recorded anchor: boom")},
		{"UnreadWiredNamesWireNothing", standing(unwirable, done(restore, scratch)...), finished,
			result(fabriclayout.ReconcileActionJunctionRepointed, "missing", "re-point junction: load fabric config: boom")},
		{"BlankMarkerWiresNothing", standing(blank, done(restore)...), finished, result(unmanaged, "", "blank")},
		{"UnreadCommittedMarkerWiresNothing", standing(unread, done(restore)...), finished, result(unmanaged, "", "boom")},
		{"UnreadTreeAnchorCommitsNone", standing(treeless, done(restore)...), finished, result(unmanaged, "", "record the anchor: boom")},
		{"UnreadWiredNamesCommitNoAnchor", standing(unnamed, done(restore)...), finished,
			result(unmanaged, "", "record the anchor: load fabric config: boom")},
		{"UnreadAnchorLayoutWiresNothing", standing(unlaid, done(restore)...), finished, result(unmanaged, "", "read the anchor: boom")},
		{"ImpliedAnchorIsCommitted", at(implied, done(restore)...), list(commit), pairResult{}},
		{"FailedMarkerCommit", standing(implied, slices.Concat(done(restore), failed(commit))...), finished, result(unmanaged, "", "record the anchor: boom")},
		{"CommittedAnchorIsPushed", at(migrated, done(restore, commit)...), list(push), pairResult{}},
		{"FailedPushStillWires", at(migrated, slices.Concat(done(restore, commit), failed(push))...), ask(fabriccore.FieldSweepJunctions), pairResult{}},

		{"BrokenSetIsWired", at(broken, done(restore)...), list(wire), pairResult{}},
		{"FailedWire", standing(broken, slices.Concat(done(restore), failed(wire), done(scratch))...), finished,
			result(fabriclayout.ReconcileActionJunctionRepointed, "missing", "re-point junction: boom")},
		{"StaleNamesAreRemoved", at(stale, done(restore, scratch)...), list(remove("_a"), remove("_b")), pairResult{}},
		{"FailedRemovalListsTheNext", at(stale, firstRemovalFailed...), list(remove("_b")), pairResult{}},
		{"OneStaleRemovalFailed", at(stale, slices.Concat(firstRemovalFailed, done(remove("_b")))...), finished,
			result(fabriclayout.ReconcileActionStaleRemoved, "stale junction(s) removed: _b", "")},
		{"UnreadDesiredNamesRemoveNothing", at(undesired, done(restore, scratch)...), finished,
			result(fabriclayout.ReconcileActionAlreadyHealthy, "stale-removal skipped: cannot load repo-wide fabric.yaml: boom", "")},
	})
}
