// broadreconcile_test.go drives the engine's reconcile and clone verbs end to end on real hubs.
// The flows are the local repair sweep of a hub and the settling of a hub's branches against origin,
// and the clone of a hub from its origin, fresh and over a hub that already stands.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reconcilePairAt returns the outcome the sweep reported for the code worktree at path.
// It fails the test when the sweep reported none.
func reconcilePairAt(t *testing.T, res fabriclayout.ReconcileResult, path string) fabriclayout.ReconcilePairResult {
	t.Helper()
	want := filepath.ToSlash(path)
	for _, pair := range res.Pairs {
		if pair.CodeWorktree == want {
			return pair
		}
	}
	t.Fatalf("Reconcile reported no pair for %s; pairs = %+v", want, res.Pairs)
	return fabriclayout.ReconcilePairResult{}
}

// judgedBranch returns the outcome the report holds for the branch of repo side, failing the test when it has none.
func judgedBranch(t *testing.T, report fabriclayout.OriginReport, repo, branch string) fabriclayout.BranchOutcome {
	t.Helper()
	for _, outcome := range report.Branches {
		if outcome.Repo == repo && outcome.Branch == branch {
			return outcome
		}
	}
	t.Fatalf("report holds no %s branch %q; branches = %+v", repo, branch, report.Branches)
	return fabriclayout.BranchOutcome{}
}

// requireJudgedState fails the test unless the report judged the branch of repo side in the wanted state.
func requireJudgedState(t *testing.T, report fabriclayout.OriginReport, repo, branch string, want fabriclayout.BranchState) fabriclayout.BranchOutcome {
	t.Helper()
	outcome := judgedBranch(t, report, repo, branch)
	if outcome.State != want {
		t.Errorf("%s branch %q state = %q; want %q", repo, branch, outcome.State, want)
	}
	return outcome
}

// readTrimmedFile returns the content of the file at path without surrounding white space.
func readTrimmedFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return strings.TrimSpace(string(data))
}

