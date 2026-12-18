// broadhostgitrequest_linux_test.go pins one git request run on the host under the shipped policy:
// what its facts hold, what its run moves on the pair's own branch or records branch and what it refuses.
// It also pins the records pull, the board commit in the hub's Bolt checkout,
// and the tented records and board writes that reach the host through the installed routes.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/hostrunkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requireRefused checks that a run answered exit status 1 with want in its error text.
func requireRefused(t *testing.T, got fabricengine.HostGitResult, want string) {
	t.Helper()
	if got.ExitCode != 1 || !strings.Contains(got.Stderr, want) {
		t.Errorf("RunHostGitOperation() = %+v; want exit 1 naming %q", got, want)
	}
}

// requireRan checks that a run answered exit status 0.
func requireRan(t *testing.T, got fabricengine.HostGitResult) {
	t.Helper()
	if got.ExitCode != 0 {
		t.Fatalf("RunHostGitOperation() = %+v; want exit 0", got)
	}
}

// nestedRepository makes a repository at rel of worktree whose clean filter writes a marker file, and leaves it dirty.
// It returns the repository's commit and the marker's path, which lies inside the worktree.
func nestedRepository(t *testing.T, worktree, rel string) (head, marker string) {
	t.Helper()
	dir := filepath.Join(worktree, rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(dir, "filter-ran")
	syncGit(t, dir, "init", "-q")
	syncGit(t, dir, "config", "filter.mark.clean", "touch '"+marker+"' && cat")
	writeFile(t, filepath.Join(dir, ".gitattributes"), "*.txt filter=mark\n")
	head = commitFile(t, dir, "inner.txt", "inner\n")
	writeFile(t, filepath.Join(dir, "inner.txt"), "changed\n")
	if err := os.RemoveAll(marker); err != nil {
		t.Fatal(err)
	}
	return head, marker
}

// It sets HOME, XDG_STATE_HOME and PATH and stops reflog creation, all process-wide, so it does not run in parallel.
// The subtests run in order on one pair, each from the state the one before left.
func TestHostGitRequest_ActsOnTheOwnBranchFromItsFacts(t *testing.T) {
	tiergate.Require(t, 1)

	h := newBroadPairHub(t)
	l, branch := pairLocationAndBranch(t, h, hubforge.TemplatePairSlug)
	worktree, prime := l.WorktreePath(), h.PrimeWorktree()
	tenter, _ := installTenterInFreshHome(t)
	lymbin.ApproveTenter(t, tenter, hostrunkit.InstallHostGitPolicy(t, l.HubPath))
	t.Cleanup(gitexec.StopReflogs())

	gitDir := syncGit(t, worktree, "rev-parse", "--absolute-git-dir")
	commonDir := filepath.Join(gitDir, "..", "..")
	indexPath := filepath.Join(gitDir, "index")

	open := func(t *testing.T, at *lymcwd.Location) *fabricengine.HostGit {
		t.Helper()
		host, err := fabricengine.OpenHostGit(at)
		if err != nil {
			t.Fatalf("OpenHostGit() = %v; want nil", err)
		}
		t.Cleanup(func() {
			if err := host.Close(); err != nil {
				t.Errorf("Close() = %v; want nil", err)
			}
		})
		return host
	}
	// read reads op's facts and returns them with the run of op on them.
	read := func(t *testing.T, op fabricengine.HostGitOp) (fabricengine.HostGitFacts, func() fabricengine.HostGitResult) {
		t.Helper()
		host := open(t, l)
		facts, err := fabricengine.ReadHostGitFacts(host, l, op)
		if err != nil {
			t.Fatalf("ReadHostGitFacts(%+v) = %v; want nil", op, err)
		}
		return facts, func() fabricengine.HostGitResult { return fabricengine.RunHostGitOperation(host, l, op, facts) }
	}
	tip := func(t *testing.T, ref string) string {
		t.Helper()
		return syncGit(t, worktree, "rev-parse", ref)
	}
	readIndex := func(t *testing.T) string {
		t.Helper()
		data, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatalf("read the index: %v", err)
		}
		return string(data)
	}
	stage := func(t *testing.T, rel string) {
		t.Helper()
		writeUntracked(t, worktree, rel, rel+"\n")
		syncGit(t, worktree, "add", "--", rel)
	}
	commitOp := fabricengine.HostGitOp{Kind: fabricengine.HostGitCommit, Message: "host commit"}
	resetOp := func(mode fabricengine.ResetMode, target string) fabricengine.HostGitOp {
		return fabricengine.HostGitOp{Kind: fabricengine.HostGitReset, Mode: mode, Target: target}
	}

	t.Run("ACommitAndAResetMoveOnlyTheOwnBranchWhateverHeadNames", func(t *testing.T) {
		base := tip(t, branch)
		commitOnBranch(t, worktree, "elsewhere", "elsewhere.txt", "elsewhere\n", "elsewhere")
		elsewhere := tip(t, "elsewhere")

		_, run := read(t, commitOp)
		requireRefused(t, run(), "nothing to commit")

		stage(t, "committed.txt")
		_, run = read(t, commitOp)
		syncGit(t, worktree, "symbolic-ref", "HEAD", "refs/heads/elsewhere")
		got := run()
		requireRan(t, got)
		made := tip(t, branch)
		if want := "[" + branch + " " + tip(t, made)[:7]; !strings.HasPrefix(got.Stdout, want) || !strings.HasSuffix(got.Stdout, "] host commit\n") {
			t.Errorf("commit's stdout = %q; want %q…] host commit", got.Stdout, want)
		}
		if parents := syncGit(t, worktree, "log", "-1", "--format=%P", made); parents != base || tip(t, "elsewhere") != elsewhere {
			t.Errorf("parents = %q, elsewhere = %s; want %s and %s", parents, tip(t, "elsewhere"), base, elsewhere)
		}

		syncGit(t, worktree, "symbolic-ref", "HEAD", "refs/heads/"+branch)
		_, run = read(t, resetOp(fabricengine.ResetModeMixed, base))
		syncGit(t, worktree, "symbolic-ref", "HEAD", "refs/heads/elsewhere")
		requireRan(t, run())
		if tip(t, branch) != base || tip(t, "elsewhere") != elsewhere {
			t.Errorf("own = %s, elsewhere = %s; want %s and %s", tip(t, branch), tip(t, "elsewhere"), base, elsewhere)
		}
		syncGit(t, worktree, "symbolic-ref", "HEAD", "refs/heads/"+branch)
		syncGit(t, worktree, "reset", "-q", "--hard")
	})

	t.Run("ACommitOverAPlantedMergeHeadHasOneParent", func(t *testing.T) {
		before := tip(t, branch)
		mergeHead := filepath.Join(gitDir, "MERGE_HEAD")
		writeFile(t, mergeHead, tip(t, "elsewhere")+"\n")
		stage(t, "merge-head.txt")

		facts, run := read(t, commitOp)
		requireRan(t, run())

		if !facts.MergeInProgress || !slices.Equal(facts.InProgress, []string{"MERGE_HEAD"}) {
			t.Errorf("facts in progress = %v, %v; want the merge", facts.InProgress, facts.MergeInProgress)
		}
		if parents := syncGit(t, worktree, "log", "-1", "--format=%P", branch); parents != before {
			t.Errorf("parents = %q; want %s alone", parents, before)
		}
		if err := os.Remove(mergeHead); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("AGitlinkWrittenAfterTheFactsRefusesTheStage", func(t *testing.T) {
		writeUntracked(t, worktree, "module/file.txt", "file\n")
		_, run := read(t, fabricengine.HostGitOp{Kind: fabricengine.HostGitStage, Pathspecs: []string{"module"}})
		syncGit(t, worktree, "update-index", "--add", "--cacheinfo", "160000,"+tip(t, branch)+",module/sub")
		before := readIndex(t)

		requireRefused(t, run(), "module/sub")

		if readIndex(t) != before {
			t.Error("the refused stage changed the index")
		}
		syncGit(t, worktree, "update-index", "--force-remove", "module/sub")
		if err := os.RemoveAll(filepath.Join(worktree, "module")); err != nil {
			t.Fatal(err)
		}
	})

	var pushed, later string
	t.Run("ARefMovingResetReadsItsFloorAgainBeforeTheSwap", func(t *testing.T) {
		pushed = tip(t, branch)
		syncGit(t, worktree, "push", "-q", "origin", branch)
		later = commitFile(t, worktree, "later.txt", "later\n")
		requireUnmoved := func(t *testing.T, got fabricengine.HostGitResult, want string) {
			t.Helper()
			requireRefused(t, got, want)
			if tip(t, branch) != later {
				t.Errorf("own = %s; want %s unmoved", tip(t, branch), later)
			}
		}
		tracking := "refs/remotes/origin/" + branch

		facts, run := read(t, resetOp(fabricengine.ResetModeMixed, pushed))
		if facts.Floor != pushed || !facts.TargetHoldsFloor || !facts.TargetOnOwn {
			t.Errorf("facts = %+v; want the target on the own branch holding the floor %s", facts, pushed)
		}
		syncGit(t, worktree, "update-ref", tracking, later)
		requireUnmoved(t, run(), "does not contain "+later)
		syncGit(t, worktree, "update-ref", tracking, pushed)

		_, run = read(t, resetOp(fabricengine.ResetModeMixed, pushed))
		release, held, err := gitrepo.NewAtGitDir(commonDir).TryHoldPushRound()
		if err != nil || !held {
			t.Fatalf("TryHoldPushRound() = %v, %v", held, err)
		}
		requireUnmoved(t, run(), "a push of this repository is running")
		if err := release(); err != nil {
			t.Fatalf("release the push round lock: %v", err)
		}

		_, run = read(t, resetOp(fabricengine.ResetModeMixed, pushed))
		syncGit(t, worktree, "push", "-q", h.CodeBare, later+":refs/heads/"+branch)
		if tip(t, tracking) != pushed {
			t.Fatalf("tracking ref = %s; want the raw push to leave it at %s", tip(t, tracking), pushed)
		}
		requireUnmoved(t, run(), "does not contain origin's tip "+later)
		syncGit(t, worktree, "push", "-q", h.CodeBare, "+"+pushed+":refs/heads/"+branch)
	})

	t.Run("ASoftResetLeavesTheIndexAndTheWorktree", func(t *testing.T) {
		before := readIndex(t)

		facts, run := read(t, resetOp(fabricengine.ResetModeSoft, pushed))
		requireRan(t, run())

		if facts.Unmerged || tip(t, branch) != pushed || readIndex(t) != before {
			t.Errorf("unmerged = %v, own = %s; want the branch at %s and the index unchanged", facts.Unmerged, tip(t, branch), pushed)
		}
		requireStands(t, filepath.Join(worktree, "later.txt"), true)
	})

	t.Run("ACommitThroughALinkedHeadReflogLeavesItsTargetAndIsTrusted", func(t *testing.T) {
		lift := plantLink(t, filepath.Join(gitDir, "logs", "HEAD"))
		_, run := read(t, commitOp)
		requireRan(t, run())
		lift()
		made := tip(t, branch)

		if subject := syncGit(t, worktree, "reflog", "show", "-1", "--format=%gs", "refs/heads/"+branch); !strings.HasPrefix(subject, fabricengine.HostReflogMark) {
			t.Errorf("the branch's newest reflog entry = %q; want it opening with %q", subject, fabricengine.HostReflogMark)
		}
		for target, want := range map[string]bool{made: true, later: false} {
			facts, _ := read(t, resetOp(fabricengine.ResetModeMixed, target))
			if facts.TargetInTrustedReflog != want {
				t.Errorf("TargetInTrustedReflog of %s = %v; want %v", target, facts.TargetInTrustedReflog, want)
			}
		}
	})

	t.Run("AHardResetEndsAConflictedMerge", func(t *testing.T) {
		parent := syncGit(t, prime, "branch", "--show-current")
		commitFile(t, prime, "clash.txt", "parent\n")
		before := commitFile(t, worktree, "clash.txt", "own\n")
		f, err := fabricengine.Open(l)
		if err != nil {
			t.Fatalf("Open() = %v", err)
		}
		if _, err := f.MergeIn(parent); err != nil {
			t.Fatalf("MergeIn() = %v; want a conflicted merge", err)
		}
		mergeHead := filepath.Join(gitDir, "MERGE_HEAD")
		requireStands(t, mergeHead, true)

		_, run := read(t, resetOp(fabricengine.ResetModeHard, before))
		got := run()
		requireRan(t, got)

		if !strings.HasPrefix(got.Stdout, "HEAD is now at "+before[:7]) {
			t.Errorf("stdout = %q; want HEAD is now at %s", got.Stdout, before[:7])
		}
		requireStands(t, mergeHead, false)
		if res, _ := f.MergeContinue(""); res.Committed || tip(t, branch) != before {
			t.Errorf("MergeContinue() committed = %v, own = %s; want no commit on %s", res.Committed, tip(t, branch), before)
		}
	})

	t.Run("ABranchOriginDoesNotHoldHasItsForkPointAsFloor", func(t *testing.T) {
		other, otherBranch := addBroadPair(t, h, "floorless")
		fork := syncGit(t, other.WorktreePath(), "rev-parse", "HEAD")
		syncGit(t, other.WorktreePath(), "push", "-q", "origin", "--delete", otherBranch)
		commitFile(t, other.WorktreePath(), "own.txt", "own\n")
		commitFile(t, prime, "moved.txt", "moved\n")

		facts, err := fabricengine.ReadHostGitFacts(open(t, other), other, resetOp(fabricengine.ResetModeMixed, fork))
		if err != nil {
			t.Fatalf("ReadHostGitFacts() = %v; want nil", err)
		}

		if facts.Floor != fork || !facts.TargetHoldsFloor {
			t.Errorf("floor = %s, held = %v; want the fork point %s", facts.Floor, facts.TargetHoldsFloor, fork)
		}
	})

	t.Run("AStagesFactsNameTheRepositoriesItReachesAndRunNoFilter", func(t *testing.T) {
		const gitlink, untracked = "vendored", "embedded"
		head, gitlinkMarker := nestedRepository(t, worktree, gitlink)
		syncGit(t, worktree, "update-index", "--add", "--cacheinfo", "160000,"+head+","+gitlink)
		gitkit.MustRun(t, worktree, "git", "commit", "-q", "-m", "a gitlink")
		_, untrackedMarker := nestedRepository(t, worktree, untracked)

		forms := map[string]fabricengine.HostGitOp{
			"paths":    {Pathspecs: []string{gitlink, untracked}},
			"all":      {All: true},
			"update":   {Update: true, Pathspecs: []string{gitlink, untracked}},
			"commit_a": {Update: true},
		}
		for form, op := range forms {
			op.Kind = fabricengine.HostGitStage
			facts, _ := read(t, op)
			for _, name := range []string{gitlink, untracked} {
				if !slices.Contains(facts.Embedded, name) {
					t.Errorf("Embedded of the %s stage = %v; want it naming %s", form, facts.Embedded, name)
				}
			}
		}
		requireStands(t, gitlinkMarker, false)
		requireStands(t, untrackedMarker, false)

		writeUntracked(t, worktree, ".gitignore", "ignored/\n")
		if err := os.MkdirAll(filepath.Join(worktree, "ignored"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(worktree, untracked), filepath.Join(worktree, "ignored", untracked)); err != nil {
			t.Fatal(err)
		}
		facts, _ := read(t, fabricengine.HostGitOp{Kind: fabricengine.HostGitStage, All: true})
		if !slices.Equal(facts.Embedded, []string{gitlink}) {
			t.Errorf("Embedded with the untracked repository ignored = %v; want [%s]", facts.Embedded, gitlink)
		}
	})

	records := fabricengine.RecordsWorktree(l)
	recordsBranch := fabriclayout.RecordsBranchName(branch)
	recordsTip := func(t *testing.T, ref string) string {
		t.Helper()
		return syncGit(t, records, "rev-parse", ref)
	}
	// readRecords reads the facts of the records commit op in the records worktree of at.
	// It returns them with the run of op on them.
	readRecords := func(t *testing.T, at *lymcwd.Location, op fabricengine.HostGitOp) (fabricengine.HostGitFacts, func() fabricengine.HostGitResult) {
		t.Helper()
		host, err := fabricengine.OpenHostRecordsGit(at)
		if err != nil {
			t.Fatalf("OpenHostRecordsGit() = %v; want nil", err)
		}
		t.Cleanup(func() {
			if err := host.Close(); err != nil {
				t.Errorf("Close() = %v; want nil", err)
			}
		})
		facts, err := fabricengine.ReadHostRecordsFacts(host, at, op)
		if err != nil {
			t.Fatalf("ReadHostRecordsFacts(%+v) = %v; want nil", op, err)
		}
		return facts, func() fabricengine.HostGitResult { return fabricengine.RunHostGitOperation(host, at, op, facts) }
	}

	t.Run("ARecordsCommitTakesItsPathsAloneOnTheRecordsBranch", func(t *testing.T) {
		before := recordsTip(t, recordsBranch)
		writeUntracked(t, records, "_lym/aside.md", "aside\n")
		syncGit(t, records, "add", "--", "_lym/aside.md")
		writeUntracked(t, records, "_lym/taken.md", "taken\n")
		op := fabricengine.HostGitOp{Kind: fabricengine.HostGitRecordsCommit, Pathspecs: []string{"_lym/taken.md"}, Message: "records commit"}

		facts, run := readRecords(t, l, op)
		got := run()
		requireRan(t, got)

		if facts.OwnName != recordsBranch || facts.OwnTip != before || facts.HeadRef != recordsBranch {
			t.Errorf("facts = %+v; want the own branch %s at %s with HEAD on it", facts, recordsBranch, before)
		}
		if got.Commit == "" || got.Commit != recordsTip(t, recordsBranch) {
			t.Errorf("Commit = %q, records tip = %s; want the commit the branch moved to", got.Commit, recordsTip(t, recordsBranch))
		}
		if parents := syncGit(t, records, "log", "-1", "--format=%P", recordsBranch); parents != before {
			t.Errorf("parents = %q; want %s", parents, before)
		}
		if changed := syncGit(t, records, "diff-tree", "--no-commit-id", "--name-only", "-r", got.Commit); changed != "_lym/taken.md" {
			t.Errorf("the commit changed %q; want _lym/taken.md alone", changed)
		}
		if staged := syncGit(t, records, "diff", "--cached", "--name-only"); staged != "_lym/aside.md" {
			t.Errorf("staged after the commit = %q; want _lym/aside.md alone", staged)
		}

		_, run = readRecords(t, l, op)
		if unchanged := run(); unchanged.ExitCode != 0 || unchanged.Commit != "" || recordsTip(t, recordsBranch) != got.Commit {
			t.Errorf("a records commit of unchanged paths = %+v, tip = %s; want no commit and %s", unchanged, recordsTip(t, recordsBranch), got.Commit)
		}
		op.AllowEmpty = true
		_, run = readRecords(t, l, op)
		empty := run()
		requireRan(t, empty)
		if empty.Commit != recordsTip(t, recordsBranch) || recordsTip(t, empty.Commit+"^{tree}") != recordsTip(t, got.Commit+"^{tree}") {
			t.Errorf("an allow-empty records commit = %+v; want a new tip with the tree of %s", empty, got.Commit)
		}
	})

	t.Run("ARecordsPullFastForwardsTheRecordsBranchAndKeepsUncommittedFiles", func(t *testing.T) {
		// The subtest before leaves a path staged, which the commit below would take.
		syncGit(t, records, "reset", "--hard", "HEAD")
		before := recordsTip(t, recordsBranch)
		commitOnBranch(t, records, recordsBranch, "_lym/pulled.md", "pulled\n", "pulled")
		ahead := recordsTip(t, recordsBranch)
		syncGit(t, records, "push", "origin", recordsBranch)
		syncGit(t, records, "reset", "--hard", before)
		if upstream := recordsTip(t, "@{u}"); upstream != ahead {
			t.Fatalf("the records branch's upstream = %s; want the pushed %s", upstream, ahead)
		}
		writeUntracked(t, records, "_lym/kept.md", "kept\n")

		_, run := readRecords(t, l, fabricengine.HostGitOp{Kind: fabricengine.HostGitRecordsPull})
		requireRan(t, run())

		if got := recordsTip(t, recordsBranch); got != ahead {
			t.Errorf("records tip after the pull = %s; want %s", got, ahead)
		}
		if status := syncGit(t, records, "status", "--porcelain", "--", "_lym"); status != "?? _lym/kept.md" {
			t.Errorf("status of _lym after the pull = %q; want the untracked _lym/kept.md alone", status)
		}
		if _, err := os.Stat(filepath.Join(records, "_lym", "pulled.md")); err != nil {
			t.Errorf("the pulled _lym/pulled.md in the worktree: %v; want it present", err)
		}

		// An uncommitted change to a path the upstream commit also changes refuses the move and leaves the branch where it was.
		syncGit(t, records, "reset", "--hard", "HEAD")
		commitOnBranch(t, records, recordsBranch, "_lym/pulled.md", "pulled again\n", "pulled again")
		syncGit(t, records, "push", "origin", recordsBranch)
		syncGit(t, records, "reset", "--hard", ahead)
		writeUntracked(t, records, "_lym/pulled.md", "mine\n")
		_, run = readRecords(t, l, fabricengine.HostGitOp{Kind: fabricengine.HostGitRecordsPull})
		if refused := run(); refused.ExitCode == 0 {
			t.Errorf("a records pull over a conflicting uncommitted change = %+v; want a refusal", refused)
		}
		if got := recordsTip(t, recordsBranch); got != ahead {
			t.Errorf("records tip after the refused pull = %s; want %s, where it was", got, ahead)
		}
		if content, err := os.ReadFile(filepath.Join(records, "_lym", "pulled.md")); err != nil || string(content) != "mine\n" {
			t.Errorf("_lym/pulled.md after the refused pull = %q, %v; want the uncommitted \"mine\\n\" kept", content, err)
		}

		// A branch ahead of its upstream has nothing to pull.
		syncGit(t, records, "reset", "--hard", "@{u}")
		commitOnBranch(t, records, recordsBranch, "_lym/local.md", "local\n", "local")
		local := recordsTip(t, recordsBranch)
		_, run = readRecords(t, l, fabricengine.HostGitOp{Kind: fabricengine.HostGitRecordsPull})
		requireRan(t, run())
		if got := recordsTip(t, recordsBranch); got != local {
			t.Errorf("records tip after a pull of a branch ahead of its upstream = %s; want %s, unmoved", got, local)
		}
	})

	bolt := fabriclayout.BoltDir(l.HubPath)

	t.Run("ABoardCommitTakesItsPathsAloneOnTheBoltBranch", func(t *testing.T) {
		writeUntracked(t, bolt, "board-aside.md", "aside\n")
		writeUntracked(t, bolt, "board-taken.md", "taken\n")
		before := syncGit(t, bolt, "rev-parse", "HEAD")
		op := fabricengine.HostGitOp{Kind: fabricengine.HostGitBoardCommit, Pathspecs: []string{"board-taken.md"}, Message: "board commit"}

		facts, err := fabricengine.ReadHostBoltFacts(l.HubPath, op)
		if err != nil {
			t.Fatalf("ReadHostBoltFacts(%+v) = %v; want nil", op, err)
		}
		branch := syncGit(t, bolt, "rev-parse", "--abbrev-ref", "HEAD")
		if facts.OwnName != branch || facts.OwnTip != before || facts.HeadRef != branch || facts.OwnRefusal != "" {
			t.Errorf("facts = %+v; want the own branch %s at %s with HEAD on it", facts, branch, before)
		}
		got := fabricengine.RunHostBoltOperation(l.HubPath, op)
		requireRan(t, got)

		if got.Commit == "" || got.Commit != syncGit(t, bolt, "rev-parse", "HEAD") {
			t.Errorf("Commit = %q; want the commit HEAD moved to", got.Commit)
		}
		if changed := syncGit(t, bolt, "diff-tree", "--no-commit-id", "--name-only", "-r", got.Commit); changed != "board-taken.md" {
			t.Errorf("the commit changed %q; want board-taken.md alone", changed)
		}
		if status := syncGit(t, bolt, "status", "--porcelain", "--", "board-aside.md"); status != "?? board-aside.md" {
			t.Errorf("status of board-aside.md = %q; want it untracked still", status)
		}
	})

	t.Run("ATentedProcessSendsItsOwnRecordsAndItsBoardToTheHost", func(t *testing.T) {
		aside, asideBranch := addBroadPair(t, h, "records-aside")
		asideRecords := fabricengine.RecordsWorktree(aside)
		t.Setenv(tenting.InsideEnv, "1")
		t.Setenv(tenting.WorktreeEnv, worktree)
		var sent []fabricengine.TentRecordsCommit
		var boardSent [][]string
		var recordsPulls, boardPulls int
		requireOwn := func(own *lymcwd.Location) {
			if own.WorktreePath() != worktree {
				t.Errorf("the route's own worktree = %s; want %s", own.WorktreePath(), worktree)
			}
		}
		restore := fabricengine.InstallTentHost(fabricengine.TentHost{
			CommitRecords: func(own *lymcwd.Location, commit fabricengine.TentRecordsCommit) (string, error) {
				requireOwn(own)
				sent = append(sent, commit)
				op := fabricengine.HostGitOp{
					Kind: fabricengine.HostGitRecordsCommit, Pathspecs: commit.Pathspecs, Message: commit.Message, AllowEmpty: commit.AllowEmpty,
				}
				_, run := readRecords(t, own, op)
				result := run()
				if result.ExitCode != 0 {
					return "", errors.New(result.Stderr)
				}
				return result.Commit, nil
			},
			PullRecords: func(own *lymcwd.Location) error {
				requireOwn(own)
				recordsPulls++
				return nil
			},
			CommitBoard: func(own *lymcwd.Location, message string, paths []string) (string, error) {
				requireOwn(own)
				boardSent = append(boardSent, append([]string{message}, paths...))
				return "board-commit", nil
			},
			PullBoard: func(own *lymcwd.Location) (fabriclayout.BoltSkip, string, error) {
				requireOwn(own)
				boardPulls++
				return fabriclayout.BoltSkipDirty, "board pull detail", nil
			},
		})
		t.Cleanup(restore)
		commit := func(t *testing.T, at *lymcwd.Location, rel string) string {
			t.Helper()
			writeUntracked(t, fabricengine.RecordsWorktree(at), rel, rel+"\n")
			sha, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), at, []string{rel}, "commit "+rel, fabricengine.SyncOptions{})
			if err != nil || !committed {
				t.Fatalf("CommitAnchoredPaths(%s) = %v, %v; want a commit", rel, committed, err)
			}
			return sha
		}

		routed := commit(t, l, "_lym/routed.md")
		inProcess := commit(t, aside, "_lym/in-process.md")

		want := []fabricengine.TentRecordsCommit{{Pathspecs: []string{"_lym/routed.md"}, Message: "commit _lym/routed.md"}}
		if !reflect.DeepEqual(sent, want) {
			t.Errorf("the committer was sent %+v; want %+v", sent, want)
		}
		if routed != recordsTip(t, recordsBranch) {
			t.Errorf("the own records commit = %s; want the records tip %s", routed, recordsTip(t, recordsBranch))
		}
		asideTip := syncGit(t, asideRecords, "rev-parse", fabriclayout.RecordsBranchName(asideBranch))
		if inProcess != asideTip {
			t.Errorf("another pair's records commit = %s; want its records tip %s", inProcess, asideTip)
		}

		fab, err := fabricengine.Open(l)
		if err != nil {
			t.Fatalf("Open(%s) = %v; want nil", worktree, err)
		}
		if err := fab.PullWeft(fabricengine.SyncOptions{}); err != nil || recordsPulls != 1 {
			t.Errorf("PullWeft() = %v with %d records pulls sent; want nil and 1", err, recordsPulls)
		}

		writeUntracked(t, bolt, "board-routed.md", "routed\n")
		board := fabricengine.NewBolt(bolt)
		sha, committed, err := board.CommitPathsHeld("board routed", []string{"board-routed.md"})
		if err != nil || !committed || sha != "board-commit" {
			t.Errorf("CommitPathsHeld() = %q, %v, %v; want the route's board-commit", sha, committed, err)
		}
		if want := [][]string{{"board routed", "board-routed.md"}}; !reflect.DeepEqual(boardSent, want) {
			t.Errorf("the board route was sent %v; want %v", boardSent, want)
		}
		skip, detail, err := board.Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(""))
		if err != nil || skip != fabriclayout.BoltSkipDirty || detail != "board pull detail" || boardPulls != 1 {
			t.Errorf("Pull() = %q, %q, %v with %d board pulls sent; want the route's skip and detail from 1", skip, detail, err, boardPulls)
		}
	})
}
