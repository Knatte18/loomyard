// entrylabels_test.go covers which board entry labels let a red-first lift past a closed scope.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRedFirstLiftPassesClosedScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		labels []string
		want   bool
	}{
		{"ABugEntryPasses", []string{"bug"}, true},
		{"ABugAmongOtherLabelsPasses", []string{"enhancement", "bug"}, true},
		{"AnEnhancementIsRefused", []string{"enhancement"}, false},
		{"AnEntryWithNoLabelIsRefused", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.RedFirstLiftPassesClosedScope(tt.labels, "bug"); got != tt.want {
				t.Errorf("RedFirstLiftPassesClosedScope(%q) = %v; want %v", tt.labels, got, tt.want)
			}
		})
	}
}
