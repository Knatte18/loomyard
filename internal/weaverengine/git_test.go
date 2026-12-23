// git_test.go exercises the real Git: its reads of a repository, and its judgement of a parent merge.
// Each test builds its own scratch repository under t.TempDir().

package weaverengine_test

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// newScratchRepo returns an initialised, empty git repository under t.TempDir() with a committer identity.
func newScratchRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	gitkit.Git(t, dir, "init")
	gitkit.Git(t, dir, "config", "user.name", "Test User")
	gitkit.Git(t, dir, "config", "user.email", "test@example.com")

	return dir
}

// objectNamedLike returns the first candidate body whose object id starts with prefix.
// It hashes objects of kind with bodies from bodyFor(0), bodyFor(1), … in turn.
// A test uses it to plant a blob and a tree sharing the commit's abbreviated name.
func objectNamedLike(t *testing.T, kind, prefix string, bodyFor func(attempt int) []byte) []byte {
	t.Helper()
	for attempt := 0; attempt < 5_000_000; attempt++ {
		body := bodyFor(attempt)
		sum := sha1.Sum(append([]byte(fmt.Sprintf("%s %d\x00", kind, len(body))), body...))
		if strings.HasPrefix(hex.EncodeToString(sum[:]), prefix) {
			return body
		}
	}
	t.Fatalf("no %s body hashes to prefix %s", kind, prefix)
	return nil
}

func TestNewGit_ReadsARepository(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	git := weaverengine.NewGit()

	t.Run("HeadSHA and CommitsNamedBy find the commit by its full and abbreviated name", func(t *testing.T) {
		t.Parallel()
		dir := newScratchRepo(t)
		want := gitkit.CommitFile(t, dir, "a.txt", "one", "first")
		if got, err := git.HeadSHA(dir); err != nil || got != want {
			t.Errorf("HeadSHA() = %q, %v; want %q", got, err, want)
		}
		blob := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD:a.txt"))
		for _, tt := range []struct {
			name   string
			prefix string
			want   []string
		}{
			{"a prefix of HEAD names HEAD alone", want[:9], []string{want}},
			{"a prefix of a blob id names no commit", blob[:9], nil},
			{"a prefix naming no object names no commit", "0000000", nil},
		} {
			if got, err := git.CommitsNamedBy(dir, tt.prefix); err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("%s: CommitsNamedBy(%q) = %v, %v; want %v", tt.name, tt.prefix, got, err, tt.want)
			}
		}
	})

	t.Run("AddedPaths lists a file a later commit deletes and none the parent branch brought in", func(t *testing.T) {
		t.Parallel()
		dir := newScratchRepo(t)
		base := gitkit.CommitFile(t, dir, "a.txt", "one", "base")
		branch := strings.TrimSpace(gitkit.Git(t, dir, "branch", "--show-current"))
		gitkit.CommitFile(t, dir, ".env", "TOKEN=x", "add a secret")
		gitkit.Git(t, dir, "rm", ".env")
		gitkit.Git(t, dir, "commit", "-m", "delete it again")
		gitkit.CommitFile(t, dir, "b.txt", "two", "other work")
		gitkit.Git(t, dir, "switch", "-c", parentBranchName, base)
		gitkit.CommitFile(t, dir, "p.env", "TOKEN=y", "parent work")
		gitkit.Git(t, dir, "switch", branch)
		gitkit.Git(t, dir, "merge", "--no-ff", "-m", "merge parent", parentBranchName)
		head := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD"))
		for _, tt := range []struct {
			name   string
			parent weaverengine.ParentBranchFunc
			want   []string
		}{
			{"a known parent branch", func() (string, error) { return parentBranchName, nil }, []string{".env", "b.txt"}},
			{"no known parent branch", nil, []string{".env", "b.txt", "p.env"}},
		} {
			if got, err := git.AddedPaths(dir, base, head, tt.parent); err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("%s: AddedPaths() = %v, %v; want %v", tt.name, got, err, tt.want)
			}
		}
	})

	t.Run("CommitLog returns the first-parent non-merge commits with their trailer values", func(t *testing.T) {
		t.Parallel()
		dir := newScratchRepo(t)
		base := gitkit.CommitFile(t, dir, "a.txt", "one", "base")
		branch := strings.TrimSpace(gitkit.Git(t, dir, "branch", "--show-current"))
		gitkit.CommitFile(t, dir, "b.txt", "two", "first work\n\nPattern-Departure: kept a legacy name\nPattern-Departure: skipped a scan")
		gitkit.CommitFile(t, dir, "c.txt", "three", "second work\n\nPattern-Departure: malformed: text; with, odd (punctuation)")
		gitkit.Git(t, dir, "switch", "-c", "side")
		gitkit.CommitFile(t, dir, "side.txt", "side", "side work\n\nPattern-Departure: from the side")
		gitkit.Git(t, dir, "switch", branch)
		gitkit.Git(t, dir, "merge", "--no-ff", "-m", "merge side", "side")
		head := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD"))

		entries, err := git.CommitLog(dir, base, head)
		if err != nil {
			t.Fatalf("CommitLog() error = %v; want nil", err)
		}
		var got []string
		for _, entry := range entries {
			got = append(got, entry.DepartureLines()...)
		}
		want := []string{"first work: kept a legacy name", "first work: skipped a scan", "second work: malformed: text; with, odd (punctuation)"}
		if len(entries) != 2 || !slices.Equal(got, want) {
			t.Errorf("CommitLog() = %+v; want two commits with the departures %q", entries, want)
		}
		side := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "side"))
		if _, err := git.CommitLog(dir, side, head); err == nil {
			t.Error("CommitLog() with a base off the first-parent line error = nil; want an error")
		}
	})
}

