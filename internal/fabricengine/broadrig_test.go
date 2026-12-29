// broadrig_test.go is the shared rig of the engine's broad tests: test hubs, parked verbs, reads and assertions.
// It holds the package's registered hub templates, for each start hub beyond the closed shape set,
// and the trace directories of a counting run, which counts the git processes each verb call starts.

package fabricengine_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
)

// countingRunRootEnv names the variable that turns a run of the broad tests into a counting run.
// Its value is the absolute directory the per-call trace directories are made under.
// Run a counting run with -parallel 1, because each call's trace directory is set process-wide.
// Each traced verb call writes git's trace2 event files to <root>/<test name>/<call number>-<verb>,
// and a detached child the call starts inherits that directory.
// The trace records gitkit.FixtureGitEnv, which a fixture's git processes carry,
// so the counting run can leave them out.
const countingRunRootEnv = "FABRICENGINE_TRACE2_ROOT"

// Git's trace2 variables: the event target, and the variables each event file records.
const (
	trace2EventEnv   = "GIT_TRACE2_EVENT"
	trace2EnvVarsEnv = "GIT_TRACE2_ENV_VARS"
)

// traceCalls counts the verb calls each test has traced, keyed by the test's name.
var (
	traceCallsMu sync.Mutex
	traceCalls   = map[string]int{}
)

// traced makes one verb call of the test t, named verb, and returns what it returns.
// In a counting run it points git's trace2 events at a fresh directory for the length of the call alone.
func traced[R any](t *testing.T, verb string, call func() (R, error)) (R, error) {
	t.Helper()
	root := os.Getenv(countingRunRootEnv)
	if root == "" {
		return call()
	}
	traceCallsMu.Lock()
	traceCalls[t.Name()]++
	number := traceCalls[t.Name()]
	traceCallsMu.Unlock()
	dir := filepath.Join(root, filepath.FromSlash(t.Name()), fmt.Sprintf("%03d-%s", number, verb))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		var zero R
		return zero, fmt.Errorf("make the trace directory of %s: %w", verb, err)
	}
	defer setEnvForCall(t, trace2EventEnv, dir)()
	defer setEnvForCall(t, trace2EnvVarsEnv, gitkit.FixtureGitEnv)()
	return call()
}

// tracedErr makes one verb call of the test t, named verb, that returns only an error, and returns that error.
// In a counting run it points git's trace2 events at a fresh directory for the length of the call alone.
func tracedErr(t *testing.T, verb string, call func() error) error {
	t.Helper()
	_, err := traced(t, verb, func() (struct{}, error) { return struct{}{}, call() })
	return err
}

// setEnvForCall sets the process variable key to value and returns the function that puts back its value before.
// Unlike t.Setenv, it may be called from a parallel test;
// a counting run runs one test at a time, so no other test sees the value.
func setEnvForCall(t *testing.T, key, value string) (restore func()) {
	t.Helper()
	previous, had := os.LookupEnv(key)
	if err := os.Setenv(key, value); err != nil {
		t.Fatalf("set %s: %v", key, err)
	}
	return func() {
		if had {
			_ = os.Setenv(key, previous)
			return
		}
		_ = os.Unsetenv(key)
	}
}

// copyBroadShape returns a copy of the template of shape, which is one of the closed shape set, that t owns.
func copyBroadShape(t testing.TB, shape hubforge.Shape) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyHub(t, shape)
}

// copyBroadRegistered returns a copy of the template of registration that t owns.
func copyBroadRegistered(t testing.TB, registration *hubforge.Registration) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyRegistered(t, registration)
}

// newBroadHub returns a fresh two-repository hub at the "." anchor, holding no pair.
func newBroadHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return copyBroadShape(t, hubforge.Shape{Anchor: "."})
}

// newBroadPairHub returns a fresh two-repository hub at the "." anchor, holding the pair hubforge.TemplatePairSlug.
func newBroadPairHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return copyBroadShape(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
}

// oneRepositoryHub is a one-repository hub at the "." anchor, holding no pair.
var oneRepositoryHub = &hubforge.Registration{
	Key:  "fabricengine-one-repository",
	Base: hubforge.Shape{Anchor: ".", OneRepository: true},
}

