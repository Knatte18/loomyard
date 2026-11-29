// taskbranchdiscard_integration_test.go covers Topology.DiscardTaskBranch and its deletion half.
// The tests run over hubforge hubs, which have an empty fabric.branch_prefix.
// A pair's task branch is therefore the bare slug, and h.CodeBare is the warp origin.
//
// The package is fabricengine_test and shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// discardHub returns a pushed hub holding slug's pair, with one unpushed commit on the task branch.
// The pair's worktrees are removed by hand, so both branches survive.
// It returns the hub and the task branch's local tip.
func discardHub(t *testing.T, slug string) (*hubforge.Hub, string) {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
	warpBranchCommit(t, h.Location, slug, "local-work.txt")
	removePairWorktreesByHand(t, h, slug)
	return h, gitkit.RevParse(t, h.PrimeWorktree(), slug)
}

// advanceOrigin commits one file on top of branch's origin tip through a scratch clone.
// It pushes that commit and returns the new origin tip.
func advanceOrigin(t *testing.T, h *hubforge.Hub, branch string) string {
	t.Helper()

	scratch := t.TempDir()
	gitkit.MustRun(t, scratch, "git", "clone", "--branch", branch, h.CodeBare, "clone")
	clone := filepath.Join(scratch, "clone")
	gitkit.CommitFile(t, clone, "origin-work.txt", "origin", "origin work")
	gitkit.MustRun(t, clone, "git", "push", "origin", branch)
	return gitkit.RevParse(t, h.CodeBare, branch)
}

// archiveTagsOnOrigin lists the archive tags of slug on h's warp origin.
func archiveTagsOnOrigin(t *testing.T, h *hubforge.Hub, slug string) []string {
	t.Helper()

	return strings.Fields(gitkit.Git(t, h.CodeBare, "tag", "--list", fabriclayout.ArchiveTagPrefix+slug+"/*"))
}

