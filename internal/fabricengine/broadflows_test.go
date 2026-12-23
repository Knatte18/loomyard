// broadflows_test.go drives the engine's pair verbs end to end on real hubs:
// The flows are add with its rollback and its hook, and remove with its archive and remote teardown.
// The others are checkout and detach, and prune and cleanup.
// Each asserts through refs, worktrees, junctions, files, the verbs' errors and the mutation kinds they record.

package fabricengine_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAdd_WiresAPairAndRollsBackAFailedOne drives Add on a fresh hub and on a hub whose removed pair origin still holds.
// The fresh add makes both worktrees and branches, wires the _lym junction and records each step.
// It also installs the post-checkout hook in lym's own git hooks directory.
// The second add adopts the pair's code branch from origin, whose tree holds a real _lym directory, so wiring fails.
// The rollback removes both worktrees and the adopted local branch.
// It leaves origin's branch and the archive tags as they were.
// An add over a named origin branch tracks that branch at origin's tip and forks records of the hub's own.
// No push of that pair reaches origin, and one over a branch origin lacks is refused with nothing made.
func TestAdd_WiresAPairAndRollsBackAFailedOne(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("WiresThePairAndInstallsLymsHook", func(t *testing.T) {
		const slug = "add-wired"
		h := newBroadHub(t)
		l := h.Location

		res, err := traced(t, "Add", func() (fabriclayout.AddResult, error) {
			return h.Topology.Add(l, slug, fabricengine.AddOptions{})
		})
		if err != nil {
			t.Fatalf("Add(%s) error = %v", slug, err)
		}

		requireStands(t, h.PairCodeWorktree(slug), true)
		requireStands(t, h.PairRecordsSibling(slug), true)
		recordsBranch := fabriclayout.RecordsBranchName(res.Branch)
		if refAt(t, l.WorktreePath(), "refs/heads/"+res.Branch) == "" || refAt(t, mustRecordsRepoRoot(t, l), "refs/heads/"+recordsBranch) == "" {
			t.Errorf("after Add, want both %s and %s made", res.Branch, recordsBranch)
		}
		requireJunction(t, fabricengine.CodeLymLink(l, slug), fabricengine.WeftLymDirFor(l, slug))
		requireMutations(t, "Add", res.Mutations,
			fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeCreated, Target: slug},
			fabriclayout.Mutation{Kind: fabriclayout.KindBranchCreated, Target: res.Branch},
			fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeCreated, Target: slug + "-weft"},
			fabriclayout.Mutation{Kind: fabriclayout.KindBranchCreated, Target: recordsBranch},
			fabriclayout.Mutation{Kind: fabriclayout.KindLinkCreated, Target: slug + "/" + lymdirs.LymDirName},
			fabriclayout.Mutation{Kind: fabriclayout.KindCommitCreated, Target: slug + "-weft"},
		)

		hooksDir, err := gitexec.HooksDir()
		if err != nil {
			t.Fatalf("HooksDir() = %v; want nil", err)
		}
		hook := filepath.Join(hooksDir, "post-checkout")
		content, err := os.ReadFile(hook)
		if err != nil {
			t.Fatalf("read the post-checkout hook in lym's hooks directory: %v", err)
		}
		info, err := os.Stat(hook)
		if err != nil {
			t.Fatalf("stat %s: %v", hook, err)
		}
		if string(content) != fabricengine.PostCheckoutScriptForTest || info.Mode().Perm()&0o111 == 0 {
			t.Errorf("%s holds %q with mode %04o; want fabric's executable hook", hook, content, info.Mode().Perm())
		}
	})

	t.Run("RollsBackAFailedAddOfAPairOriginHolds", func(t *testing.T) {
		const slug = hubforge.TemplatePairSlug
		h := removedPair(t)
		l := h.Location
		recordsRoot := mustRecordsRepoRoot(t, l)
		// A records branch on origin past its archive tag makes the pair live, so Add adopts both branches from origin.
		pushCommitToOrigin(t, h.RecordsBare, fabriclayout.RecordsBranchName(slug))
		clone := t.TempDir()
		mustGit(clone, "clone", "--quiet", h.CodeBare, ".")
		mustGit(clone, "checkout", "--quiet", slug)
		originTip := commitFile(t, clone, lymdirs.LymDirName+"/blocker.txt", "a tracked file where the junction goes\n")
		mustGit(clone, "push", "--quiet", "origin", slug)
		tagsBefore := [][]string{archiveTagsAt(t, recordsRoot), archiveTagsAt(t, h.RecordsBare)}

		res, err := traced(t, "Add", func() (fabriclayout.AddResult, error) {
			return h.Topology.Add(l, slug, fabricengine.AddOptions{})
		})
		if err == nil {
			t.Fatalf("Add(%s) error = nil; want the junction wiring refused over the tracked %s directory", slug, lymdirs.LymDirName)
		}

		requireMutations(t, "Add", res.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeCreated, Target: slug})
		requireStands(t, h.PairCodeWorktree(slug), false)
		requireStands(t, h.PairRecordsSibling(slug), false)
		if got := refAt(t, l.WorktreePath(), "refs/heads/"+slug); got != "" {
			t.Errorf("local code branch %s = %s after the rollback; want the adopted copy deleted", slug, got)
		}
		if got := refAt(t, h.CodeBare, "refs/heads/"+slug); got != originTip {
			t.Errorf("origin code branch %s = %s after the rollback; want it unchanged at %s", slug, got, originTip)
		}
		tagsAfter := [][]string{archiveTagsAt(t, recordsRoot), archiveTagsAt(t, h.RecordsBare)}
		if !slices.EqualFunc(tagsAfter, tagsBefore, slices.Equal) {
			t.Errorf("archive tags (local, origin) = %v after the rollback; want them as they were, %v", tagsAfter, tagsBefore)
		}
	})

	t.Run("MakesThePairOverANamedOriginBranch", func(t *testing.T) {
		const slug, branch = "add-origin-branch", "feature/review-me"
		h := newBroadHub(t)
		l := h.Location
		// The branch carries a commit HEAD lacks, as another author's branch does.
		clone := t.TempDir()
		mustGit(clone, "clone", "--quiet", h.CodeBare, ".")
		mustGit(clone, "checkout", "--quiet", "-b", branch)
		originTip := commitFile(t, clone, "review.txt", "the change under review\n")
		mustGit(clone, "push", "--quiet", "origin", branch)
		// The author runs the same tooling, so origin also holds records under the branch's name.
		recordsBranch := fabriclayout.RecordsBranchName(branch)
		mustGit(h.PrimeRecords(), "push", "--quiet", "origin", fabriclayout.RecordsBranchName("main")+":refs/heads/"+recordsBranch)
		pushCommitToOrigin(t, h.RecordsBare, recordsBranch)
		authorsRecords := refAt(t, h.RecordsBare, "refs/heads/"+recordsBranch)

		if _, err := h.Topology.Add(l, "add-origin-missing", fabricengine.AddOptions{OriginBranch: "feature/absent"}); !errors.As(err, new(*fabricengine.ErrOriginBranchMissing)) {
			t.Errorf("Add over an absent origin branch error = %v; want *ErrOriginBranchMissing", err)
		}
		requireStands(t, h.PairCodeWorktree("add-origin-missing"), false)

		// A re-made review pair whose records are not on this machine never adopts the author's from origin.
		// The refusal names the named branch's records, though the slug is another name than the branch's.
		var notLive *fabricengine.ErrNotLive
		if _, err := h.Topology.Add(l, "colleague", fabricengine.AddOptions{AdoptLocal: true, AdoptOnly: true, OriginBranch: branch}); !errors.As(err, &notLive) || !notLive.Records || notLive.Branch != recordsBranch {
			t.Errorf("adopt-only Add over an origin branch with no local records error = %v; want *ErrNotLive of %s", err, recordsBranch)
		}
		requireStands(t, h.PairCodeWorktree("colleague"), false)

		res, err := h.Topology.Add(l, slug, fabricengine.AddOptions{OriginBranch: branch})
		if err != nil {
			t.Fatalf("Add(%s) over origin branch %s error = %v", slug, branch, err)
		}
		if res.Branch != branch {
			t.Errorf("Add result branch = %q; want %q", res.Branch, branch)
		}
		if got := refAt(t, l.WorktreePath(), "refs/heads/"+branch); got != originTip {
			t.Errorf("local %s = %s; want origin's tip %s", branch, got, originTip)
		}
		upstream, err := gitexec.Run([]string{"rev-parse", "--abbrev-ref", branch + "@{upstream}"}, l.WorktreePath())
		if got := strings.TrimSpace(upstream); err != nil || got != "origin/"+branch {
			t.Errorf("upstream of %s = %q, %v; want origin/%s", branch, got, err, branch)
		}
		if _, err := gitexec.Run([]string{"merge-base", "--is-ancestor", authorsRecords, "HEAD"}, h.PairRecordsSibling(slug)); err == nil {
			t.Errorf("the pair's records descend from the author's %s; want them forked from the hub's own", authorsRecords)
		}
		if review, err := fabricengine.IsReviewPair(l.HubPath, slug); err != nil || !review {
			t.Errorf("IsReviewPair(%s) = %v, %v; want true", slug, review, err)
		}

		pair := h.PairCodeWorktree(slug)
		commitFile(t, pair, "note.txt", "a reviewer's note\n")
		pairLocation, err := lymcwd.ResolveWorktree(pair)
		if err != nil {
			t.Fatalf("ResolveWorktree(%s) error = %v", pair, err)
		}
		if err := fabricengine.FetchDefaultBranch(context.Background(), l); err != nil {
			t.Errorf("FetchDefaultBranch() error = %v; want nil", err)
		}
		defaultRef, err := fabricengine.OriginDefaultRef(pairLocation)
		if want := refAt(t, h.CodeBare, "HEAD"); err != nil || refAt(t, pair, defaultRef) != want {
			t.Errorf("OriginDefaultRef() = %q, %v; want a ref at origin's default tip %s", defaultRef, err, want)
		}
		if _, err := fabricengine.PushPairAnchored(pairLocation, fabricengine.SyncOptions{}, fabriclayout.PairPush{}); err != nil {
			t.Errorf("PushPairAnchored over the review pair error = %v; want nothing pushed and no error", err)
		}
		if _, err := fabricengine.CoalescePushBothAt(pair, h.PairRecordsSibling(slug), fabricengine.SyncOptions{}); err != nil {
			t.Errorf("CoalescePushBothAt over the review pair error = %v; want nothing pushed and no error", err)
		}
		if ahead, err := fabricengine.RunCommitsAhead(pairLocation); err != nil || ahead {
			t.Errorf("RunCommitsAhead of the review pair = %v, %v; want false, since no push of it starts", ahead, err)
		}
		if onOrigin, err := fabricengine.TipsOnOrigin(pairLocation); err != nil || !onOrigin {
			t.Errorf("TipsOnOrigin of the review pair = %v, %v; want true, since none of its commits is owed", onOrigin, err)
		}
		if got := refAt(t, h.RecordsBare, "refs/heads/"+recordsBranch); got != authorsRecords {
			t.Errorf("origin's records branch of %s = %s after the pushes; want the author's %s", branch, got, authorsRecords)
		}
		if got := refAt(t, h.CodeBare, "refs/heads/"+branch); got != originTip {
			t.Errorf("origin %s = %s after the pushes; want it unchanged at %s", branch, got, originTip)
		}
		for _, tt := range []struct {
			branch string
			want   bool
		}{{branch, true}, {"feature/absent", false}} {
			if got, err := fabricengine.CodeBranchOnOrigin(l, tt.branch); err != nil || got != tt.want {
				t.Errorf("CodeBranchOnOrigin(%s) = %v, %v; want %v", tt.branch, got, err, tt.want)
			}
		}
	})
}

