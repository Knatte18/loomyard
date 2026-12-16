// review_test.go covers the refusals of a review pair's add.

package battencli

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReviewCreateRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want []string
	}{
		{"ALocalCopyOfTheBranch", &fabricengine.ErrBranchExists{Branch: "hanf/login"}, []string{"local branch hanf/login", "git branch -D hanf/login", `"lym batten run login"`}},
		{"ABranchGoneFromOrigin", &fabricengine.ErrOriginBranchMissing{Branch: "hanf/login"}, []string{"no longer holds the branch hanf/login", `"lym batten cancel login --remove"`}},
		{"ADirtySource", &fabricengine.ErrSourceDirty{Paths: []string{"a.go"}}, []string{"a.go", "commit or revert"}},
	} {
		err := reviewCreateRefusal(tt.err, "login", "hanf/login", func() bool { return false })
		for _, want := range tt.want {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: reviewCreateRefusal() = %v; want it to contain %q", tt.name, err, want)
			}
		}
	}
}