// TestDiscardTaskBranch pins what each half of a discard reads on a real hub and what it leaves behind.
// A refused archive push deletes nothing.
func TestDiscardTaskBranch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("DivergedTipsAreBothArchived", func(t *testing.T) {
		t.Parallel()
		const slug, rerun = "discard", "discard again"
		h, localTip := discardHub(t, slug)
		originTip := advanceOrigin(t, h, slug)

		local, origin, res, err := fabricengine.DiscardSnapshotForTest(h.Topology, h.Location, slug, rerun)
		if err != nil {
			t.Fatalf("DiscardTaskBranch: %v", err)
		}

		read := fabriccore.DiscardFacts{
			Slug: slug, Rerun: rerun, Worktree: h.Location.WorktreePath(), Branch: slug, LocalTip: localTip,
		}
		if want := []fabriccore.Phase{fabriccore.PhaseUnderLock}; !slices.Equal(local.Phases, want) || local.Discard != read {
			t.Errorf("local half read phases %v, facts %+v; want %v, %+v", local.Phases, local.Discard, want, read)
		}
		read.HasOrigin, read.OriginTip, read.LocalInOriginRead, read.OriginInLocalRead = true, originTip, true, true
		if want := []fabriccore.Phase{fabriccore.PhaseOrigin}; !slices.Equal(origin.Phases, want) || origin.Discard != read {
			t.Errorf("origin half read phases %v, facts %+v; want %v, %+v", origin.Phases, origin.Discard, want, read)
		}

		if !res.LocalDeleted || !res.OriginDeleted {
			t.Errorf("LocalDeleted = %v, OriginDeleted = %v; want both true", res.LocalDeleted, res.OriginDeleted)
		}
		if gitkit.BranchExists(t, h.PrimeWorktree(), slug) {
			t.Errorf("task branch %q still local", slug)
		}
		if gitkit.BranchExists(t, h.CodeBare, slug) {
			t.Errorf("task branch %q still on origin", slug)
		}
		localTag := fabriclayout.ArchiveTagPrefix + slug + "/" + localTip[:12]
		originTag := fabriclayout.ArchiveTagPrefix + slug + "/" + originTip[:12]
		if want := []string{localTag, originTag}; !slices.Equal(res.ArchiveTags, want) {
			t.Errorf("ArchiveTags = %v; want %v", res.ArchiveTags, want)
		}
		onOrigin := []string{localTag, originTag}
		slices.Sort(onOrigin)
		if got := archiveTagsOnOrigin(t, h, slug); !slices.Equal(got, onOrigin) {
			t.Errorf("archive tags on origin = %v; want %v", got, onOrigin)
		}
		prime, err := filepath.Rel(h.Location.HubPath, h.Location.WorktreePath())
		if err != nil {
			t.Fatalf("Rel: %v", err)
		}
		wantMutations := []fabriclayout.Mutation{
			{Kind: fabriclayout.KindBranchDeleted, Target: slug},
			{Kind: fabriclayout.KindTagPushed, Target: filepath.ToSlash(prime), Detail: localTag},
			{Kind: fabriclayout.KindTagPushed, Target: filepath.ToSlash(prime), Detail: originTag},
			{Kind: fabriclayout.KindRemoteBranchDeleted, Target: slug, Detail: "origin"},
		}
		if got := res.Mutations.Entries(); !slices.Equal(got, wantMutations) {
			t.Errorf("Mutations = %+v; want %+v", got, wantMutations)
		}
	})

	t.Run("RefusedArchivePushKeepsOriginAndTheLocalTag", func(t *testing.T) {
		t.Parallel()
		const slug = "discard-hook"
		h, _ := discardHub(t, slug)
		hook := "#!/bin/sh\nwhile read old new ref; do\n  case \"$ref\" in refs/tags/archive/*) echo \"archive tags refused\" >&2; exit 1;; esac\ndone\n"
		if err := os.WriteFile(filepath.Join(h.CodeBare, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
			t.Fatalf("install pre-receive hook: %v", err)
		}
		localTip := gitkit.RevParse(t, h.PrimeWorktree(), slug)

		_, err := h.Topology.DiscardTaskBranch(h.Location, slug, "")
		if !errors.Is(err, fabricengine.ErrArchiveFailed) {
			t.Fatalf("DiscardTaskBranch error = %v; want one wrapping ErrArchiveFailed", err)
		}
		if got := gitkit.RevParse(t, h.PrimeWorktree(), "refs/tags/"+fabriclayout.ArchiveTagName(slug, localTip)); got != localTip {
			t.Errorf("local archive tag points at %s; want the local tip %s", got, localTip)
		}
		if gitkit.BranchExists(t, h.PrimeWorktree(), slug) {
			t.Errorf("task branch %q kept locally; want it deleted under its local archive tag", slug)
		}
		if !gitkit.BranchExists(t, h.CodeBare, slug) {
			t.Errorf("task branch %q gone from origin; want it kept", slug)
		}
	})
}

// TestDiscardTaskBranch_OneRepositoryHubArchivesUnderTheCodeStoresPrefix pins where a discard archives.
// The hub is a one-repository hub.
// The task branch's archive tag lands under the code store's own prefix below origin's records namespace root.
// Nothing lands under origin's plain refs/tags/ or among the records store's tags.
// That holds however the code store spells origin's URL.
func TestDiscardTaskBranch_OneRepositoryHubArchivesUnderTheCodeStoresPrefix(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// originURL returns the URL the code store names origin by, given the path of origin's bare repository.
		originURL func(bare string) string
	}{
		{"TheCodeStoreSpellsOriginAsTheRecordsStoreDoes", func(bare string) string { return bare }},
		{"TheCodeStoreSpellsOriginAsAFileURL", func(bare string) string { return "file://" + filepath.ToSlash(bare) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			const slug = "ns-discard"
			h := hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{})
			branch := hubforge.AddPair(t, h, slug).Branch
			warpBranchCommit(t, h.Location, slug, "local-work.txt")
			removePairWorktreesByHand(t, h, slug)
			tip := gitkit.RevParse(t, h.PrimeWorktree(), branch)
			gitkit.Git(t, h.PrimeWorktree(), "remote", "set-url", "origin", tt.originURL(h.CodeBare))

			res, err := h.Topology.DiscardTaskBranch(h.Location, slug, "")

			if err != nil {
				t.Fatalf("DiscardTaskBranch: %v", err)
			}
			tag := fabriclayout.ArchiveTagName(slug, tip)
			if !slices.Equal(res.ArchiveTags, []string{tag}) {
				t.Errorf("ArchiveTags = %v; want [%s]", res.ArchiveTags, tag)
			}
			if got := refLines(t, h.CodeBare, "%(objectname)", namespaceCodeTagsPrefix+tag); !slices.Equal(got, []string{tip}) {
				t.Errorf("origin's archive tag under %s = %v; want one at %s", namespaceCodeTagsPrefix, got, tip)
			}
			if got := refLines(t, h.CodeBare, "%(refname)", "refs/tags/", namespaceTagsPrefix); len(got) != 0 {
				t.Errorf("origin holds tags %v under refs/tags/ or %s; want none", got, namespaceTagsPrefix)
			}
			if gitkit.BranchExists(t, h.CodeBare, branch) {
				t.Errorf("task branch %q still on origin", branch)
			}
		})
	}
}

