// broadrig_test.go is the shared rig of the engine's broad tests:
// a fresh hub and pair, a verb parked on a lock its test holds,
// and the reads and assertions over refs, worktrees, junctions, files and mutation kinds.

package fabricengine_test

import (
	"errors"
	"os"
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
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// newBroadHub returns a fresh two-repository hub at the "." anchor, holding no pair.
func newBroadHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
}

// addBroadPair adds slug to h and pushes both of its branches.
// It returns the location of the pair's code worktree and the pair's code branch.
func addBroadPair(t *testing.T, h *hubforge.Hub, slug string) (*lymcwd.Location, string) {
	t.Helper()
	added := hubforge.AddPair(t, h, slug)
	l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", h.PairCodeWorktree(slug), err)
	}
	return l, added.Branch
}

// commitFile commits content at the slash-separated path rel of the checkout at dir and returns the new HEAD.
func commitFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	return gitkit.CommitFile(t, dir, rel, content, "commit "+rel)
}

// headBranch returns the branch the checkout at dir is on.
func headBranch(t *testing.T, dir string) string {
	t.Helper()
	return gitkit.CurrentBranch(t, dir)
}

// refAt returns the commit ref names in the repository at repo, peeling a tag, or "" when ref names nothing.
func refAt(t *testing.T, repo, ref string) string {
	t.Helper()
	out, err := gitexec.Run([]string{"rev-parse", "--verify", "--quiet", ref + "^{commit}"}, repo)
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) && gitErr.ExitCode == 1 {
		return ""
	}
	if err != nil {
		t.Fatalf("read %s in %s: %v", ref, repo, err)
	}
	return strings.TrimSpace(out)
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

// parkOnHeldLock runs verb on a goroutine while the test holds the lock at lockPath.
// It returns once the lock-wait test hook shows verb waiting on that lock.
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
