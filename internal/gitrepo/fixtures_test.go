// fixtures_test.go holds the fixtures the package's external tests share:
// repositories, bare remotes and clones, commits made past the Repo under test, and reads of a repository's state.

package gitrepo_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// pushFromOtherClone clones bareRemote into a fresh directory under container, commits there and pushes.
// The push advances the remote past every other clone.
func pushFromOtherClone(t *testing.T, container, bareRemote string) {
	t.Helper()

	otherPath, other := cloneFromBare(t, container, "other", bareRemote)
	writeFile(t, otherPath, "other.txt", "from other")
	commitAll(t, otherPath, "commit from other")
	if err := other.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("PushRebaseFree() (other clone) error = %v; want nil", err)
	}
}

// commitLongHistory adds more commits to the checked-out branch of dir than a walk in process visits.
func commitLongHistory(t *testing.T, dir string) {
	t.Helper()

	repo := gitrepo.New(dir)
	tree, err := repo.HeadTree()
	if err != nil {
		t.Fatalf("HeadTree() error = %v", err)
	}
	// git's range walk trusts commit dates, so these must not predate the commits they stand on.
	when := time.Unix(4_000_000_000, 0)
	commit := gitrepo.ChainCommit{
		Tree: tree, Message: "long history", Authored: when, Committed: when,
		AuthorName: "Test", AuthorEmail: "test@test.com", CommitterName: "Test", CommitterEmail: "test@test.com",
	}
	shas, err := repo.ImportChain(requireCurrentSHA(t, repo), slices.Repeat([]gitrepo.ChainCommit{commit}, gitrepo.InProcessWalkLimit+1))
	if err != nil {
		t.Fatalf("ImportChain() error = %v", err)
	}
	gitkit.MustRun(t, dir, "git", "update-ref", "HEAD", shas[len(shas)-1])
}

// newBareRemote creates a bare git repository at <dir>/remote.git.
func newBareRemote(t *testing.T, dir string) string {
	t.Helper()

	bare := filepath.Join(dir, "remote.git")
	if err := os.Mkdir(bare, 0o755); err != nil {
		t.Fatalf("mkdir bare remote: %v", err)
	}
	gitkit.MustRun(t, bare, "git", "init", "--bare", "-b", "main")
	return bare
}

// newRepoWithRemote creates a fresh git repository on main with bareRemote configured as "origin".
// The repository has no upstream tracking configured.
func newRepoWithRemote(t *testing.T, dir, name, bareRemote string) (path string, repo *gitrepo.Repo) {
	t.Helper()

	path = filepath.Join(dir, name)
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", name, err)
	}
	gitkit.MustRun(t, path, "git", "init", "-b", "main")
	gitkit.MustRun(t, path, "git", "remote", "add", "origin", bareRemote)
	return path, gitrepo.New(path)
}

// cloneFromBare clones bareRemote into dir/name on branch main.
// The bare remote must already have history on main to check out.
// The clone starts with its upstream tracking for main already set.
func cloneFromBare(t *testing.T, dir, name, bareRemote string) (path string, repo *gitrepo.Repo) {
	t.Helper()

	path = filepath.Join(dir, name)
	gitkit.MustRun(t, dir, "git", "clone", "-b", "main", bareRemote, path)
	return path, gitrepo.New(path)
}

// upstreamRef returns the upstream ref name of the checkout, such as "origin/main", or "" if none is configured.
// Tests use it to check that a first push establishes tracking.
func upstreamRef(t *testing.T, dir string) string {
	t.Helper()

	stdout, _, code, err := runGit(t, dir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	if err != nil {
		t.Fatalf("git rev-parse @{u} error = %v", err)
	}
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(stdout)
}

// remoteBranchSHA returns the SHA that branch points to in bareRemote.
func remoteBranchSHA(t *testing.T, bareRemote, branch string) string {
	t.Helper()

	stdout, stderr, code, err := runGit(t, bareRemote, "--git-dir=.", "rev-parse", branch)
	if err != nil {
		t.Fatalf("git rev-parse %s (bare) error = %v", branch, err)
	}
	if code != 0 {
		t.Fatalf("git rev-parse %s (bare) exited %d: %s", branch, code, stderr)
	}
	return strings.TrimSpace(stdout)
}

// newPushedMainClone returns a clone whose main is pushed to a fresh bare remote, with main checked out.
func newPushedMainClone(t *testing.T) (container, bareRemote, clonePath string, repo *gitrepo.Repo) {
	t.Helper()

	container = t.TempDir()
	bareRemote = newBareRemote(t, container)
	clonePath, repo = newRepoWithRemote(t, container, "cloneA", bareRemote)
	writeFile(t, clonePath, "a.txt", "from A")
	commitAll(t, clonePath, "commit from A")
	if err := repo.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("PushRebaseFree() (establish main) error = %v; want nil", err)
	}
	return container, bareRemote, clonePath, repo
}

