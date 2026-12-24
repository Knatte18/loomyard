// reponame_test.go covers hubSuffix trimming in buildLocation:
// the current -LYMHUB suffix is trimmed from Location.RepoName, the retired -HUB suffix is not,
// and a hub basename with no suffix is left untouched.

package lymcwd

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins that only the current hub suffix is trimmed from RepoName and the retired one is not, which the resolution scenario covering its blocks never reads
func TestBuildLocation_RepoNameSuffixTrimming(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		hubBasename  string
		wantRepoName string
	}{
		{
			name:         "current suffix is trimmed",
			hubBasename:  "loomyard-LYMHUB",
			wantRepoName: "loomyard",
		},
		{
			// This is an accepted degradation, not a bug:
			// the retired suffix is not parsed, and RepoName is display-only.
			name:         "retired suffix is not trimmed",
			hubBasename:  "loomyard-HUB",
			wantRepoName: "loomyard-HUB",
		},
		{
			name:         "no suffix present is a no-op",
			hubBasename:  "loomyard",
			wantRepoName: "loomyard",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			hubPath := filepath.Join("home", "user", tt.hubBasename)
			workTreeRoot := filepath.Join(hubPath, "worktree")
			cwd := workTreeRoot

			got, err := buildLocation(cwd, workTreeRoot, hubPath, ".", false)
			if err != nil {
				t.Fatalf("buildLocation(%q, %q, %q, %q, false) returned error: %v", cwd, workTreeRoot, hubPath, ".", err)
			}
			if got.RepoName != tt.wantRepoName {
				t.Errorf("buildLocation(...).RepoName = %q; want %q", got.RepoName, tt.wantRepoName)
			}
		})
	}
}