// TestRemove_ArchivesTheRecordsTipAndTearsThePairDown drives Remove over a pushed pair.
// With remote set, the worktrees and branches go and the records tip is kept under an archive tag on origin.
// The remote steps then delete origin's records branch.
// Its housekeeping runs under another pair's live session.
// It deletes the local archive tags past retention that origin holds, and keeps a younger one and one origin lacks.
// It repacks with every reachable object still readable.
// Read with origin's, the records store's archive tags then list the dropped tag and one only origin holds.
// Each is dated by its commit, and the read writes no local tag.
// With origin unreachable, the local teardown still runs and the tip stays under a local archive tag.
// Remove then fails with ErrArchiveFailed.
// A discard of a removed pair's unlanded task branch archives its tip on origin and deletes the branch on both sides.
// The removal before it keeps that unlanded branch and reports why.
// A removal that discards the task branch does the archive and both deletes itself, for a branch already on origin.
// A pair a checkout left on a colleague's branch loses the slug's own branches on both sides.
// The colleague's branch stays on origin.
// That holds too for a colleague's branch ending in "/" and the slug, with the slug's own branches only on origin.
// A records worktree holding a directory without owner write is removed whole.
// So is a records directory that git deregistered and failed to delete, with no git run inside it.
// A merge task whose unlanded merge changes no file keeps its branch on origin, also once the beam's pair is gone.
func TestRemove_ArchivesTheRecordsTipAndTearsThePairDown(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	for _, beamGone := range []bool{false, true} {
		h := newBroadHub(t)
		l := h.Location
		const beam = "beam"
		task := addBroadMergeTask(t, h, beam)
		_, branch := pairLocationAndBranch(t, h, task)
		// An empty commit is history the beam lacks and no file change.
		gitkit.Git(t, h.PairCodeWorktree(task), "commit", "--quiet", "--allow-empty", "-m", "history alone")
		gitkit.Git(t, h.PairCodeWorktree(task), "push", "--quiet", "origin", branch)
		taskHead := refAt(t, h.PairCodeWorktree(task), "HEAD")
		if beamGone {
			// The unlanded commit keeps the beam's local branch, which the task's delete is compared with.
			commitFile(t, h.PairCodeWorktree(beam), "beam.txt", "beam\n")
			if _, err := h.Topology.Remove(l, beam, false, false, ""); err != nil {
				t.Fatalf("Remove(%s) error = %v", beam, err)
			}
		}

		if _, err := h.Topology.Remove(l, task, false, true, ""); err != nil {
			t.Fatalf("Remove(%s) error = %v", task, err)
		}

		if got := refAt(t, h.CodeBare, "refs/heads/"+branch); got != taskHead {
			t.Errorf("origin's %s = %q after Remove with the beam gone %v; want the merge task's head %s kept", branch, got, beamGone, taskHead)
		}
	}

	t.Run("WithRemote", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newBroadPairHub(t)
		l := h.Location
		_, branch := pairLocationAndBranch(t, h, slug)
		recordsBranch := fabriclayout.RecordsBranchName(branch)
		recordsTip := commitFile(t, h.PairRecordsSibling(slug), "_lym/record.txt", "run record\n")
		recordsRoot := mustRecordsRepoRoot(t, l)
		const expiredPushed, expiredUnpushed = "archive/expired-pushed/1", "archive/expired-unpushed/1"
		expiredPushedTip := tagDatedCommit(t, recordsRoot, expiredPushed, "2020-01-01T00:00:00Z", "HEAD^{tree}")
		expiredUnpushedTip := tagDatedCommit(t, recordsRoot, expiredUnpushed, "2020-01-02T00:00:00Z", "HEAD^{tree}")
		mustGit(recordsRoot, "push", "--quiet", "origin", "refs/tags/"+expiredPushed)
		h.Topology.SetInFlightProbe(func(string) ([]string, error) { return []string{"other-pair"}, nil })

		res, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
			return h.Topology.Remove(l, slug, false, true, "")
		})
		if err != nil {
			t.Fatalf("Remove(%s) error = %v", slug, err)
		}

		for _, tt := range []struct{ repo, tag, want string }{
			{recordsRoot, expiredPushed, ""},
			{h.RecordsBare, expiredPushed, expiredPushedTip},
			{recordsRoot, expiredUnpushed, expiredUnpushedTip},
			{recordsRoot, wantArchiveTag(slug, recordsTip), recordsTip},
		} {
			if got := refAt(t, tt.repo, "refs/tags/"+tt.tag); got != tt.want {
				t.Errorf("archive tag %s in %s = %q after Remove's housekeeping; want %q", tt.tag, tt.repo, got, tt.want)
			}
		}
		midx, err := gitexec.Run([]string{"rev-parse", "--path-format=absolute", "--git-path", "objects/pack/multi-pack-index"}, recordsRoot)
		if err != nil {
			t.Fatalf("locate the multi-pack index of %s: %v", recordsRoot, err)
		}
		requireStands(t, strings.TrimSpace(midx), true)
		requireReachableObjectsReadable(t, recordsRoot)
		requireReachableObjectsReadable(t, l.WorktreePath())

		const originOnly = "archive/origin-only/1"
		originOnlyTip := tagDatedCommit(t, h.RecordsBare, originOnly, "2020-01-03T00:00:00Z", recordsTip+"^{tree}")
		listed, err := fabricengine.RecordsArchiveTags(recordsRoot, "expired-pushed", "origin-only")
		if err != nil {
			t.Fatalf("RecordsArchiveTags(%s) error = %v", recordsRoot, err)
		}
		wantListed := []struct{ name, commit, date string }{
			{expiredPushed, expiredPushedTip, "2020-01-01T00:00:00Z"},
			{originOnly, originOnlyTip, "2020-01-03T00:00:00Z"},
		}
		if len(listed) != len(wantListed) {
			t.Fatalf("RecordsArchiveTags(%s) = %+v; want %d tags", recordsRoot, listed, len(wantListed))
		}
		for i, want := range wantListed {
			got := listed[i]
			if got.Name != want.name || got.Commit != want.commit || got.Committed.UTC().Format(time.RFC3339) != want.date {
				t.Errorf("RecordsArchiveTags(%s)[%d] = %+v; want %s at %s dated %s", recordsRoot, i, got, want.name, want.commit, want.date)
			}
		}
		if got := refAt(t, recordsRoot, "refs/tags/"+originOnly); got != "" {
			t.Errorf("archive tag %s in %s = %q after RecordsArchiveTags; want no local tag", originOnly, recordsRoot, got)
		}

		requireStands(t, h.PairCodeWorktree(slug), false)
		requireStands(t, h.PairRecordsSibling(slug), false)
		for _, gone := range []struct{ repo, ref string }{
			{l.WorktreePath(), "refs/heads/" + branch},
			{mustRecordsRepoRoot(t, l), "refs/heads/" + recordsBranch},
			{h.RecordsBare, "refs/heads/" + recordsBranch},
		} {
			if got := refAt(t, gone.repo, gone.ref); got != "" {
				t.Errorf("%s in %s = %s after Remove; want it deleted", gone.ref, gone.repo, got)
			}
		}
		tag := wantArchiveTag(slug, recordsTip)
		if got := refAt(t, h.RecordsBare, "refs/tags/"+tag); got != recordsTip {
			t.Errorf("origin's archive tag %s = %q; want the records tip %s", tag, got, recordsTip)
		}
		if !res.CodeBranchDeleted || !res.RemoteBranchDeleted {
			t.Errorf("Remove() CodeBranchDeleted = %v, RemoteBranchDeleted = %v; want both", res.CodeBranchDeleted, res.RemoteBranchDeleted)
		}
		requireMutations(t, "Remove", res.Mutations,
			fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeRemoved, Target: slug},
			fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeRemoved, Target: slug + "-weft"},
			fabriclayout.Mutation{Kind: fabriclayout.KindBranchDeleted, Target: branch},
		)
	})

	checkouts := []struct {
		name string
		// slug is the pair's slug; a colleague's branch named after it makes the slug's name part of the row.
		slug string
		// prefixed copies the hub whose pair sits on a branch under a prefix, with a topology of that prefix.
		prefixed  bool
		colleague string
		// ownOnlyOnOrigin deletes the slug's own branches locally before the removal, leaving origin's.
		ownOnlyOnOrigin bool
	}{
		{"AfterACheckoutOfAColleaguesBranch", hubforge.TemplatePairSlug, false, "knut/colleague-work", false},
		{"AfterACheckoutOfAColleaguesBranchNamedAfterTheSlug", prefixedPairSlug, true, "knut/" + prefixedPairSlug, false},
		{"AfterACheckoutOfAColleaguesBranchNamedAfterTheSlugWithTheOwnBranchesOnlyOnOrigin", prefixedPairSlug, true, "knut/" + prefixedPairSlug, true},
	}
	for _, tt := range checkouts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newBroadPairHub(t)
			if tt.prefixed {
				h = newBroadPrefixedPairHub(t)
			}
			l := h.Location
			checkedOut := tt.slug
			pair, own := pairLocationAndBranch(t, h, checkedOut)
			ownRecords := fabriclayout.RecordsBranchName(own)
			commitFile(t, h.PairRecordsSibling(checkedOut), "_lym/record.txt", "run record\n")
			mustGit(h.PairCodeWorktree(checkedOut), "branch", tt.colleague)
			mustGit(h.PairCodeWorktree(checkedOut), "push", "--quiet", "origin", tt.colleague)
			colleagueTip := refAt(t, h.CodeBare, "refs/heads/"+tt.colleague)
			if _, err := h.Topology.Checkout(pair, tt.colleague); err != nil {
				t.Fatalf("Checkout(%s) error = %v", tt.colleague, err)
			}
			if tt.ownOnlyOnOrigin {
				mustGit(l.WorktreePath(), "branch", "-D", own)
				mustGit(mustRecordsRepoRoot(t, l), "branch", "-D", ownRecords)
			}

			res, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
				return h.Topology.Remove(l, checkedOut, false, true, "")
			})
			if err != nil {
				t.Fatalf("Remove(%s) error = %v", checkedOut, err)
			}

			for _, gone := range []struct{ repo, ref string }{
				{l.WorktreePath(), "refs/heads/" + own},
				{mustRecordsRepoRoot(t, l), "refs/heads/" + ownRecords},
				{h.RecordsBare, "refs/heads/" + ownRecords},
				{h.CodeBare, "refs/heads/" + own},
			} {
				if got := refAt(t, gone.repo, gone.ref); got != "" {
					t.Errorf("%s in %s = %s after Remove; want it deleted", gone.ref, gone.repo, got)
				}
			}
			if got := refAt(t, h.CodeBare, "refs/heads/"+tt.colleague); got != colleagueTip {
				t.Errorf("origin %s = %q after Remove; want the colleague's branch kept at %s", tt.colleague, got, colleagueTip)
			}
			if res.OwnBranch != own {
				t.Errorf("Remove() OwnBranch = %q; want %q", res.OwnBranch, own)
			}
		})
	}

	t.Run("OriginUnreachable", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newBroadPairHub(t)
		l := h.Location
		_, branch := pairLocationAndBranch(t, h, slug)
		recordsRoot := mustRecordsRepoRoot(t, l)
		recordsTip := refAt(t, recordsRoot, "refs/heads/"+fabriclayout.RecordsBranchName(branch))
		mustBreakOrigin(t, recordsRoot)

		_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
			return h.Topology.Remove(l, slug, false, false, "")
		})
		if !errors.Is(err, fabricengine.ErrArchiveFailed) {
			t.Fatalf("Remove(%s) error = %v; want one wrapping ErrArchiveFailed", slug, err)
		}

		requireStands(t, h.PairCodeWorktree(slug), false)
		requireStands(t, h.PairRecordsSibling(slug), false)
		tag := wantArchiveTag(slug, recordsTip)
		if got := refAt(t, recordsRoot, "refs/tags/"+tag); got != recordsTip {
			t.Errorf("local archive tag %s = %q; want the records tip %s kept", tag, got, recordsTip)
		}
	})

	readOnlyTrees := []struct {
		name string
		// deregisterFirst runs a `git worktree remove` of the records worktree with its root read-only first.
		// git drops the registration and then fails on the directory, which stays with its .git file.
		deregisterFirst bool
	}{
		{"RemovesARecordsWorktreeHoldingAReadOnlyTree", false},
		{"FinishesARecordsDirectoryGitDeregisteredAndLeft", true},
	}
	for _, tt := range readOnlyTrees {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("directory mode bits bind neither Windows nor root")
			}
			const slug = hubforge.TemplatePairSlug
			h := newBroadPairHub(t)
			l := h.Location
			weft := h.PairRecordsSibling(slug)
			commitFile(t, weft, "scratch/cache/entry.txt", "a cached file\n")
			permkit.Chmod(t, filepath.Join(weft, "scratch", "cache"), 0o555)
			if tt.deregisterFirst {
				permkit.Chmod(t, weft, 0o555)
				deregister := exec.Command("git", "worktree", "remove", weft)
				deregister.Dir = mustRecordsRepoRoot(t, l)
				deregister.Env = append(os.Environ(), gitkit.FixtureGitEnv+"=1")
				if output, err := deregister.CombinedOutput(); err == nil {
					t.Fatalf("git worktree remove %s succeeded over a read-only root; want it to fail on the directory: %s", weft, output)
				}
				requireStands(t, weft, true)
			}

			if _, err := h.Topology.Remove(l, slug, false, false, ""); err != nil {
				t.Fatalf("Remove(%s) error = %v", slug, err)
			}

			requireStands(t, h.PairCodeWorktree(slug), false)
			requireStands(t, weft, false)
		})
	}

	t.Run("DiscardsAnUnlandedTaskBranchUnderAnArchiveTag", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newBroadPairHub(t)
		l := h.Location
		_, branch := pairLocationAndBranch(t, h, slug)
		localTip := commitFile(t, h.PairCodeWorktree(slug), "unlanded.txt", "work no parent holds\n")
		// With no in-flight probe the removal's housekeeping runs the full gc, which writes a commit graph.
		recordsRoot := mustRecordsRepoRoot(t, l)
		const expired = "archive/expired-pushed/1"
		tagDatedCommit(t, recordsRoot, expired, "2020-01-01T00:00:00Z", "HEAD^{tree}")
		mustGit(recordsRoot, "push", "--quiet", "origin", "refs/tags/"+expired)

		removed, err := h.Topology.Remove(l, slug, true, false, "")
		if err != nil {
			t.Fatalf("Remove(%s) error = %v", slug, err)
		}
		if got := refAt(t, recordsRoot, "refs/tags/"+expired); got != "" {
			t.Errorf("archive tag %s = %q after Remove's housekeeping; want it dropped", expired, got)
		}
		graph, err := gitexec.Run([]string{"rev-parse", "--path-format=absolute", "--git-path", "objects/info/commit-graph"}, recordsRoot)
		if err != nil {
			t.Fatalf("locate the commit graph of %s: %v", recordsRoot, err)
		}
		requireStands(t, strings.TrimSpace(graph), true)
		requireReachableObjectsReadable(t, recordsRoot)
		requireReachableObjectsReadable(t, l.WorktreePath())
		if got := refAt(t, l.WorktreePath(), "refs/heads/"+branch); got != localTip {
			t.Fatalf("local task branch %s = %s after Remove; want it kept at %s for the discard", branch, got, localTip)
		}
		if removed.CodeBranchKeptReason == "" {
			t.Errorf("Remove(%s) CodeBranchKeptReason is empty; want why the branch was kept", slug)
		}

		res, err := h.Topology.DiscardTaskBranch(l, slug, "")
		if err != nil {
			t.Fatalf("DiscardTaskBranch(%s) error = %v", slug, err)
		}

		tag := wantArchiveTag(slug, localTip)
		if !slices.Contains(res.ArchiveTags, tag) {
			t.Errorf("DiscardTaskBranch() ArchiveTags = %v; want %s among them", res.ArchiveTags, tag)
		}
		requireBroadTagOnOrigin(t, h.CodeBare, tag, localTip)
		for _, gone := range []struct{ repo, ref string }{
			{l.WorktreePath(), "refs/heads/" + branch},
			{h.CodeBare, "refs/heads/" + branch},
		} {
			if got := refAt(t, gone.repo, gone.ref); got != "" {
				t.Errorf("%s in %s = %s after the discard; want it deleted", gone.ref, gone.repo, got)
			}
		}
		if !res.LocalDeleted || !res.OriginDeleted {
			t.Errorf("DiscardTaskBranch() LocalDeleted = %v, OriginDeleted = %v; want both", res.LocalDeleted, res.OriginDeleted)
		}
	})

	// The remote steps run in process here, so the discard has run when the removal returns.
	t.Run("RemoveDiscardingTaskBranchArchivesAndDeletesTheUnlandedBranch", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newBroadPairHub(t)
		l := h.Location
		_, branch := pairLocationAndBranch(t, h, slug)
		tip := commitFile(t, h.PairCodeWorktree(slug), "unlanded.txt", "work no parent holds\n")
		mustGit(h.PairCodeWorktree(slug), "push", "--quiet", "origin", branch)

		if _, err := h.Topology.RemoveDiscardingTaskBranch(l, slug, false, ""); err != nil {
			t.Fatalf("RemoveDiscardingTaskBranch(%s) error = %v", slug, err)
		}

		requireBroadTagOnOrigin(t, h.CodeBare, wantArchiveTag(slug, tip), tip)
		for _, gone := range []struct{ repo, ref string }{
			{l.WorktreePath(), "refs/heads/" + branch},
			{h.CodeBare, "refs/heads/" + branch},
		} {
			if got := refAt(t, gone.repo, gone.ref); got != "" {
				t.Errorf("%s in %s = %s after RemoveDiscardingTaskBranch; want it deleted", gone.ref, gone.repo, got)
			}
		}
	})
}

