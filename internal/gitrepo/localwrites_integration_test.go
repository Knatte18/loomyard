// localwrites_integration_test.go drives the writes that touch no remote through one repository:
// commits, staging, cherry-picks, resets and history rewrites.
// The merges of the same flow stand in a file of their own.

package gitrepo_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// emptyTreeSHA names the tree that holds no file.
const emptyTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

func TestLocalWrites(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	// The steps take the repository from an unborn HEAD, each from what the one before left, with main checked out.
	steps := []struct {
		name string
		run  func(t *testing.T, dir string, repo *gitrepo.Repo)
	}{
		{"EmptyCommits", writeEmptyCommits},
		{"Commits", writeCommits},
		{"Staging", stageChanges},
		{"Merges", writeMerges},
		{"CherryPicks", writeCherryPicks},
		{"Resets", resetKeepingChanges},
		{"History", rewriteHistory},
	}
	for _, step := range steps {
		if !t.Run(step.name, func(t *testing.T) { step.run(t, dir, repo) }) {
			return
		}
	}
}

// commitFiles writes files, by name, and commits them on the checked-out branch of dir, returning the commit.
// Empty content removes the file.
func commitFiles(t *testing.T, dir string, files map[string]string) string {
	t.Helper()

	for name, content := range files {
		if content != "" {
			writeFile(t, dir, name, content)
		} else if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatalf("remove %s: %v", name, err)
		}
	}
	commitAll(t, dir, "commit files")
	return requireCurrentSHA(t, gitrepo.New(dir))
}

// requireHead reports an error unless repo's HEAD is at want.
func requireHead(t *testing.T, stage string, repo *gitrepo.Repo, want string) {
	t.Helper()

	if got := requireCurrentSHA(t, repo); got != want {
		t.Errorf("HEAD after %s = %s; want %s", stage, got, want)
	}
}

// requireStaged reports an error unless exactly the paths want are staged in dir.
func requireStaged(t *testing.T, stage, dir string, want ...string) {
	t.Helper()

	if got := strings.Fields(gitkit.Git(t, dir, "diff", "--cached", "--name-only")); !slices.Equal(got, want) {
		t.Errorf("staged paths after %s = %q; want %q", stage, got, want)
	}
}

// writeEmptyCommits commits nothing on an unborn and on a born HEAD, and leaves wip.txt staged.
func writeEmptyCommits(t *testing.T, dir string, repo *gitrepo.Repo) {
	requireRefusal := func(stage string) {
		t.Helper()
		if sha, err := repo.CommitEmpty("must not happen"); !errors.Is(err, gitrepo.ErrIndexNotEmpty) || sha != "" {
			t.Fatalf("CommitEmpty() with a staged file on %s = (%q, %v); want ErrIndexNotEmpty", stage, sha, err)
		}
	}
	writeFile(t, dir, "wip.txt", "half-staged")
	gitkit.Git(t, dir, "add", "wip.txt")
	requireRefusal("an unborn HEAD")
	if _, err := repo.CurrentSHA(); !errors.Is(err, gitrepo.ErrNoCommits) {
		t.Errorf("CurrentSHA() after the refusal error = %v; want ErrNoCommits", err)
	}

	gitkit.Git(t, dir, "rm", "-f", "--cached", "wip.txt")
	root, err := repo.CommitEmpty("root")
	if err != nil {
		t.Fatalf("CommitEmpty() on an unborn HEAD error = %v; want nil", err)
	}
	if got, want := gitkit.Git(t, dir, "log", "--format=%H %T", "HEAD"), root+" "+emptyTreeSHA; got != want {
		t.Errorf("history after the root commit = %q; want %q", got, want)
	}

	parent := gitkit.CommitFile(t, dir, "a.txt", "initial\n", "init")
	empty, err := repo.CommitEmpty("empty")
	if err != nil {
		t.Fatalf("CommitEmpty() on a born HEAD error = %v; want nil", err)
	}
	if got, want := gitkit.Git(t, dir, "log", "-1", "--format=%P %T", empty), parent+" "+treeSHA(t, dir, parent); got != want {
		t.Errorf("parent and tree of the empty commit = %q; want the parent's own %q", got, want)
	}
	gitkit.Git(t, dir, "add", "wip.txt")
	requireRefusal("a born HEAD")
	requireHead(t, "the refused empty commit", repo, empty)
}

