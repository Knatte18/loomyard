// clonechecks_test.go tests the checks a clone makes on its directory and its fresh code store,
// and the hub name it derives.

package fabriccore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCloneDirectoryRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	statErr := errors.New("stat failed")
	tests := []struct {
		name      string
		statErr   error
		isDir     bool
		wantParts []string
	}{
		{"DirectoryIsUsable", nil, true, nil},
		{"UnreadableDirectoryNamesTheFailure", statErr, false, []string{"stat failed", "pass --into an existing directory"}},
		{"FileIsRefusedByName", nil, false, []string{"/work/hubs", "is not a directory", "pass --into an existing directory"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := fabriccore.CloneDirectoryRefusal("/work/hubs", tt.statErr, tt.isDir)
			if tt.wantParts == nil {
				if err != nil {
					t.Errorf("CloneDirectoryRefusal(%v, %v) = %v; want nil", tt.statErr, tt.isDir, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CloneDirectoryRefusal(%v, %v) = nil; want a refusal", tt.statErr, tt.isDir)
			}
			if tt.statErr != nil && !errors.Is(err, tt.statErr) {
				t.Errorf("CloneDirectoryRefusal error = %v; want it to wrap the stat failure", err)
			}
			for _, part := range tt.wantParts {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("CloneDirectoryRefusal error = %q; want it to contain %q", err, part)
				}
			}
		})
	}
}

func TestUncheckedOutWarpCloneRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name           string
		headBorn       bool
		remoteBranches []string
		wantRefused    bool
	}{
		{"BornHeadIsKept", true, []string{"origin/main"}, false},
		{"BornHeadWithNoBranchesIsKept", true, nil, false},
		{"UnbornHeadWithNoBranchesIsTheEmptyRemote", false, nil, false},
		{"UnbornHeadWithBranchesIsRefused", false, []string{"origin/main", "origin/dev"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := fabriccore.UncheckedOutWarpCloneRefusal(tt.headBorn, tt.remoteBranches, "https://example.com/warp")
			if (err != nil) != tt.wantRefused {
				t.Fatalf("UncheckedOutWarpCloneRefusal(%v, %v) = %v; want refused %v", tt.headBorn, tt.remoteBranches, err, tt.wantRefused)
			}
			if err == nil {
				return
			}
			for _, part := range []string{"https://example.com/warp", "nothing checked out", "(origin/main, origin/dev)"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("UncheckedOutWarpCloneRefusal error = %q; want it to contain %q", err, part)
				}
			}
		})
	}
}

func TestDeriveWarpName(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		url  string
		want string
	}{
		{"HttpsWithDotGit", "https://github.com/u/repo.git", "repo"},
		{"HttpsWithoutDotGit", "https://github.com/u/repo", "repo"},
		{"ScpFormWithDotGit", "git@github.com:u/repo.git", "repo"},
		{"TrailingSlash", "https://github.com/u/repo/", "repo"},
		{"WindowsFilePath", "C:\\path\\to\\repo.git", "repo"},
		{"TrailingBackslash", "C:\\path\\to\\repo\\", "repo"},
		{"OnlySeparators", ":", ""},
		{"Empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.DeriveWarpName(tt.url); got != tt.want {
				t.Errorf("DeriveWarpName(%q) = %q; want %q", tt.url, got, tt.want)
			}
		})
	}
}