// TestCheckoutAndDetach_SwitchAndRestoreTheCodeSide drives Checkout on a hub's prime and the detach verbs on a pair.
// Checkout switches both sides to the branch and its forked records branch, and keeps the _lym junction wired.
// A checkout that fails at junction wiring rolls both sides back and deletes the records branch it adopted from origin.
// A detach is refused over an untracked file and checks a commit out once the worktree is clean.
// A restore returns the worktree to the marked branch and removes the marker:
// a stale marker on a worktree on its branch is only removed.
// A marker naming no branch is an error naming the marker.
func TestCheckoutAndDetach_SwitchAndRestoreTheCodeSide(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newBroadHub(t)
	l := h.Location
	prime := l.WorktreePath()
	primeRecords := fabricengine.RecordsWorktree(l)
	weftLym := filepath.Join(primeRecords, l.AnchorRel, lymdirs.LymDirName)
	if err := fabricengine.WireJunctions(l, filepath.Base(prime), []string{lymdirs.LymDirName}); err != nil {
		t.Fatalf("WireJunctions() error = %v", err)
	}

	const switched = "checkout-switched"
	mustGit(prime, "branch", switched)
	res, err := traced(t, "Checkout", func() (fabriclayout.CheckoutResult, error) {
		return h.Topology.Checkout(l, switched)
	})
	if err != nil {
		t.Fatalf("Checkout(%s) error = %v", switched, err)
	}
	if code, records := headBranch(t, prime), headBranch(t, primeRecords); code != switched || records != fabriclayout.RecordsBranchName(switched) {
		t.Errorf("after Checkout(%s) the sides are on (%s, %s); want (%s, %s)", switched, code, records, switched, fabriclayout.RecordsBranchName(switched))
	}
	requireJunction(t, fabricengine.WarpLymLinkHere(l), weftLym)
	requireMutations(t, "Checkout", res.Mutations,
		fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeSwitched},
		fabriclayout.Mutation{Kind: fabriclayout.KindBranchCreated, Target: fabriclayout.RecordsBranchName(switched)},
	)

	// The target's records branch exists on origin alone, and a real _lym directory makes the junction wiring fail.
	const target = "checkout-from-origin"
	targetRecords := fabriclayout.RecordsBranchName(target)
	mustGit(prime, "branch", target)
	clone := t.TempDir()
	mustGit(clone, "clone", "--quiet", h.RecordsBare, ".")
	mustGit(clone, "checkout", "--quiet", "-b", targetRecords)
	originTip := commitFile(t, clone, "origin-marker.txt", "from origin\n")
	mustGit(clone, "push", "--quiet", "origin", targetRecords)
	warpLym := fabricengine.WarpLymLinkHere(l)
	if err := os.Remove(warpLym); err != nil {
		t.Fatalf("remove the _lym junction: %v", err)
	}
	if err := os.MkdirAll(warpLym, 0o755); err != nil {
		t.Fatalf("make a real _lym directory: %v", err)
	}

	failed, err := traced(t, "Checkout", func() (fabriclayout.CheckoutResult, error) {
		return h.Topology.Checkout(l, target)
	})
	if err == nil {
		t.Fatalf("Checkout(%s) error = nil; want the junction wiring refused", target)
	}
	if code, records := headBranch(t, prime), headBranch(t, primeRecords); code != switched || records != fabriclayout.RecordsBranchName(switched) {
		t.Errorf("after the failed Checkout the sides are on (%s, %s); want them back on (%s, %s)", code, records, switched, fabriclayout.RecordsBranchName(switched))
	}
	if got := refAt(t, mustRecordsRepoRoot(t, l), "refs/heads/"+targetRecords); got != "" {
		t.Errorf("local %s = %s after the rollback; want the copy adopted from origin deleted", targetRecords, got)
	}
	if got := refAt(t, h.RecordsBare, "refs/heads/"+targetRecords); got != originTip {
		t.Errorf("origin %s = %s after the rollback; want it unchanged at %s", targetRecords, got, originTip)
	}
	requireMutations(t, "Checkout", failed.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindBranchDeleted, Target: targetRecords})

	pair, branch := addBroadPair(t, h, "detach-pair")
	code := pair.WorktreePath()
	f, err := fabricengine.Open(pair)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	earlier := refAt(t, code, "HEAD")
	tip := commitFile(t, code, "work.txt", "work\n")
	writeUntracked(t, code, "stray.txt", "stray\n")
	detach := func(commit string) error {
		return tracedErr(t, "CheckoutDetached", func() error { return f.CheckoutDetached(commit) })
	}
	restore := func() (fabricengine.DetachState, error) {
		return traced(t, "RestoreDetached", func() (fabricengine.DetachState, error) { return fabricengine.RestoreDetached(pair) })
	}
	if err := detach(earlier); err == nil || !strings.Contains(err.Error(), "stray.txt") {
		t.Errorf("CheckoutDetached() over an untracked file = %v; want a refusal naming stray.txt", err)
	}
	requireHead(t, code, branch)
	if err := os.Remove(filepath.Join(code, "stray.txt")); err != nil {
		t.Fatalf("remove stray.txt: %v", err)
	}
	if err := detach(earlier); err != nil {
		t.Fatalf("CheckoutDetached() error = %v", err)
	}
	requireHead(t, code, "")
	markDetach(t, pair, branch)

	state, err := restore()
	if err != nil || !state.Restored || state.Commit != earlier {
		t.Errorf("RestoreDetached() = %+v, %v; want restored from %s", state, err, earlier)
	}
	requireHead(t, code, branch)
	if got := refAt(t, code, "HEAD"); got != tip {
		t.Errorf("HEAD after the restore = %s; want the branch tip %s", got, tip)
	}
	requireMarker(t, pair, false)

	markDetach(t, pair, branch)
	if state, err := restore(); err != nil || state.Restored {
		t.Errorf("RestoreDetached() on the branch = %+v, %v; want nothing restored", state, err)
	}
	requireMarker(t, pair, false)

	if err := detach("HEAD"); err != nil {
		t.Fatalf("CheckoutDetached(HEAD) error = %v", err)
	}
	markDetach(t, pair, "gone-branch")
	_, err = restore()
	if marker := fabricengine.DetachMarkerPath(pair); err == nil || !strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), "lym loom resume") {
		t.Errorf("RestoreDetached() under a marker naming no branch = %v; want an error naming %s and lym loom resume", err, marker)
	}
	requireHead(t, code, "")
}