// commitOnUncheckedBranch creates branch from main with one commit and leaves main checked out, returning the branch tip.
func commitOnUncheckedBranch(t *testing.T, clonePath, branch string) string {
	t.Helper()

	gitkit.Git(t, clonePath, "checkout", "-b", branch)
	tip := gitkit.CommitFile(t, clonePath, branch+".txt", branch, "commit on "+branch)
	gitkit.Git(t, clonePath, "checkout", "main")
	return tip
}

// newRepo creates a fresh git repository on branch main and returns the raw directory and a gitrepo.Repo wrapping it.
func newRepo(t *testing.T) (dir string, repo *gitrepo.Repo) {
	t.Helper()

	dir = t.TempDir()
	gitkit.MustRun(t, dir, "git", "init", "-b", "main")
	return dir, gitrepo.New(dir)
}

// writeFile creates or overwrites a file with the given content, making its parent directories.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("make the directory of %s: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// commitAll stages and commits all changes in dir via git, bypassing the Repo under test.
// It is used only for fixture setup.
func commitAll(t *testing.T, dir, message string) {
	t.Helper()

	gitkit.Git(t, dir, "add", ".")
	gitkit.Git(t, dir, "commit", "-m", message)
}

// runGit runs git with args in dir and returns its output and exit code.
func runGit(t *testing.T, dir string, args ...string) (stdout, stderr string, code int, err error) {
	t.Helper()

	return gitexec.RunGit(args, dir)
}

// runGitStatus runs the porcelain status in dir and returns its output and exit code.
func runGitStatus(t *testing.T, dir string) (stdout, stderr string, code int, err error) {
	t.Helper()

	return runGit(t, dir, "status", "--porcelain")
}

// statusOf returns the porcelain status output for dir, failing the test on a git error.
func statusOf(t *testing.T, dir string) string {
	t.Helper()

	stdout, stderr, code, err := runGitStatus(t, dir)
	if err != nil {
		t.Fatalf("git status error = %v", err)
	}
	if code != 0 {
		t.Fatalf("git status exited %d: %s", code, stderr)
	}
	return stdout
}

// headFilesOf returns the file names the HEAD commit touches, one per line, failing the test on a git error.
func headFilesOf(t *testing.T, dir string) string {
	t.Helper()

	shown, stderr, code, err := runGit(t, dir, "show", "--name-only", "--format=", "HEAD")
	if err != nil {
		t.Fatalf("git show error = %v", err)
	}
	if code != 0 {
		t.Fatalf("git show exited %d: %s", code, stderr)
	}
	return strings.TrimSpace(shown)
}

// mergeHeadPresent reports whether a merge is pending in dir.
func mergeHeadPresent(t *testing.T, dir string) bool {
	t.Helper()

	_, _, code, _ := runGit(t, dir, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	return code == 0
}

// requireCurrentSHA returns repo's HEAD, failing the test on an error.
func requireCurrentSHA(t *testing.T, repo *gitrepo.Repo) string {
	t.Helper()

	sha, err := repo.CurrentSHA()
	if err != nil {
		t.Fatalf("CurrentSHA() error = %v", err)
	}
	return sha
}

// requireSameFiles fails the test unless got lists exactly the files in want, in any order.
func requireSameFiles(t *testing.T, call string, got []string, want ...string) {
	t.Helper()

	wantSet := map[string]bool{}
	for _, f := range want {
		wantSet[f] = true
	}
	if len(got) != len(wantSet) {
		t.Fatalf("%s = %v; want exactly %v", call, got, want)
	}
	for _, f := range got {
		if !wantSet[f] {
			t.Errorf("%s contains unexpected file %q", call, f)
		}
	}
}

// branchSHA returns the full SHA that ref resolves to in the repository at dir, or "" when the ref does not exist.
func branchSHA(t *testing.T, dir, ref string) string {
	t.Helper()
	return verifiedSHA(t, dir, ref)
}

// bareBranchSHA returns the full SHA that ref resolves to in the bare repository at dir.
// It returns "" when the ref does not exist.
func bareBranchSHA(t *testing.T, dir, ref string) string {
	t.Helper()
	return verifiedSHA(t, dir, ref, "--git-dir=.")
}

// verifiedSHA resolves ref in dir with git's global options globalArgs set, and returns "" when the ref does not exist.
func verifiedSHA(t *testing.T, dir, ref string, globalArgs ...string) string {
	t.Helper()
	stdout, _, code, err := runGit(t, dir, append(globalArgs, "rev-parse", "--verify", "--quiet", ref)...)
	if err != nil {
		t.Fatalf("git rev-parse %s in %s error = %v", ref, dir, err)
	}
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(stdout)
}

// publishedClone returns a clone of a bare remote whose main has one commit, with the bare remote's path.
func publishedClone(t *testing.T) (clone, bareRemote string) {
	t.Helper()
	container := t.TempDir()
	bareRemote = newBareRemote(t, container)
	seedPath, seed := newRepoWithRemote(t, container, "seed", bareRemote)
	writeFile(t, seedPath, "seed.txt", "seed")
	commitAll(t, seedPath, "seed")
	if err := seed.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("PushRebaseFree() of the seed error = %v", err)
	}
	clone, _ = cloneFromBare(t, container, "clone", bareRemote)
	return clone, bareRemote
}