// newBroadOneRepoHub returns a fresh one-repository hub, holding no pair.
func newBroadOneRepoHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return copyBroadRegistered(t, oneRepositoryHub)
}

// syncPairHub is a hub holding the pair hubforge.TemplatePairSlug, whose two branches track their origin branches.
var syncPairHub = &hubforge.Registration{
	Key:  "fabricengine-sync-pair",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		tb.Helper()
		_, branch := pairLocationAndBranch(tb, h, hubforge.TemplatePairSlug)
		syncGit(tb, h.PairCodeWorktree(hubforge.TemplatePairSlug), "branch", "--set-upstream-to=origin/"+branch)
		syncGit(tb, h.PairRecordsSibling(hubforge.TemplatePairSlug), "branch", "--set-upstream-to=origin/"+fabriclayout.RecordsBranchName(branch))
	},
}

// takeoverRunHub is a hub whose pair hubforge.TemplatePairSlug holds a run record on its records branch.
// The prime's records branch holds the same record, and both records branches are pushed.
var takeoverRunHub = &hubforge.Registration{
	Key:  "fabricengine-takeover-run",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		tb.Helper()
		slug := hubforge.TemplatePairSlug
		statusRel, err := fabricengine.TreeStatusRelForTest(slug)
		if err != nil {
			tb.Fatalf("TreeStatusRelForTest(%q) error = %v", slug, err)
		}
		_, branch := pairLocationAndBranch(tb, h, slug)
		const record = `{"kept":"as is"}`
		commitFile(tb, h.PairRecordsSibling(slug), statusRel, record)
		gitkit.Git(tb, h.PairRecordsSibling(slug), "push", "origin", fabriclayout.RecordsBranchName(branch))
		commitFile(tb, h.PrimeRecords(), statusRel, record)
		gitkit.Git(tb, h.PrimeRecords(), "push", "origin", headBranch(tb, h.PrimeRecords()))
	},
}

// prefixedPairSlug is the slug of the pair of prefixedPairHub.
// Its name is part of what the tests that copy that hub assert, through the branches of a colleague.
const prefixedPairSlug = "remove-checked-out"

// prefixedPairBranchPrefix is the branch prefix of the topology prefixedPairHub's pair was added through.
const prefixedPairBranchPrefix = "me/"

// prefixedPairHub is a hub holding the pair prefixedPairSlug, added on a branch under prefixedPairBranchPrefix.
var prefixedPairHub = &hubforge.Registration{
	Key:  "fabricengine-prefixed-pair",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		tb.Helper()
		h.Topology = fabricengine.NewTopology(fabricengine.Config{BranchPrefix: prefixedPairBranchPrefix})
		addBroadPairWith(tb, h, prefixedPairSlug, fabricengine.AddOptions{})
	},
}

// newBroadPrefixedPairHub returns a fresh hub holding the pair prefixedPairSlug.
// Its topology adds pairs under the branch prefix that pair was added with.
func newBroadPrefixedPairHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	h := copyBroadRegistered(t, prefixedPairHub)
	h.Topology = fabricengine.NewTopology(fabricengine.Config{BranchPrefix: prefixedPairBranchPrefix})
	return h
}

// pairLocation returns the location of the code worktree of slug in h.
func pairLocation(t testing.TB, h *hubforge.Hub, slug string) *lymcwd.Location {
	t.Helper()
	l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", h.PairCodeWorktree(slug), err)
	}
	return l
}

// pairLocationAndBranch returns the location of the code worktree of slug in h and the branch that worktree is on.
func pairLocationAndBranch(t testing.TB, h *hubforge.Hub, slug string) (*lymcwd.Location, string) {
	t.Helper()
	return pairLocation(t, h, slug), headBranch(t, h.PairCodeWorktree(slug))
}

// addBroadPair adds slug to h and pushes both of its branches.
// It returns the location of the pair's code worktree and the pair's code branch.
func addBroadPair(t testing.TB, h *hubforge.Hub, slug string) (*lymcwd.Location, string) {
	t.Helper()
	return addBroadPairWith(t, h, slug, fabricengine.AddOptions{})
}

