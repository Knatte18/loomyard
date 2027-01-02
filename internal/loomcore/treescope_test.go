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
		name  string
		facts loomcore.TreeScopeFacts
		want  loomcore.TreeScope
	}{
		{"ADiffOutsideTheTreesRunsTheKeysOwnScope", loomcore.TreeScopeFacts{ChangedPaths: 1}, loomcore.TreeScopeOff},
		{"AnEmptyDiffRunsNothing", loomcore.TreeScopeFacts{Scoped: true}, loomcore.TreeScopeNothing},
		{"ADiffUnderTreesWithNoTargetRunsTheGuardTests", loomcore.TreeScopeFacts{ChangedPaths: 1, Scoped: true, Untargeted: true}, loomcore.TreeScopeGuards},
		{"ADiffUnderTreesWithTargetsRunsThem", loomcore.TreeScopeFacts{ChangedPaths: 2, Scoped: true, Targets: []string{"./cmd/x", "./tools/..."}}, loomcore.TreeScopeTargets},
		{"ADiffThatAlsoTouchesATreeWithNoTargetRunsTheGuardTestsToo", loomcore.TreeScopeFacts{ChangedPaths: 2, Scoped: true, Targets: []string{"./tools/..."}, Untargeted: true}, loomcore.TreeScopeTargetsAndGuards},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.ClassifyTreeScope(tt.facts); got != tt.want {
				t.Errorf("ClassifyTreeScope(%+v) = %v; want %v", tt.facts, got, tt.want)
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
