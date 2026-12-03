// reconcile_test.go tests the rules the reconcile sweep calls, and the sweep's flow.

package fabriccore_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReconcileVerdicts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	binding := func(origin, recorded string) fabriccore.WarpBindingFacts {
		return fabriccore.WarpBindingFacts{Origin: origin, Recorded: recorded, RecordedFound: true}
	}
	const diverged = "recorded warp binding https://host/a does not match warp origin https://host/b"
	pair := fabriclayout.ReconcilePairResult{CodeWorktree: "/hub/a", Action: fabriclayout.ReconcileActionWeftRecreated, Error: "boom"}

	tests := []struct {
		name      string
		got, want any
	}{
		{"BindingNoOrigin", verdictOf(fabriccore.WarpBindingFacts{}), []string{"skipped", ""}},
		{"BindingUnreadOrigin", verdictOf(fabriccore.WarpBindingFacts{Origin: "b", OriginError: "boom", Recorded: "a", RecordedFound: true}), []string{"skipped", ""}},
		{"BindingNoRecord", verdictOf(fabriccore.WarpBindingFacts{Origin: "b"}), []string{"skipped", "no warp binding is recorded"}},
		{"BindingPresentAfterNormalizing", verdictOf(binding("https://Host/a.git", "https://host/a")), []string{"present", ""}},
		{"BindingDiverged", verdictOf(binding("https://host/b", "https://host/a")), []string{"diverged", diverged}},
		{"BindingDivergedByTransport", verdictOf(binding("https://host/a", "git@host:a")), []string{"diverged",
			"recorded warp binding git@host:a does not match warp origin https://host/a" +
				"; the two spellings differ only by transport, which is advisory: the record does not describe the transport in use"}},
		{"StaleNamesInOnDiskOrder", fabriccore.StaleJunctions([]string{"_lym"}, []string{"_z", "_lym", "_a"}), []string{"_z", "_a"}},
		{"StaleNone", fabriccore.StaleJunctions([]string{"_lym"}, []string{"_lym"}), []string(nil)},
		{"NoneRemoved", afterRemoval(fabriclayout.ReconcileActionAlreadyHealthy), []string{"already_healthy", ""}},
		{"HealthyPairRemoved", afterRemoval(fabriclayout.ReconcileActionAlreadyHealthy, "_a", "_b"),
			[]string{"stale_removed", "stale junction(s) removed: _a, _b"}},
		{"OtherActionKept", afterRemoval(fabriclayout.ReconcileActionJunctionRepointed, "_a"),
			[]string{"junction_repointed", "stale junction(s) removed: _a"}},
		{"WiresAnExistingWeft", fabriccore.ReconcileRepairsWiring(true, "", "boom"), true},
		{"WiresARecreatedWeft", fabriccore.ReconcileRepairsWiring(false, fabriclayout.ReconcileActionWeftRecreated, ""), true},
		{"NoWiringAfterAFailedRecreate", fabriccore.ReconcileRepairsWiring(false, fabriclayout.ReconcileActionWeftRecreated, "boom"), false},
		{"NoWiringForADormantWeft", fabriccore.ReconcileRepairsWiring(false, fabriclayout.ReconcileActionRawAdopted, ""), false},
		{"Vanished", fabriccore.VanishedPair(pair), fabriclayout.ReconcilePairResult{
			CodeWorktree: "/hub/a", Action: fabriclayout.ReconcileActionVanishedMidWalk,
			Detail: "warp worktree removed by a concurrent remove or prune after this pass enumerated it",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("got %#v; want %#v", tt.got, tt.want)
			}
		})
	}
}

func verdictOf(facts fabriccore.WarpBindingFacts) []string {
	outcome, detail := fabriccore.WarpBindingVerdict(facts)
	return []string{string(outcome), detail}
}

func afterRemoval(action fabriclayout.ReconcileAction, removed ...string) []string {
	got, detail := fabriccore.AfterStaleRemoval(action, removed)
	return []string{string(got), detail}
}

func TestReconcileSweepFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	ask := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhasePreLock, field) }
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	// at is a sweep of one worktree that is walking pair.
	at := func(pair fabriccore.ReconcilePairFacts, outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		pair.CodeWorktree, pair.RecordsWorktree, pair.Slug, pair.Branch = "/hub/a", "/hub/a-weft", "a", "a"
		return fabriccore.Snapshot{Sweep: fabriccore.ReconcileSweepFacts{
			OriginRemote: "origin", AnchorFile: ".anchor", WorktreesRead: true,
			Worktrees: []fabriclayout.WorktreeEntry{{Path: "/hub/a"}},
			Pairs:     []fabriccore.ReconcilePairFacts{pair},
		}, Outcomes: outcomes}
	}
	done := func(actions ...fabriccore.Action) []fabriccore.Outcome { return ranActions(false, actions...) }
	failed := func(actions ...fabriccore.Action) []fabriccore.Outcome {
		outcomes := ranActions(true, actions...)
		outcomes[len(outcomes)-1].Detail = "boom"
		return outcomes
	}

	// producing is the outcome of action done, having produced produced.
	producing := func(action fabriccore.Action, produced fabriccore.Produced) []fabriccore.Outcome {
		outcomes := done(action)
		outcomes[0].Produced = produced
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
	fromOrigin := producing(resolve, fabriccore.Produced{BranchExists: true, BranchFromOrigin: true})
	fromLocal := producing(resolve, fabriccore.Produced{BranchExists: true})

	missing := fabriccore.ReconcilePairFacts{}
	unknown := fabriccore.ReconcilePairFacts{RawRead: true}
	raw := fabriccore.ReconcilePairFacts{RawRead: true, Raw: true}
	existing := fabriccore.ReconcilePairFacts{RecordsExists: true}
	moving := fabriccore.ReconcilePairFacts{RecordsExists: true, MoveStanding: true, MoveWayForward: "wait"}
	unmarked := fabriccore.ReconcilePairFacts{RecordsExists: true, MarkerRead: true}
	implied := unmarked
	implied.TreeAnchorRead, implied.Anchor = true, "sub"
	migrated := implied
	migrated.MigratedRead = true
	marked := fabriccore.ReconcilePairFacts{RecordsExists: true, MarkerRead: true, MarkerFound: true}
	broken := marked
	broken.JunctionsRead, broken.UnhealthyReason, broken.WiredNames = true, "missing", []string{"_lym"}
	healthy := marked
	healthy.JunctionsRead, healthy.Healthy = true, true
	stale := healthy
	stale.StaleRead, stale.Desired, stale.OnDisk = true, []string{"_lym"}, []string{"_a", "_lym", "_b"}
	errored := moving
	errored.VanishedRead = true

	firstRemovalFailed := slices.Concat(done(restore, scratch), failed(remove("_a")))

	checkFlow(t, fabriccore.ReconcileSweepRule, []flowRow{
		{"WorktreesFirst", fabriccore.Snapshot{}, ask(fabriccore.FieldSweepWorktrees)},
		{"ThenAPair", fabriccore.Snapshot{Sweep: fabriccore.ReconcileSweepFacts{
			WorktreesRead: true, Worktrees: []fabriclayout.WorktreeEntry{{Path: "/hub/a"}},
		}}, ask(fabriccore.FieldSweepPair)},
		{"GonePair", at(fabriccore.ReconcilePairFacts{Gone: true}), ask(fabriccore.FieldSweepVanished)},
		{"UnreadableBranch", at(fabriccore.ReconcilePairFacts{BranchError: "boom"}), ask(fabriccore.FieldSweepVanished)},
		{"MissingWeftResolves", at(missing), list(resolve)},
		{"FoundBranchIsAdded", at(missing, fromOrigin...), list(prune, add)},
		{"FailedAdoptFromOriginDeletesTheBranch", at(missing, slices.Concat(fromOrigin, done(prune), failed(add))...), list(branchDelete)},
		{"FailedAddOfALocalBranchDeletesNothing", at(missing, slices.Concat(fromLocal, done(prune), failed(add))...), ask(fabriccore.FieldSweepVanished)},
		{"FailedPruneEndsThePair", at(missing, slices.Concat(fromOrigin, failed(prune))...), ask(fabriccore.FieldSweepVanished)},
		{"NoBranchAsksForRaw", at(missing, done(resolve)...), ask(fabriccore.FieldSweepRaw)},
		{"RawGetsADormantWeft", at(raw, done(resolve)...), list(dormant)},
		{"UnmanagedPairIsFinished", at(unknown, done(resolve)...), ask(fabriccore.FieldWarpBinding)},
		{"ExistingWeftRestoresTheLockDir", at(existing), list(restore)},
		{"MoveRecordWiresNothing", at(moving), ask(fabriccore.FieldSweepVanished)},
		{"MarkerAsked", at(existing, done(restore)...), ask(fabriccore.FieldSweepMarker)},
		{"NoMarkerAsksForTheTreeAnchor", at(unmarked, done(restore)...), ask(fabriccore.FieldSweepTreeAnchor)},
		{"ImpliedAnchorIsCommitted", at(implied, done(restore)...), list(commit)},
		{"CommittedAnchorIsReadAgain", at(implied, done(restore, commit)...), ask(fabriccore.FieldSweepMigrated)},
		{"ThenPushed", at(migrated, done(restore, commit)...), list(push)},
		{"FailedPushStillWires", at(migrated, slices.Concat(done(restore, commit), failed(push))...), ask(fabriccore.FieldSweepJunctions)},
		{"HealthAsked", at(marked, done(restore)...), ask(fabriccore.FieldSweepJunctions)},
		{"BrokenSetIsWired", at(broken, done(restore)...), list(wire)},
		{"ThenTheScratchLink", at(broken, slices.Concat(done(restore), failed(wire))...), list(scratch)},
		{"OnDiskNamesAskedAfterAFailedWire", at(broken, slices.Concat(done(restore), failed(wire), done(scratch))...), ask(fabriccore.FieldSweepJunctions)},
		{"HealthySetGoesToTheScratchLink", at(healthy, done(restore)...), list(scratch)},
		{"StaleNamesRemoved", at(stale, done(restore, scratch)...), list(remove("_a"), remove("_b"))},
		{"FailedRemovalListsTheNext", at(stale, firstRemovalFailed...), list(remove("_b"))},
		{"ErroredPairIsLookedUp", at(stale, slices.Concat(failed(restore), done(scratch, remove("_a"), remove("_b")))...), ask(fabriccore.FieldSweepVanished)},
		{"BindingLast", at(errored), ask(fabriccore.FieldWarpBinding)},
		{"Done", fabriccore.Snapshot{Sweep: fabriccore.ReconcileSweepFacts{WorktreesRead: true, BindingRead: true}}, fabriccore.Answer{}},
	})

	result := func(action fabriclayout.ReconcileAction, detail, pairError string) fabriclayout.ReconcilePairResult {
		return fabriclayout.ReconcilePairResult{
			CodeWorktree: "/hub/a", RecordsWorktree: "/hub/a-weft", Action: action, Detail: detail, Error: pairError,
		}
	}
	vanished := fabriccore.ReconcilePairFacts{Gone: true, VanishedRead: true, Vanished: true}
	with := func(base fabriccore.ReconcilePairFacts, change func(*fabriccore.ReconcilePairFacts)) fabriccore.ReconcilePairFacts {
		change(&base)
		return base
	}
	unnamed := with(unmarked, func(f *fabriccore.ReconcilePairFacts) { f.TreeAnchorRead, f.NamesError = true, "boom" })
	treeless := with(unmarked, func(f *fabriccore.ReconcilePairFacts) { f.TreeAnchorRead, f.TreeAnchorError = true, "boom" })
	unmigrated := with(migrated, func(f *fabriccore.ReconcilePairFacts) { f.MigratedError = "boom" })
	unwirable := with(broken, func(f *fabriccore.ReconcilePairFacts) { f.WiredNamesError = "boom" })
	undesired := with(healthy, func(f *fabriccore.ReconcilePairFacts) { f.StaleRead, f.DesiredError = true, "boom" })
	unscanned := with(healthy, func(f *fabriccore.ReconcilePairFacts) { f.StaleRead, f.ScanError = true, "boom" })
	const recreated = "recreated weft worktree at /hub/a-weft (branch a-weft "
	unmanaged := fabriclayout.ReconcileActionUnmanagedReported
	verdicts := []struct {
		name     string
		snapshot fabriccore.Snapshot
		want     fabriclayout.ReconcilePairResult
	}{
		{"Vanished", at(vanished), fabriccore.VanishedPair(result("", "", ""))},
		{"UnreadableLayout", at(fabriccore.ReconcilePairFacts{LayoutError: "boom"}),
			result(fabriclayout.ReconcileActionUnmanagedReported, "", "resolve layout: boom")},
		{"MissingRepo", at(fabriccore.ReconcilePairFacts{RepoMissing: true, RepoRoot: "/hub/prime-weft"}),
			result(fabriclayout.ReconcileActionUnmanagedReported, "", "weft repo missing at /hub/prime-weft; restore it or re-clone the hub")},
		{"FailedResolve", at(missing, failed(resolve)...),
			result(fabriclayout.ReconcileActionWeftRecreated, "", "recreate weft worktree: boom")},
		{"FailedAdd", at(missing, slices.Concat(fromOrigin, done(prune), failed(add), done(branchDelete))...),
			result(fabriclayout.ReconcileActionWeftRecreated, "", "recreate weft worktree: boom")},
		{"FailedPrune", at(missing, slices.Concat(fromOrigin, failed(prune))...),
			result(fabriclayout.ReconcileActionWeftRecreated, "", "recreate weft worktree: boom")},
		{"DormantWeft", at(raw, done(resolve, dormant)...), result(fabriclayout.ReconcileActionRawAdopted,
			"adopted raw warp worktree at /hub/a; weft branch a-weft created dormant (re-run lym fabric reconcile to wire it)", "")},
		{"Unmanaged", at(unknown, done(resolve)...), result(fabriclayout.ReconcileActionUnmanagedReported,
			"warp worktree /hub/a is on branch a with no weft sibling; run `lym fabric add` or `lym fabric reconcile`", "")},
		{"MoveStanding", at(moving), result(fabriclayout.ReconcileActionUnmanagedReported, "", "wait")},
		{"FailedWire", at(broken, slices.Concat(done(restore), failed(wire), done(scratch))...),
			result(fabriclayout.ReconcileActionJunctionRepointed, "missing", "re-point junction: boom")},
		{"RecordedAnchorWithAFailedPush", at(migrated, slices.Concat(done(restore, commit), failed(push))...),
			result("", "recorded anchor sub in .anchor; the recorded anchor is not pushed yet: boom", "")},
		{"OneStaleRemovalFailed", at(stale, slices.Concat(firstRemovalFailed, done(remove("_b")))...),
			result(fabriclayout.ReconcileActionStaleRemoved, "stale junction(s) removed: _b", "")},
		{"RecreatedFromALocalBranch", at(missing, slices.Concat(fromLocal, done(prune, add))...),
			result(fabriclayout.ReconcileActionWeftRecreated, recreated+"existed)", "")},
		{"RecreatedFromOrigin", at(missing, slices.Concat(fromOrigin, done(prune, add))...),
			result(fabriclayout.ReconcileActionWeftRecreated, recreated+"adopted from origin)", "")},
		{"UnreadRepoRoot", at(fabriccore.ReconcilePairFacts{RepoMissing: true, RepoRootError: "boom"}),
			result(unmanaged, "", "resolve weft repo root: boom")},
		{"FailedDormantCreate", at(raw, slices.Concat(done(resolve), failed(dormant))...),
			result(fabriclayout.ReconcileActionRawAdopted, "", "adopt raw warp worktree: boom")},
		{"FailedLockDirRestore", at(existing, failed(restore)...), result("", "", "restore weft lock directory: boom")},
		{"UnreadWiredNamesForTheAnchor", at(unnamed, done(restore)...), result(unmanaged, "", "record the anchor: load fabric config: boom")},
		{"UnreadTreeAnchor", at(treeless, done(restore)...), result(unmanaged, "", "record the anchor: boom")},
		{"FailedMarkerCommit", at(implied, slices.Concat(done(restore), failed(commit))...), result(unmanaged, "", "record the anchor: boom")},
		{"UnreadRecordedAnchor", at(unmigrated, done(restore, commit)...),
			result(unmanaged, "recorded anchor sub in .anchor", "read the recorded anchor: boom")},
		{"UnreadWiredNamesForTheWire", at(unwirable, done(restore, scratch)...),
			result(fabriclayout.ReconcileActionJunctionRepointed, "missing", "re-point junction: load fabric config: boom")},
		{"UnreadDesiredNames", at(undesired, done(restore, scratch)...),
			result(fabriclayout.ReconcileActionAlreadyHealthy, "stale-removal skipped: cannot load repo-wide fabric.yaml: boom", "")},
		{"FailedJunctionScan", at(unscanned, done(restore, scratch)...),
			result(fabriclayout.ReconcileActionAlreadyHealthy, "stale-removal skipped: cannot scan on-disk junctions: boom", "")},
		{"UnreadBranch", at(fabriccore.ReconcilePairFacts{BranchError: "boom"}), result(unmanaged, "", "read warp branch: boom")},
		{"UnreadMoveRecord", at(fabriccore.ReconcilePairFacts{RecordsExists: true, MoveError: "boom"}), result(unmanaged, "", "boom")},
		{"RestoredLockDir", at(existing, producing(restore, fabriccore.Produced{RestoredLockDir: "/lock"})...),
			result("", "weft lock directory restored at /lock", "")},
		{"UnreadAnchorLayout", at(with(unmarked, func(f *fabriccore.ReconcilePairFacts) { f.MarkerLayoutError = "boom" }), done(restore)...),
			result(unmanaged, "", "read the anchor: boom")},
		{"RefusedMarker", at(with(unmarked, func(f *fabriccore.ReconcilePairFacts) { f.MarkerError = "boom" }), done(restore)...),
			result(unmanaged, "", "boom")},
		{"BlankMarkerRefusalWinsOverAnUnreadCommittedMarker", at(with(unmarked, func(f *fabriccore.ReconcilePairFacts) {
			f.MarkerError, f.CommittedMarkerError = "blank", "unread"
		}), done(restore)...), result(unmanaged, "", "blank")},
		{"UnreadCommittedMarker", at(with(unmarked, func(f *fabriccore.ReconcilePairFacts) { f.CommittedMarkerError = "boom" }), done(restore)...),
			result(unmanaged, "", "boom")},
		{"Rewired", at(broken, slices.Concat(done(restore), producing(wire, fabriccore.Produced{RepointedDetail: "repointed"}), done(scratch))...),
			result(fabriclayout.ReconcileActionJunctionRepointed, "missing; repointed", "")},
		{"ScratchNote", at(healthy, slices.Concat(done(restore), producing(scratch, fabriccore.Produced{ScratchDetail: "left as found"}))...),
			result(fabriclayout.ReconcileActionAlreadyHealthy, "left as found", "")},
	}
	for _, tt := range verdicts {
		t.Run("Verdict"+tt.name, func(t *testing.T) {
			t.Parallel()
			got := fabriccore.ReconcileSweepVerdict(tt.snapshot).Pairs
			if want := []fabriclayout.ReconcilePairResult{tt.want}; !reflect.DeepEqual(got, want) {
				t.Errorf("pairs = %+v; want %+v", got, want)
			}
		})
	}
}
