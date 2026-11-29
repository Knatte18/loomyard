// cleanupremote_integration_test.go covers Cleanup's remote branch deletion under --remote.
// The tests cover a bare-slug orphan, the idempotent never-pushed path and the non-fatal remote failure.
// They also cover the once-per-verb no-origin pre-check across apply and remote.
//
// Every hub here is built through hubforge.CopyHub.
// The hub's RecordsBare field is its private weft bare remote.
// A test pushes an orphan branch to it and then asserts the ref is gone.
//
// Package fabricengine_test; assertions go through the exported API.
// The package shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// mustCreateOrphanWeftBranch creates branch in the weft repo at weftRoot, pointed at HEAD.
// It leaves no worktree checkout.
// Cleanup treats such a branch as an orphan candidate only with the "-weft" suffix that `WeftWarpSlug` requires.
func mustCreateOrphanWeftBranch(t *testing.T, weftRoot, branch string) {
	t.Helper()
	gitkit.MustRun(t, weftRoot, "git", "branch", branch, "HEAD")
}

// mustPushBranch pushes branch from repoRoot to its configured origin remote.
func mustPushBranch(t *testing.T, repoRoot, branch string) {
	t.Helper()
	gitkit.MustRun(t, repoRoot, "git", "push", "origin", branch)
}

// mustBreakOrigin points repoRoot's origin remote at a filesystem path that does not exist.
// A push against it fails locally, with no network involved.
func mustBreakOrigin(t *testing.T, repoRoot string) {
	t.Helper()
	gitkit.MustRun(t, repoRoot, "git", "remote", "set-url", "origin", filepath.Join(t.TempDir(), "no-such-remote.git"))
}

// mustRemoveOrigin removes repoRoot's origin remote entirely.
func mustRemoveOrigin(t *testing.T, repoRoot string) {
	t.Helper()
	gitkit.MustRun(t, repoRoot, "git", "remote", "remove", "origin")
}

// TestCleanup_PrefixSetOverBareSlugOrphan covers an orphan weft branch from before fabric.branch_prefix was set.
// The branch is read as its bare slug, so the sweep archives and deletes it under that slug.
//
//testtiming:keep the archive tag of a bare-slug orphan named under archive/<slug>/ after a branch prefix was set
func TestCleanup_PrefixSetOverBareSlugOrphan(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "cleanup-bare-before-prefix"
	branch := fabriclayout.RecordsBranchName(slug)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	weftRoot := mustRecordsRepoRoot(t, l)
	mustCreateOrphanWeftBranch(t, weftRoot, branch)
	mustPushBranch(t, weftRoot, branch)

	res, err := topologyWithPrefix(t, l, laterBranchPrefix).Cleanup(l, true, false, true)
	if err != nil {
		t.Fatalf("Cleanup(apply=true, remote=true) error = %v", err)
	}

	entry := findCleanupEntry(t, res.Entries, branch)
	if !entry.Deleted || !entry.RemoteDeleted || entry.Error != "" {
		t.Errorf("entry = %+v; want the bare-slug orphan deleted locally and on the remote with no error", entry)
	}
	if !strings.HasPrefix(entry.ArchiveTag, fabriclayout.ArchiveTagPrefix+slug+"/") {
		t.Errorf("entry.ArchiveTag = %q; want a tag under %q", entry.ArchiveTag, fabriclayout.ArchiveTagPrefix+slug+"/")
	}
}

