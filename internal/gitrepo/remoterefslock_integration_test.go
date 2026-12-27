// remoterefslock_integration_test.go drives the calls that wait on a repository's remote-refs lock.
// Fetches, pulls and tag writes wait for the lock whole.
// Pushes transfer outside it and write their tracking ref under it.

package gitrepo_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// remoteRefsHeldWindow is how long a call must stay blocked behind a held remote-refs lock to count as waiting on it.
// A call that ignored the lock finishes a local git operation well inside it;
// a blocked call can never fail the check, so the window only bounds how fast a missing lock is caught.
const remoteRefsHeldWindow = 500 * time.Millisecond

// originLandedWithin is how long the push transfers may take to show on the bare remote while the lock is held.
const originLandedWithin = 30 * time.Second

// namedCall is a remote call and the name a failure gives it.
type namedCall struct {
	name string
	run  func() error
}

// callResult is what a named call returned.
type callResult struct {
	name string
	err  error
}

// heldCalls are calls started while the remote-refs lock is held.
type heldCalls struct {
	release func() error
	// released is set once release has been called, which may happen only once.
	released bool
	results  chan callResult
	count    int
}

// startUnderHeldLock takes the remote-refs lock through holder and then starts every call at once.
func startUnderHeldLock(t *testing.T, holder *gitrepo.Repo, calls []namedCall) *heldCalls {
	t.Helper()

	release, err := holder.HoldRemoteRefs()
	if err != nil {
		t.Fatalf("HoldRemoteRefs() error = %v", err)
	}
	held := &heldCalls{release: release, results: make(chan callResult, len(calls)), count: len(calls)}
	t.Cleanup(func() {
		if !held.released {
			_ = held.release()
		}
	})
	for _, call := range calls {
		go func() { held.results <- callResult{call.name, call.run()} }()
	}
	return held
}

// requireAllWaiting fails the test when a call returns while the lock is held.
func (h *heldCalls) requireAllWaiting(t *testing.T) {
	t.Helper()

	select {
	case result := <-h.results:
		t.Fatalf("%s returned error %v while the remote-refs lock was held; want it to wait", result.name, result.err)
	case <-time.After(remoteRefsHeldWindow):
	}
}

// releaseAndWait releases the lock and reports every call that then fails.
func (h *heldCalls) releaseAndWait(t *testing.T) {
	t.Helper()

	h.released = true
	if err := h.release(); err != nil {
		t.Fatalf("release() error = %v", err)
	}
	requireAllSucceed(t, h.results, h.count)
}

// requireAllSucceed receives count results and reports each error among them.
func requireAllSucceed(t *testing.T, results <-chan callResult, count int) {
	t.Helper()

	for range count {
		if result := <-results; result.err != nil {
			t.Errorf("%s error = %v; want nil", result.name, result.err)
		}
	}
}