// addBroadPairWith adds slug to h with the options opts and pushes both of its branches.
// It returns the location of the pair's code worktree and the pair's code branch.
func addBroadPairWith(t testing.TB, h *hubforge.Hub, slug string, opts fabricengine.AddOptions) (*lymcwd.Location, string) {
	t.Helper()
	added := hubforge.AddPairWith(t, h, slug, opts)
	return pairLocation(t, h, slug), added.Branch
}

// addBroadMergeTask adds the pair beam and, forked from it, the pair of the task merging the beam's parent.
// It returns the task's slug.
func addBroadMergeTask(t *testing.T, h *hubforge.Hub, beam string) string {
	t.Helper()
	addBroadPairWith(t, h, beam, fabricengine.AddOptions{Beam: true})
	task := beam + "-merge-in"
	addBroadPairWith(t, h, task, fabricengine.AddOptions{Parent: beam})
	return task
}

// commitFile commits content at the slash-separated path rel of the checkout at dir and returns the new HEAD.
func commitFile(t testing.TB, dir, rel, content string) string {
	t.Helper()
	return gitkit.CommitFile(t, dir, rel, content, "commit "+rel)
}

// commitOnBranch commits content at filename on branch of the checkout at dir, then switches back.
// It creates branch off the current checkout when it does not exist yet.
func commitOnBranch(t *testing.T, dir, branch, filename, content, msg string) {
	t.Helper()
	current := gitkit.CurrentBranch(t, dir)
	if gitkit.BranchExists(t, dir, branch) {
		gitkit.MustRun(t, dir, "git", "checkout", "-q", branch)
	} else {
		gitkit.MustRun(t, dir, "git", "checkout", "-q", "-b", branch)
	}
	gitkit.CommitFile(t, dir, filename, content, msg)
	gitkit.MustRun(t, dir, "git", "checkout", "-q", current)
}

// setupConflictingDivergence commits filename on the current branch of the checkout at dir.
// It then gives filename different content on branch and on the current branch.
// Merging branch into the current branch then conflicts on filename.
func setupConflictingDivergence(t *testing.T, dir, branch, filename string) {
	t.Helper()
	gitkit.CommitFile(t, dir, filename, "seed content\n", "seed "+filename)
	commitOnBranch(t, dir, branch, filename, "branch content\n", "diverge "+filename+" on "+branch)
	gitkit.CommitFile(t, dir, filename, "current content\n", "diverge "+filename+" on current")
}

// removedPair returns a fresh hub from which the pair hubforge.TemplatePairSlug was removed.
func removedPair(t *testing.T) *hubforge.Hub {
	t.Helper()
	h := newBroadPairHub(t)
	if _, err := h.Topology.Remove(h.Location, hubforge.TemplatePairSlug, false, false, ""); err != nil {
		t.Fatalf("setup Remove(%q): %v", hubforge.TemplatePairSlug, err)
	}
	return h
}

// pushCommitToOrigin adds one commit to branch of the bare repository bare through a clone of its own.
// Origin's branch then moves past any local copy.
func pushCommitToOrigin(t *testing.T, bare, branch string) {
	t.Helper()
	clone := t.TempDir()
	mustGit(clone, "clone", "--quiet", bare, ".")
	mustGit(clone, "checkout", "--quiet", branch)
	gitkit.CommitFile(t, clone, "leftover.txt", "leftover\n", "leftover work")
	mustGit(clone, "push", "--quiet", "origin", branch)
}

// mustGit runs git with args in dir and panics when it fails.
// The process carries the fixture marker, so a counting run leaves it out of a verb's figure.
func mustGit(dir string, args ...string) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitkit.FixtureGitEnv+"=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		panic("git " + strings.Join(args, " ") + ": " + err.Error() + "; " + string(output))
	}
}

// tagDatedCommit commits the tree treeish names, dated date, on no branch of the repository at dir.
// It tags the commit as tag and returns it.
func tagDatedCommit(t *testing.T, dir, tag, date, treeish string) string {
	t.Helper()
	cmd := exec.Command("git", "commit-tree", "-m", "dated "+tag, treeish)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitkit.FixtureGitEnv+"=1", "GIT_COMMITTER_DATE="+date, "GIT_AUTHOR_DATE="+date)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git commit-tree in %s: %v", dir, err)
	}
	commit := strings.TrimSpace(string(out))
	mustGit(dir, "tag", tag, commit)
	return commit
}

