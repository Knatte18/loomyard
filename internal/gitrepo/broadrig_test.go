// broadrig_test.go builds the package's shared scratch repositories and remotes.
// Its names are exported so that the external tests reach them too.

package gitrepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
)

// NewRigEmptyRepo returns the directory of a new repository on main with an unborn HEAD, and a Repo over it.
func NewRigEmptyRepo(t testing.TB) (dir string, repo *Repo) {
	t.Helper()
	dir = t.TempDir()
	gitkit.MustRun(t, dir, "git", "init", "-b", "main")
	return dir, New(dir)
}

// NewRigRepo returns the directory of a new repository on main whose one commit adds seed.txt, holding "seed".
func NewRigRepo(t testing.TB) string {
	t.Helper()
	dir, _ := NewRigEmptyRepo(t)
	RigCommit(t, dir, "seed.txt", "seed")
	return dir
}

// NewRigRepoHandle returns a repository as NewRigRepo builds it, with a Repo over it.
func NewRigRepoHandle(t testing.TB) (dir string, repo *Repo) {
	t.Helper()
	dir = NewRigRepo(t)
	return dir, New(dir)
}

// NewBareRemote creates a bare repository on main at dir/remote.git and returns its path.
func NewBareRemote(t testing.TB, dir string) string {
	t.Helper()
	bare := filepath.Join(dir, "remote.git")
	if err := os.Mkdir(bare, 0o755); err != nil {
		t.Fatalf("mkdir bare remote: %v", err)
	}
	gitkit.MustRun(t, bare, "git", "init", "--bare", "-b", "main")
	return bare
}

// NewRepoWithRemote creates a repository on main at dir/name with bareRemote as "origin" and no upstream tracking.
func NewRepoWithRemote(t testing.TB, dir, name, bareRemote string) (path string, repo *Repo) {
	t.Helper()
	path = filepath.Join(dir, name)
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", name, err)
	}
	gitkit.MustRun(t, path, "git", "init", "-b", "main")
	gitkit.MustRun(t, path, "git", "remote", "add", "origin", bareRemote)
	return path, New(path)
}

// CloneFromBare clones bareRemote, which must have history on main, into dir/name with main tracked.
func CloneFromBare(t testing.TB, dir, name, bareRemote string) (path string, repo *Repo) {
	t.Helper()
	path = filepath.Join(dir, name)
	gitkit.MustRun(t, dir, "git", "clone", "-b", "main", bareRemote, path)
	return path, New(path)
}

// NewRigRemote returns a new bare remote and a clone of it whose main has one commit, published and tracked.
func NewRigRemote(t testing.TB) (remote, clone string) {
	t.Helper()
	remote = NewBareRemote(t, t.TempDir())
	clone, _ = NewRepoWithRemote(t, t.TempDir(), "clone", remote)
	RigCommit(t, clone, "seed.txt", "seed")
	gitkit.MustRun(t, clone, "git", "push", "-u", "origin", "main")
	return remote, clone
}

// RigClone returns the directory of a new clone of remote with main checked out and tracked.
func RigClone(t testing.TB, remote string) string {
	t.Helper()
	dir, _ := CloneFromBare(t, t.TempDir(), "clone", remote)
	return dir
}

// NewPublishedClone returns a `git clone` of a bare remote whose main has one commit, with the remote's path.
func NewPublishedClone(t testing.TB) (clone, bareRemote string) {
	t.Helper()
	bareRemote, _ = NewRigRemote(t)
	return RigClone(t, bareRemote), bareRemote
}

// NewFeatureClone returns a published clone checked out on a new branch "feature" with one unpushed commit.
// It also returns the remote's path and that commit.
func NewFeatureClone(t testing.TB) (clone, origin, commit string) {
	t.Helper()
	clone, origin = NewPublishedClone(t)
	gitkit.Git(t, clone, "checkout", "-b", "feature")
	return clone, origin, RigCommit(t, clone, "feature.txt", "feature")
}

// NewPushedMainClone returns a clone whose main is pushed to a fresh bare remote, with main checked out.
// container holds both, for the files a test puts beside them.
func NewPushedMainClone(t testing.TB) (container, bareRemote, clonePath string, repo *Repo) {
	t.Helper()
	container = t.TempDir()
	bareRemote = NewBareRemote(t, container)
	clonePath, repo = NewRepoWithRemote(t, container, "cloneA", bareRemote)
	RigCommit(t, clonePath, "a.txt", "from A")
	if err := repo.Push(RefNamespace{}); err != nil {
		t.Fatalf("Push() (establish main) error = %v; want nil", err)
	}
	return container, bareRemote, clonePath, repo
}

// hookLogPlaceholder marks where the hook log's path goes in the refusing hook script.
const hookLogPlaceholder = "@HOOK_LOG@"

// procReceiveRefuseScript is the script installed as git's proc-receive hook.
// It appends one line to the hook log for each push, and it refuses every command with a remote "cannot lock ref".
// It speaks the pkt-line protocol with dd, because git holds the hook's stdin open until the answer is written.
const procReceiveRefuseScript = `#!/bin/sh
echo run >> '` + hookLogPlaceholder + `'
read_packet() {
	length=$(dd bs=1 count=4 2>/dev/null)
	if [ "$length" = "0000" ]; then
		packet=
		return 1
	fi
	packet=$(dd bs=1 count=$((0x$length - 4)) 2>/dev/null)
	return 0
}
write_packet() {
	printf '%04x%s\n' $((${#1} + 5)) "$1"
}
while read_packet; do :; done
write_packet "version=1"
printf '0000'
refs=
while read_packet; do
	set -- $packet
	refs="$refs $3"
done
for ref in $refs; do
	write_packet "ng $ref cannot lock ref '$ref': reference is busy"
done
printf '0000'
`