// TestReconcile_RepairsALocalHubAndSettlesItAgainstOrigin drives Reconcile and ReconcileOrigin on two hubs.
// The first hub holds three drifts.
// One pair's records worktree was deleted by hand, leaving its git registration behind.
// Another has a missing _lym junction beside a stale junction of fabric's own and a user's symlink.
// A third pair's code worktree is gone.
// Reconcile recreates the records worktree, re-points the junction and removes only the stale junction.
// It reports the gone pair as vanished and the rest as healthy, and it records the repairs it made.
// A second pass reports every repaired pair healthy.
// A binding that differs from the code origin is reported as diverged and left as it was.
// The second hub has one pair origin moved ahead and one pair whose branches origin dropped.
// A judge-only ReconcileOrigin reads fast_forward and gone and moves nothing, and a run scope judges its own pair alone.
// A moving one fast-forwards the moved pair and leaves the dropped pair's branches where they were.
func TestReconcile_RepairsALocalHubAndSettlesItAgainstOrigin(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("RepairsLocalDriftAndConverges", func(t *testing.T) {
		t.Parallel()
		const (
			weftGone  = "drift-weft-gone"
			junctions = "drift-junctions"
			codeGone  = "drift-code-gone"
		)
		h := newBroadHub(t)
		l := h.Location
		addBroadPair(t, h, weftGone)
		junctionPair, _ := addBroadPair(t, h, junctions)
		addBroadPair(t, h, codeGone)

		weftPath := h.PairRecordsSibling(weftGone)
		if err := os.RemoveAll(weftPath); err != nil {
			t.Fatalf("delete the records worktree by hand: %v", err)
		}
		if err := fabricengine.WireJunctions(junctionPair, junctions, []string{lymdirs.LymDirName, "_extra"}); err != nil {
			t.Fatalf("WireJunctions() error = %v", err)
		}
		anchorDir := filepath.Join(junctionPair.WorktreePath(), junctionPair.AnchorRel)
		versions := filepath.Join(anchorDir, "versions")
		if err := os.MkdirAll(versions, 0o755); err != nil {
			t.Fatalf("make the user's directory: %v", err)
		}
		userLink := filepath.Join(anchorDir, "latest")
		if err := fslink.CreateDirLink(userLink, versions); err != nil {
			t.Fatalf("make the user's symlink: %v", err)
		}
		if err := os.Remove(fabricengine.CodeLymLink(l, junctions)); err != nil {
			t.Fatalf("remove the %s junction: %v", lymdirs.LymDirName, err)
		}
		if err := os.RemoveAll(h.PairCodeWorktree(codeGone)); err != nil {
			t.Fatalf("delete the code worktree by hand: %v", err)
		}

		res, err := traced(t, "Reconcile", func() (fabriclayout.ReconcileResult, error) { return h.Topology.Reconcile(l) })
		if err != nil {
			t.Fatalf("Reconcile() error = %v", err)
		}

		for _, pair := range res.Pairs {
			if pair.Error != "" {
				t.Errorf("pair %s Error = %q; want none", pair.CodeWorktree, pair.Error)
			}
		}
		recreated := reconcilePairAt(t, res, h.PairCodeWorktree(weftGone))
		if recreated.Action != fabriclayout.ReconcileActionWeftRecreated {
			t.Errorf("pair %s Action = %q; want %q", weftGone, recreated.Action, fabriclayout.ReconcileActionWeftRecreated)
		}
		if got, want := headBranch(t, weftPath), fabriclayout.RecordsBranchName(weftGone); got != want {
			t.Errorf("recreated records worktree is on %q; want %q", got, want)
		}
		requireJunction(t, fabricengine.CodeLymLink(l, weftGone), fabricengine.WeftLymDirFor(l, weftGone))

		repointed := reconcilePairAt(t, res, h.PairCodeWorktree(junctions))
		if repointed.Action != fabriclayout.ReconcileActionJunctionRepointed || !strings.Contains(repointed.Detail, "_extra") {
			t.Errorf("pair %s = %+v; want the junction re-pointed and the stale _extra named in the detail", junctions, repointed)
		}
		requireJunction(t, fabricengine.CodeLymLink(l, junctions), fabricengine.WeftLymDirFor(l, junctions))
		requireStands(t, filepath.Join(anchorDir, "_extra"), false)
		requireStands(t, userLink, true)

		if vanished := reconcilePairAt(t, res, h.PairCodeWorktree(codeGone)); vanished.Action != fabriclayout.ReconcileActionVanishedMidWalk {
			t.Errorf("pair %s Action = %q; want %q", codeGone, vanished.Action, fabriclayout.ReconcileActionVanishedMidWalk)
		}
		if prime := reconcilePairAt(t, res, h.PrimeWorktree()); prime.Action != fabriclayout.ReconcileActionAlreadyHealthy {
			t.Errorf("the prime's Action = %q; want %q", prime.Action, fabriclayout.ReconcileActionAlreadyHealthy)
		}
		requireMutations(t, "Reconcile", res.Mutations,
			fabriclayout.Mutation{Kind: fabriclayout.KindDirCreated, Target: filepath.ToSlash(filepath.Join(weftGone+"-weft", lymdirs.DotLymDirName, "scratch"))},
			fabriclayout.Mutation{Kind: fabriclayout.KindLinkCreated, Target: junctions + "/" + lymdirs.LymDirName},
		)

		origin := filepath.ToSlash(h.CodeBare)
		divergent := origin + "-not-the-same-repo"
		bindingPath := filepath.Join(h.BoardDir(), fabriclayout.WarpBindingFileName)
		if err := os.WriteFile(bindingPath, []byte(divergent+"\n"), 0o644); err != nil {
			t.Fatalf("write the divergent binding: %v", err)
		}

		again, err := traced(t, "Reconcile", func() (fabriclayout.ReconcileResult, error) { return h.Topology.Reconcile(l) })
		if err != nil {
			t.Fatalf("second Reconcile() error = %v", err)
		}

		for _, slug := range []string{weftGone, junctions} {
			if pair := reconcilePairAt(t, again, h.PairCodeWorktree(slug)); pair.Action != fabriclayout.ReconcileActionAlreadyHealthy || pair.Error != "" {
				t.Errorf("second pass pair %s = %+v; want it healthy with no error", slug, pair)
			}
		}
		if vanished := reconcilePairAt(t, again, h.PairCodeWorktree(codeGone)); vanished.Action != fabriclayout.ReconcileActionVanishedMidWalk {
			t.Errorf("second pass pair %s Action = %q; want %q", codeGone, vanished.Action, fabriclayout.ReconcileActionVanishedMidWalk)
		}
		if again.WarpBinding != fabriclayout.WarpBindingOutcomeDiverged ||
			!strings.Contains(again.WarpBindingDetail, divergent) || !strings.Contains(again.WarpBindingDetail, origin) {
			t.Errorf("WarpBinding = %q, detail %q; want diverged, naming %q and %q", again.WarpBinding, again.WarpBindingDetail, divergent, origin)
		}
		if got := readTrimmedFile(t, bindingPath); got != divergent {
			t.Errorf("binding record = %q; want it left as %q", got, divergent)
		}
	})

	t.Run("SettlesBranchesAgainstOrigin", func(t *testing.T) {
		t.Parallel()
		const (
			movedSlug   = "origin-moved"
			droppedSlug = "origin-dropped"
		)
		h := newBroadHub(t)
		l := h.Location
		movedPair, movedBranch := addBroadPair(t, h, movedSlug)
		droppedPair, droppedBranch := addBroadPair(t, h, droppedSlug)
		movedRecords := fabriclayout.RecordsBranchName(movedBranch)
		droppedRecords := fabriclayout.RecordsBranchName(droppedBranch)
		reconcileOrigin := func(scope fabriclayout.ReconcileScope) fabriclayout.OriginReport {
			t.Helper()
			report, err := traced(t, "ReconcileOrigin", func() (fabriclayout.OriginReport, error) {
				return fabricengine.ReconcileOrigin(l, scope, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{})
			})
			if err != nil {
				t.Fatalf("ReconcileOrigin(%+v) error = %v", scope, err)
			}
			if report.Unreachable {
				t.Fatalf("ReconcileOrigin(%+v) reported origin unreachable", scope)
			}
			return report
		}

		level := reconcileOrigin(fabriclayout.ReconcileScope{JudgeOnly: true})
		requireJudgedState(t, level, fabriclayout.RepoCode, movedBranch, fabriclayout.BranchLevel)
		requireJudgedState(t, level, fabriclayout.RepoRecords, movedRecords, fabriclayout.BranchLevel)

		localTip := refAt(t, movedPair.WorktreePath(), "HEAD")
		originTip := gitkit.CommitOnBare(t, h.CodeBare, movedBranch, "moved.txt", "moved", "origin moved code")
		gitkit.Git(t, h.CodeBare, "update-ref", "-d", "refs/heads/"+droppedBranch)
		gitkit.Git(t, h.RecordsBare, "update-ref", "-d", "refs/heads/"+droppedRecords)

		judged := reconcileOrigin(fabriclayout.ReconcileScope{JudgeOnly: true})

		ahead := requireJudgedState(t, judged, fabriclayout.RepoCode, movedBranch, fabriclayout.BranchFastForward)
		if ahead.OriginHead != originTip || ahead.Moved {
			t.Errorf("moved pair's code outcome = %+v; want origin's head %s and nothing moved", ahead, originTip)
		}
		requireJudgedState(t, judged, fabriclayout.RepoRecords, movedRecords, fabriclayout.BranchLevel)
		requireJudgedState(t, judged, fabriclayout.RepoCode, droppedBranch, fabriclayout.BranchGone)
		requireJudgedState(t, judged, fabriclayout.RepoRecords, droppedRecords, fabriclayout.BranchGone)
		if got := judged.Mutations.Entries(); len(got) != 0 {
			t.Errorf("judge-only Mutations = %v; want none", got)
		}
		if got := refAt(t, movedPair.WorktreePath(), "HEAD"); got != localTip {
			t.Errorf("moved pair's code HEAD = %s after a judge-only reconcile; want it unmoved at %s", got, localTip)
		}

		scoped := reconcileOrigin(fabriclayout.ReconcileScope{Run: droppedSlug, JudgeOnly: true})

		requireJudgedState(t, scoped, fabriclayout.RepoCode, droppedBranch, fabriclayout.BranchGone)
		for _, outcome := range scoped.Branches {
			if outcome.Slug == movedSlug {
				t.Errorf("run scope %s judged %s branch %q of another pair", droppedSlug, outcome.Repo, outcome.Branch)
			}
		}

		droppedTip := refAt(t, droppedPair.WorktreePath(), "HEAD")
		moved := reconcileOrigin(fabriclayout.ReconcileScope{})

		caughtUp := requireJudgedState(t, moved, fabriclayout.RepoCode, movedBranch, fabriclayout.BranchLevel)
		if !caughtUp.Moved {
			t.Errorf("moved pair's code outcome = %+v; want it moved to origin's head", caughtUp)
		}
		if got := refAt(t, movedPair.WorktreePath(), "HEAD"); got != originTip {
			t.Errorf("moved pair's code HEAD = %s; want origin's head %s", got, originTip)
		}
		requireMutations(t, "ReconcileOrigin", moved.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindRepoAdvanced, Target: movedSlug})
		requireJudgedState(t, moved, fabriclayout.RepoCode, droppedBranch, fabriclayout.BranchGone)
		requireJudgedState(t, moved, fabriclayout.RepoRecords, droppedRecords, fabriclayout.BranchGone)
		if got := refAt(t, droppedPair.WorktreePath(), "HEAD"); got != droppedTip {
			t.Errorf("dropped pair's code HEAD = %s; want it left at %s", got, droppedTip)
		}
		for _, kept := range []struct{ repo, ref string }{
			{droppedPair.WorktreePath(), "refs/heads/" + droppedBranch},
			{h.PairRecordsSibling(droppedSlug), "refs/heads/" + droppedRecords},
		} {
			if refAt(t, kept.repo, kept.ref) == "" {
				t.Errorf("%s in %s was deleted; want the reconcile to leave a branch origin dropped", kept.ref, kept.repo)
			}
		}
	})

	t.Run("RealignsTheBoardOntoASquashedOriginAndReplaysItsOwnCommit", func(t *testing.T) {
		t.Parallel()
		h := newBroadHub(t)
		board := h.BoardDir()
		branch := headBranch(t, board)
		originRepo := syncGit(t, board, "remote", "get-url", "origin")

		// The board pushes its tip, so its tracking reflog holds that tip as an `update by push` entry.
		tip := commitFile(t, board, "held.txt", "held\n")
		syncGit(t, board, "push", "--quiet", "origin", "HEAD")
		if reflog := syncGit(t, board, "reflog", "show", "--format=%gs", "refs/remotes/origin/"+branch); !strings.Contains(reflog, "update by push") {
			t.Fatalf("reflog of the board's tracking ref = %q; want an `update by push` entry", reflog)
		}
		localOnly := commitFile(t, board, "local.txt", "local\n")

		// Origin's board history is squashed: a baseline root, then the twin of the board's pushed tip.
		var originRef string
		for _, line := range strings.Split(syncGit(t, board, "ls-remote", "origin", branch), "\n") {
			if sha, ref, found := strings.Cut(line, "\t"); found && sha == tip && !strings.HasPrefix(ref, "refs/tags/") {
				originRef = ref
			}
		}
		if originRef == "" {
			t.Fatalf("origin lists no ref of branch %s at the pushed tip %s", branch, tip)
		}
		baseline := syncGit(t, originRepo, "-c", "user.name=Squasher", "-c", "user.email=squasher@example.com",
			"commit-tree", "-m", "Fold the board history\n\nLym-Bolt-Squash: baseline", tip+"^{tree}")
		twin := commitTwin(t, originRepo, tip, baseline)
		syncGit(t, originRepo, "update-ref", originRef, twin)

		report, err := traced(t, "ReconcileOrigin", func() (fabriclayout.OriginReport, error) {
			return fabricengine.ReconcileOrigin(h.Location, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{})
		})
		if err != nil {
			t.Fatalf("ReconcileOrigin() error = %v", err)
		}
		if report.Unreachable {
			t.Fatalf("ReconcileOrigin() reported origin unreachable")
		}

		requireSyncTip(t, board, "HEAD~1", twin)
		if got := refAt(t, board, "HEAD"); got == localOnly {
			t.Errorf("board HEAD = %s; want the local commit replayed onto origin's tip, not left in place", got)
		}
		if changed := strings.Fields(syncGit(t, board, "show", "--name-only", "--format=", "HEAD")); !slices.Equal(changed, []string{"local.txt"}) {
			t.Errorf("replayed commit changed %v; want only local.txt", changed)
		}
		requireStands(t, filepath.Join(board, "held.txt"), true)
		requireStands(t, filepath.Join(board, "local.txt"), true)
		if tags := syncGit(t, board, "tag", "--list", "set-aside/*"); tags != "" {
			t.Errorf("set-aside tags = %q; want none, since the realign counts only the commit past the last-held tip", tags)
		}
		if reachable := syncGit(t, board, "rev-list", "--all", "--reflog"); strings.Contains(reachable, tip) || strings.Contains(reachable, localOnly) {
			t.Errorf("rev-list --all --reflog = %q; want neither the pushed tip %s nor the replaced %s", reachable, tip, localOnly)
		}
		if reflog := syncGit(t, board, "reflog", "show", "--format=%H", "refs/heads/"+branch); !strings.Contains(reflog, refAt(t, board, "HEAD")) {
			t.Errorf("reflog of %s = %q; want the board's HEAD kept", branch, reflog)
		}
	})
}