// commitTwin commits, in the repository at dir, a commit holding the tree, message, author and dates of twinned.
// It sits on parent, or is a root when parent is empty, and it moves no ref.
func commitTwin(t *testing.T, dir, twinned, parent string) string {
	t.Helper()
	fields := strings.Split(syncGit(t, dir, "log", "-1", "--format=%T%n%an%n%ae%n%at%n%cn%n%ce%n%ct", twinned), "\n")
	args := []string{"commit-tree", "-m", syncGit(t, dir, "log", "-1", "--format=%B", twinned), fields[0]}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitkit.FixtureGitEnv+"=1",
		"GIT_AUTHOR_NAME="+fields[1], "GIT_AUTHOR_EMAIL="+fields[2], "GIT_AUTHOR_DATE="+fields[3]+" +0000",
		"GIT_COMMITTER_NAME="+fields[4], "GIT_COMMITTER_EMAIL="+fields[5], "GIT_COMMITTER_DATE="+fields[6]+" +0000")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git commit-tree of the twin of %s in %s: %v", twinned, dir, err)
	}
	return strings.TrimSpace(string(out))
}

// requireReachableObjectsReadable fails t unless git finds every object a ref of the repository at dir reaches.
func requireReachableObjectsReadable(t *testing.T, dir string) {
	t.Helper()
	if _, err := gitexec.Run([]string{"fsck", "--connectivity-only", "--no-progress", "--no-dangling"}, dir); err != nil {
		t.Errorf("git fsck in %s: %v; want every reachable object readable", dir, err)
	}
}

// mustRecordsRepoRoot returns the path of the records store's prime worktree of l.
func mustRecordsRepoRoot(t *testing.T, l *lymcwd.Location) string {
	t.Helper()
	root, err := fabricengine.RecordsRepoRoot(l)
	if err != nil {
		t.Fatalf("RecordsRepoRoot: %v", err)
	}
	return root
}

// mustBreakOrigin points the origin remote of the repository at repoRoot at a path that does not exist,
// so a push against it fails locally.
func mustBreakOrigin(t *testing.T, repoRoot string) {
	t.Helper()
	gitkit.MustRun(t, repoRoot, "git", "remote", "set-url", "origin", filepath.Join(t.TempDir(), "no-such-remote.git"))
}

// archiveTagsAt lists the archive tags of the repository at repoRoot.
func archiveTagsAt(t *testing.T, repoRoot string) []string {
	t.Helper()
	out, err := gitexec.Run(gitArgsFor(repoRoot, []string{"tag", "--list", "archive/*"}), repoRoot)
	if err != nil {
		t.Fatalf("list archive tags in %s: %v", repoRoot, err)
	}
	return strings.Fields(out)
}

// wantArchiveTag returns the archive tag name a teardown derives for slug and its records tip.
func wantArchiveTag(slug, tip string) string {
	return "archive/" + slug + "/" + tip[:12]
}

// writeUntracked writes content to the slash-separated path rel of the checkout at dir, without staging it.
func writeUntracked(t *testing.T, dir, rel, content string) {
	t.Helper()
	filekit.Write(t, filepath.Join(dir, filepath.FromSlash(rel)), content)
}

// escapeRelName returns a junction name that, joined onto a pair's worktree and anchorRel, walks out of the hub.
func escapeRelName(anchorRel, name string) string {
	depth := 1
	if anchorRel != "." {
		depth += len(strings.Split(anchorRel, "/"))
	}
	return strings.Repeat("../", depth) + name
}

// requireHead fails the test unless the checkout at dir is on branch, or detached when branch is empty.
func requireHead(t *testing.T, dir, branch string) {
	t.Helper()
	got := gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD")
	if branch == "" {
		branch = "HEAD"
	}
	if got != branch {
		t.Errorf("HEAD of %s = %s; want %s", dir, got, branch)
	}
}

