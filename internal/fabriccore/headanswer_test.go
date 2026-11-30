// headanswer_test.go tests when a kept answer about a code HEAD still holds.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHeadAnswerKept(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		head, sha string
		want      bool
	}{
		{"SameHeadAndShaKeep", "head", "sha", true},
		{"AMovedHeadDoesNot", "moved", "sha", false},
		{"AnotherShaDoesNot", "head", "other", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.HeadAnswerKept("head", "sha", tt.head, tt.sha); got != tt.want {
				t.Errorf("HeadAnswerKept(head, sha, %s, %s) = %v; want %v", tt.head, tt.sha, got, tt.want)
			}
		})
	}
}