// TestPruneAndCleanup_RemoveAStalePairThenArchiveItsOrphanBranch drives Prune and then Cleanup over a stale pair.
// The pair's code worktree was removed by hand.
// Prune protects the records worktree while it holds uncommitted work, until forced.
// It never removes a directory it does not own.
// The forced prune leaves the records branch, which Cleanup then reports;
// under apply, Cleanup archives it on origin and deletes it there and here.
// A review pair whose worktrees are gone is re-made from its local branches after origin deleted the reviewed one.
// Swept in turn, its records branch is set aside here, and origin's refs stay, the author's records branch included.
func TestPruneAndCleanup_RemoveAStalePairThenArchiveItsOrphanBranch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = hubforge.TemplatePairSlug
	h := newBroadPairHub(t)
	l := h.Location
	_, branch := pairLocationAndBranch(t, h, slug)
	recordsBranch := fabriclayout.RecordsBranchName(branch)
	recordsPath := h.PairRecordsSibling(slug)
	recordsTip := commitFile(t, recordsPath, "tracked.md", "committed\n")
	const uncommitted = "committed\nuncommitted work\n"
	writeFile(t, filepath.Join(recordsPath, "tracked.md"), uncommitted)
	if err := os.RemoveAll(h.PairCodeWorktree(slug)); err != nil {
		t.Fatalf("remove the code worktree by hand: %v", err)
	}
	userFile := filepath.Join(l.HubPath, "notes-weft", "precious.md")
	writeFile(t, userFile, "user notes\n")

	for _, run := range []struct {
		name         string
		apply, force bool
	}{
		{"DryRun", false, false},
		{"Apply", true, false},
		{"ApplyForced", true, true},
	} {
		res, err := traced(t, "Prune", func() (fabricengine.PruneResult, error) {
			return h.Topology.Prune(l, run.apply, run.force)
		})
		if err != nil {
			t.Fatalf("Prune(%s) error = %v", run.name, err)
		}
		entry := findPruneEntryByWeftPath(t, res.Entries, recordsPath)
		if user := findPruneEntryByWeftPath(t, res.Entries, filepath.Dir(userFile)); !user.Unowned || user.Removed {
			t.Errorf("Prune(%s) entry of the user's directory = %+v; want it Unowned and kept", run.name, *user)
		}
		requireStands(t, userFile, true)
		if run.force {
			if !entry.Removed {
				t.Errorf("Prune(%s) entry = %+v; want the records worktree removed", run.name, *entry)
			}
			requireStands(t, recordsPath, false)
			requireMutations(t, "Prune", res.Mutations,
				fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeRemoved, Target: slug + "-weft"},
				fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeRemoved, Target: slug},
			)
			continue
		}
		if !entry.Protected || entry.Removed || (run.apply && !strings.Contains(entry.Error, "--force")) {
			t.Errorf("Prune(%s) entry = %+v; want it protected and kept, an apply naming --force", run.name, *entry)
		}
		if got, err := os.ReadFile(filepath.Join(recordsPath, "tracked.md")); err != nil || string(got) != uncommitted {
			t.Errorf("tracked.md after Prune(%s) = %q, %v; want the uncommitted work kept", run.name, got, err)
		}
	}

	recordsRoot := mustRecordsRepoRoot(t, l)
	cleanup := func(apply bool) (fabricengine.CleanupResult, error) {
		return traced(t, "Cleanup", func() (fabricengine.CleanupResult, error) { return h.Topology.Cleanup(l, apply, false, true) })
	}
	dry, err := cleanup(false)
	if err != nil {
		t.Fatalf("Cleanup(dry run) error = %v", err)
	}
	if entry := findCleanupEntry(t, dry.Entries, recordsBranch); entry.Deleted || refAt(t, recordsRoot, "refs/heads/"+recordsBranch) != recordsTip {
		t.Errorf("Cleanup(dry run) entry = %+v; want the orphan reported and kept at %s", *entry, recordsTip)
	}

	applied, err := cleanup(true)
	if err != nil {
		t.Fatalf("Cleanup(apply) error = %v", err)
	}
	entry := findCleanupEntry(t, applied.Entries, recordsBranch)
	if !entry.Deleted || !entry.RemoteDeleted || entry.Error != "" {
		t.Errorf("Cleanup(apply) entry = %+v; want the orphan deleted here and on origin", *entry)
	}
	if got := refAt(t, h.RecordsBare, "refs/tags/"+entry.ArchiveTag); got != recordsTip {
		t.Errorf("origin's archive tag %q = %q; want the orphan's tip %s", entry.ArchiveTag, got, recordsTip)
	}
	for _, repo := range []string{recordsRoot, h.RecordsBare} {
		if got := refAt(t, repo, "refs/heads/"+recordsBranch); got != "" {
			t.Errorf("%s in %s = %s after Cleanup; want it deleted", recordsBranch, repo, got)
		}
	}
	requireMutations(t, "Cleanup", applied.Mutations,
		fabriclayout.Mutation{Kind: fabriclayout.KindBranchDeleted, Target: recordsBranch},
		fabriclayout.Mutation{Kind: fabriclayout.KindRemoteBranchDeleted, Target: recordsBranch},
	)

	const reviewSlug, reviewed = "review-orphan", "reviewed"
	authorsRecords := fabriclayout.RecordsBranchName(reviewed)
	mustGit(h.CodeBare, "update-ref", "refs/heads/"+reviewed, "HEAD")
	mustGit(h.PrimeRecords(), "push", "--quiet", "origin", fabriclayout.RecordsBranchName("main")+":refs/heads/"+authorsRecords)
	if _, err := h.Topology.Add(l, reviewSlug, fabricengine.AddOptions{OriginBranch: reviewed}); err != nil {
		t.Fatalf("Add over origin branch %s error = %v", reviewed, err)
	}
	loseWorktrees := func() {
		for _, dir := range []string{h.PairCodeWorktree(reviewSlug), h.PairRecordsSibling(reviewSlug)} {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatalf("remove %s by hand: %v", dir, err)
			}
		}
		mustGit(l.WorktreePath(), "worktree", "prune")
		mustGit(recordsRoot, "worktree", "prune")
	}
	loseWorktrees()
	mustGit(h.CodeBare, "update-ref", "-d", "refs/heads/"+reviewed)
	if _, err := h.Topology.Add(l, reviewSlug, fabricengine.AddOptions{AdoptLocal: true, AdoptOnly: true, OriginBranch: reviewed}); err != nil {
		t.Errorf("adopt-only Add over the local branches of a review error = %v; want the pair re-made", err)
	}
	loseWorktrees()

	originRefs := func() string {
		refs, err := gitexec.Run([]string{"--git-dir", h.RecordsBare, "for-each-ref"}, l.WorktreePath())
		if err != nil {
			t.Fatalf("list the records origin's refs: %v", err)
		}
		return refs
	}
	before := originRefs()
	swept, err := cleanup(true)
	if err != nil {
		t.Fatalf("Cleanup(apply) over the review's records error = %v", err)
	}
	if entry := findCleanupEntry(t, swept.Entries, authorsRecords); !entry.Deleted || entry.RemoteDeleted || !strings.HasPrefix(entry.ArchiveTag, "set-aside/") {
		t.Errorf("Cleanup entry of the review's records = %+v; want it deleted here alone, under a set-aside tag", *entry)
	}
	if got := originRefs(); got != before {
		t.Errorf("the records origin's refs after the sweep = %q; want them as before, %q", got, before)
	}
}
