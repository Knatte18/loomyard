// ownerarchive_integration_test.go covers ArchiveOwnerTips and ReadOwnerArchives over the prime pair of a hubforge hub.
// The hub's CodeBare and RecordsBare are the code and records origins.
// Each row builds its own hub, since a row commits to the prime or breaks its origin.
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestArchiveOwnerTips archives a code tip origin's branch diverged from.
func TestArchiveOwnerTips(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	codeDir, recordsDir := l.WorktreePath(), fabricengine.RecordsWorktree(l)
	// The fixture leaves the records prime's tip unpushed, so push it to start from tips origin holds.
	gitkit.MustRun(t, recordsDir, "git", "push", "origin", "HEAD")
	gitkit.CommitFile(t, codeDir, "diverged.txt", "origin", "origin side")
	gitkit.Git(t, codeDir, "push", "origin", "HEAD")
	gitkit.Git(t, codeDir, "reset", "--hard", "HEAD~1")
	tip := gitkit.CommitFile(t, codeDir, "diverged.txt", "local", "local side")
	want := []string{"archive-owner/root/" + tip[:12]}
	pairs := []fabricengine.OwnerArchivePair{{Slug: "root", Pair: l}}
	originBranchBefore := gitkit.Git(t, h.CodeBare, "rev-parse", "HEAD")

	tags, err := fabricengine.ArchiveOwnerTips(l.HubPath, pairs)

	if err != nil {
		t.Fatalf("ArchiveOwnerTips() error = %v", err)
	}
	if !slices.Equal(tags, want) {
		t.Fatalf("ArchiveOwnerTips() = %v; want %v", tags, want)
	}
	if got := tagTargetAt(t, h.CodeBare, want[0]); got != tip {
		t.Errorf("code origin tag %s points at %q; want the tip %s", want[0], got, tip)
	}
	if got := gitkit.Git(t, h.CodeBare, "rev-parse", "HEAD"); got != originBranchBefore {
		t.Errorf("code origin branch tip = %s after the archive; want it unchanged at %s, no branch pushed", got, originBranchBefore)
	}
	again, err := fabricengine.ArchiveOwnerTips(l.HubPath, pairs)
	if err != nil || !slices.Equal(again, want) {
		t.Errorf("re-run ArchiveOwnerTips() = %v, %v; want %v, nil", again, err, want)
	}
}

func TestArchiveOwnerTips_ATornPairDoesNotStopTheOthers(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	l := h.Location
	gitkit.MustRun(t, fabricengine.RecordsWorktree(l), "git", "push", "origin", "HEAD")
	tip := gitkit.CommitFile(t, l.WorktreePath(), "owner-archive.txt", "local", "local code commit")
	// A detached checkout has no branch to archive, so the pair fails.
	gitkit.Git(t, h.PairCodeWorktree("b"), "checkout", "--detach")
	torn, err := lymcwd.NamedWorktree(h.Path, "b")
	if err != nil {
		t.Fatalf("NamedWorktree() = %v; want nil", err)
	}
	pairs := []fabricengine.OwnerArchivePair{{Slug: "b", Pair: torn}, {Slug: "root", Pair: l}}

	tags, err := fabricengine.ArchiveOwnerTips(l.HubPath, pairs)

	if !errors.Is(err, fabricengine.ErrArchiveFailed) || !strings.Contains(err.Error(), "pair b") {
		t.Errorf("ArchiveOwnerTips() error = %v; want one wrapping ErrArchiveFailed and naming pair b", err)
	}
	if want := []string{"archive-owner/root/" + tip[:12]}; !slices.Equal(tags, want) {
		t.Errorf("ArchiveOwnerTips() = %v; want %v, the other pair still tagged", tags, want)
	}
}