// TestDeleteArchivedTaskBranch pins the gates of the deletion half.
// A local tag that does not hold the tip refuses the local delete.
// The remote gate refuses the local-only archived-tip kind.
// A stale lease fails and keeps the origin tip.
func TestDeleteArchivedTaskBranch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("LocalTagNotHoldingTheTipRefusesTheLocalDelete", func(t *testing.T) {
		t.Parallel()
		const slug = "dat-local"
		h, tip := discardHub(t, slug)
		base := gitkit.RevParse(t, h.PrimeWorktree(), slug+"~1")
		const tag = "archive/dat-local/base"
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "tag", tag, base)

		localDeleted, _, err := fabricengine.DeleteArchivedTaskBranchForTest(h.PrimeWorktree(), slug, tag, "", "")
		if !RefusedByGate(err, fabricengine.CheckDirtiness) {
			t.Fatalf("error = %v; want a CheckDirtiness refusal", err)
		}
		if localDeleted {
			t.Errorf("localDeleted = true; want false")
		}
		if got := gitkit.RevParse(t, h.PrimeWorktree(), slug); got != tip {
			t.Errorf("task branch = %q; want it kept at %q", got, tip)
		}
	})

	t.Run("RemoteGateRefusesTheArchivedTipKind", func(t *testing.T) {
		t.Parallel()
		const slug = "dat-kind"
		h, _ := discardHub(t, slug)
		originTip := gitkit.RevParse(t, h.CodeBare, slug)

		err := fabricengine.DeleteRemoteWithArchivedTipForTest(h.PrimeWorktree(), slug, "archive/dat-kind/x", originTip)
		if !RefusedByGate(err, fabricengine.CheckDirtiness) {
			t.Fatalf("error = %v; want a CheckDirtiness refusal", err)
		}
		if got := gitkit.RevParse(t, h.CodeBare, slug); got != originTip {
			t.Errorf("origin task branch = %q; want unchanged %q", got, originTip)
		}
	})

	t.Run("StaleLeaseFailsAndKeepsTheOriginTip", func(t *testing.T) {
		t.Parallel()
		const slug = "dat-stale"
		h, _ := discardHub(t, slug)
		staleTip := gitkit.RevParse(t, h.CodeBare, slug)
		advanced := advanceOrigin(t, h, slug)

		_, originDeleted, err := fabricengine.DeleteArchivedTaskBranchForTest(h.PrimeWorktree(), slug, "", "archive/dat-stale/x", staleTip)
		if err == nil {
			t.Fatal("error = nil; want a stale-lease failure")
		}
		if !strings.Contains(err.Error(), slug) {
			t.Errorf("error %q does not name the branch %q", err, slug)
		}
		if originDeleted {
			t.Errorf("originDeleted = true; want false")
		}
		if got := gitkit.RevParse(t, h.CodeBare, slug); got != advanced {
			t.Errorf("origin task branch = %q; want the advanced tip %q", got, advanced)
		}
	})
}