// TestCloneHub_BuildsAHubFromItsOriginAndReplacesAStandingOne drives CloneHub over a hub's origin repositories.
// A fresh clone into an empty directory makes the prime's code and records worktrees on their branches.
// It also makes the board checkout, the board's warp binding and a committed anchor marker at the requested subpath.
// It wires no junction.
// After origin takes the prime's records branch, a clone with no subpath adopts that branch with its upstream.
// It adopts the anchor the branch records as well.
// A clone over the standing hub is refused, and a reset clone is refused over work origin lacks, which stays in place.
// Only a reset that accepts the loss of that work replaces the hub, and it rebuilds the hub from origin.
func TestCloneHub_BuildsAHubFromItsOriginAndReplacesAStandingOne(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const anchor = "backend"
	origin := hubforge.CopyHub(t, hubforge.Shape{Anchor: anchor})
	options := fabriclayout.CloneOptions{
		WeftURL:   filepath.ToSlash(origin.RecordsBare),
		WarpURL:   filepath.ToSlash(origin.CodeBare),
		Shortname: hubforge.TestShortname,
	}
	clone := func(parent string, opts fabriclayout.CloneOptions) (fabricengine.CloneResult, error) {
		return traced(t, "CloneHub", func() (fabricengine.CloneResult, error) { return fabricengine.CloneHub(parent, opts) })
	}
	originCodeTip := refAt(t, origin.CodeBare, "refs/heads/main")
	const codeBranch = "main"
	recordsBranch := fabriclayout.RecordsBranchName(codeBranch)

	freshOptions := options
	freshOptions.Subpath = anchor
	freshParent := t.TempDir()

	fresh, err := clone(freshParent, freshOptions)
	if err != nil {
		t.Fatalf("CloneHub(%+v) error = %v", freshOptions, err)
	}

	name := strings.TrimSuffix(filepath.Base(fresh.HubPath), fabriclayout.HubSuffix)
	freshCode := filepath.Join(fresh.HubPath, name)
	freshRecords := filepath.Join(fresh.HubPath, name+"-weft")
	if fresh.Anchor != anchor || fresh.PrimeCwd != filepath.Join(freshCode, anchor) {
		t.Errorf("fresh clone Anchor = %q, PrimeCwd = %q; want %q at %s", fresh.Anchor, fresh.PrimeCwd, anchor, filepath.Join(freshCode, anchor))
	}
	if got := headBranch(t, freshCode); got != codeBranch {
		t.Errorf("fresh code worktree is on %q; want %q", got, codeBranch)
	}
	if got := refAt(t, freshCode, "HEAD"); got != originCodeTip {
		t.Errorf("fresh code HEAD = %s; want origin's %s", got, originCodeTip)
	}
	if got := headBranch(t, freshRecords); got != recordsBranch {
		t.Errorf("fresh records worktree is on %q; want %q", got, recordsBranch)
	}
	if got := readTrimmedFile(t, filepath.Join(freshRecords, lymcwd.AnchorFileName)); got != anchor {
		t.Errorf("fresh anchor marker = %q; want %q", got, anchor)
	}
	if fresh.BoardDir != fabriclayout.BoltDir(fresh.HubPath) || headBranch(t, fresh.BoardDir) != "main" {
		t.Errorf("fresh BoardDir = %q on %q; want the board checkout on main", fresh.BoardDir, headBranch(t, fresh.BoardDir))
	}
	requireStands(t, filepath.Join(fresh.BoardDir, fabriclayout.WarpBindingFileName), true)
	requireStands(t, filepath.Join(fresh.PrimeCwd, lymdirs.LymDirName), false)
	requireMutations(t, "CloneHub", fresh.Mutations,
		fabriclayout.Mutation{Kind: fabriclayout.KindDirCreated, Target: "."},
		fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeCreated, Target: name},
		fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeCreated, Target: name + "-weft"},
		fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeCreated, Target: fabriclayout.BoltDirName},
	)

	originRecordsBranch := headBranch(t, origin.PrimeRecords())
	originRecordsTip := refAt(t, origin.PrimeRecords(), "HEAD")
	gitkit.Git(t, origin.PrimeRecords(), "push", "origin", originRecordsBranch)
	standingParent := t.TempDir()

	standing, err := clone(standingParent, options)
	if err != nil {
		t.Fatalf("CloneHub(%+v) error = %v", options, err)
	}

	standingCode := filepath.Join(standing.HubPath, name)
	standingRecords := filepath.Join(standing.HubPath, name+"-weft")
	if standing.Anchor != anchor || standing.PrimeCwd != filepath.Join(standingCode, anchor) {
		t.Errorf("adopting clone Anchor = %q, PrimeCwd = %q; want the recorded %q at %s", standing.Anchor, standing.PrimeCwd, anchor, filepath.Join(standingCode, anchor))
	}
	if got := refAt(t, standingRecords, "HEAD"); got != originRecordsTip {
		t.Errorf("adopting clone's records HEAD = %s; want the branch origin took, %s", got, originRecordsTip)
	}
	if got := gitkit.Git(t, standingRecords, "rev-parse", "--abbrev-ref", recordsBranch+"@{u}"); got != "origin/"+recordsBranch {
		t.Errorf("adopted records branch upstream = %q; want %q", got, "origin/"+recordsBranch)
	}
	if got := readTrimmedFile(t, filepath.Join(standingRecords, lymcwd.AnchorFileName)); got != anchor {
		t.Errorf("adopted anchor marker = %q; want %q", got, anchor)
	}

	_, err = clone(standingParent, options)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("CloneHub() over a standing hub error = %v; want a refusal naming that it already exists", err)
	}
	if got := refAt(t, standingRecords, "HEAD"); got != originRecordsTip {
		t.Errorf("standing records HEAD = %s after the refused clone; want it unchanged at %s", got, originRecordsTip)
	}

	stray := filepath.Join(standingCode, "stray.txt")
	if err := os.WriteFile(stray, []byte("work origin lacks\n"), 0o644); err != nil {
		t.Fatalf("write the stray file: %v", err)
	}
	resetOptions := options
	resetOptions.Reset = true

	_, err = clone(standingParent, resetOptions)
	if err == nil || !strings.Contains(err.Error(), "origin lacks") {
		t.Fatalf("CloneHub(reset) over work origin lacks error = %v; want a refusal naming that work", err)
	}
	requireStands(t, stray, true)

	resetOptions.DiscardWork = true
	replaced, err := clone(standingParent, resetOptions)
	if err != nil {
		t.Fatalf("CloneHub(reset, discard work) error = %v", err)
	}

	if replaced.HubPath != standing.HubPath {
		t.Errorf("replacing clone HubPath = %q; want %q", replaced.HubPath, standing.HubPath)
	}
	requireStands(t, stray, false)
	if got := refAt(t, standingCode, "HEAD"); got != originCodeTip {
		t.Errorf("replaced code HEAD = %s; want origin's %s", got, originCodeTip)
	}
	if got := refAt(t, standingRecords, "HEAD"); got != originRecordsTip {
		t.Errorf("replaced records HEAD = %s; want origin's %s", got, originRecordsTip)
	}
	requireMutations(t, "CloneHub", replaced.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindPathRemoved})
}