// treeSHA resolves rev's tree object SHA in dir, so tests can compare the trees of two commits.
func treeSHA(t *testing.T, dir, rev string) string {
	t.Helper()

	stdout, stderr, code, err := runGit(t, dir, "rev-parse", rev+"^{tree}")
	if err != nil {
		t.Fatalf("git rev-parse %s^{tree} error = %v", rev, err)
	}
	if code != 0 {
		t.Fatalf("git rev-parse %s^{tree} exited %d: %s", rev, code, stderr)
	}
	return strings.TrimSpace(stdout)
}

// resolveRevOrFatal resolves rev to its object SHA via `git rev-parse` and fails the test on any error.
// Use it for tree or blob SHAs, such as HEAD^{tree} or HEAD:<path>.
// The fixture builders return only commit SHAs.
func resolveRevOrFatal(t *testing.T, dir, rev string) string {
	t.Helper()

	stdout, stderr, code, err := runGit(t, dir, "rev-parse", rev)
	if err != nil {
		t.Fatalf("git rev-parse %s error = %v", rev, err)
	}
	if code != 0 {
		t.Fatalf("git rev-parse %s exited %d: %s", rev, code, stderr)
	}
	return strings.TrimSpace(stdout)
}

// gitRows runs `git args...` in dir and returns each line of its output split on NUL.
// A caller whose format puts %00 between fields gets one row of fields per line.
func gitRows(t *testing.T, dir string, args ...string) [][]string {
	t.Helper()

	var rows [][]string
	for _, line := range strings.Split(gitkit.Git(t, dir, args...), "\n") {
		if line != "" {
			rows = append(rows, strings.Split(line, "\x00"))
		}
	}
	return rows
}

// requireRead reports an error unless a read returned want and no error.
func requireRead[T any](t *testing.T, call string, got T, err error, want T) {
	t.Helper()

	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%s = (%+v, %v); want (%+v, nil)", call, got, err, want)
	}
}

// requireList reports an error unless a read returned the elements want, in order, and no error.
func requireList[T comparable](t *testing.T, call string, got []T, err error, want ...T) {
	t.Helper()

	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%s = (%+v, %v); want (%+v, nil)", call, got, err, want)
	}
}

// parseDate parses an RFC 3339 fixture date.
func parseDate(t *testing.T, date string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, date)
	if err != nil {
		t.Fatalf("parse date %q: %v", date, err)
	}
	return parsed
}

// commitAt runs the committing git command args in dir with the committer date date and returns the new HEAD.
// The author and the committer have distinct names and emails.
func commitAt(t *testing.T, dir, date string, args ...string) string {
	t.Helper()

	stdout, code := gitkit.GitWithEnv(t, dir, []string{
		"GIT_AUTHOR_NAME=Ada Author", "GIT_AUTHOR_EMAIL=ada@author.example",
		"GIT_AUTHOR_DATE=" + parseDate(t, date).Add(-time.Hour).Format(time.RFC3339),
		"GIT_COMMITTER_NAME=Cid Committer", "GIT_COMMITTER_EMAIL=cid@committer.example",
		"GIT_COMMITTER_DATE=" + date,
	}, args...)
	if code != 0 {
		t.Fatalf("git %s in %s exited %d: %s", strings.Join(args, " "), dir, code, stdout)
	}
	return gitkit.RevParse(t, dir, "HEAD")
}
