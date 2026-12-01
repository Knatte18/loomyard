// treeanchor_integration_test.go pins how a branch's committed anchor marker settles its anchor.
// A marker wins, a blank one counts as none, and an unusable one is an error.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTreeAnchor covers what a committed marker answers, over a plain repository holding the listed files.
func TestTreeAnchor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const fallback = "the-fallback"
	wired := []string{"_lym", ".lym"}

	tests := []struct {
		name    string
		files   map[string]string
		want    string
		wantErr bool
	}{
		{"CommittedMarkerWins", map[string]string{lymcwd.AnchorFileName: "sub\n", "_lym/config.yaml": "x"}, "sub", false},
		{"BlankCommittedMarkerCountsAsNone", map[string]string{lymcwd.AnchorFileName: " \n", "sub/_lym/config.yaml": "x"}, "sub", false},
		{"UnusableCommittedMarkerIsAnError", map[string]string{lymcwd.AnchorFileName: "../out\n"}, "", true},
		{"NoWiredNameAnswersTheFallback", map[string]string{"docs/readme": "x"}, fallback, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := fabricengine.NewPlainWarpRepoForTest(t)
			for rel, content := range tt.files {
				gitkit.CommitFile(t, repo, rel, content, "add "+rel)
			}

			got, err := fabricengine.TreeAnchorForTest(repo, "HEAD", wired, fallback)
			if (err != nil) != tt.wantErr {
				t.Fatalf("TreeAnchor(HEAD) error = %v; want error: %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("TreeAnchor(HEAD) = %q; want %q", got, tt.want)
			}
		})
	}
}