// parentBranchName is the parent branch the merge judgement tests merge from.
const parentBranchName = "parent"

// commitOnBranch commits name=content on branch, which it creates off the current branch when absent.
// It checks the current branch back out.
func commitOnBranch(t *testing.T, dir, branch, name, content string) {
	t.Helper()
	base := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
	gitkit.Git(t, dir, "checkout", "-b", branch)
	gitkit.CommitFile(t, dir, name, content, branch+": "+name)
	gitkit.Git(t, dir, "checkout", base)
}

func TestNewGit_MergeRejectionAcceptsOnlyACleanParentMerge(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	parent := func() (string, error) { return parentBranchName, nil }

	tests := []struct {
		name   string
		parent weaverengine.ParentBranchFunc
		// move leaves the merge commit to judge at HEAD of dir.
		move func(t *testing.T, dir string)
		// want is what the rejection holds, empty for an accepted merge.
		want string
	}{
		{
			name:   "clean merge of a parent branch only origin holds",
			parent: parent,
			move: func(t *testing.T, dir string) {
				commitOnBranch(t, dir, parentBranchName, "p.txt", "p")
				gitkit.Git(t, dir, "merge", "--no-ff", "-m", "merge parent", parentBranchName)
				gitkit.Git(t, dir, "update-ref", "refs/remotes/origin/"+parentBranchName, parentBranchName)
				gitkit.Git(t, dir, "branch", "-D", parentBranchName)
			},
		},
		{
			name:   "evil merge carrying an extra edit",
			parent: parent,
			move: func(t *testing.T, dir string) {
				commitOnBranch(t, dir, parentBranchName, "p.txt", "p")
				gitkit.Git(t, dir, "merge", "--no-ff", "--no-commit", parentBranchName)
				if err := os.WriteFile(filepath.Join(dir, "smuggled.txt"), []byte("unaudited"), 0o644); err != nil {
					t.Fatalf("write smuggled file: %v", err)
				}
				gitkit.Git(t, dir, "add", "smuggled.txt")
				gitkit.Git(t, dir, "commit", "--no-edit")
			},
			want: "carries changes beyond a clean merge",
		},
		{
			name:   "merge of a non-parent branch",
			parent: parent,
			move: func(t *testing.T, dir string) {
				commitOnBranch(t, dir, parentBranchName, "p.txt", "p")
				commitOnBranch(t, dir, "other", "o.txt", "o")
				gitkit.Git(t, dir, "merge", "--no-ff", "-m", "merge other", "other")
			},
			want: "not on the run's parent branch",
		},
		{
			name:   "hand-made two-parent commit with an arbitrary tree",
			parent: parent,
			move: func(t *testing.T, dir string) {
				commitOnBranch(t, dir, parentBranchName, "p.txt", "p")
				gitkit.CommitFile(t, dir, "scratch.txt", "arbitrary", "scratch")
				tree := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD^{tree}"))
				gitkit.Git(t, dir, "reset", "--hard", "HEAD~1")
				forged := strings.TrimSpace(gitkit.Git(t, dir, "commit-tree", tree, "-p", "HEAD", "-p", parentBranchName, "-m", "forged merge"))
				gitkit.Git(t, dir, "reset", "--hard", forged)
			},
			want: "carries changes beyond a clean merge",
		},
		{
			name:   "hand-resolved conflicting parent merge",
			parent: parent,
			move: func(t *testing.T, dir string) {
				commitOnBranch(t, dir, parentBranchName, "a.txt", "parent side")
				gitkit.CommitFile(t, dir, "a.txt", "our side", "our side")
				if _, _, exitCode, err := gitexec.RunGit([]string{"merge", "--no-ff", parentBranchName}, dir); err != nil || exitCode == 0 {
					t.Fatalf("expected a conflicting merge; exit %d err %v", exitCode, err)
				}
				if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("resolved"), 0o644); err != nil {
					t.Fatalf("resolve conflict: %v", err)
				}
				gitkit.Git(t, dir, "add", "a.txt")
				gitkit.Git(t, dir, "commit", "--no-edit")
			},
			want: "do not merge cleanly",
		},
		{
			name:   "octopus merge",
			parent: parent,
			move: func(t *testing.T, dir string) {
				// Two independent lines, both merged into the parent branch, so each octopus head is reachable from its tip.
				base := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
				commitOnBranch(t, dir, "line-a", "a-line.txt", "a")
				commitOnBranch(t, dir, "line-b", "b-line.txt", "b")
				gitkit.Git(t, dir, "checkout", "-b", parentBranchName, "line-a")
				gitkit.Git(t, dir, "merge", "--no-ff", "-m", "parent takes line-b", "line-b")
				gitkit.Git(t, dir, "checkout", base)
				gitkit.Git(t, dir, "merge", "--no-ff", "-m", "octopus", "line-a", "line-b")
			},
			want: "has 3 parents",
		},
		{
			name: "no known parent branch",
			move: func(t *testing.T, dir string) {
				commitOnBranch(t, dir, parentBranchName, "p.txt", "p")
				gitkit.Git(t, dir, "merge", "--no-ff", "-m", "merge parent", parentBranchName)
			},
			want: "no known parent branch",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			git := weaverengine.NewGit()
			dir := newScratchRepo(t)
			gitkit.CommitFile(t, dir, "a.txt", "one", "first")
			tt.move(t, dir)
			head, err := git.HeadSHA(dir)
			if err != nil {
				t.Fatalf("HeadSHA() error = %v", err)
			}
			parents, err := git.CommitParents(dir, head)
			if err != nil {
				t.Fatalf("CommitParents() error = %v", err)
			}

			got := git.MergeRejection(dir, head, parents, tt.parent)

			if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
				t.Errorf("MergeRejection() = %q; want %q in it", got, tt.want)
			}
		})
	}
}
