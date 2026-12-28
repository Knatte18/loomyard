// snapshotread_reftable_test.go drives the snapshot reader's ref and HEAD reads.
// The repository it reads keeps its refs in a backend other than files.
package fabricengine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reftableGit runs git with args in dir and returns its trimmed output.
func reftableGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitexec.Run(args, dir)
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(out)
}

func TestSnapshotReader_ReadsARefsNotFilesRepositoryThroughGit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := t.TempDir()
	if _, err := gitexec.Run([]string{"init", "--ref-format=reftable", "-b", "main"}, dir); err != nil {
		// A skip is read by its last printed line, so git's error goes before the reason.
		t.Logf("git init: %v", err)
		t.Skip("this git cannot create a reftable repository")
	}
	reader := fabricengine.NewSnapshotReaderForTest()

	if branch, detached, err := reader.HeadRef(dir); err != nil || branch != "main" || detached {
		t.Errorf("HeadRef() on an unborn branch = (%q, %v, %v); want (main, false, nil)", branch, detached, err)
	}
	if _, err := reader.HeadCommit(dir); !errors.Is(err, gitrepo.ErrNoCommits) {
		t.Errorf("HeadCommit() on an unborn branch error = %v; want ErrNoCommits", err)
	}
	if tip, err := reader.BranchTip(dir, "main"); err != nil || tip != "" {
		t.Errorf("BranchTip(main) on an unborn branch = (%q, %v); want (\"\", nil)", tip, err)
	}

	reftableGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "first")
	commit := reftableGit(t, dir, "rev-parse", "HEAD")
	if tip, err := reader.BranchTip(dir, "main"); err != nil || tip != commit {
		t.Errorf("BranchTip(main) = (%q, %v); want (%q, nil)", tip, err, commit)
	}
	if tip, err := reader.BranchTip(dir, "absent"); err != nil || tip != "" {
		t.Errorf("BranchTip(absent) = (%q, %v); want (\"\", nil)", tip, err)
	}
	if head, err := reader.HeadCommit(dir); err != nil || head != commit {
		t.Errorf("HeadCommit() = (%q, %v); want (%q, nil)", head, err, commit)
	}

	if detached, err := gitrepo.New(dir).HeadDetached(); err != nil || detached {
		t.Errorf("HeadDetached() on a branch = (%v, %v); want (false, nil)", detached, err)
	}

	reftableGit(t, dir, "checkout", "--detach")
	if detached, err := gitrepo.New(dir).HeadDetached(); err != nil || !detached {
		t.Errorf("HeadDetached() on a detached HEAD = (%v, %v); want (true, nil)", detached, err)
	}
	if branch, detached, err := reader.HeadRef(dir); err != nil || branch != "" || !detached {
		t.Errorf("HeadRef() on a detached HEAD = (%q, %v, %v); want (\"\", true, nil)", branch, detached, err)
	}
	if head, err := reader.HeadCommit(dir); err != nil || head != commit {
		t.Errorf("HeadCommit() on a detached HEAD = (%q, %v); want (%q, nil)", head, err, commit)
	}
}
