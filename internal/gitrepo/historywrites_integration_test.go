// historywrites_integration_test.go covers the fast-import chain writer and the reflog expiry over real repositories.

package gitrepo_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHistoryRewrites drives the two history writes, each over a repository of its own.
func TestHistoryRewrites(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("ImportChainReusesEachTreeAndIdentityAndLeavesNoRef", func(t *testing.T) {
		t.Parallel()
		dir, repo := gitrepo.NewRigEmptyRepo(t)
		base := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
		for i, content := range []string{"one", "two", "three"} {
			writeFile(t, dir, "file"+content+".txt", content)
			gitkit.Git(t, dir, "add", ".")
			offset := time.Duration(i) * 36 * time.Hour
			commitApart(t, dir, "commit "+content+"\n\nKey: "+content, base.Add(offset), base.Add(offset+time.Hour))
		}
		chain, err := repo.FirstParentChain(resolveRevOrFatal(t, dir, "HEAD"))
		if err != nil {
			t.Fatalf("FirstParentChain(HEAD) error = %v; want nil", err)
		}

		shas, err := repo.ImportChain("", chain)
		if err != nil || len(shas) != len(chain) {
			t.Fatalf("ImportChain(\"\", chain) = (%v, %v); want %d commit names and nil", shas, err, len(chain))
		}
		written, err := repo.FirstParentChain(shas[len(shas)-1])
		if err != nil {
			t.Fatalf("FirstParentChain(%s) error = %v; want nil", shas[len(shas)-1], err)
		}
		if !slices.Equal(written, chain) {
			t.Errorf("ImportChain(\"\", chain) wrote chain %+v; want %+v", written, chain)
		}

		again, err := repo.ImportChain("", chain)
		if err != nil || !slices.Equal(again, shas) {
			t.Errorf("ImportChain(\"\", chain) a second time = (%v, %v); want (%v, nil)", again, err, shas)
		}

		onRoot, err := repo.ImportChain(chain[0].SHA, chain[1:])
		if want := shas[1:]; err != nil || !slices.Equal(onRoot, want) {
			t.Errorf("ImportChain(root, chain[1:]) = (%v, %v); want (%v, nil)", onRoot, err, want)
		}

		if refs := strings.TrimSpace(gitkit.Git(t, dir, "for-each-ref", "refs/gitrepo-import/")); refs != "" {
			t.Errorf("for-each-ref refs/gitrepo-import/ = %q; want no ref", refs)
		}
	})

	t.Run("ExpireUnreachableReflogDropsOnlyWhatTheTipNoLongerReaches", func(t *testing.T) {
		t.Parallel()
		dir, repo := gitrepo.NewRigEmptyRepo(t)
		writeFile(t, dir, "a.txt", "first")
		commitAll(t, dir, "first")
		first := resolveRevOrFatal(t, dir, "HEAD")
		writeFile(t, dir, "a.txt", "second")
		commitAll(t, dir, "second")
		second := resolveRevOrFatal(t, dir, "HEAD")
		gitkit.Git(t, dir, "reset", "--hard", first)
		if before := gitkit.Git(t, dir, "reflog", "show", "--format=%H", "refs/heads/main"); !strings.Contains(before, second) {
			t.Fatalf("reflog of main before the expiry = %q; want it to hold %s", before, second)
		}

		if err := repo.ExpireUnreachableReflog("refs/heads/main", "HEAD"); err != nil {
			t.Fatalf("ExpireUnreachableReflog(refs/heads/main, HEAD) error = %v; want nil", err)
		}

		for _, ref := range []string{"refs/heads/main", "HEAD"} {
			after := gitkit.Git(t, dir, "reflog", "show", "--format=%H", ref)
			if strings.Contains(after, second) || !strings.Contains(after, first) {
				t.Errorf("reflog of %s after the expiry = %q; want %s kept and %s dropped", ref, after, first, second)
			}
		}
	})
}
