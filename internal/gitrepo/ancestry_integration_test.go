// ancestry_integration_test.go covers the ahead-and-behind count over a real repository with a fork.

package gitrepo_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAheadBehind counts the commits on each side of a fork where main is two commits past the fork and up one.
// A pair whose second commit is an ancestor of the first counts 0 behind.
func TestAheadBehind(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	writeFile(t, dir, "a.txt", "fork")
	commitAll(t, dir, "fork")
	gitkit.Git(t, dir, "branch", "up")
	writeFile(t, dir, "a.txt", "main one")
	commitAll(t, dir, "main one")
	parent := resolveRevOrFatal(t, dir, "HEAD")
	writeFile(t, dir, "a.txt", "main two")
	commitAll(t, dir, "main two")
	gitkit.Git(t, dir, "checkout", "-q", "up")
	writeFile(t, dir, "b.txt", "up one")
	commitAll(t, dir, "up one")
	gitkit.Git(t, dir, "checkout", "-q", "main")

	tests := []struct {
		name string
		a, b string
		want gitrepo.AheadBehind
	}{
		{"BothSidesOfAFork", "main", "up", gitrepo.AheadBehind{Ahead: 2, Behind: 1}},
		{"TheOtherOrderSwapsTheCounts", "refs/heads/up", "HEAD", gitrepo.AheadBehind{Ahead: 1, Behind: 2}},
		{"AnAncestorIsNothingBehind", "main", parent, gitrepo.AheadBehind{Ahead: 1, Behind: 0}},
		{"ACommitAgainstItselfIsLevel", "main", "main", gitrepo.AheadBehind{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := repo.AheadBehind(tt.a, tt.b)
			if err != nil || got != tt.want {
				t.Errorf("AheadBehind(%q, %q) = (%+v, %v); want (%+v, nil)", tt.a, tt.b, got, err, tt.want)
			}
		})
	}

	t.Run("AnUnknownRevisionIsAnError", func(t *testing.T) {
		t.Parallel()
		if _, err := repo.AheadBehind("main", "no-such-branch"); err == nil {
			t.Error("AheadBehind(main, no-such-branch) error = nil; want an error")
		}
	})
}