// TestCleanup_NeverPushedOrphanIsIdempotentOnRemote covers an orphan branch that was never pushed.
// It deletes locally and reports no remote deletion or remote error.
// It records no KindRemoteBranchDeleted entry.
//
//testtiming:keep no remote_branch_deleted mutation record for a branch that was never on origin; coverage of its blocks by other tests does not show an assertion of this
func TestCleanup_NeverPushedOrphanIsIdempotentOnRemote(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const branch = "cleanup-never-pushed-weft"
	h := hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{})
	l := h.Location
	mustCreateOrphanWeftBranch(t, mustRecordsRepoRoot(t, l), branch)
	// The orphan is never pushed, but origin holds a code branch of its name.
	// A tip read that ignored the namespace would find it and delete it as the orphan's origin copy.
	codeTip := gitkit.RevParse(t, h.CodeBare, "refs/heads/main")
	gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/"+branch, codeTip)
	headsBefore := refLines(t, h.RecordsBare, "%(refname) %(objectname)", "refs/heads/", "refs/lym/heads/")

	res, err := h.Topology.Cleanup(l, true, false, true)
	if err != nil {
		t.Fatalf("Cleanup(apply=true, remote=true) error = %v", err)
	}

	entry := findCleanupEntry(t, res.Entries, branch)
	if !entry.Deleted {
		t.Errorf("entry.Deleted = false; want true")
	}
	if entry.RemoteDeleted {
		t.Errorf("entry.RemoteDeleted = true; want false — the ref was never on the remote")
	}
	if entry.RemoteError != "" {
		t.Errorf("entry.RemoteError = %q; want empty — an already-absent remote ref is idempotent success", entry.RemoteError)
	}
	for _, m := range res.Mutated().Entries() {
		if m.Kind == fabriclayout.KindRemoteBranchDeleted && m.Target == branch {
			t.Errorf("mutation record has a %s entry for %q; want none, since nothing was deleted on the remote", fabriclayout.KindRemoteBranchDeleted, branch)
		}
	}
	if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+branch); got != codeTip {
		t.Errorf("origin's code branch %s = %s; want it kept at %s", branch, got, codeTip)
	}
	if got := refLines(t, h.RecordsBare, "%(refname) %(objectname)", "refs/heads/", "refs/lym/heads/"); !slices.Equal(got, headsBefore) {
		t.Errorf("origin's branches = %v; want them as they were, %v", got, headsBefore)
	}
}

// TestCleanup_RemoteFailureIsNonFatal checks that a failed remote deletion returns a nil error.
// The local branch is still deleted, and RemoteError is populated.
// The test makes the bare origin refuse ref deletions.
// The archive tag push still succeeds ahead of the failing branch deletion, and no network is needed.
func TestCleanup_RemoteFailureIsNonFatal(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const branch = "cleanup-remote-fail-weft"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	weftRoot := mustRecordsRepoRoot(t, l)

	mustCreateOrphanWeftBranch(t, weftRoot, branch)
	mustPushBranch(t, weftRoot, branch)
	gitkit.MustRun(t, h.RecordsBare, "git", "config", "receive.denyDeletes", "true")

	topology := h.Topology
	res, err := topology.Cleanup(l, true, false, true)
	if err != nil {
		t.Fatalf("Cleanup(apply=true, remote=true) error = %v; want nil — a remote failure is non-fatal", err)
	}

	entry := findCleanupEntry(t, res.Entries, branch)
	if !entry.Deleted {
		t.Errorf("entry.Deleted = false; want true — the local deletion must still succeed")
	}
	if entry.RemoteError == "" {
		t.Errorf("entry.RemoteError is empty; want a reason naming the remote deletion failure")
	}
	if gitkit.BranchExists(t, weftRoot, branch) {
		t.Errorf("branch %q still exists locally after Cleanup(apply=true)", branch)
	}
}

// TestCleanup_NoOriginUnderApplyAndRemoteSkipsOnceReportsOnce covers a weft repo with no origin.
// Under apply and remote both true, every orphan weft branch is still deleted locally.
// RemoteSkippedReason is non-empty exactly once on the result, and no entry carries a RemoteError.
// The verb returns a nil error.
func TestCleanup_NoOriginUnderApplyAndRemoteSkipsOnceReportsOnce(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	weftRoot := mustRecordsRepoRoot(t, l)

	branches := []string{"cleanup-no-origin-one-weft", "cleanup-no-origin-two-weft"}
	for _, b := range branches {
		mustCreateOrphanWeftBranch(t, weftRoot, b)
	}
	mustRemoveOrigin(t, weftRoot)

	topology := h.Topology
	res, err := topology.Cleanup(l, true, false, true)
	if err != nil {
		t.Fatalf("Cleanup(apply=true, remote=true) error = %v", err)
	}

	if res.RemoteSkippedReason == "" {
		t.Errorf("RemoteSkippedReason is empty; want a reason naming the missing origin remote")
	}

	for _, b := range branches {
		entry := findCleanupEntry(t, res.Entries, b)
		if !entry.Deleted {
			t.Errorf("entry for %q: Deleted = false; want true — the local sweep must still run", b)
		}
		if entry.RemoteError != "" {
			t.Errorf("entry for %q: RemoteError = %q; want empty — the reason lives on the verb-level field, not here", b, entry.RemoteError)
		}
		if gitkit.BranchExists(t, weftRoot, b) {
			t.Errorf("branch %q still exists locally after Cleanup(apply=true)", b)
		}
	}
}
