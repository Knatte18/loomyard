// invalidargs_test.go covers the refusal of a malformed or option-shaped revision by the reads and writes that take one.

package gitrepo

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// errOf returns the error of a read and drops its value.
func errOf[T any](_ T, err error) error {
	return err
}

func TestInvalidRevisionsAreRefusedBeforeGitRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const valid = "0123456789abcdef0123456789abcdef01234567"
	// The directory is no repository, so a method that reached git would return git's error instead of ErrInvalidSHA.
	repo := New(t.TempDir())
	dest := t.TempDir()

	tests := []struct {
		name string
		call func(bad string) error
	}{
		{"IsAncestor", func(bad string) error { return errOf(repo.IsAncestor(bad, "HEAD")) }},
		{"IsAncestor of an option-shaped ref", func(string) error { return errOf(repo.IsAncestor(valid, "-d")) }},
		{"AncestorSHAs", func(bad string) error { return errOf(repo.AncestorSHAs(bad)) }},
		{"MergeBase first", func(bad string) error { return errOf(repo.MergeBase(bad, valid)) }},
		{"MergeBase second", func(bad string) error { return errOf(repo.MergeBase(valid, bad)) }},
		{"CommitsNotIn tip", func(bad string) error { return errOf(repo.CommitsNotIn(bad, valid)) }},
		{"CommitsNotIn base", func(bad string) error { return errOf(repo.CommitsNotIn(valid, bad)) }},
		{"FirstParentsNotIn tip", func(bad string) error { return errOf(repo.FirstParentsNotIn(bad, valid)) }},
		{"FirstParentsNotIn base", func(bad string) error { return errOf(repo.FirstParentsNotIn(valid, bad)) }},
		{"FirstParentSHAs", func(bad string) error { return errOf(repo.FirstParentSHAs(bad)) }},
		{"FirstParentPathCommits tip", func(bad string) error { return errOf(repo.FirstParentPathCommits(bad, "a.txt", 0, "")) }},
		{"FirstParentPathCommits floor", func(bad string) error { return errOf(repo.FirstParentPathCommits(valid, "a.txt", 0, bad)) }},
		{"FirstParentMessagesContaining", func(bad string) error { return errOf(repo.FirstParentMessagesContaining(bad, "Key:")) }},
		{"FirstParentChain", func(bad string) error { return errOf(repo.FirstParentChain(bad)) }},
		{"FileAtRevision", func(bad string) error { return errOf(repo.FileAtRevision(bad, "a.txt")) }},
		{"FileIDAtRevision", func(bad string) error { return errOf(repo.FileIDAtRevision(bad, "a.txt")) }},
		{"FilesInDirAtRevision", func(bad string) error { return errOf(repo.FilesInDirAtRevision(bad, "dir")) }},
		{"FilesUnderDirAtRevision", func(bad string) error { return errOf(repo.FilesUnderDirAtRevision(bad, "dir")) }},
		{"TreeEntriesUnderDirAtRevision", func(bad string) error { return errOf(repo.TreeEntriesUnderDirAtRevision(bad, "dir")) }},
		{"HeadContains", func(bad string) error { return errOf(repo.HeadContains(bad)) }},
		{"WriteTreeAtRevision", func(bad string) error { return repo.WriteTreeAtRevision(bad, dest) }},
		{"Log", func(bad string) error { return errOf(repo.Log(bad, LogQuery{})) }},
		{"SubdirsAtRevision", func(bad string) error { return errOf(repo.SubdirsAtRevision(bad, "")) }},
		{"PreImageLines", func(bad string) error { return errOf(repo.PreImageLines(bad)) }},
		{"BlameLines", func(bad string) error { return errOf(repo.BlameLines(bad, "a.txt", []int{1})) }},
		{"BlameLines of an option-shaped path", func(string) error { return errOf(repo.BlameLines(valid, "-x", []int{1})) }},
		{"CommitDetail", func(bad string) error { return errOf(repo.CommitDetail(bad)) }},
		{"ChangedFilesSince", func(bad string) error { return errOf(repo.ChangedFilesSince(bad)) }},
		{"ResetHard", func(bad string) error { return repo.ResetHard(bad) }},
		{"ResetKeep", func(bad string) error { return repo.ResetKeep(bad) }},
		{"MergeStart of an option-shaped ref", func(string) error { return errOf(repo.MergeStart("--squash", false)) }},
		{"MergeFFOnly of an option-shaped ref", func(string) error { return repo.MergeFFOnly("--squash") }},
		{"MergeTreeStages ours", func(bad string) error { return errOf(repo.MergeTreeStages(bad, valid)) }},
		{"MergeTreeStages theirs", func(bad string) error { return errOf(repo.MergeTreeStages(valid, bad)) }},
		{"MergeTreeFrom base", func(bad string) error { return errOf(repo.MergeTreeFrom(bad, valid, valid)) }},
		{"WriteCommitTree tree", func(bad string) error { return errOf(repo.WriteCommitTree(bad, []string{valid}, "message")) }},
		{"WriteCommitTree parent", func(bad string) error { return errOf(repo.WriteCommitTree(valid, []string{bad}, "message")) }},
		{"UpdateRemoteBranchLeased sha", func(bad string) error {
			return repo.UpdateRemoteBranchLeased("origin", "main", bad, valid, RefNamespace{})
		}},
		{"UpdateRemoteBranchLeased lease", func(bad string) error {
			return repo.UpdateRemoteBranchLeased("origin", "main", valid, bad, RefNamespace{})
		}},
		{"DeleteRemoteBranchLeased", func(bad string) error { return repo.DeleteRemoteBranchLeased("origin", "main", bad, RefNamespace{}) }},
		{"DeleteRemoteBranchLeased of an empty lease", func(string) error { return repo.DeleteRemoteBranchLeased("origin", "main", "", RefNamespace{}) }},
		{"DeleteRemoteTagsLeased", func(bad string) error {
			return repo.DeleteRemoteTagsLeased("origin", []TagLease{{Name: "tag", Expect: bad}}, RefNamespace{})[0]
		}},
		{"DeleteRemoteTagsLeased of an empty lease", func(string) error {
			return repo.DeleteRemoteTagsLeased("origin", []TagLease{{Name: "tag", Expect: ""}}, RefNamespace{})[0]
		}},
	}
	for _, tt := range tests {
		for _, bad := range []string{"abc", "--help"} {
			if err := tt.call(bad); !errors.Is(err, ErrInvalidSHA) {
				t.Errorf("%s with %q error = %v; want ErrInvalidSHA", tt.name, bad, err)
			}
		}
	}
}