// awaitLanded waits until the loose branch refs of the bare remote are at want.
// It fails the test when a call returns first.
// An empty commit in want stands for an absent branch.
func (h *heldCalls) awaitLanded(t *testing.T, bareRemote string, want map[string]string) {
	t.Helper()

	deadline := time.Now().Add(originLandedWithin)
	for branch, commit := range want {
		for {
			ref, err := os.ReadFile(filepath.Join(bareRemote, "refs", "heads", branch))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("read origin's %s: %v", branch, err)
			}
			if strings.TrimSpace(string(ref)) == commit {
				break
			}
			select {
			case result := <-h.results:
				t.Fatalf("%s returned error %v while the remote-refs lock was held; want it to wait", result.name, result.err)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("origin's %s = %q while the remote-refs lock was held; want the transfer of %q to run outside the lock", branch, ref, commit)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

func TestRemoteRefsLock(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The steps run the remote calls of one clone and its linked worktree, which share one lock.
	// Each step starts from what the one before left.
	clone, bareRemote := publishedClone(t)
	repo := gitrepo.New(clone)
	base := requireCurrentSHA(t, repo)
	fresh := newBranch(t, clone, "fresh")
	linkedDir := filepath.Join(t.TempDir(), "linked")
	gitkit.Git(t, clone, "worktree", "add", linkedDir, "fresh")
	linked := gitrepo.New(linkedDir)
	identity := gitrepo.RefNamespace{}

	fetches := startUnderHeldLock(t, linked, []namedCall{
		{"Fetch()", repo.Fetch},
		{"FetchWithArgs()", func() error { _, err := repo.FetchWithArgs("origin"); return err }},
		{"Pull()", repo.Pull},
		{"CreateTag() on the git dir", func() error { return gitrepo.New(filepath.Join(clone, ".git")).CreateTag("held-light", base) }},
		{"CreateAnnotatedTag()", func() error { return repo.CreateAnnotatedTag("held-annotated", base, "held") }},
	})
	fetches.requireAllWaiting(t)
	fetches.releaseAndWait(t)

	ahead := newBranch(t, clone, "ahead")
	gitkit.Git(t, clone, "push", "origin", "ahead:moved", "main:doomed", "main:doomed-leased")
	trackingRefs := func() string { return gitkit.Git(t, clone, "for-each-ref", "refs/remotes/origin") }
	trackingBefore := trackingRefs()
	pushes := startUnderHeldLock(t, repo, []namedCall{
		{"PushRebaseFree()", func() error { return linked.PushRebaseFree(identity) }},
		{"PushBranch()", func() error { return repo.PushBranch("origin", "ahead", identity) }},
		{"UpdateRemoteBranchLeased()", func() error { return repo.UpdateRemoteBranchLeased("origin", "moved", base, ahead, identity) }},
		{"DeleteRemoteBranchLeased()", func() error { return repo.DeleteRemoteBranchLeased("origin", "doomed-leased", base, identity) }},
		{"DeleteRemoteBranch()", func() error {
			deleted, err := repo.DeleteRemoteBranch("origin", "doomed", identity)
			if err == nil && !deleted {
				return errors.New("the present branch was reported absent")
			}
			return err
		}},
	})
	pushes.awaitLanded(t, bareRemote, map[string]string{"fresh": fresh, "ahead": ahead, "moved": base, "doomed": "", "doomed-leased": ""})
	pushes.requireAllWaiting(t)
	if got := trackingRefs(); got != trackingBefore {
		t.Errorf("tracking refs while the lock was held = %q; want them unchanged at %q", got, trackingBefore)
	}
	if got := upstreamRef(t, linkedDir); got != "" {
		t.Errorf("upstream of the first push while the lock was held = %q; want none", got)
	}

	// Git's own push moves ahead's tracking ref with no regard to the lock.
	// It stands for a fetch that read origin after PushBranch's transfer and wrote the ref before its record.
	later := gitkit.Git(t, clone, "commit-tree", "HEAD^{tree}", "-p", ahead, "-m", "later")
	gitkit.Git(t, clone, "push", "origin", later+":refs/heads/ahead")
	pushes.releaseAndWait(t)
	for branch, want := range map[string]string{"fresh": fresh, "ahead": later, "moved": base, "doomed": "", "doomed-leased": ""} {
		if got := branchSHA(t, clone, "refs/remotes/origin/"+branch); got != want {
			t.Errorf("tracking ref origin/%s after the release = %q; want %q", branch, got, want)
		}
	}
	if got := upstreamRef(t, linkedDir); got != "origin/fresh" {
		t.Errorf("upstream after the first push = %q; want origin/fresh", got)
	}

	fetchAndPushAtOnce(t, clone, bareRemote, later)
}

// fetchAndPushAtOnce moves origin's main to moved, a commit origin holds, and then fetches and pushes from many handles.
// Without the lock, git fails the loser of two writes with "incorrect old value provided" or "cannot lock ref".
func fetchAndPushAtOnce(t *testing.T, clone, bareRemote, moved string) {
	t.Helper()

	gitkit.Git(t, bareRemote, "--git-dir=.", "update-ref", "refs/heads/main", moved)
	const writers = 4
	results := make(chan callResult, 2*writers)
	tips := map[string]string{}
	for _, branch := range []string{"writer-1", "writer-2", "writer-3", "writer-4"} {
		tips[branch] = newBranch(t, clone, branch)
	}
	for branch := range tips {
		go func() { results <- callResult{"a concurrent Fetch()", gitrepo.New(clone).Fetch()} }()
		go func() {
			results <- callResult{"a concurrent PushBranch()", gitrepo.New(clone).PushBranch("origin", branch, gitrepo.RefNamespace{})}
		}()
	}
	requireAllSucceed(t, results, 2*writers)
	tips["main"] = moved
	for branch, want := range tips {
		if got := branchSHA(t, clone, "refs/remotes/origin/"+branch); got != want {
			t.Errorf("tracking ref origin/%s after concurrent fetches and pushes = %q; want %q", branch, got, want)
		}
	}
}