// markDetach writes the detach marker of l naming branch.
func markDetach(t *testing.T, l *lymcwd.Location, branch string) {
	t.Helper()
	if err := fabricengine.WriteDetachMarker(l, branch); err != nil {
		t.Fatalf("WriteDetachMarker() = %v; want nil", err)
	}
}

// requireMarker fails the test unless the detach marker of l stands when stands is true, and is gone otherwise.
func requireMarker(t *testing.T, l *lymcwd.Location, stands bool) {
	t.Helper()
	if _, got, err := fabricengine.ReadDetachMarker(l); err != nil || got != stands {
		t.Errorf("ReadDetachMarker() stands = %v, %v; want %v, nil", got, err, stands)
	}
}

// findPruneEntryByWeftPath returns the prune entry of the records worktree at weftPath, failing the test when none is.
func findPruneEntryByWeftPath(t *testing.T, entries []fabriclayout.PruneEntry, weftPath string) *fabriclayout.PruneEntry {
	t.Helper()
	for i := range entries {
		if filepath.Clean(entries[i].RecordsWorktree) == filepath.Clean(weftPath) {
			return &entries[i]
		}
	}
	t.Fatalf("Prune: no entry for weft path %s", weftPath)
	return nil
}

// findCleanupEntry returns the cleanup entry of branch, failing the test when none is.
func findCleanupEntry(t *testing.T, entries []fabriclayout.CleanupBranchEntry, branch string) *fabriclayout.CleanupBranchEntry {
	t.Helper()
	for i := range entries {
		if entries[i].Branch == branch {
			return &entries[i]
		}
	}
	t.Fatalf("Cleanup: no entry for branch %q; entries=%+v", branch, entries)
	return nil
}

// headBranch returns the branch the checkout at dir is on, read in process.
func headBranch(t testing.TB, dir string) string {
	t.Helper()
	branch, err := gitrepo.New(dir).CurrentBranch()
	if err != nil {
		t.Fatalf("read the branch of %s: %v", dir, err)
	}
	return branch
}

// repoAt returns a handle on the repository at dir, bare or a checkout.
func repoAt(dir string) *gitrepo.Repo {
	if len(gitArgsFor(dir, nil)) > 0 {
		return gitrepo.NewBare(dir)
	}
	return gitrepo.New(dir)
}

// gitArgsFor returns args prefixed with the explicit git-dir option when dir is a bare repository.
// Under safe.bareRepository=explicit git refuses a bare repository the call does not name.
// A checkout has a .git entry; a bare repository has none and holds HEAD at its top.
func gitArgsFor(dir string, args []string) []string {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return args
	}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		return args
	}
	return append([]string{"--git-dir=."}, args...)
}

// refAt returns the commit ref names in the repository at repo, peeling a tag, or "" when ref names nothing.
func refAt(t *testing.T, repo, ref string) string {
	t.Helper()
	handle := repoAt(repo)
	// Only a plain ref name can be looked up as a ref: a revision such as a parent of one holds a character no ref name may.
	if strings.HasPrefix(ref, "refs/") && !strings.ContainsAny(ref, "~^:") {
		if _, err := handle.RefSHA(ref); errors.Is(err, gitrepo.ErrRefNotFound) {
			return ""
		}
	}
	sha, err := handle.VerifyCommit(ref)
	if err == nil {
		return sha
	}
	// rev-parse --quiet exits 1 for a revision that names nothing, and otherwise for a repository it cannot read.
	_, quietErr := gitexec.Run(gitArgsFor(repo, []string{"rev-parse", "--verify", "--quiet", ref + "^{commit}"}), repo)
	var gitErr *gitexec.GitError
	if !errors.As(quietErr, &gitErr) || gitErr.ExitCode != 1 {
		t.Fatalf("read %s in %s: %v", ref, repo, err)
	}
	return ""
}

// requireStands fails the test unless path stands on disk when stands is true, and is gone when it is false.
func requireStands(t *testing.T, path string, stands bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("Lstat(%s): %v", path, err)
	}
	if got := err == nil; got != stands {
		t.Errorf("%s stands = %v; want %v", path, got, stands)
	}
}

