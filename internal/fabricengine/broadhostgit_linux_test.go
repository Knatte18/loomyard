// broadhostgit_linux_test.go pins the host git verbs on a pair's own branch under the shipped policy:
// the refusals while the policy is not in force, a stage, a commit, the two kinds of reset, and the stage sweep.
// It pins the refusal for a layer missing since the approval, and the new start of a binary replaced while it starts.
// It also pins that no process a confined git leaves outlives that git.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/hostrunkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// installTenterInFreshHome puts a built tenter on PATH and points HOME and XDG_STATE_HOME at fresh directories.
// It returns the tenter binary and the state directory.
// It sets process-wide variables, so the calling test is not parallel.
func installTenterInFreshHome(t *testing.T) (tenter, stateDir string) {
	t.Helper()
	// The build of tenter needs the real HOME, so it comes before the test's own.
	tenter = lymbin.InstallTenter(t)

	home := t.TempDir()
	stateDir = filepath.Join(home, ".local", "state")
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateDir)
	for _, dir := range []string{filepath.Join(stateDir, "lym"), filepath.Join(stateDir, "tenter"), filepath.Join(home, ".config", "git")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(home, ".gitconfig"), "")
	return tenter, stateDir
}

// It sets HOME, XDG_STATE_HOME and PATH, which are process-wide, so neither it nor its subtests run in parallel.
// The subtests run in order on one pair.
func TestHostGit_RunsEachOperationOnTheOwnBranchUnderThePolicy(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = hubforge.TemplatePairSlug
	h := newBroadPairHub(t)
	l, branch := pairLocationAndBranch(t, h, slug)
	worktree := l.WorktreePath()
	tenter, stateDir := installTenterInFreshHome(t)

	configDir, err := tenting.HostGitConfigDir(l.HubPath)
	if err != nil {
		t.Fatalf("HostGitConfigDir() = %v", err)
	}
	hubHash, err := standalonestate.Hash8(l.HubPath)
	if err != nil {
		t.Fatalf("Hash8() = %v", err)
	}
	stageRoot := filepath.Join(stateDir, "lym", lymdirs.LymHostDirName, hubHash)
	if userState, err := standalonestate.UserStateDir(); err != nil || userState != filepath.Join(stateDir, "lym") {
		t.Fatalf("UserStateDir() = %q, %v; want %q", userState, err, filepath.Join(stateDir, "lym"))
	}
	gitDir := syncGit(t, worktree, "rev-parse", "--absolute-git-dir")
	commonDir := filepath.Join(gitDir, "..", "..")
	indexPath := filepath.Join(gitDir, "index")

	readIndex := func(t *testing.T) string {
		t.Helper()
		data, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatalf("read the index: %v", err)
		}
		return string(data)
	}
	open := func(t *testing.T) *fabricengine.HostGit {
		t.Helper()
		host, err := fabricengine.OpenHostGit(l)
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
	own := func(t *testing.T) fabricengine.OwnBranch {
		t.Helper()
		got, err := h.Topology.PairOwnBranch(l, slug)
		if err != nil {
			t.Fatalf("PairOwnBranch() = %v; want nil", err)
		}
		return got
	}
	branchTip := func(t *testing.T) string {
		t.Helper()
		return syncGit(t, worktree, "rev-parse", "refs/heads/"+branch)
	}

	t.Run("TheOwnBranchIsReadFromNoHead", func(t *testing.T) {
		syncGit(t, worktree, "switch", "-q", "-c", "elsewhere")
		commitFile(t, worktree, "elsewhere.txt", "elsewhere\n")

		got := own(t)

		want := fabricengine.OwnBranch{Name: branch, Ref: "refs/heads/" + branch, Tip: branchTip(t)}
		if got != want {
			t.Errorf("PairOwnBranch() = %+v; want %+v", got, want)
		}
		syncGit(t, worktree, "switch", "-q", branch)
		syncGit(t, worktree, "branch", "-q", "-D", "elsewhere")
	})

	t.Run("RefusesWhileThePolicyIsMissingOrUnapproved", func(t *testing.T) {
		before := readIndex(t)
		requireRefusal := func(t *testing.T, state string) {
			t.Helper()
			_, openErr := fabricengine.OpenHostGit(l)
			for call, err := range map[string]error{
				"OpenHostGit":  openErr,
				"CheckHostGit": fabricengine.CheckHostGit(tenter, l.HubPath, worktree, nil),
			} {
				if err == nil || !strings.Contains(err.Error(), "hostgitpolicy/grants.yaml") || !strings.Contains(err.Error(), "tenter approve") {
					t.Errorf("%s() with the policy %s = %v; want a refusal naming the policy to copy and the approve line", call, state, err)
				}
			}
		}

		requireRefusal(t, "missing")
		hostrunkit.InstallHostGitPolicy(t, l.HubPath)
		requireRefusal(t, "not approved")

		// A commit's opener starts no check, so its confined write-tree is what refuses.
		host, err := fabricengine.OpenHostGitFor(l, fabricengine.HostGitCommit)
		if err != nil {
			t.Fatalf("OpenHostGitFor(commit) with the policy not approved = %v; want nil", err)
		}
		commit := fabricengine.HostGitOp{Kind: fabricengine.HostGitCommit, Message: "refused", AllowEmpty: true}
		facts, err := fabricengine.ReadHostGitFacts(host, l, commit)
		if err != nil {
			t.Fatalf("ReadHostGitFacts(commit) = %v; want nil", err)
		}
		tipBefore := branchTip(t)
		// Under tenter's freeze verb the refused start reads as the verb's refusal, holding tenter's own line.
		confinement, err := tenting.ForHostGit(tenter, configDir, worktree, t.TempDir())
		if err != nil {
			t.Fatalf("ForHostGit() = %v", err)
		}
		_, checkErr := confinement.CheckLine(worktree, "true")
		if checkErr == nil {
			t.Fatal("CheckLine(true) with the policy not approved = nil; want a refusal")
		}
		underVerb := fabricengine.AsHostGitRefusalForTest(host, &gitexec.FreezeRefusedError{Stderr: checkErr.Error()})
		if !strings.Contains(underVerb.Error(), "hostgitpolicy/grants.yaml") {
			t.Errorf("the refusal of a start under the freeze verb = %v; want it naming the policy to copy", underVerb)
		}
		got := fabricengine.RunHostGitOperation(host, l, commit, facts)
		if err := host.Close(); err != nil {
			t.Errorf("Close() = %v; want nil", err)
		}
		if got.ExitCode != 1 || !strings.Contains(got.Stderr, "hostgitpolicy/grants.yaml") || !strings.Contains(got.Stderr, "tenter approve") {
			t.Errorf("RunHostGitOperation(commit) with the policy not approved = %+v; want exit 1 naming the policy to copy and the approve line", got)
		}
		if tip := branchTip(t); tip != tipBefore {
			t.Errorf("the own branch after the refused commit = %s; want %s", tip, tipBefore)
		}

		if after := readIndex(t); after != before {
			t.Error("a refused open changed the index")
		}
		if left, err := os.ReadDir(stageRoot); err != nil || len(left) != 0 {
			t.Errorf("stage directory after the refusals holds %v, %v; want it empty", left, err)
		}
	})

	lymbin.ApproveTenter(t, tenter, configDir)
	if err := fabricengine.CheckHostGit(tenter, l.HubPath, worktree, nil); err != nil {
		t.Errorf("CheckHostGit() with the policy approved = %v; want nil", err)
	}

	t.Run("AReplacedBinaryIsStartedAgainAndAMissingLayerIsNamed", func(t *testing.T) {
		confinement, err := tenting.ForHostGit(tenter, configDir, worktree, t.TempDir())
		if err != nil {
			t.Fatalf("ForHostGit() = %v", err)
		}
		check, err := confinement.CheckLine(worktree, "true")
		if err != nil {
			t.Fatalf("CheckLine(true) = %v; want nil", err)
		}
		if strings.Contains(check.NotEnforced, "namespaces") {
			t.Skipf("tenter does not enforce here: %s", check.NotEnforced)
		}
		kept := tenter + ".kept"
		if err := os.Rename(tenter, kept); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			// A rename between two links of one file does nothing, so the name at tenter goes first.
			if err := os.RemoveAll(tenter); err != nil {
				t.Error(err)
			}
			if err := os.Rename(kept, tenter); err != nil {
				t.Error(err)
			}
		})
		// Each start runs the binary from a file unlinked by then, as one replaced after its exec is.
		// tenter's namespaces probe cannot mount such a file, so tenter reports the layer missing.
		writeStart := func(t *testing.T, replace string) {
			t.Helper()
			script := "#!/bin/sh\nln '" + kept + "' '" + tenter + ".gone'\nexec 9<'" + tenter + ".gone'\nrm '" + tenter + ".gone'\n" +
				replace + "exec /proc/self/fd/9 \"$@\"\n"
			if err := os.WriteFile(tenter+".script", []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tenter+".script", tenter); err != nil {
				t.Fatal(err)
			}
		}
		calls := map[string]func() error{
			"OpenHostGit": func() error {
				host, err := fabricengine.OpenHostGit(l)
				if err != nil {
					return err
				}
				return host.Close()
			},
			"CheckHostGit": func() error { return fabricengine.CheckHostGit(tenter, l.HubPath, worktree, nil) },
		}
		for call, run := range calls {
			writeStart(t, "")
			err := run()
			if err == nil || !strings.Contains(err.Error(), "is installed and approved, but this machine does not enforce the namespaces layer now") ||
				strings.Contains(err.Error(), "missing or not approved") {
				t.Errorf("%s() with the namespaces layer missing = %v; want a refusal naming the layer and an approved policy", call, err)
			}

			writeStart(t, "ln '"+kept+"' '"+tenter+".new'\nmv -f '"+tenter+".new' '"+tenter+"'\n")
			if err := run(); err != nil {
				t.Errorf("%s() with the binary replaced while it starts = %v; want nil", call, err)
			}
		}
	})

	t.Run("StagesThroughACopyInAHostPrivateDirectory", func(t *testing.T) {
		writeUntracked(t, worktree, "staged.txt", "staged\n")
		var stageDir string
		var held []string
		fabricengine.SetHostStageHook(func(dir string) {
			stageDir = dir
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Errorf("list the stage directory: %v", err)
			}
			for _, entry := range entries {
				held = append(held, entry.Name())
			}
		})
		t.Cleanup(func() { fabricengine.SetHostStageHook(nil) })
		host, err := fabricengine.OpenHostGit(l)
		if err != nil {
			t.Fatalf("OpenHostGit() = %v; want nil", err)
		}

		if err := host.Stage(&fabricengine.Mutations{}, []string{"staged.txt"}); err != nil {
			t.Fatalf("Stage() = %v; want nil", err)
		}

		if got := syncGit(t, worktree, "diff", "--cached", "--name-only"); got != "staged.txt" {
			t.Errorf("staged paths = %q; want staged.txt", got)
		}
		if filepath.Dir(stageDir) != stageRoot || !slices.Contains(held, "index") {
			t.Errorf("stage ran in %q holding %q; want a directory below %q holding the index copy", stageDir, held, stageRoot)
		}
		if err := host.Close(); err != nil {
			t.Fatalf("Close() = %v; want nil", err)
		}
		requireStands(t, stageDir, false)
		requireStands(t, filepath.Join(gitDir, "index.lock"), false)
	})

	t.Run("AConfinedChildCannotWriteTheAdminDirsCommondir", func(t *testing.T) {
		confinement, err := tenting.ForHostGit(tenter, configDir, worktree, t.TempDir())
		if err != nil {
			t.Fatalf("ForHostGit() = %v", err)
		}
		check, err := confinement.CheckLine(worktree, "true")
		if err != nil {
			t.Fatalf("CheckLine(true) = %v; want nil", err)
		}
		if strings.Contains(check.NotEnforced, "namespaces") {
			t.Skipf("tenter does not enforce here: %s", check.NotEnforced)
		}
		commondir := filepath.Join(gitDir, "commondir")

		_, err = confinement.CheckLine(worktree, "echo /tmp > '"+commondir+"'")

		if !errors.Is(err, tenting.ErrRefused) {
			t.Errorf("CheckLine(write of commondir) = %v; want the write to fail", err)
		}
		if data, err := os.ReadFile(commondir); err != nil || strings.TrimSpace(string(data)) != "../.." {
			t.Errorf("commondir = %q, %v; want it unchanged", data, err)
		}
	})

	t.Run("NoProcessAConfinedGitLeavesOutlivesThatGit", func(t *testing.T) {
		confinement, err := tenting.ForHostGit(tenter, configDir, worktree, t.TempDir())
		if err != nil {
			t.Fatalf("ForHostGit() = %v", err)
		}
		check, err := confinement.CheckLine(worktree, "true")
		if err != nil {
			t.Fatalf("CheckLine(true) = %v; want nil", err)
		}
		if strings.Contains(check.NotEnforced, "namespaces") {
			t.Skipf("tenter does not enforce here: %s", check.NotEnforced)
		}
		runner := open(t).Runner()
		leave := []string{"-c", "alias.leave=!sleep 300 >/dev/null 2>&1 & echo $!", "leave"}
		out, err := runner.Run(leave, worktree, "", nil)
		pid := strings.TrimSpace(out)
		if err != nil || pid == "" {
			t.Fatalf("Runner.Run(a git leaving a process) = %q, %v; want its pid, nil", out, err)
		}

		// The namespace's init reaps the killed process, so the probe waits up to 5 s for it to go.
		probe := "!i=0; while kill -0 " + pid + " 2>/dev/null; do i=$((i+1)); [ $i -lt 50 ] || exit 1; sleep 0.1; done"
		if _, err := runner.Run([]string{"-c", "alias.gone=" + probe, "gone"}, worktree, "", nil); err != nil {
			t.Errorf("the next git found the process the last one left, pid %s: %v; want it gone", pid, err)
		}
	})

	t.Run("AStageReachingARepositoryOrALinkedIndexLeavesTheIndex", func(t *testing.T) {
		host := open(t)
		requireUnchanged := func(t *testing.T, pathspec, state string) {
			t.Helper()
			before := readIndex(t)
			if err := host.Stage(&fabricengine.Mutations{}, []string{pathspec}); err == nil {
				t.Errorf("Stage(%q) with %s = nil; want a refusal", pathspec, state)
			}
			if after := readIndex(t); after != before {
				t.Errorf("Stage(%q) with %s changed the index", pathspec, state)
			}
			requireStands(t, filepath.Join(gitDir, "index.lock"), false)
		}

		syncGit(t, worktree, "update-index", "--add", "--cacheinfo", "160000,"+branchTip(t)+",module/sub")
		requireUnchanged(t, "module", "a gitlink in the index")
		syncGit(t, worktree, "update-index", "--force-remove", "module/sub")

		// The directory must hold no tracked file, or the add takes its files instead of a gitlink.
		nested := filepath.Join(worktree, "embedded")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			t.Fatal(err)
		}
		syncGit(t, nested, "init", "-q")
		commitFile(t, nested, "inner.txt", "inner\n")
		requireUnchanged(t, "embedded", "an untracked nested repository")

		outside := filepath.Join(t.TempDir(), "index")
		if err := os.Rename(indexPath, outside); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, indexPath); err != nil {
			t.Fatal(err)
		}
		requireUnchanged(t, "staged.txt", "the index replaced by a symlink")
		if err := os.Rename(outside, indexPath); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("CommitLandsOnTheOwnTipOrRefuses", func(t *testing.T) {
		host := open(t)
		before := own(t)

		sha, err := host.Commit(&fabricengine.Mutations{}, before, nil, "host commit")
		if err != nil {
			t.Fatalf("Commit() = %v; want nil", err)
		}
		if got := syncGit(t, worktree, "log", "-1", "--format=%H %P %s", "refs/heads/"+branch); got != sha+" "+before.Tip+" host commit" {
			t.Errorf("the branch's tip = %q; want the commit %s on %s", got, sha, before.Tip)
		}

		if _, err := host.Commit(&fabricengine.Mutations{}, before, nil, "stale"); !errors.Is(err, gitrepo.ErrRefMoved) {
			t.Errorf("Commit() from a stale tip = %v; want ErrRefMoved", err)
		}
		if got := branchTip(t); got != sha {
			t.Errorf("branch after the stale commit = %s; want %s", got, sha)
		}

		reflog := filepath.Join(commonDir, "logs", "refs", "heads", filepath.FromSlash(branch))
		target := filepath.Join(t.TempDir(), "profile")
		writeFile(t, target, "untouched\n")
		if err := os.Rename(reflog, reflog+".aside"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, reflog); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Commit(&fabricengine.Mutations{}, own(t), nil, "through a link"); err == nil {
			t.Error("Commit() with the branch's reflog a symlink = nil; want a refusal")
		}
		if got := branchTip(t); got != sha {
			t.Errorf("branch after the refused commit = %s; want %s", got, sha)
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "untouched\n" {
			t.Errorf("the link's target = %q, %v; want it unchanged", data, err)
		}
		if err := os.Rename(reflog+".aside", reflog); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("ResetMovingMovesTheOwnBranchAndRefusesBelowItsFloor", func(t *testing.T) {
		host := open(t)
		writeUntracked(t, worktree, "locked/file.txt", "one\n")
		commitFile(t, worktree, "locked/file.txt", "one\n")
		target := branchTip(t)
		commitFile(t, worktree, "locked/file.txt", "two\n")
		tip := commitFile(t, worktree, "later.txt", "later\n")
		mergeHead := filepath.Join(gitDir, "MERGE_HEAD")
		writeFile(t, mergeHead, tip+"\n")

		release, held, err := gitrepo.New(worktree).TryHoldRemoteRefs()
		if err != nil || !held {
			t.Fatalf("TryHoldRemoteRefs() = %v, %v", held, err)
		}
		err = host.ResetMoving(&fabricengine.Mutations{}, own(t), target, fabricengine.ResetModeHard, fabricengine.ResetMoveOptions{})
		if err == nil {
			t.Error("ResetMoving() with the remote-refs lock held = nil; want a refusal")
		}
		if err := release(); err != nil {
			t.Fatalf("release the remote-refs lock: %v", err)
		}
		err = host.ResetMoving(&fabricengine.Mutations{}, own(t), target, fabricengine.ResetModeHard, fabricengine.ResetMoveOptions{Floor: tip})
		if err == nil {
			t.Error("ResetMoving() to a target lacking the floor = nil; want a refusal")
		}
		indexLock := filepath.Join(gitDir, "index.lock")
		writeFile(t, indexLock, "")
		err = host.ResetMoving(&fabricengine.Mutations{}, own(t), target, fabricengine.ResetModeHard, fabricengine.ResetMoveOptions{})
		if err == nil || !strings.Contains(err.Error(), "index.lock exists") {
			t.Errorf("ResetMoving() with the index locked = %v; want the refusal before any move", err)
		}
		if err := os.Remove(indexLock); err != nil {
			t.Fatal(err)
		}
		// The worktree reset cannot replace a file of a read-only directory, so it fails after the branch moved.
		locked := filepath.Join(worktree, "locked")
		permkit.Chmod(t, locked, 0o500)
		err = host.ResetMoving(&fabricengine.Mutations{}, own(t), target, fabricengine.ResetModeHard, fabricengine.ResetMoveOptions{})
		permkit.Chmod(t, locked, 0o755)
		if err == nil || !strings.Contains(err.Error(), "moved back") {
			t.Errorf("ResetMoving() over a read-only directory = %v; want the branch moved back", err)
		}
		if got := branchTip(t); got != tip {
			t.Fatalf("branch after the refused resets = %s; want %s", got, tip)
		}

		if err := host.ResetMoving(&fabricengine.Mutations{}, own(t), target, fabricengine.ResetModeHard, fabricengine.ResetMoveOptions{}); err != nil {
			t.Fatalf("ResetMoving() = %v; want nil", err)
		}
		if got := branchTip(t); got != target {
			t.Errorf("branch = %s; want %s", got, target)
		}
		requireStands(t, filepath.Join(worktree, "later.txt"), false)
		requireStands(t, mergeHead, false)
		if got := syncGit(t, worktree, "diff", "--cached", "--name-only"); got != "" {
			t.Errorf("staged paths after the hard reset = %q; want none", got)
		}
	})

	t.Run("ResetMovingWithPushMovesOriginsBranch", func(t *testing.T) {
		host := open(t)
		originTip := func(t *testing.T) string {
			t.Helper()
			sha, _, _ := strings.Cut(syncGit(t, worktree, "ls-remote", "origin", "refs/heads/"+branch), "\t")
			return sha
		}
		target := branchTip(t)
		lease := originTip(t)

		opts := fabricengine.ResetMoveOptions{Push: true, PushLease: lease}
		if err := host.ResetMoving(&fabricengine.Mutations{}, own(t), target, fabricengine.ResetModeSoft, opts); err != nil {
			t.Fatalf("ResetMoving() with a push = %v; want nil", err)
		}

		if got := originTip(t); got != target || lease == target {
			t.Errorf("origin's branch = %s, was %s; want it moved to %s", got, lease, target)
		}
	})

	t.Run("ResetInPlaceWritesADetachedHeadAndMovesNoBranch", func(t *testing.T) {
		host := open(t)
		tip := branchTip(t)
		parent := syncGit(t, worktree, "rev-parse", tip+"^")
		syncGit(t, worktree, "switch", "-q", "--detach", tip)

		if err := host.ResetInPlace(&fabricengine.Mutations{}, parent, fabricengine.ResetModeMixed); err != nil {
			t.Fatalf("ResetInPlace() = %v; want nil", err)
		}

		if data, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err != nil || string(data) != parent+"\n" {
			t.Errorf("HEAD = %q, %v; want %s", data, err, parent)
		}
		if got := branchTip(t); got != tip {
			t.Errorf("branch = %s; want %s unmoved", got, tip)
		}
	})

	t.Run("TheSweepRemovesOnlyTheStageDirectoriesNoRunHolds", func(t *testing.T) {
		left := filepath.Join(stageRoot, "stage-left")
		live := filepath.Join(stageRoot, "stage-live")
		for _, dir := range []string{left, live} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		holder, err := lock.AcquireWriteLock(live + ".lock")
		if err != nil {
			t.Fatal(err)
		}
		defer holder.Release()

		if err := fabricengine.SweepHostStageDirs(l.HubPath); err != nil {
			t.Fatalf("SweepHostStageDirs() = %v; want nil", err)
		}

		requireStands(t, left, false)
		requireStands(t, live, true)
	})
}
