// push_destination_integration_test.go covers the pushes whose record step writes nothing or fails.
// It runs them against real git repositories.

package gitrepo_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPush_AFailedRecordAfterALandedTransferStillSucceeds(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name   string
		branch string
		// prepare readies the clone and returns the push to run.
		// It also returns the commit that origin's branch holds afterwards, or an empty string for a deleted branch.
		prepare func(t *testing.T, clone string, repo *gitrepo.Repo) (call func() error, want string)
	}{
		{"PushBranch", "feature", func(t *testing.T, clone string, repo *gitrepo.Repo) (func() error, string) {
			gitkit.Git(t, clone, "checkout", "-b", "feature")
			want := gitkit.CommitFile(t, clone, "feature.txt", "feature", "feature commit")
			return func() error { return repo.PushBranch("origin", "feature", gitrepo.RefNamespace{}) }, want
		}},
		{"DeleteRemoteBranch", "doomed", func(t *testing.T, clone string, repo *gitrepo.Repo) (func() error, string) {
			gitkit.Git(t, clone, "push", "origin", "main:doomed")
			return func() error {
				deleted, err := repo.DeleteRemoteBranch("origin", "doomed", gitrepo.RefNamespace{})
				if err == nil && !deleted {
					return fmt.Errorf("DeleteRemoteBranch() deleted = false; want true")
				}
				return err
			}, ""
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			clone, origin := gitrepo.NewPublishedClone(t)
			repo := gitrepo.New(clone)
			call, want := tt.prepare(t, clone, repo)
			commonDir, err := repo.CommonDir()
			if err != nil {
				t.Fatalf("CommonDir() error = %v", err)
			}
			// A leftover lock file makes git refuse to write the tracking ref, so the record step fails after the transfer landed.
			trackingRef := "refs/remotes/origin/" + tt.branch
			lockFile := filepath.Join(commonDir, filepath.FromSlash(trackingRef)+".lock")
			if err := os.WriteFile(lockFile, nil, 0o644); err != nil {
				t.Fatalf("write %s: %v", lockFile, err)
			}
			trackingBefore := branchSHA(t, clone, trackingRef)

			if err := call(); err != nil {
				t.Errorf("%s error = %v; want nil, since the transfer landed", tt.name, err)
			}
			if got := bareBranchSHA(t, origin, "refs/heads/"+tt.branch); got != want {
				t.Errorf("origin's %s = %q; want %q", tt.branch, got, want)
			}
			// The held lock keeps the record off the ref, and the lock stays its holder's.
			if got := branchSHA(t, clone, trackingRef); got != trackingBefore {
				t.Errorf("%s after the push = %q; want it unmoved at %q", trackingRef, got, trackingBefore)
			}
			if _, err := os.Stat(lockFile); err != nil {
				t.Errorf("stat %s after the push = %v; want the held lock file left in place", lockFile, err)
			}
		})
	}
}

func TestPushBranch_APushWithNoTrackingRefToWriteLandsAndRecordsNothing(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name string
		// remoteFor readies the clone and returns the remote argument of the push.
		remoteFor func(t *testing.T, clone, bare string) string
	}{
		{"RemoteGivenAsAPath", func(t *testing.T, clone, bare string) string { return bare }},
		{"RemoteWhoseFetchRefspecMapsOnlyAnotherBranch", func(t *testing.T, clone, bare string) string {
			gitkit.Git(t, clone, "remote", "add", "-t", "other", "second", bare)
			return "second"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			clone, _, commit := gitrepo.NewFeatureClone(t)
			second := newBareRemote(t, t.TempDir())
			remote := tt.remoteFor(t, clone, second)
			trackingBefore := gitkit.Git(t, clone, "for-each-ref", "refs/remotes")

			if err := gitrepo.New(clone).PushBranch(remote, "feature", gitrepo.RefNamespace{}); err != nil {
				t.Fatalf("PushBranch(%q, feature) error = %v; want nil", remote, err)
			}

			if got := bareBranchSHA(t, second, "refs/heads/feature"); got != commit {
				t.Errorf("the pushed-to remote's feature = %q; want %q", got, commit)
			}
			if got := gitkit.Git(t, clone, "for-each-ref", "refs/remotes"); got != trackingBefore {
				t.Errorf("remote-tracking refs after the push = %q; want them unchanged at %q", got, trackingBefore)
			}
		})
	}
}