// requireJunction fails the test unless link is a link that resolves to the directory target.
func requireJunction(t *testing.T, link, target string) {
	t.Helper()
	isLink, err := fslink.IsLink(link)
	if err != nil || !isLink {
		t.Fatalf("IsLink(%s) = %v, %v; want a link", link, isLink, err)
	}
	resolved, err := fslink.PointsTo(link)
	if err != nil {
		t.Fatalf("PointsTo(%s): %v", link, err)
	}
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", target, err)
	}
	if resolved != want {
		t.Errorf("%s resolves to %s; want %s", link, resolved, want)
	}
}

// requireMutations fails the test unless got holds an entry of each wanted kind and target, in any order.
// A wanted entry with no target matches every entry of its kind.
func requireMutations(t *testing.T, verb string, got fabriclayout.Mutations, want ...fabriclayout.Mutation) {
	t.Helper()
	entries := got.Entries()
	for _, wanted := range want {
		matches := func(entry fabriclayout.Mutation) bool {
			return entry.Kind == wanted.Kind && (wanted.Target == "" || entry.Target == wanted.Target)
		}
		if !slices.ContainsFunc(entries, matches) {
			t.Errorf("%s mutations = %v; want an entry of kind %s with target %q", verb, entries, wanted.Kind, wanted.Target)
		}
	}
}

// requireNoRecordsChange fails the test unless f's diff since the code commit warpSHA lists no records path.
// The diff must have found a records commit to start from.
func requireNoRecordsChange(t *testing.T, f *fabricengine.Fabric, warpSHA string) {
	t.Helper()
	res, err := traced(t, "Diff", func() (fabriclayout.DiffResult, error) { return f.Diff(warpSHA) })
	if err != nil || res.NoWeftCorrespondence {
		t.Errorf("Diff(%s) = %+v, %v; want a diff with a records commit to start from", warpSHA, res, err)
	}
	for _, entry := range res.Entries {
		if entry.Side == fabriclayout.SideWeft {
			t.Errorf("Diff(%s) lists the records path %s; want none, since no records commit followed", warpSHA, entry.Path)
		}
	}
}

// holdParentLock takes the parent lock of branch in h as the run slug, owned by the live process pid.
// The record names no start time, so it stands for as long as pid runs.
// It returns the release.
func holdParentLock(t *testing.T, h *hubforge.Hub, branch, slug string, pid int) (release func()) {
	t.Helper()
	locks := &parentlock.Store{Dir: parentlock.Dir(h.BoardDir())}
	owner := parentlock.Owner{Slug: slug, RunID: "holder", PID: pid}
	if attempt, err := locks.TryAcquire(branch, owner); err != nil || !attempt.Granted {
		t.Fatalf("TryAcquire(%s) = %+v, %v; want the lock granted", branch, attempt, err)
	}
	return func() {
		t.Helper()
		if released, err := locks.Release(branch, owner); err != nil || !released {
			t.Errorf("Release(%s) = %v, %v; want the lock still held until here", branch, released, err)
		}
	}
}

// parkOnHeldLock runs verb on a goroutine while the test holds the lock at lockPath.
// It returns once verb is waiting on that lock.
// It fails the test when verb returns first.
// The returned function releases the lock through release, then returns verb's error once verb has run on.
// A test that fails before calling it has the lock released and verb ended at its cleanup.
func parkOnHeldLock(t *testing.T, lockPath string, release func() error, verb func() error) (releaseAndWait func() error) {
	t.Helper()
	releaseOnce := sync.OnceValue(release)
	waiting := fabricengine.AwaitLockWaitForTest(t, lockPath)
	var verbErr error
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		verbErr = verb()
	}()
	t.Cleanup(func() {
		_ = releaseOnce()
		<-finished
	})

	select {
	case <-waiting:
	case <-finished:
		t.Fatalf("the verb returned (error = %v) before it waited on the held lock %s", verbErr, lockPath)
	case <-time.After(time.Minute):
		// The deadline only bounds a failing test.
		t.Fatalf("the verb never waited on the held lock %s", lockPath)
	}
	return func() error {
		t.Helper()
		if err := releaseOnce(); err != nil {
			t.Fatalf("release the lock %s: %v", lockPath, err)
		}
		<-finished
		return verbErr
	}
}
