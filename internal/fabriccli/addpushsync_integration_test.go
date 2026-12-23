// addpushsync_integration_test.go drives the fabric CLI's add, push and sync verbs over one hub.
// It also drives the refusals of checkout, reconcile, shortname and merge-stage that keep work and records as they are.
// The push, takeover and origin reads run here with a seam unset, and the reconcile with the prime's run lock held.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand_PushAndSyncFlow runs the add, push and sync verbs and the refusals beside them over one hub, in order.
// It is serial, since it touches process-wide state:
// the bypass push step asserts where the trace sink points, one step unsets the installed seams,
// and the last group sets FABRIC_SKIP_PUSH.
// The steps with pushes skipped come last and rewrite the weft placeholder file, so each commit differs from the last.
func TestCommand_PushAndSyncFlow(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	t.Cleanup(func() { logger.SetDurableSinkDir("") })
	prime := h.PrimeWorktree()
	// beam is the pair a member forks from, whose push a held teardown lock skips, and which later syncs.
	const beam = "beam"

	// With an unpushed commit on the prime's code branch, "lym fabric push" from the prime exits 0.
	// It pushes the records side and leaves the code branch on its bare unchanged, naming it in code_push_skipped.
	t.Run("PrimePushReportsItsUnpushedCodeBranchAndPushesRecords", func(t *testing.T) {
		warpBranch := gitkit.CurrentBranch(t, prime)
		warpBareBefore := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+warpBranch)

		gitkit.CommitFile(t, prime, "local-only.txt", "local\n", "local warp work")
		gitkit.CommitFile(t, h.PrimeRecords(), filepath.Join(lymdirs.LymDirName, "weft-after-skip.txt"), "weft\n", "weft after skip")
		weftBranch := gitkit.CurrentBranch(t, h.PrimeRecords())

		code, output := runFabric(t, prime, "push")
		if code != 0 {
			t.Fatalf("Execute(push) from the prime = %d; want 0\noutput: %s", code, output)
		}
		env := envelope.RequireOK(t, output)
		if skipped, _ := env.Raw["code_push_skipped"].(string); !strings.Contains(skipped, warpBranch) {
			t.Errorf("code_push_skipped = %q; want it to name branch %q", skipped, warpBranch)
		}
		if got, want := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch), gitkit.RevParse(t, h.PrimeRecords(), "HEAD"); got != want {
			t.Errorf("weft bare %s = %s; want %s (the records side must be pushed)", weftBranch, got, want)
		}
		if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+warpBranch); got != warpBareBefore {
			t.Errorf("warp bare %s = %s; want unchanged %s (the prime's code side is never pushed)", warpBranch, got, warpBareBefore)
		}
	})

	// A member added with --parent forks from the parent pair's branch and records the parent worktree.
	// Later steps use the pairs this step adds, so a failure here ends the flow.
	if !t.Run("AddParentForksFromThePair", func(t *testing.T) {
		const member = "member"
		if code, output := runFabric(t, prime, "add", beam); code != 0 {
			t.Fatalf("Execute(add %s) = %d; want 0\noutput: %s", beam, code, output)
		}
		beamHead := gitkit.CommitFile(t, h.PairCodeWorktree(beam), "beam-only.txt", "beam\n", "commit on the beam")

		code, output := runFabric(t, prime, "add", member, "--parent", beam)
		if code != 0 {
			t.Fatalf("Execute(add %s --parent %s) = %d; want 0\noutput: %s", member, beam, code, output)
		}
		envelope.RequireOK(t, output)
		if got := gitkit.RevParse(t, h.PairCodeWorktree(member), "HEAD"); got != beamHead {
			t.Errorf("member HEAD = %s; want the beam's HEAD %s", got, beamHead)
		}
		origin, found, err := fabricengine.ReadOriginFor(h.Location, member)
		if err != nil || !found || origin.ParentWorktree != beam {
			t.Errorf("ReadOriginFor(%q) = (%+v, %v, %v); want a record naming %q as the parent worktree", member, origin, found, err, beam)
		}
	}) {
		return
	}

	// With an unpushed commit on each side of the beam, a --warp-path/--weft-path bypass push exits 0.
	// Both bare upstreams then sit at their local checkout's HEAD, and the trace sink points at the hub's logs directory.
	// A real forked push child cannot be observed from a test binary, since it would re-exec the test binary.
	// The synchronous bypass handler that the child runs is the deterministic proof that a supplied path is pushed.
	t.Run("BypassPushAdvancesBothUpstreamsAndPointsTheTraceSinkAtItsHub", func(t *testing.T) {
		warp, weft := h.PairCodeWorktree(beam), h.PairRecordsSibling(beam)
		weftBranch := fabriclayout.RecordsBranchName(beam)
		wantWarpSHA := gitkit.CommitFile(t, warp, "bypass.txt", "bypass\n", "code bypass push")
		wantWeftSHA := gitkit.CommitFile(t, weft, filepath.Join(lymdirs.LymDirName, "placeholder"), "bypass push test", "weft bypass push")

		code, output := runFabric(t, h.BoardDir(), "--warp-path", warp, "--weft-path", weft, "push")
		if code != 0 {
			t.Fatalf("Execute bypass push = %d; want 0\noutput: %s", code, output)
		}

		envelope.RequireOK(t, output)
		if got := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch); got != wantWeftSHA {
			t.Errorf("weft bare %s = %s; want %s (the unpushed commit was not pushed)", weftBranch, got, wantWeftSHA)
		}
		if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+beam); got != wantWarpSHA {
			t.Errorf("warp bare %s = %s; want %s", beam, got, wantWarpSHA)
		}
		if got, want := logger.TraceDir(), fabriclayout.HubLogsDir(h.Path); got != want {
			t.Errorf("trace sink after bypass push = %q; want the test hub's %q", got, want)
		}
	})

	// A pair's teardown lock held exclusive, as a removal holds it, makes `push` push nothing and say why.
	// Once the lock is free, the same push brings both sides to origin and reports nothing skipped.
	t.Run("PushSkipsUnderAHeldTeardownLockThenPushesBothSides", func(t *testing.T) {
		weftBranch := fabriclayout.RecordsBranchName(beam)
		originTips := func() [2]string {
			return [2]string{gitkit.RevParse(t, h.CodeBare, "refs/heads/"+beam), gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch)}
		}
		gitkit.CommitFile(t, h.PairCodeWorktree(beam), "held-code.txt", "held\n", "code work while the lock is held")
		gitkit.CommitFile(t, h.PairRecordsSibling(beam), "held.txt", "held\n", "records work while the lock is held")
		tipsBefore := originTips()
		wantTips := [2]string{gitkit.RevParse(t, h.PairCodeWorktree(beam), "HEAD"), gitkit.RevParse(t, h.PairRecordsSibling(beam), "HEAD")}

		lockPath := fabriclayout.TeardownLockPath(h.Path, beam)
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			t.Fatalf("mkdir the teardown lock dir: %v", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("hold the teardown lock exclusive: %v", err)
		}
		code, output := runFabric(t, h.PairCodeWorktree(beam), "push")
		if err := held.Release(); err != nil {
			t.Fatalf("release the teardown lock: %v", err)
		}
		if code != 0 {
			t.Fatalf("Execute(push) under the held lock = %d; want 0\noutput: %s", code, output)
		}
		if skipped, _ := envelope.RequireOK(t, output).Raw["push_skipped"].(string); skipped == "" {
			t.Errorf("push envelope under the held lock = %s; want push_skipped to hold the reason", output)
		}
		if got := originTips(); got != tipsBefore {
			t.Errorf("origin's code and records tips = %v; want unchanged %v", got, tipsBefore)
		}

		code, output = runFabric(t, h.PairCodeWorktree(beam), "push")
		if code != 0 {
			t.Fatalf("Execute(push) = %d; want 0\noutput: %s", code, output)
		}
		if _, skipped := envelope.RequireOK(t, output).Raw["code_push_skipped"]; skipped {
			t.Errorf("push envelope carries code_push_skipped in a task pair: %s", output)
		}
		if got := originTips(); got != wantTips {
			t.Errorf("origin's code and records tips = %v; want the pair's HEADs %v", got, wantTips)
		}
	})

	// Each push, takeover and origin read refuses a seam it needs and is not given, and pushes nothing.
	t.Run("PushTakeoverAndOriginReadsRefuseAnUnsetSeam", func(t *testing.T) {
		pair, err := lymcwd.NamedWorktree(h.Path, beam)
		if err != nil {
			t.Fatalf("NamedWorktree(%q): %v", beam, err)
		}
		records := h.PairRecordsSibling(beam)
		gitkit.CommitFile(t, records, "unset-seam.txt", "unpushed\n", "records work behind an unset seam")
		weftRef := "refs/heads/" + fabriclayout.RecordsBranchName(beam)
		originTip := gitkit.RevParse(t, h.RecordsBare, weftRef)

		noPaths := func() func() { return fabricengine.SetRunRecordPaths(nil) }
		noCodec := func() func() { return fabricengine.SetStatusCodec(nil) }
		noLocks := func() func() { return fabricengine.SetRunLocks(nil) }
		pushPair := func(here fabriclayout.MachineNames) func() error {
			return func() error {
				_, err := fabricengine.PushPairAnchored(pair, fabricengine.SyncOptions{}, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded, Here: here})
				return err
			}
		}
		pushRequest := func(here fabriclayout.MachineNames) func() error {
			return func() error {
				_, err := fabricengine.CoalescePushRequest(fabriclayout.PushSpawn{WeftPath: records}, fabricengine.SyncOptions{}, here)
				return err
			}
		}
		takeOver := func() error {
			_, err := fabricengine.TakeOverRun(h.Location, fabricengine.TakeOverRequest{Slug: beam, Subject: "beam", Machine: "oslo", Pair: pair, At: time.Now()})
			return err
		}
		readTakeover := func() error {
			_, _, err := fabricengine.ReadUpstreamTakeover(pair, records, beam)
			return err
		}
		originStatus := func() error {
			_, _, err := fabricengine.OriginRunStatus(fabricengine.NewRepoHandles(), h.Location, beam)
			return err
		}
		codeTip := func() error {
			_, err := fabricengine.OriginCodeTip(fabricengine.NewRepoHandles(), h.Location, beam)
			return err
		}
		here := fabriclayout.MachineNames{Current: "neve"}

		for _, tt := range []struct {
			name  string
			unset func() (restore func())
			call  func() error
			seam  fabriccore.RequiredSeam
		}{
			{"PushPairAnchored", noPaths, pushPair(fabriclayout.MachineNames{}), fabriccore.SeamRunRecordPaths},
			{"CoalescePushRequest", noPaths, pushRequest(fabriclayout.MachineNames{}), fabriccore.SeamRunRecordPaths},
			{"TakeOverRun", noPaths, takeOver, fabriccore.SeamRunRecordPaths},
			{"ReadUpstreamTakeover", noPaths, readTakeover, fabriccore.SeamRunRecordPaths},
			{"OriginRunStatus", noPaths, originStatus, fabriccore.SeamRunRecordPaths},
			{"OriginCodeTip", noPaths, codeTip, fabriccore.SeamRunRecordPaths},
			{"ReadUpstreamTakeover", noCodec, readTakeover, fabriccore.SeamStatusCodec},
			{"OriginCodeTip", noCodec, codeTip, fabriccore.SeamStatusCodec},
			{"PushPairAnchored", noCodec, pushPair(here), fabriccore.SeamStatusCodec},
			{"CoalescePushRequest", noCodec, pushRequest(here), fabriccore.SeamStatusCodec},
			{"TakeOverRun", noLocks, takeOver, fabriccore.SeamRunLocks},
		} {
			restore := tt.unset()
			err := tt.call()
			restore()
			if err == nil || !strings.Contains(err.Error(), string(tt.seam)) {
				t.Errorf("%s error = %v; want a refusal naming %s", tt.name, err, tt.seam)
			}
			if got := gitkit.RevParse(t, h.RecordsBare, weftRef); got != originTip {
				t.Errorf("%s without %s: origin's records tip = %s; want unchanged %s", tt.name, tt.seam, got, originTip)
			}
		}
	})

	// Origin holds a live pair's warp and weft branches, with commits the hub's HEAD lacks and a run record,
	// and the hub has neither locally:
	// add builds the pair on both origin tips and pushes only fast-forwards.
	t.Run("AddAdoptsLivePairFromOrigin", func(t *testing.T) {
		const slug = "add-live"
		weftBranch := fabriclayout.RecordsBranchName(slug)
		runRecord := filepath.Join(h.Location.AnchorRel, shedrun.RunsRootRel(), "run-1", "note.txt")

		warpClone := t.TempDir()
		gitkit.MustRun(t, warpClone, "git", "clone", "--quiet", h.CodeBare, ".")
		gitkit.MustRun(t, warpClone, "git", "checkout", "--quiet", "-b", slug)
		warpTip := gitkit.CommitFile(t, warpClone, "warp-origin.txt", "from origin\n", "origin-only warp work")
		gitkit.MustRun(t, warpClone, "git", "push", "--quiet", "origin", slug)

		weftClone := t.TempDir()
		gitkit.MustRun(t, weftClone, "git", "clone", "--quiet", h.RecordsBare, ".")
		gitkit.MustRun(t, weftClone, "git", "checkout", "--quiet", "-b", weftBranch)
		gitkit.CommitFile(t, weftClone, lymcwd.AnchorFileName, h.Location.AnchorRel+"\n", "record the anchor")
		weftTip := gitkit.CommitFile(t, weftClone, runRecord, "run record\n", "origin-only run record")
		gitkit.MustRun(t, weftClone, "git", "push", "--quiet", "origin", weftBranch)

		if code, output := runFabric(t, prime, "add", slug); code != 0 {
			t.Fatalf("Execute(add %s) = %d; want 0\noutput: %s", slug, code, output)
		}

		warp, weft := h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)
		if got := gitkit.RevParse(t, warp, "HEAD"); got != warpTip {
			t.Errorf("warp HEAD = %s; want origin's tip %s", got, warpTip)
		}
		if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+slug); got != warpTip {
			t.Errorf("origin warp tip = %s; want unchanged %s", got, warpTip)
		}
		for _, side := range []struct{ dir, branch string }{{warp, slug}, {weft, weftBranch}} {
			if got := gitkit.Git(t, side.dir, "rev-parse", "--abbrev-ref", side.branch+"@{upstream}"); got != "origin/"+side.branch {
				t.Errorf("upstream of %s = %q; want origin/%s", side.branch, got, side.branch)
			}
		}
		if n := gitkit.RevListCount(t, weft, weftTip+"..HEAD"); n != 1 {
			t.Errorf("weft HEAD is %d commits past the scratch clone's tip; want 1 (the origin record)", n)
		}
		if got, want := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch), gitkit.RevParse(t, weft, "HEAD"); got != want {
			t.Errorf("origin weft tip = %s; want the pair's weft HEAD %s", got, want)
		}
		if _, err := os.Stat(filepath.Join(weft, runRecord)); err != nil {
			t.Errorf("run record missing after add: %v", err)
		}
	})

	// A plain add takes over neither a local branch of the slug nor a leftover code branch on origin.
	// The leftover holds a commit the prime's HEAD lacks, and origin has no records branch for it.
	t.Run("AddRefusesABranchThatHoldsOtherWork", func(t *testing.T) {
		const local, leftover = "local-branch", "leftover-branch"
		work := gitkit.Git(t, prime, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "work of another pair")
		gitkit.MustRun(t, prime, "git", "branch", local, work)
		gitkit.MustRun(t, prime, "git", "push", "--quiet", "origin", work+":refs/heads/"+leftover)

		for _, tt := range []struct{ slug, repo string }{{local, prime}, {leftover, h.CodeBare}} {
			code, output := runFabric(t, prime, "add", tt.slug)
			if code == 0 {
				t.Errorf("Execute(add %s) = 0; want a refusal\noutput: %s", tt.slug, output)
				continue
			}
			envelope.RequireErr(t, output, tt.slug)
			if got := gitkit.RevParse(t, tt.repo, "refs/heads/"+tt.slug); got != work {
				t.Errorf("branch %s after the refused add = %s; want unchanged %s", tt.slug, got, work)
			}
		}
	})

	// A reconcile of the whole hub leaves the prime's records where they are while the prime's run lock is held.
	// Origin is ahead of them here, so a reconcile without that stop would move them.
	t.Run("ReconcileOriginLeavesThePrimeUnderItsRunLock", func(t *testing.T) {
		records := h.PrimeRecords()
		gitkit.CommitFile(t, records, "ahead-on-origin.txt", "ahead\n", "records the prime lacks")
		gitkit.MustRun(t, records, "git", "push", "--quiet", "origin", gitkit.CurrentBranch(t, records))
		gitkit.MustRun(t, records, "git", "reset", "--quiet", "--keep", "HEAD~1")
		head := gitkit.RevParse(t, records, "HEAD")
		lockPath := shedrun.PrimeRunLock(h.Location)
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			t.Fatalf("mkdir the prime run lock dir: %v", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("hold the prime run lock: %v", err)
		}

		report, err := fabricengine.ReconcileOrigin(h.Location, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{})

		if releaseErr := held.Release(); releaseErr != nil {
			t.Fatalf("release the prime run lock: %v", releaseErr)
		}
		if err != nil {
			t.Fatalf("ReconcileOrigin() error = %v; want nil", err)
		}
		at := slices.IndexFunc(report.Branches, func(b fabriclayout.BranchOutcome) bool {
			return b.Prime && b.Repo == fabriclayout.RepoRecords
		})
		if at < 0 || report.Branches[at].State != fabriclayout.BranchBusy || report.Branches[at].BusyLock != "prime" {
			t.Errorf("ReconcileOrigin() branches = %+v; want the prime's records busy on the prime lock", report.Branches)
		}
		if got := gitkit.RevParse(t, records, "HEAD"); got != head {
			t.Errorf("prime records HEAD = %s; want unchanged %s", got, head)
		}
		// Later steps start level with origin.
		gitkit.MustRun(t, records, "git", "merge", "--quiet", "--ff-only", "@{upstream}")
	})

	// Checkout and reconcile each stop at an unreachable records origin when no local records branch exists.
	// Origin may already hold that branch, so neither verb forks one.
	unreachable := func(t *testing.T) {
		gitkit.MustRun(t, h.PrimeRecords(), "git", "remote", "set-url", "origin", filepath.Join(h.Container, "missing-remote"))
		t.Cleanup(func() { gitkit.MustRun(t, h.PrimeRecords(), "git", "remote", "set-url", "origin", h.RecordsBare) })
	}
	t.Run("CheckoutRefusesUnreachableOrigin", func(t *testing.T) {
		const branch = "co-unreachable"
		gitkit.MustRun(t, prime, "git", "branch", branch)
		unreachable(t)

		code, output := runFabric(t, h.PairCodeWorktree(beam), "checkout", branch)
		if code == 0 {
			t.Fatalf("Execute(checkout) with an unreachable origin = 0; want a refusal\noutput: %s", output)
		}
		if !strings.Contains(output, "origin") {
			t.Errorf("output %q does not name origin", output)
		}
		if got := gitkit.CurrentBranch(t, h.PairCodeWorktree(beam)); got != beam {
			t.Errorf("warp branch = %q; want %q (unchanged)", got, beam)
		}
		if got, want := gitkit.CurrentBranch(t, h.PairRecordsSibling(beam)), fabriclayout.RecordsBranchName(beam); got != want {
			t.Errorf("weft branch = %q; want %q (unchanged)", got, want)
		}
		if gitkit.BranchExists(t, h.PrimeRecords(), fabriclayout.RecordsBranchName(branch)) {
			t.Errorf("a local weft branch of %s exists after the refused checkout; want none", branch)
		}
	})
	t.Run("ReconcileRefusesUnreachableOrigin", func(t *testing.T) {
		// The pair is a warp worktree made outside lym, and is removed again so later steps meet no broken pair.
		const slug = "rc-unreachable"
		gitkit.MustRun(t, prime, "git", "worktree", "add", "-b", slug, h.PairCodeWorktree(slug))
		t.Cleanup(func() { gitkit.MustRun(t, prime, "git", "worktree", "remove", "--force", h.PairCodeWorktree(slug)) })
		unreachable(t)

		code, output := runFabric(t, prime, "reconcile")
		if code == 0 {
			t.Errorf("Execute(reconcile) with an unreachable origin = 0; want non-zero\noutput: %s", output)
		}
		var reason string
		pairs, _ := envelope.Decode(t, output).Raw["pairs"].([]any)
		for _, raw := range pairs {
			pair, _ := raw.(map[string]any)
			if warp, _ := pair["code_worktree"].(string); filepath.Base(warp) == slug {
				reason, _ = pair["error"].(string)
			}
		}
		if !strings.Contains(reason, "origin") {
			t.Errorf("error of pair %s = %q; want it to name origin\noutput: %s", slug, reason, output)
		}
		if gitkit.BranchExists(t, h.PrimeRecords(), fabriclayout.RecordsBranchName(slug)) {
			t.Errorf("a local weft branch of %s exists after the refused reconcile; want none", slug)
		}
	})

	// `shortname` keeps a recorded name, and commits a new record without the board write that is pending beside it.
	t.Run("ShortnameKeepsTheRecordedNameAndCommitsANewRecordAlone", func(t *testing.T) {
		code, output := runFabric(t, prime, "shortname", "other")
		if code == 0 {
			t.Errorf("Execute(shortname other) = 0; want a refusal\noutput: %s", output)
		}
		envelope.RequireErr(t, output, hubforge.TestShortname)
		if got, found := fabricengine.ReadShortname(h.BoardDir()); !found || got != hubforge.TestShortname {
			t.Errorf("recorded shortname = %q, found %v; want %q", got, found, hubforge.TestShortname)
		}

		if err := os.Remove(filepath.Join(h.BoardDir(), fabriclayout.ShortnameFileName)); err != nil {
			t.Fatalf("remove the shortname record: %v", err)
		}
		if _, _, err := fabricengine.NewBolt(h.BoardDir()).Commit("test: remove the shortname record", fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("commit the removal of the shortname record: %v", err)
		}
		const pending = "pending-board-write.md"
		if err := os.WriteFile(filepath.Join(h.BoardDir(), pending), []byte("half written\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		// A later step commits the whole board.
		t.Cleanup(func() {
			if err := os.Remove(filepath.Join(h.BoardDir(), pending)); err != nil {
				t.Errorf("remove the pending board write: %v", err)
			}
		})

		code, output = runFabric(t, prime, "shortname", hubforge.TestShortname)
		if code != 0 {
			t.Fatalf("Execute(shortname %s) = %d; want 0\noutput: %s", hubforge.TestShortname, code, output)
		}
		if got := gitkit.Git(t, h.BoardDir(), "show", "--name-only", "--format=", "HEAD"); got != fabriclayout.ShortnameFileName {
			t.Errorf("files of the board's HEAD commit = %q; want %q alone", got, fabriclayout.ShortnameFileName)
		}
		if got := gitkit.Git(t, h.BoardDir(), "status", "--porcelain", "--", pending); got == "" {
			t.Errorf("%s is committed; want it left pending", pending)
		}
	})

	t.Run("MergeStageStagesNoPathWithoutAConflict", func(t *testing.T) {
		const file = "local-only.txt"
		if err := os.WriteFile(filepath.Join(prime, file), []byte("uncommitted\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		t.Cleanup(func() { gitkit.MustRun(t, prime, "git", "checkout", "--", file) })

		code, output := runFabric(t, prime, "merge-stage", file)
		if code == 0 {
			t.Errorf("Execute(merge-stage %s) = 0; want a refusal\noutput: %s", file, output)
		}
		envelope.RequireErr(t, output, file)
		if staged := gitkit.Git(t, prime, "diff", "--cached", "--name-only"); staged != "" {
			t.Errorf("staged paths after the refused merge-stage = %q; want none", staged)
		}
	})

	// FABRIC_SKIP_PUSH stops the detached push child from doing any network work:
	// SpawnDetachedPush checks it before it spawns the child.
	t.Run("WithPushesSkipped", func(t *testing.T) {
		t.Setenv("FABRIC_SKIP_PUSH", "1")
		weftConfigFile := filepath.Join(h.WeftBase, lymdirs.LymDirName, "placeholder")

		// The CLI edge maps FABRIC_SKIP_PUSH to SyncOptions on the push verb.
		if !t.Run("PushPushesNothing", func(t *testing.T) {
			gitkit.CommitFile(t, h.PrimeRecords(), filepath.Join(lymdirs.LymDirName, "unpushed.txt"), "unpushed\n", "unpushed records work")
			weftRef := "refs/heads/" + gitkit.CurrentBranch(t, h.PrimeRecords())
			weftBareBefore := gitkit.RevParse(t, h.RecordsBare, weftRef)

			code, output := runFabric(t, prime, "push")
			if code != 0 {
				t.Fatalf("Execute(push) = %d; want 0\noutput: %s", code, output)
			}
			envelope.RequireOK(t, output)

			if got := gitkit.RevParse(t, h.RecordsBare, weftRef); got != weftBareBefore {
				t.Errorf("weft bare %s = %s; want %s (FABRIC_SKIP_PUSH must push nothing)", weftRef, got, weftBareBefore)
			}
		}) {
			return
		}

		// The repo-wide fabric.yaml names only "_extra" as its pathspec, so "lym fabric sync" must still commit _lym content.
		// The sync pathspec is built from fabricengine.PathspecNames, which always contains "_lym".
		// It is never built from the raw Config.Dirs(), which would silently drop _lym.
		// A miss here is silent, not loud.
		// In the prime, sync hands the detached child the records side alone, so the record holds a single push_spawned entry.
		t.Run("SyncStillCommitsLym_WhenRepoWidePathspecNamesOnlyAnotherPath", func(t *testing.T) {
			hubforge.SeedFabricConfig(t, h, "branch_prefix: \"\"\npathspec: _extra\n")
			if err := os.WriteFile(weftConfigFile, []byte("modified for sync regression"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			code, output := runFabric(t, prime, "sync")
			if code != 0 {
				t.Fatalf("Execute(sync) = %d; want 0\noutput: %s", code, output)
			}
			if got := pushSpawnedTargets(envelope.RequireOK(t, output)); len(got) != 1 {
				t.Errorf("push_spawned targets = %v; want exactly the records side\noutput: %s", got, output)
			}

			tracked := gitkit.Git(t, h.PrimeRecords(), "log", "-1", "--name-only", "--pretty=format:")
			if !strings.Contains(tracked, filepath.ToSlash(filepath.Join(lymdirs.LymDirName, "placeholder"))) {
				t.Errorf("HEAD commit on %s does not touch %s; want the sync-built pathspec to still cover _lym even though the repo-wide config names only _extra\nfiles: %s", h.PrimeRecords(), lymdirs.LymDirName, tracked)
			}
		})

		// In a task pair, sync hands the detached child both sides, one push_spawned entry each.
		t.Run("SyncInATaskPairSpawnsBothSides", func(t *testing.T) {
			pairLym := filepath.Join(h.PairRecordsSibling(beam), lymdirs.LymDirName)
			if err := os.MkdirAll(pairLym, 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(filepath.Join(pairLym, "placeholder"), []byte("modified in the pair"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			code, output := runFabric(t, h.PairCodeWorktree(beam), "sync")
			if code != 0 {
				t.Fatalf("Execute(sync) = %d; want 0\noutput: %s", code, output)
			}
			if got := pushSpawnedTargets(envelope.RequireOK(t, output)); len(got) != 2 {
				t.Errorf("push_spawned targets = %v; want one entry per side (code and records)\noutput: %s", got, output)
			}
		})
	})
}

// pushSpawnedTargets returns the targets of the push_spawned entries in an envelope's mutation record.
func pushSpawnedTargets(result envelope.Envelope) map[string]bool {
	targets := map[string]bool{}
	mutations, _ := result.Raw["mutations"].([]any)
	for _, raw := range mutations {
		entry, _ := raw.(map[string]any)
		if entry["kind"] == string(fabriclayout.KindPushSpawned) {
			target, _ := entry["target"].(string)
			targets[target] = true
		}
	}
	return targets
}
