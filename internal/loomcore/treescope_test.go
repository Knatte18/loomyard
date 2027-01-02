// treescope_test.go covers how a verify site runs over a diff a tree map may scope, and the command it then runs.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestClassifyTreeScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		changed int
		scoped  bool
		targets []string
		want    loomcore.TreeScope
	}{
		{"ADiffOutsideTheTreesRunsTheKeysOwnScope", 1, false, nil, loomcore.TreeScopeOff},
		{"AnEmptyDiffRunsNothing", 0, true, nil, loomcore.TreeScopeNothing},
		{"ADiffUnderTreesWithNoTargetRunsTheGuardTests", 1, true, nil, loomcore.TreeScopeGuards},
		{"ADiffUnderTreesWithTargetsRunsThem", 2, true, []string{"./docs/...", "./tools/..."}, loomcore.TreeScopeTargets},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.ClassifyTreeScope(tt.changed, tt.scoped, tt.targets); got != tt.want {
				t.Errorf("ClassifyTreeScope(%d, %v, %q) = %v; want %v", tt.changed, tt.scoped, tt.targets, got, tt.want)
			}
		})
	}
}

func TestTreeScopedCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	want := "lym gate test --wait --gate darn-write ./docs/... ./tools/..."
	if got := loomcore.TreeScopedCommand("lym gate test --wait --gate darn-write", []string{"./docs/...", "./tools/..."}); got != want {
		t.Errorf("TreeScopedCommand() = %q; want %q", got, want)
	}
}
