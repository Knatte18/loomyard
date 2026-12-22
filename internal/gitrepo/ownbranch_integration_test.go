// ownbranch_integration_test.go covers the confined and git-dir handles and the plumbing writes on real repositories.

package gitrepo_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// emptyTreeSHA is git's name for the tree with no entries.
const emptyTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

func TestOwnBranchPlumbing(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// twoCommits returns a repository whose main holds file f at "one" and then at "two".
	twoCommits := func(t *testing.T) (dir string, repo *gitrepo.Repo, first, second string) {
		t.Helper()
		dir, repo = gitrepo.NewRigEmptyRepo(t)
		writeFile(t, dir, "f", "one\n")
		commitAll(t, dir, "one")
		first = requireCurrentSHA(t, repo)
		writeFile(t, dir, "f", "two\n")
		commitAll(t, dir, "two")
		return dir, repo, first, requireCurrentSHA(t, repo)
	}
	fileContent := func(t *testing.T, dir string) string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(dir, "f"))
		if err != nil {
			t.Fatalf("read f: %v", err)
		}
		return string(content)
	}

	t.Run("ConfinedHandleStartsGitThroughTheWrap", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS != "linux" {
			t.Skip("a runner opens its spool files without following a link, which needs Linux")
		}
		dir, _, _, _ := twoCommits(t)
		absentIndex := filepath.Join(t.TempDir(), "absent-index")
		runner := gitexec.NewRunner(func(program string, args []string) (string, []string, []string) {
			return "env", append([]string{"GIT_INDEX_FILE=" + absentIndex, program}, args...), nil
		}, nil, dir, t.TempDir(), time.Minute)
		t.Cleanup(func() {
			if err := runner.Close(); err != nil {
				t.Errorf("Close() = %v; want nil", err)
			}
		})
		confined := gitrepo.NewThroughRunner(dir, runner)

		tree, err := confined.WriteTreeFromIndex()
		if err != nil || tree != emptyTreeSHA {
			t.Errorf("WriteTreeFromIndex() through the wrap = %q, %v; want %q", tree, err, emptyTreeSHA)
		}
	})

	t.Run("UpdateRefFrom", func(t *testing.T) {
		t.Parallel()
		dir, repo, first, second := twoCommits(t)
		gitkit.MustRun(t, dir, "git", "branch", "topic", first)

		if err := repo.UpdateRefFrom("refs/heads/topic", second, first, "move topic"); err != nil {
			t.Fatalf("UpdateRefFrom() error = %v", err)
		}
		if got := gitkit.RevParse(t, dir, "topic"); got != second {
			t.Errorf("topic = %s; want %s", got, second)
		}
		if err := repo.UpdateRefFrom("refs/heads/topic", first, first, "stale"); !errors.Is(err, gitrepo.ErrRefMoved) {
			t.Errorf("UpdateRefFrom(stale old) error = %v; want ErrRefMoved", err)
		}
		if got := gitkit.RevParse(t, dir, "topic"); got != second {
			t.Errorf("topic after a refused move = %s; want %s", got, second)
		}
	})

	t.Run("ReadTreeReset", func(t *testing.T) {
		t.Parallel()
		dir, repo, first, _ := twoCommits(t)

		if err := repo.ReadTreeReset(first, false); err != nil {
			t.Fatalf("ReadTreeReset(worktree false) error = %v", err)
		}
		if staged, content := gitkit.Git(t, dir, "show", ":f"), fileContent(t, dir); strings.TrimSpace(staged) != "one" || content != "two\n" {
			t.Errorf("index, worktree = %q, %q; want one in the index and two in the worktree", staged, content)
		}
		if err := repo.ReadTreeReset(first, true); err != nil {
			t.Fatalf("ReadTreeReset(worktree true) error = %v", err)
		}
		if content := fileContent(t, dir); content != "one\n" {
			t.Errorf("worktree = %q; want one", content)
		}
	})

	t.Run("ReadTreeMove", func(t *testing.T) {
		t.Parallel()
		dir, repo, first, second := twoCommits(t)

		writeFile(t, dir, "f", "mine\n")
		var gitErr *gitexec.GitError
		if err := repo.ReadTreeMove(second, first); !errors.As(err, &gitErr) {
			t.Errorf("ReadTreeMove() over an uncommitted change error = %v; want a *gitexec.GitError", err)
		}
		if content := fileContent(t, dir); content != "mine\n" {
			t.Errorf("worktree after a refused move = %q; want mine", content)
		}

		// A file whose timestamp alone changed is no uncommitted change.
		writeFile(t, dir, "f", "two\n")
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(dir, "f"), later, later); err != nil {
			t.Fatalf("chtimes f: %v", err)
		}
		if err := repo.ReadTreeMove(second, first); err != nil {
			t.Fatalf("ReadTreeMove() error = %v", err)
		}
		if content := fileContent(t, dir); content != "one\n" {
			t.Errorf("worktree after the move = %q; want one", content)
		}
	})

	t.Run("StageIntoIndexAndIndexGitlinks", func(t *testing.T) {
		t.Parallel()
		dir, repo, first, _ := twoCommits(t)
		ownIndex, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
		if err != nil {
			t.Fatalf("read index: %v", err)
		}
		indexCopy := filepath.Join(t.TempDir(), "index")
		if err := os.WriteFile(indexCopy, ownIndex, 0o644); err != nil {
			t.Fatalf("write index copy: %v", err)
		}
		writeFile(t, dir, "added", "new\n")

		if err := repo.StageIntoIndex(indexCopy, []string{"added"}); err != nil {
			t.Fatalf("StageIntoIndex() error = %v", err)
		}
		tree, err := repo.WriteIndexTree(indexCopy)
		if err != nil {
			t.Fatalf("WriteIndexTree() error = %v", err)
		}
		if got := gitkit.Git(t, dir, "ls-tree", "--name-only", tree); strings.TrimSpace(got) != "added\nf" {
			t.Errorf("index copy holds %q; want added and f", got)
		}
		if after, err := os.ReadFile(filepath.Join(dir, ".git", "index")); err != nil || !slices.Equal(after, ownIndex) {
			t.Errorf("the checkout's own index changed, error = %v", err)
		}

		if err := repo.SetIndexEntry(indexCopy, "sub", "160000", first); err != nil {
			t.Fatalf("SetIndexEntry() error = %v", err)
		}
		if got, err := repo.IndexGitlinks(indexCopy, []string{"."}); err != nil || !slices.Equal(got, []string{"sub"}) {
			t.Errorf("IndexGitlinks(.) = %v, %v; want [sub]", got, err)
		}
		if got, err := repo.IndexGitlinks(indexCopy, []string{"added"}); err != nil || len(got) != 0 {
			t.Errorf("IndexGitlinks(added) = %v, %v; want none", got, err)
		}
	})

	t.Run("StageUpdateIntoIndexAndHasUnmergedEntries", func(t *testing.T) {
		t.Parallel()
		dir, repo, base, _ := twoCommits(t)
		ownIndex, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
		if err != nil {
			t.Fatalf("read index: %v", err)
		}
		indexCopy := filepath.Join(t.TempDir(), "index")
		if err := os.WriteFile(indexCopy, ownIndex, 0o644); err != nil {
			t.Fatalf("write index copy: %v", err)
		}
		writeFile(t, dir, "f", "changed\n")
		writeFile(t, dir, "untracked", "new\n")

		if err := repo.StageUpdateIntoIndex(indexCopy, nil); err != nil {
			t.Fatalf("StageUpdateIntoIndex() error = %v", err)
		}
		tree, err := repo.WriteIndexTree(indexCopy)
		if err != nil {
			t.Fatalf("WriteIndexTree() error = %v", err)
		}
		if got := gitkit.Git(t, dir, "ls-tree", "--name-only", tree); got != "f" {
			t.Errorf("index copy holds %q; want f alone", got)
		}
		if got := gitkit.Git(t, dir, "show", tree+":f"); got != "changed" {
			t.Errorf("index copy's f = %q; want changed", got)
		}
		if after, err := os.ReadFile(filepath.Join(dir, ".git", "index")); err != nil || !slices.Equal(after, ownIndex) {
			t.Errorf("the checkout's own index changed, error = %v", err)
		}

		if got, err := repo.HasUnmergedEntries(); err != nil || got {
			t.Errorf("HasUnmergedEntries() on a clean index = %v, %v; want false", got, err)
		}
		gitkit.MustRun(t, dir, "git", "checkout", "-q", "-f", "-b", "side", base)
		writeFile(t, dir, "f", "theirs\n")
		commitAll(t, dir, "theirs")
		gitkit.MustRun(t, dir, "git", "checkout", "-q", "main")
		if _, _, code, err := gitexec.RunGit([]string{"merge", "side"}, dir); err != nil || code != 1 {
			t.Fatalf("merge side = exit %d, %v; want a conflict", code, err)
		}
		if got, err := repo.HasUnmergedEntries(); err != nil || !got {
			t.Errorf("HasUnmergedEntries() over a conflicted merge = %v, %v; want true", got, err)
		}
	})

	t.Run("MergeTreeStagesAndUpdateIndexInfo", func(t *testing.T) {
		t.Parallel()
		dir, repo, base, ours := twoCommits(t)
		gitkit.MustRun(t, dir, "git", "checkout", "-q", "-b", "side", base)
		writeFile(t, dir, "f", "theirs\n")
		commitAll(t, dir, "theirs")
		theirs := requireCurrentSHA(t, repo)
		gitkit.MustRun(t, dir, "git", "checkout", "-q", "main")

		result, err := repo.MergeTreeStages(ours, theirs)
		if err != nil {
			t.Fatalf("MergeTreeStages() error = %v", err)
		}
		want := []gitrepo.IndexStage{
			{Mode: "100644", Object: gitkit.RevParse(t, dir, base+":f"), Stage: 1, Path: "f"},
			{Mode: "100644", Object: gitkit.RevParse(t, dir, ours+":f"), Stage: 2, Path: "f"},
			{Mode: "100644", Object: gitkit.RevParse(t, dir, theirs+":f"), Stage: 3, Path: "f"},
		}
		if result.Clean || !slices.Equal(result.Stages, want) {
			t.Errorf("MergeTreeStages() = clean %v, stages %v; want conflicted with %v", result.Clean, result.Stages, want)
		}
		if merged := gitkit.Git(t, dir, "show", result.Tree+":f"); !strings.Contains(merged, "<<<<<<<") {
			t.Errorf("the merged tree's f = %q; want conflict markers", merged)
		}

		if err := repo.UpdateIndexInfo(result.Stages); err != nil {
			t.Fatalf("UpdateIndexInfo() error = %v", err)
		}
		var listed []string
		for _, line := range gitkit.LsFiles(t, dir, "-s") {
			fields := strings.Fields(line)
			listed = append(listed, fields[2]+" "+fields[3])
		}
		if wantListed := []string{"1 f", "2 f", "3 f"}; !slices.Equal(listed, wantListed) {
			t.Errorf("index entries = %v; want %v", listed, wantListed)
		}

		clean, err := repo.MergeTreeStages(base, theirs)
		wantTree := gitkit.RevParse(t, dir, theirs+"^{tree}")
		if err != nil || !clean.Clean || clean.Tree != wantTree || len(clean.Stages) != 0 {
			t.Errorf("MergeTreeStages(base, theirs) = %+v, %v; want a clean merge to tree %s", clean, err, wantTree)
		}
	})

	t.Run("TryLocksRefuseAHeldLock", func(t *testing.T) {
		t.Parallel()
		_, repo, _, _ := twoCommits(t)

		for name, try := range map[string]func() (func() error, bool, error){
			"TryHoldRemoteRefs": repo.TryHoldRemoteRefs,
			"TryHoldPushRound":  repo.TryHoldPushRound,
		} {
			release, held, err := try()
			if err != nil || !held {
				t.Fatalf("%s() = held %v, %v; want held", name, held, err)
			}
			if _, held, err := try(); err != nil || held {
				t.Errorf("%s() while held = held %v, %v; want not held", name, held, err)
			}
			if err := release(); err != nil {
				t.Errorf("%s release() error = %v", name, err)
			}
		}
	})

	t.Run("GitDirAndWorktreeHandlesPushUnderHeldLocks", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		bare := newBareRemote(t, root)
		seed, seedRepo := newRepoWithRemote(t, root, "seed", bare)
		writeFile(t, seed, "f", "one\n")
		commitAll(t, seed, "one")
		gitkit.MustRun(t, seed, "git", "push", "-q", "origin", "main")
		clone, cloneRepo := cloneFromBare(t, root, "clone", bare)
		writeFile(t, seed, "f", "two\n")
		commitAll(t, seed, "two")
		tip := requireCurrentSHA(t, seedRepo)
		gitkit.MustRun(t, seed, "git", "push", "-q", "origin", "main")

		gitDir := filepath.Join(clone, ".git")
		handle := gitrepo.NewAtGitDir(gitDir)
		if got, err := handle.CommonDir(); err != nil || got != gitDir {
			t.Errorf("CommonDir() = %q, %v; want %q", got, err, gitDir)
		}
		if _, err := handle.FetchWithArgs("origin"); err != nil {
			t.Fatalf("FetchWithArgs() error = %v", err)
		}
		if got := gitkit.RevParse(t, clone, "refs/remotes/origin/main"); got != tip {
			t.Errorf("tracking ref after the fetch = %s; want %s", got, tip)
		}

		releaseRound, held, err := handle.TryHoldPushRound()
		if err != nil || !held {
			t.Fatalf("TryHoldPushRound() = held %v, %v; want held", held, err)
		}
		defer func() { _ = releaseRound() }()
		releaseRefs, held, err := handle.TryHoldRemoteRefs()
		if err != nil || !held {
			t.Fatalf("TryHoldRemoteRefs() = held %v, %v; want held", held, err)
		}
		defer func() { _ = releaseRefs() }()

		previous := gitkit.RevParse(t, clone, "HEAD")
		if err := handle.UpdateRemoteBranchLeasedUnderHeldLocks("origin", "main", previous, tip, gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("UpdateRemoteBranchLeasedUnderHeldLocks() error = %v", err)
		}
		if onRemote, tracking := gitkit.RevParse(t, bare, "main"), gitkit.RevParse(t, clone, "refs/remotes/origin/main"); onRemote != previous || tracking != previous {
			t.Errorf("remote, tracking = %s, %s; want both %s", onRemote, tracking, previous)
		}
		err = handle.UpdateRemoteBranchLeasedUnderHeldLocks("origin", "main", tip, tip, gitrepo.RefNamespace{})
		if !errors.Is(err, gitrepo.ErrLeaseRejected) {
			t.Errorf("UpdateRemoteBranchLeasedUnderHeldLocks(stale lease) error = %v; want ErrLeaseRejected", err)
		}

		// The handle on the worktree writes a tracking ref in process, and an all-zero sha must delete it as git does.
		const null = "0000000000000000000000000000000000000000"
		for _, move := range [][2]string{{tip, ""}, {null, tip}} {
			if err := cloneRepo.UpdateRemoteBranchLeasedUnderHeldLocks("origin", "doomed", move[0], move[1], gitrepo.RefNamespace{}); err != nil {
				t.Fatalf("UpdateRemoteBranchLeasedUnderHeldLocks(doomed, %s) error = %v", move[0], err)
			}
		}
		doomed := filepath.Join(gitDir, "refs", "remotes", "origin", "doomed")
		if _, err := os.Stat(doomed); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat %s after a null push = %v; want the tracking ref deleted", doomed, err)
		}
	})
}
