// failurereport_integration_test.go covers the failure report's reads of a real repository.
// One hub with a pair serves a flow:
// the changed files read from the merge base with the pair's parent branch and their fallback,
// and the lint steps a gate key lists.
// It is Tier 1: it builds a real hub and spawns git.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/tierlint"
)

func TestFailureReport_ReadsARealRepository(t *testing.T) {
	tiergate.Require(t, 1)
	// The steps run one after another: each changes the one hub's repository that the next step reads.
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	prime := h.PrimeWorktree()
	pair := h.PairCodeWorktree(hubforge.TemplatePairSlug)

	t.Run("PatternHeadroomLintNamesAnOverviewGrownPastTheHeadroom", func(t *testing.T) {
		from, err := patternlint.BaseAt(prime, prime, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		base := from.Overview
		head := bytes.Repeat([]byte("x"), len(base)+pattern.HeadroomBytes+500)
		if err := os.WriteFile(filepath.Join(prime, "PATTERN.md"), head, 0o644); err != nil {
			t.Fatal(err)
		}

		got := runLints(prime, prime, []string{gateslot.LintPattern}, "", nil)
		message := fmt.Sprintf("PATTERN.md: overview grew to %d bytes from %d, past the %d-byte headroom line; cut %d bytes", len(head), len(base), pattern.HeadroomBytes, len(head)-max(len(base), pattern.HeadroomBytes))
		want := []failedRun{{
			label: "lint pattern", outcome: "1 finding", wayForward: patternlint.WayForward,
			failures: []runFailure{{lines: []string{message}}},
		}}
		if diff := cmp.Diff(want, got, cmp.AllowUnexported(failedRun{}, runFailure{})); diff != "" {
			t.Errorf("runLints() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("TheMergeBaseWithTheParentListsCommittedAndUntrackedFiles", func(t *testing.T) {
		for rel, content := range map[string]string{"committed/c.go": "package committed\n", "untracked/u.go": "package untracked\n"} {
			full := filepath.Join(pair, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitkit.Git(t, pair, "add", "committed")
		gitkit.Git(t, pair, "commit", "-q", "-m", "commit one file after the merge base")
		location, err := lymcwd.ResolveWorktree(pair)
		if err != nil {
			t.Fatal(err)
		}

		got := touchedFiles(context.Background(), location, pair, true)
		if diff := cmp.Diff([]string{"committed/c.go", "untracked/u.go"}, got); diff != "" {
			t.Errorf("touchedFiles() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AnUnreadableMergeBaseFallsBackToTheFilesChangedSinceHEAD", func(t *testing.T) {
		// Renaming the parent branch the pair's origin record names leaves the merge base unreadable.
		gitkit.Git(t, prime, "branch", "-m", "main", "main-renamed")
		location, err := lymcwd.ResolveWorktree(pair)
		if err != nil {
			t.Fatal(err)
		}

		got := touchedFiles(context.Background(), location, pair, true)
		if diff := cmp.Diff([]string{"untracked/u.go"}, got); diff != "" {
			t.Errorf("touchedFiles() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("TierRuleLintNamesATestThatDoesNotOpenWithRequire", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(pair, "bare_test.go"), []byte("package p\n\nimport \"testing\"\n\nfunc TestBare(t *testing.T) {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		got := runLints(pair, pair, []string{gateslot.LintTiers}, "", nil)
		want := []failedRun{{
			label: "lint tiers", outcome: "1 finding", wayForward: tierlint.WayForward,
			failures: []runFailure{{lines: []string{"bare_test.go: TestBare does not open with tiergate.Require(t, N) naming its tier"}}},
		}}
		if diff := cmp.Diff(want, got, cmp.AllowUnexported(failedRun{}, runFailure{})); diff != "" {
			t.Errorf("runLints() mismatch (-want +got):\n%s", diff)
		}
	})
}