func TestReadOwnerArchives(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// teardownTag also pushes a teardown archive tag, archive/root/<tip>, naming the same tip.
		teardownTag bool
		// pushRecordsAs, when set, archives a records tip instead of a code tip.
		// The tip is then pushed to the records origin under the branch name it returns for the code branch.
		pushRecordsAs func(codeBranch string) string
		wantUnlisted  bool
	}{
		{name: "ACodeTagTheBranchOnOriginLacksIsListedAndFetched"},
		{name: "ATeardownArchiveTagIsNeitherListedNorFetched", teardownTag: true},
		{name: "ARecordsTagTheRecordsBranchHoldsIsNotListed", pushRecordsAs: fabriclayout.RecordsBranchName, wantUnlisted: true},
		{name: "ARecordsTagOnlyTheCodeBranchNameHoldsIsListed", pushRecordsAs: func(codeBranch string) string { return codeBranch }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			l := h.Location
			// The fixture leaves the records prime's tip unpushed, so push it to archive one side alone.
			gitkit.MustRun(t, fabricengine.RecordsWorktree(l), "git", "push", "origin", "HEAD")
			dir, side := l.WorktreePath(), fabriclayout.OwnerArchiveSideCode
			if tt.pushRecordsAs != nil {
				dir, side = fabricengine.RecordsWorktree(l), fabriclayout.OwnerArchiveSideRecords
			}
			tip := gitkit.CommitFile(t, dir, "owner-archive.txt", "local", "local commit")
			tags, err := fabricengine.ArchiveOwnerTips(l.HubPath, []fabricengine.OwnerArchivePair{{Slug: "root", Pair: l}})
			if err != nil || len(tags) != 1 {
				t.Fatalf("ArchiveOwnerTips() = %v, %v; want one tag", tags, err)
			}
			if tt.pushRecordsAs != nil {
				gitkit.Git(t, dir, "push", "--force", "origin", "HEAD:refs/heads/"+tt.pushRecordsAs(gitkit.CurrentBranch(t, l.WorktreePath())))
			}
			// The new owner holds no local tag, so the read must fetch it.
			gitkit.Git(t, dir, "tag", "-d", tags[0])
			if tt.teardownTag {
				teardown := fabriclayout.ArchiveTagPrefix + "root/" + tip[:fabriclayout.ArchiveTagSHALen]
				gitkit.Git(t, dir, "tag", teardown, tip)
				gitkit.Git(t, dir, "push", "origin", "refs/tags/"+teardown)
				gitkit.Git(t, dir, "tag", "-d", teardown)
			}
			keep := func(slug string) bool { return slug == "root" }

			got, err := fabricengine.NewTopology(fabricengine.Config{}).ReadOwnerArchives(l, "root", keep)

			if err != nil {
				t.Fatalf("ReadOwnerArchives() error = %v", err)
			}
			var want []fabriclayout.OwnerArchive
			if !tt.wantUnlisted {
				branch := gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD")
				want = []fabriclayout.OwnerArchive{{Slug: "root", Side: side, Tag: tags[0], Commit: tip, Branch: branch, Dir: dir}}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ReadOwnerArchives() = %+v; want %+v", got, want)
			}
			if local := gitkit.Git(t, dir, "tag", "--list", tags[0]); (local == "") != tt.wantUnlisted {
				t.Errorf("local tag %s after the read = %q; want it fetched only when listed", tags[0], local)
			}
			if local := gitkit.Git(t, dir, "tag", "--list", fabriclayout.ArchiveTagPrefix+"*"); local != "" {
				t.Errorf("local teardown archive tags after the read = %q; want none fetched", local)
			}
		})
	}
}

// TestReadOwnerArchives_OneRepositoryHubKeepsEachStoresTagsApart covers a hub whose two stores share one origin.
// Each side's owner archive tag is listed once, under its own side.
// Neither store is handed the other's tag or commit, by the read or by a fetch of the records store's own refspecs.
func TestReadOwnerArchives_OneRepositoryHubKeepsEachStoresTagsApart(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{})
	l := h.Location
	codeDir, recordsDir := l.WorktreePath(), fabricengine.RecordsWorktree(l)
	// Push the prime's records tip first, so the archive tags only the commits made here.
	if _, err := hubforge.OpenFabric(t, h).PushWeft(fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("push the prime's records: %v", err)
	}
	codeTip := gitkit.CommitFile(t, codeDir, "owner-archive.txt", "local", "local code commit")
	recordsTip := gitkit.CommitFile(t, recordsDir, "owner-archive.txt", "local", "local records commit")
	pairs := []fabricengine.OwnerArchivePair{{Slug: "root", Pair: l}}
	if tags, err := fabricengine.ArchiveOwnerTips(l.HubPath, pairs); err != nil || len(tags) != 2 {
		t.Fatalf("ArchiveOwnerTips() = %v, %v; want two tags", tags, err)
	}
	codeTag := fabriclayout.OwnerArchiveTagName("root", codeTip)
	recordsTag := fabriclayout.OwnerArchiveTagName("root", recordsTip)
	// The new owner holds no local tag, so the read must fetch each.
	gitkit.Git(t, codeDir, "tag", "-d", codeTag)
	gitkit.Git(t, recordsDir, "tag", "-d", recordsTag)

	got, err := h.Topology.ReadOwnerArchives(l, "root", func(string) bool { return true })

	if err != nil {
		t.Fatalf("ReadOwnerArchives() error = %v", err)
	}
	want := []fabriclayout.OwnerArchive{
		{Slug: "root", Side: fabriclayout.OwnerArchiveSideCode, Tag: codeTag, Commit: codeTip, Branch: gitkit.CurrentBranch(t, codeDir), Dir: codeDir},
		{Slug: "root", Side: fabriclayout.OwnerArchiveSideRecords, Tag: recordsTag, Commit: recordsTip, Branch: gitkit.CurrentBranch(t, recordsDir), Dir: recordsDir},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ReadOwnerArchives() = %+v; want %+v", got, want)
	}
	gitkit.Git(t, recordsDir, "fetch", "origin")
	for _, store := range []struct{ name, dir, ownTag, otherCommit string }{
		{"code", codeDir, codeTag, recordsTip},
		{"records", recordsDir, recordsTag, codeTip},
	} {
		if local := gitkit.Git(t, store.dir, "tag", "--list", fabriclayout.OwnerArchiveTagPrefix+"*"); local != store.ownTag {
			t.Errorf("owner archive tags of the %s store = %q; want its own %s alone", store.name, local, store.ownTag)
		}
		if gitrepo.New(store.dir).SHAExists(store.otherCommit) {
			t.Errorf("the %s store holds the other store's commit %s; want it never fetched", store.name, store.otherCommit)
		}
	}
}
