// mergerecord_test.go covers the overlap computation.

package landingshed

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestComputeOverlap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		parent, task []string
		want         Overlap
	}{
		{
			name:   "a shared file is a file overlap and, being Go, a package overlap",
			parent: []string{"internal/x/a.go", "docs/only-parent.md"},
			task:   []string{"internal/x/a.go", "docs/only-task.md"},
			want:   Overlap{Files: []string{"internal/x/a.go"}, Packages: []string{"internal/x"}},
		},
		{
			name:   "different Go files in one directory overlap by package only",
			parent: []string{"internal/x/b.go", "internal/x/c.go"},
			task:   []string{"internal/x/a.go"},
			want:   Overlap{Packages: []string{"internal/x"}},
		},
		{
			name:   "a parent change to PATTERN.md is a pattern overlap",
			parent: []string{"PATTERN.md"},
			task:   []string{"internal/y/a.go"},
			want:   Overlap{Pattern: []string{"PATTERN.md"}},
		},
		{
			name:   "a parent change under pattern/ is a pattern overlap",
			parent: []string{"pattern/PATTERN-x.md", "patterns/other.md"},
			task:   nil,
			want:   Overlap{Pattern: []string{"pattern/PATTERN-x.md"}},
		},
		{
			name:   "a parent change to PATTERN at the anchor is a pattern overlap, and one beside the anchor is not",
			parent: []string{"sub/PATTERN.md", "sub/pattern/PATTERN-x.md", "other/PATTERN.md", "other/pattern/PATTERN-x.md"},
			task:   nil,
			want:   Overlap{Pattern: []string{"sub/PATTERN.md", "sub/pattern/PATTERN-x.md"}},
		},
		{
			name:   "disjoint sides overlap nowhere",
			parent: []string{"a/one.go"},
			task:   []string{"b/two.go"},
			want:   Overlap{},
		},
	}
	// The anchor is the worktree root's subdirectory sub.
	patternDirs := []string{"sub", "."}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := computeOverlap(langtable.Shipped(), patternDirs, tt.parent, tt.task); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("computeOverlap(%v, %v) = %+v; want %+v", tt.parent, tt.task, got, tt.want)
			}
		})
	}
}
