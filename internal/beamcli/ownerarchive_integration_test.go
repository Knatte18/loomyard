// ownerarchive_integration_test.go pins which pairs the owner archive covers and when `lym beam start` skips it.
// It runs over hubforge hubs whose pairs hold tips origin lacks.

package beamcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// archiveOwnerTagsOnCodeOrigin lists the owner archive tags on the hub's code origin, sorted.
func archiveOwnerTagsOnCodeOrigin(t *testing.T, h *hubforge.Hub) []string {
	t.Helper()

	out := gitkit.Git(t, h.CodeBare, "tag", "--list", fabriclayout.OwnerArchiveTagPrefix+"*")
	if out == "" {
		return nil
	}
	tags := strings.Fields(out)
	slices.Sort(tags)
	return tags
}

func TestArchiveOwnerTips_CoversTheWorktreesOwnPairAndTheRunsUnderIt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The prime archives first, and its tags leave the code origin before the beam archives.
	// A tag depends on the slug and tip alone, so a beam that also archived the prime's pairs would otherwise not show.
	h := hubforge.CopyRegistered(t, &beamHub)
	hubforge.AddPairWith(t, h, "r", fabricengine.AddOptions{SkipPush: true})
	gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/reviewed", "HEAD")
	hubforge.AddPairWith(t, h, "v", fabricengine.AddOptions{OriginBranch: "reviewed"})
	prime := h.Location
	seedBattenRun(t, prime, "r")
	// The review pair under the prime holds a commit origin lacks, and no tag of it is pushed.
	gitkit.CommitFile(t, h.PairCodeWorktree("v"), "note.txt", "a note\n", "a reviewer's commit origin never gets")
	seedBattenRun(t, prime, "v")
	tips := map[string]string{
		"root": gitkit.CommitFile(t, h.PrimeWorktree(), "owner-archive.txt", "local", "local code commit"),
		"b":    gitkit.Git(t, h.PairCodeWorktree("b"), "rev-parse", "HEAD"),
		"r":    gitkit.Git(t, h.PairCodeWorktree("r"), "rev-parse", "HEAD"),
	}
	tagsOf := func(slugs ...string) []string {
		var tags []string
		for _, slug := range slugs {
			tags = append(tags, fabriclayout.OwnerArchiveTagName(slug, tips[slug]))
		}
		slices.Sort(tags)
		return tags
	}

	if err := archiveOwnerTips(prime, prime.WorktreeName); err != nil {
		t.Fatalf("archiveOwnerTips(%s) = %v; want nil", prime.WorktreeName, err)
	}
	if got, want := archiveOwnerTagsOnCodeOrigin(t, h), tagsOf("r", "root"); !slices.Equal(got, want) {
		t.Errorf("owner archive tags after the prime archives = %v; want its own pair named root and each run under it, %v", got, want)
	}

	gitkit.Git(t, h.CodeBare, append([]string{"tag", "-d"}, tagsOf("r", "root")...)...)
	if err := archiveOwnerTips(prime, "b"); err != nil {
		t.Fatalf("archiveOwnerTips(b) = %v; want nil", err)
	}
	if got, want := archiveOwnerTagsOnCodeOrigin(t, h), tagsOf("b"); !slices.Equal(got, want) {
		t.Errorf("owner archive tags after a beam archives = %v; want its own pair alone, %v", got, want)
	}
	if got := gitkit.Git(t, h.RecordsBare, "tag", "--list", fabriclayout.OwnerArchiveTagPrefix+"v/*"); got != "" {
		t.Errorf("owner archive tags of the review pair on the records origin = %q; want none", got)
	}
}

func TestOwnerArchiveBeforeRefusal_SkipsWhileAnAdoptCoversTheWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	here, err := machinename.ReadIdentity()
	if err != nil {
		t.Fatalf("ReadIdentity() = %v; want nil", err)
	}
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.Location
	tip := gitkit.CommitFile(t, h.PrimeWorktree(), "owner-archive.txt", "local", "local code commit")
	archive := ownerArchiveBeforeRefusal(primeTarget(prime))
	writeBoard := func(holds string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(`{"version":1,`+holds+`"entries":[]}`), 0o644); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
	}

	writeBoard(rootHoldJSON(here.Name))
	if err := archive(); err != nil {
		t.Fatalf("archive() under this machine's hold = %v; want nil", err)
	}
	if got := archiveOwnerTagsOnCodeOrigin(t, h); len(got) != 0 {
		t.Errorf("owner archive tags under this machine's hold = %v; want none", got)
	}

	writeBoard("")
	if err := archive(); err != nil {
		t.Fatalf("archive() with no hold = %v; want nil", err)
	}
	if got, want := archiveOwnerTagsOnCodeOrigin(t, h), []string{fabriclayout.OwnerArchiveTagName("root", tip)}; !slices.Equal(got, want) {
		t.Errorf("owner archive tags with no hold = %v; want %v", got, want)
	}
}