// NewRefusingRemoteClone returns a clone whose bare origin refuses every pushed ref under refusedRefs.
// The origin's proc-receive hook refuses each command with a remote "cannot lock ref".
// The origin's main already holds one commit, pushed before the refusals start.
// It also returns the path of the hook log, which gains one line per push.
func NewRefusingRemoteClone(t testing.TB, refusedRefs string) (clonePath, hookLog string) {
	t.Helper()
	container := t.TempDir()
	bare := NewBareRemote(t, container)
	clonePath = filepath.Join(container, "clone")
	gitkit.MustRun(t, container, "git", "clone", bare, clonePath)
	RigCommit(t, clonePath, "first.txt", "first")
	gitkit.Git(t, clonePath, "push", "origin", "HEAD:main")

	hookLog = filepath.Join(container, "hook.log")
	hook := filepath.Join(bare, "hooks", "proc-receive")
	script := strings.ReplaceAll(procReceiveRefuseScript, hookLogPlaceholder, filepath.ToSlash(hookLog))
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatalf("write proc-receive hook: %v", err)
	}
	gitkit.Git(t, bare, "config", "receive.procReceiveRefs", refusedRefs)
	return clonePath, hookLog
}

// commonDirProbeRef is the ref that NewLinkedParityFixture writes from the main worktree.
// The common-dir step reads it back through the linked worktree.
// Any ref in the common directory shows the shared-common-dir read, so its name carries no significance.
const commonDirProbeRef = "refs/gitrepo-test/common-dir-probe"

// linkedParityFixture holds the paths and fixed SHAs that NewLinkedParityFixture builds.
// The fixture has a bare remote; its main worktree's common dir carries commonDirProbeRef at sharedSHA.
// Its linked worktree is on branch "feature", whose upstream another clone advances past its tip.
// Production runs only in linked worktrees,
// so the parity reads run against one rather than against a standalone `git init` repository.
type linkedParityFixture struct {
	mainDir string
	// linkedDir is the worktree's real path, never the junction.
	linkedDir string
	// sharedSHA is the commit before main and feature diverge, in the history of both worktrees.
	sharedSHA string
	// linkedSHA is the linked worktree's own HEAD commit on branch "feature".
	// It is strictly ahead of sharedSHA, and after the fixture's final fetch it is strictly behind its upstream.
	linkedSHA string
}

// NewLinkedParityFixture builds the linked-worktree fixture that the parity checks run against:
// the main worktree has one commit, pushed to a bare remote with tracking;
// a linked worktree on branch "feature" has its own commit, also pushed with tracking;
// then a second clone advances "feature" on the remote,
// and the linked worktree fetches it without merging.
// Its own branch therefore never gains a commit the upstream lacks.
// That gives the "strictly behind" state that HasUnpushed must report.
func NewLinkedParityFixture(t testing.TB) *linkedParityFixture {
	t.Helper()
	container := t.TempDir()
	bare := NewBareRemote(t, container)
	mainDir, _ := NewRepoWithRemote(t, container, "main", bare)
	sharedSHA := RigCommit(t, mainDir, "base.txt", "base")
	gitkit.MustRun(t, mainDir, "git", "update-ref", commonDirProbeRef, sharedSHA)
	gitkit.MustRun(t, mainDir, "git", "push", "-u", "origin", "main")

	linkedDir := filepath.Join(container, "linked")
	gitkit.MustRun(t, mainDir, "git", "worktree", "add", "-b", "feature", linkedDir)
	linkedSHA := RigCommit(t, linkedDir, "feature-only.txt", "feature advances")
	gitkit.MustRun(t, linkedDir, "git", "push", "-u", "origin", "feature")

	otherClone := filepath.Join(container, "other-clone")
	gitkit.MustRun(t, container, "git", "clone", "-b", "feature", bare, otherClone)
	RigCommit(t, otherClone, "elsewhere.txt", "elsewhere advances")
	gitkit.MustRun(t, otherClone, "git", "push")
	gitkit.MustRun(t, linkedDir, "git", "fetch", "origin")

	return &linkedParityFixture{
		mainDir:   mainDir,
		linkedDir: linkedDir,
		sharedSHA: sharedSHA,
		linkedSHA: linkedSHA,
	}
}

// RigCommit writes content to the file rel of the repository at dir, commits that file alone and returns the commit.
func RigCommit(t testing.TB, dir, rel, content string) string {
	t.Helper()
	return gitkit.CommitFile(t, dir, rel, content, "write "+rel)
}

// RigRefSHA returns the commit that ref names in the repository at dir, bare or not, or "" when there is no such ref.
func RigRefSHA(t testing.TB, dir, ref string) string {
	t.Helper()
	args := []string{"rev-parse", "--verify", "--quiet", ref}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		args = append([]string{"--git-dir=."}, args...)
	}
	stdout, _ := gitkit.GitWithEnv(t, dir, nil, args...)
	return strings.TrimSpace(stdout)
}
