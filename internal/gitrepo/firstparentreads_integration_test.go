// firstparentreads_integration_test.go covers the first-parent history walks by SHA, path and message.
// It also covers the read of a whole first-parent chain and of the first parents of a range.
// The walks run over a real repository whose main line merges a side branch.
// A second repository holds a signed commit, and its config shows signatures.

package gitrepo_test

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// commitApart commits everything staged in dir under message, with the author and the committer set apart:
// distinct names and emails, the author dated authored and the committer dated committed.
func commitApart(t *testing.T, dir, message string, authored, committed time.Time) {
	t.Helper()

	cmd := exec.Command("git", "commit", "-m", message)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Ada Author", "GIT_AUTHOR_EMAIL=ada@author.example",
		"GIT_AUTHOR_DATE="+authored.Format(time.RFC3339),
		"GIT_COMMITTER_NAME=Cid Committer", "GIT_COMMITTER_EMAIL=cid@committer.example",
		"GIT_COMMITTER_DATE="+committed.Format(time.RFC3339))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit %q in %s: %v; output: %s", message, dir, err, out)
	}
}

// TestFirstParentReads walks a main line of root, m1, a merge of a side commit, m2 and m3.
// The side commit edits dir/b.txt and carries the searched text, so a read that leaves the first-parent chain shows it.
// The signed-commit case reads a repository of its own.
func TestFirstParentReads(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := gitrepo.NewRigEmptyRepo(t)
	writeFile(t, dir, "a.txt", "root")
	commitAll(t, dir, "root")
	root := resolveRevOrFatal(t, dir, "HEAD")

	gitkit.Git(t, dir, "checkout", "-b", "side")
	if err := os.Mkdir(filepath.Join(dir, "dir"), 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	writeFile(t, dir, "dir/b.txt", "side")
	commitAll(t, dir, "side\n\nKey: side")
	gitkit.Git(t, dir, "checkout", "main")

	writeFile(t, dir, "other.txt", "m1")
	gitkit.Git(t, dir, "add", ".")
	commitApart(t, dir, "m1\n\nKey: one",
		time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), time.Date(2024, 1, 3, 4, 5, 6, 0, time.UTC))
	m1 := resolveRevOrFatal(t, dir, "HEAD")
	gitkit.Git(t, dir, "merge", "--no-ff", "-m", "merge side", "side")
	merge := resolveRevOrFatal(t, dir, "HEAD")
	writeFile(t, dir, "dir/b.txt", "main")
	commitAll(t, dir, "m2")
	m2 := resolveRevOrFatal(t, dir, "HEAD")
	gitkit.Git(t, dir, "rm", "-q", "dir/b.txt")
	gitkit.Git(t, dir, "commit", "-m", "m3\n\nkey: lower case")
	m3 := resolveRevOrFatal(t, dir, "HEAD")

	t.Run("SHAsFollowTheMainLineOnly", func(t *testing.T) {
		t.Parallel()
		got, err := repo.FirstParentSHAs(m3)
		if want := []string{m3, m2, merge, m1, root}; err != nil || !slices.Equal(got, want) {
			t.Errorf("FirstParentSHAs(m3) = (%v, %v); want (%v, nil)", got, err, want)
		}
	})

	t.Run("FirstParentsOfARange", func(t *testing.T) {
		t.Parallel()
		side := resolveRevOrFatal(t, dir, "side")
		got, err := repo.FirstParentsNotIn(m3, m1)
		if want := map[string]string{m3: m2, m2: merge, merge: m1, side: root}; err != nil || !maps.Equal(got, want) {
			t.Errorf("FirstParentsNotIn(m3, m1) = (%v, %v); want (%v, nil)", got, err, want)
		}
		orphan := strings.TrimSpace(gitkit.Git(t, dir, "commit-tree", "-m", "orphan", m3+"^{tree}"))
		got, err = repo.FirstParentsNotIn(orphan, m3)
		if want := map[string]string{orphan: ""}; err != nil || !maps.Equal(got, want) {
			t.Errorf("FirstParentsNotIn(orphan, m3) = (%v, %v); want (%v, nil)", got, err, want)
		}
	})

	t.Run("PathCommits", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			path  string
			limit int
			floor string
			want  []string
		}{
			{"AFileTakesTheMergeAndTheDeletion_NotTheSideCommit", "dir/b.txt", 0, "", []string{m3, m2, merge}},
			{"ADirectoryCountsTheChangesUnderIt", "dir", 0, "", []string{m3, m2, merge}},
			{"TheRootCommitChangesEveryPathItHolds", "a.txt", 0, "", []string{root}},
			{"AGlobIsMatchedLiterally", "*.txt", 0, "", nil},
			{"ANeverTouchedPathHasNone", "never.txt", 0, "", nil},
			{"ALimitKeepsTheNewest", "dir/b.txt", 2, "", []string{m3, m2}},
			{"AFloorLeavesOutItselfAndEveryOlderCommit", "dir/b.txt", 0, merge, []string{m3, m2}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := repo.FirstParentPathCommits(m3, tt.path, tt.limit, tt.floor)
				if err != nil || !slices.Equal(got, tt.want) {
					t.Errorf("FirstParentPathCommits(m3, %q, %d, %q) = (%v, %v); want (%v, nil)", tt.path, tt.limit, tt.floor, got, err, tt.want)
				}
			})
		}
	})

	t.Run("ChainRunsRootFirstWithEachCommitsTreeAuthorDatesAndMessage", func(t *testing.T) {
		t.Parallel()
		chain, err := repo.FirstParentChain(m3)
		if err != nil {
			t.Fatalf("FirstParentChain(m3) error = %v; want nil", err)
		}
		var shas []string
		for _, commit := range chain {
			shas = append(shas, commit.SHA)
		}
		if want := []string{root, m1, merge, m2, m3}; !slices.Equal(shas, want) {
			t.Fatalf("FirstParentChain(m3) SHAs = %v; want %v", shas, want)
		}
		identity := strings.Split(strings.TrimSpace(gitkit.Git(t, dir, "show", "-s", "--format=%an|%ae|%at|%ct|%cn|%ce", m1)), "|")
		authored, err := strconv.ParseInt(identity[2], 10, 64)
		if err != nil {
			t.Fatalf("parse the author date %q: %v", identity[2], err)
		}
		committed, err := strconv.ParseInt(identity[3], 10, 64)
		if err != nil {
			t.Fatalf("parse the committer date %q: %v", identity[3], err)
		}
		want := gitrepo.ChainCommit{
			SHA:            m1,
			Tree:           resolveRevOrFatal(t, dir, m1+"^{tree}"),
			AuthorName:     identity[0],
			AuthorEmail:    identity[1],
			Authored:       time.Unix(authored, 0).UTC(),
			CommitterName:  identity[4],
			CommitterEmail: identity[5],
			Committed:      time.Unix(committed, 0).UTC(),
			Message:        "m1\n\nKey: one\n",
		}
		if chain[1] != want {
			t.Errorf("FirstParentChain(m3)[1] = %+v; want %+v", chain[1], want)
		}
	})

	t.Run("MessagesContainingMatchCaseAndTheMainLineOnly", func(t *testing.T) {
		t.Parallel()
		got, err := repo.FirstParentMessagesContaining(m3, "Key:")
		if want := []gitrepo.CommitMessage{{SHA: m1, Message: "m1\n\nKey: one\n"}}; err != nil || !slices.Equal(got, want) {
			t.Errorf("FirstParentMessagesContaining(m3, Key:) = (%q, %v); want (%q, nil)", got, err, want)
		}
	})

	// log.showSignature makes git log print its signature check on stdout, ahead of the formatted commit.
	t.Run("ASignedCommitParsesUnderLogShowSignature", func(t *testing.T) {
		t.Parallel()
		signedDir, signedRepo := gitrepo.NewRigEmptyRepo(t)
		key := filepath.Join(t.TempDir(), "signing-key")
		gitkit.MustRun(t, signedDir, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key)
		gitkit.Git(t, signedDir, "config", "gpg.format", "ssh")
		gitkit.Git(t, signedDir, "config", "user.signingkey", key)
		gitkit.Git(t, signedDir, "config", "log.showSignature", "true")
		writeFile(t, signedDir, "a.txt", "signed")
		gitkit.Git(t, signedDir, "add", ".")
		gitkit.Git(t, signedDir, "commit", "-S", "-m", "signed\n\nKey: signed")
		tip := resolveRevOrFatal(t, signedDir, "HEAD")

		got, err := signedRepo.FirstParentPathCommits(tip, "a.txt", 0, "")
		if want := []string{tip}; err != nil || !slices.Equal(got, want) {
			t.Errorf("FirstParentPathCommits(tip, a.txt) = (%q, %v); want (%q, nil)", got, err, want)
		}
		commits, err := signedRepo.FirstParentMessagesContaining(tip, "Key:")
		if want := []gitrepo.CommitMessage{{SHA: tip, Message: "signed\n\nKey: signed\n"}}; err != nil || !slices.Equal(commits, want) {
			t.Errorf("FirstParentMessagesContaining(tip, Key:) = (%q, %v); want (%q, nil)", commits, err, want)
		}
		chain, err := signedRepo.FirstParentChain(tip)
		if err != nil || len(chain) != 1 || chain[0].SHA != tip || chain[0].Message != "signed\n\nKey: signed\n" {
			t.Errorf("FirstParentChain(tip) = (%+v, %v); want the one signed commit with its message", chain, err)
		}
	})

	t.Run("AnInvalidTipIsRefused", func(t *testing.T) {
		t.Parallel()
		const tip = "--all"
		if _, err := repo.FirstParentSHAs(tip); !errors.Is(err, gitrepo.ErrInvalidSHA) {
			t.Errorf("FirstParentSHAs(%q) error = %v; want ErrInvalidSHA", tip, err)
		}
		if _, err := repo.FirstParentPathCommits(tip, "a.txt", 0, ""); !errors.Is(err, gitrepo.ErrInvalidSHA) {
			t.Errorf("FirstParentPathCommits(%q) error = %v; want ErrInvalidSHA", tip, err)
		}
		if _, err := repo.FirstParentMessagesContaining(tip, "Key:"); !errors.Is(err, gitrepo.ErrInvalidSHA) {
			t.Errorf("FirstParentMessagesContaining(%q) error = %v; want ErrInvalidSHA", tip, err)
		}
		if _, err := repo.FirstParentChain(tip); !errors.Is(err, gitrepo.ErrInvalidSHA) {
			t.Errorf("FirstParentChain(%q) error = %v; want ErrInvalidSHA", tip, err)
		}
	})
}