// writeCommits commits listed paths, one path and then everything, over the staged wip.txt it starts with.
func writeCommits(t *testing.T, dir string, repo *gitrepo.Repo) {
	head := requireCurrentSHA(t, repo)
	for _, files := range [][]string{nil, {"a.txt"}} {
		if sha, committed, err := repo.StageAndCommit("must not happen", files); err != nil || committed || sha != "" {
			t.Errorf("StageAndCommit(%q) with nothing to commit = (%q, %v, %v); want (\"\", false, nil)", files, sha, committed, err)
		}
	}
	requireHead(t, "commits of nothing", repo, head)

	writeFile(t, dir, "a.txt", "listed\n")
	writeFile(t, dir, "b.txt", "untracked\n")
	sha, committed, err := repo.StageAndCommit("listed", []string{"a.txt"})
	if err != nil || !committed {
		t.Fatalf("StageAndCommit(a.txt) = (%q, %v, %v); want a commit", sha, committed, err)
	}
	requireHead(t, "StageAndCommit", repo, sha)
	if got := headFilesOf(t, dir); got != "a.txt" {
		t.Errorf("StageAndCommit(a.txt) committed %q; want a.txt alone", got)
	}
	requireStaged(t, "StageAndCommit", dir, "wip.txt")

	for _, content := range []string{"listed\n", "path\n"} {
		writeFile(t, dir, "a.txt", content)
		parent := requireCurrentSHA(t, repo)
		sha, err := repo.CommitPathAllowEmpty("one path", "a.txt")
		if err != nil || sha == parent {
			t.Fatalf("CommitPathAllowEmpty(a.txt) = (%q, %v); want a new commit", sha, err)
		}
		requireHead(t, "CommitPathAllowEmpty", repo, sha)
		if got, want := gitkit.Git(t, dir, "show", sha+":a.txt")+"\n", content; got != want {
			t.Errorf("a.txt in the commit = %q; want %q", got, want)
		}
		requireStaged(t, "CommitPathAllowEmpty", dir, "wip.txt")
	}
	head = requireCurrentSHA(t, repo)
	if sha, err := repo.CommitPathAllowEmpty("must not happen", "missing.txt"); err == nil {
		t.Errorf("CommitPathAllowEmpty(missing.txt) = (%q, nil); want git's refusal", sha)
	}
	requireHead(t, "the refused path commit", repo, head)

	writeFile(t, dir, "a.txt", "everything\n")
	if sha, committed, err = repo.StageAllAndCommit("everything"); err != nil || !committed {
		t.Fatalf("StageAllAndCommit() = (%q, %v, %v); want a commit", sha, committed, err)
	}
	requireHead(t, "StageAllAndCommit", repo, sha)
	if got, want := headFilesOf(t, dir), "a.txt\nb.txt\nwip.txt"; got != want {
		t.Errorf("StageAllAndCommit() committed %q; want %q", got, want)
	}
	if again, committed, err := repo.StageAllAndCommit("must not happen"); err != nil || committed || again != "" {
		t.Errorf("StageAllAndCommit() of a clean tree = (%q, %v, %v); want (\"\", false, nil)", again, committed, err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	gitkit.Git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+sha+",sub")
	if bump, committed, err := repo.StageAllAndCommit("bump sub"); err != nil || !committed {
		t.Errorf("StageAllAndCommit() of a submodule bump = (%q, %v, %v); want a commit", bump, committed, err)
	}
	gitkit.Git(t, dir, "reset", "--hard", sha)
}

// stageChanges stages the tracked changes of a checkout that also holds new and ignored files, and reads both kinds.
func stageChanges(t *testing.T, dir string, repo *gitrepo.Repo) {
	base := requireCurrentSHA(t, repo)
	// A tracked attribute that hides a file's patch hides none of its lines from AddedTexts.
	commitFiles(t, dir, map[string]string{".gitattributes": "a.txt -diff\n", "a.txt": "modified\n", "notes/added.txt": "new\n", "notes-old.txt": "new\n", "transient.txt": "short-lived\n"})
	adding := requireCurrentSHA(t, repo)
	tip := commitFiles(t, dir, map[string]string{"transient.txt": ""})
	// The merge adds the same files over both its parents, and its other parent adds none.
	other := strings.TrimSpace(gitkit.Git(t, dir, "commit-tree", base+"^{tree}", "-p", base, "-m", "other side"))
	merge := strings.TrimSpace(gitkit.Git(t, dir, "commit-tree", adding+"^{tree}", "-p", base, "-p", other, "-m", "merge that adds files"))
	for _, tt := range []struct {
		tip  string
		want string
	}{{tip, adding}, {merge, merge}} {
		added, err := repo.AddedPaths(gitrepo.CommitQuery{Tips: []string{tt.tip}, Hide: []string{base}})
		want := []gitrepo.CommitAdditions{{Commit: tt.want, Paths: []string{".gitattributes", "notes-old.txt", "notes/added.txt", "transient.txt"}}}
		if err != nil || !reflect.DeepEqual(added, want) {
			t.Errorf("AddedPaths(%s) = %+v, %v; want %+v", tt.tip, added, err, want)
		}
		texts, err := repo.AddedTexts(gitrepo.CommitQuery{Tips: []string{tt.tip}, Hide: []string{base}})
		wantTexts := []gitrepo.AddedText{
			{Commit: tt.want, Path: ".gitattributes", Line: 1, Text: "a.txt -diff"},
			{Commit: tt.want, Path: "a.txt", Line: 1, Text: "modified"},
			{Commit: tt.want, Path: "notes-old.txt", Line: 1, Text: "new"},
			{Commit: tt.want, Path: "notes/added.txt", Line: 1, Text: "new"},
			{Commit: tt.want, Path: "transient.txt", Line: 1, Text: "short-lived"},
		}
		if err != nil || !reflect.DeepEqual(texts, wantTexts) {
			t.Errorf("AddedTexts(%s) = %+v, %v; want %+v", tt.tip, texts, err, wantTexts)
		}
	}
	tracked, err := repo.Files(gitrepo.FileQuery{Tracked: true, Pathspec: []string{"notes"}})
	requireList(t, "Files() of a directory with a sibling of the same prefix", tracked, err, "notes/added.txt")
	tracked, err = repo.Files(gitrepo.FileQuery{Tracked: true, Pathspec: []string{"notes*"}})
	requireList(t, "Files() of a glob", tracked, err, "notes-old.txt", "notes/added.txt")

	writeFile(t, dir, ".git/info/exclude", "ignored.txt\n")
	writeFile(t, dir, "a.txt", "tracked edit\n")
	if err := os.Remove(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatalf("remove b.txt: %v", err)
	}
	for _, name := range []string{"fresh.txt", "ignored.txt", "staged.txt"} {
		writeFile(t, dir, name, "new\n")
	}
	gitkit.Git(t, dir, "add", "staged.txt")
	newPaths, err := repo.NewPathsIn([]string{"."})
	requireList(t, "NewPathsIn(.)", newPaths, err, "fresh.txt", "staged.txt")
	newPaths, err = repo.NewPathsIn(nil)
	requireList(t, "NewPathsIn(nil)", newPaths, err)
	if err := repo.StageTrackedChanges(); err != nil {
		t.Fatalf("StageTrackedChanges() error = %v; want nil", err)
	}
	requireStaged(t, "StageTrackedChanges", dir, "a.txt", "b.txt", "staged.txt")
	untracked, err := repo.UntrackedFiles()
	requireList(t, "UntrackedFiles()", untracked, err, "fresh.txt")

	gitkit.Git(t, dir, "reset", "--hard", tip)
	gitkit.Git(t, dir, "clean", "-fdq")
}

// writeCherryPicks picks a side branch's commits onto main while a.txt holds an uncommitted edit that must stay.
func writeCherryPicks(t *testing.T, dir string, repo *gitrepo.Repo) {
	gitkit.Git(t, dir, "checkout", "-q", "-b", "side")
	pickable := commitFiles(t, dir, map[string]string{"picked.txt": "from side\n"})
	conflicting := commitFiles(t, dir, map[string]string{"contested.txt": "side version\n"})
	gitkit.Git(t, dir, "commit", "--allow-empty", "-m", "side empty")
	emptyFromStart := requireCurrentSHA(t, repo)
	blocked := commitFiles(t, dir, map[string]string{"blocked.txt": "side\n"})
	gitkit.Git(t, dir, "checkout", "-q", "main")
	before := commitFiles(t, dir, map[string]string{"contested.txt": "main version\n"})
	writeFile(t, dir, "a.txt", "dirty\n")

	requireDirtyAlone := func(stage string) {
		t.Helper()
		if got := strings.TrimSpace(statusOf(t, dir)); got != "M a.txt" {
			t.Errorf("git status after %s = %q; want the uncommitted a.txt alone", stage, got)
		}
	}
	if err := repo.CherryPick(pickable); err != nil {
		t.Fatalf("CherryPick(%s) error = %v; want nil", pickable, err)
	}
	picked := requireCurrentSHA(t, repo)
	if got := gitkit.Git(t, dir, "log", "-1", "--format=%P"); got != before || headFilesOf(t, dir) != "picked.txt" {
		t.Errorf("the picked commit's parent = %s; want %s, with picked.txt alone changed", got, before)
	}
	if err := repo.CherryPick(pickable); err != nil {
		t.Fatalf("CherryPick(%s) of a change already carried error = %v; want nil", pickable, err)
	}
	requireHead(t, "a pick already carried", repo, picked)
	requireDirtyAlone("a pick already carried")

	branchLock := filepath.Join(dir, ".git", "refs", "heads", "main.lock")
	tests := []struct {
		name, sha string
		// holdLock holds the branch's lock file, so the change applies but its commit fails.
		holdLock       bool
		wantGitError   bool
		wantInProgress bool
	}{
		{"a conflict", conflicting, false, true, true},
		{"a commit empty from the start", emptyFromStart, false, false, true},
		{"an absent commit", absentSHA, false, true, false},
		{"a commit step that fails", blocked, true, true, true},
	}
	for _, tt := range tests {
		if tt.holdLock {
			if err := os.WriteFile(branchLock, nil, 0o644); err != nil {
				t.Fatalf("write the branch lock: %v", err)
			}
		}
		err := repo.CherryPick(tt.sha)
		var gitErr *gitexec.GitError
		if err == nil || errors.As(err, &gitErr) != tt.wantGitError || !strings.Contains(err.Error(), tt.sha) {
			t.Errorf("CherryPick() of %s error = %v; want one naming the commit, a *gitexec.GitError: %v", tt.name, err, tt.wantGitError)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git", "CHERRY_PICK_HEAD")); (err == nil) != tt.wantInProgress {
			t.Errorf("stat CHERRY_PICK_HEAD after %s error = %v; want the pick in progress: %v", tt.name, err, tt.wantInProgress)
		}
		if tt.holdLock {
			if err := os.Remove(branchLock); err != nil {
				t.Fatalf("remove the branch lock: %v", err)
			}
		}
		if err := repo.CherryPickAbort(); err != nil {
			t.Fatalf("CherryPickAbort() after %s error = %v; want nil", tt.name, err)
		}
		requireHead(t, "aborting "+tt.name, repo, picked)
		requireDirtyAlone("aborting " + tt.name)
	}
	gitkit.Git(t, dir, "checkout", "--", "a.txt")
}

// resetKeepingChanges moves main between two commits over an uncommitted file, unrelated and then in the way.
func resetKeepingChanges(t *testing.T, dir string, repo *gitrepo.Repo) {
	earlier := requireCurrentSHA(t, repo)
	later := commitFiles(t, dir, map[string]string{"a.txt": "later\n"})

	writeFile(t, dir, "shared.txt", "dirty\n")
	if err := repo.ResetKeep(earlier); err != nil {
		t.Fatalf("ResetKeep(earlier) error = %v; want nil", err)
	}
	requireHead(t, "ResetKeep", repo, earlier)
	requireFile(t, dir, "shared.txt", "dirty\n")
	if err := repo.ResetKeep(later); err != nil {
		t.Fatalf("ResetKeep(later) error = %v; want nil", err)
	}
	requireFile(t, dir, "a.txt", "later\n")

	writeFile(t, dir, "a.txt", "in the way\n")
	if err := repo.ResetKeep(earlier); !gitrepo.IsLocalChangeRefusal(err) {
		t.Errorf("ResetKeep(earlier) over an uncommitted a.txt error = %v; want git's refusal over a local change", err)
	}
	requireHead(t, "the refused ResetKeep", repo, later)
	requireFile(t, dir, "a.txt", "in the way\n")
	gitkit.Git(t, dir, "reset", "--hard", later)
}

// rewriteHistory writes two commits again as a chain, then expires the reflog entries that main no longer reaches.
func rewriteHistory(t *testing.T, dir string, repo *gitrepo.Repo) {
	base := requireCurrentSHA(t, repo)
	for _, date := range []string{dateA, dateB} {
		writeFile(t, dir, "chain.txt", date)
		gitkit.Git(t, dir, "add", ".")
		commitAt(t, dir, date, "commit", "-m", "chain commit\n\nKey: "+date)
	}
	tip := requireCurrentSHA(t, repo)
	chain, err := repo.FirstParentChain(tip)
	if err != nil {
		t.Fatalf("FirstParentChain(tip) error = %v; want nil", err)
	}
	chain = chain[len(chain)-2:]

	onBase, err := repo.ImportChain(base, chain)
	requireList(t, "ImportChain(base, chain)", onBase, err, chain[0].SHA, tip)
	fromRoot, err := repo.ImportChain("", chain)
	if err != nil || len(fromRoot) != len(chain) {
		t.Fatalf("ImportChain(\"\", chain) = (%q, %v); want %d commits", fromRoot, err, len(chain))
	}
	want := slices.Clone(chain)
	for i := range want {
		want[i].SHA = fromRoot[i]
	}
	written, err := repo.FirstParentChain(fromRoot[1])
	requireList(t, "FirstParentChain() of the chain written from a root", written, err, want...)
	if refs := gitkit.Git(t, dir, "for-each-ref", "refs/gitrepo-import/"); refs != "" {
		t.Errorf("refs left by ImportChain = %q; want none", refs)
	}

	gitkit.Git(t, dir, "reset", "--hard", base)
	if before := gitkit.Git(t, dir, "reflog", "show", "--format=%H", "refs/heads/main"); !strings.Contains(before, tip) {
		t.Fatalf("reflog of main before the expiry = %q; want it to hold %s", before, tip)
	}
	if err := repo.ExpireUnreachableReflog("refs/heads/main", "HEAD"); err != nil {
		t.Fatalf("ExpireUnreachableReflog() error = %v; want nil", err)
	}
	for _, ref := range []string{"refs/heads/main", "HEAD"} {
		if after := gitkit.Git(t, dir, "reflog", "show", "--format=%H", ref); strings.Contains(after, tip) || !strings.Contains(after, base) {
			t.Errorf("reflog of %s after the expiry = %q; want %s kept and %s dropped", ref, after, base, tip)
		}
	}
}
