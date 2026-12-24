// raddle_guard_test.go guards that internal/lymcwd never discovers or enumerates the _raddle directory,
// checking every non-test .go file in the package, with no file exempted.
// The package never scans the worktree to mirror dirs, so a nested or ignored _raddle is never treated as a sibling.

package lymcwd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRaddleGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("tree-scan", func(t *testing.T) {
		containsRaddle := func(data []byte) bool {
			return strings.Contains(string(data), "_raddle")
		}

		var failures []string

		scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/lymcwd"}, Shallow: true}, func(f *scankit.File) {
			if containsRaddle(f.Data) {
				failures = append(failures, filepath.Base(f.Rel))
			}
		})
		scankit.RequireFloor(t, scanned, 1, "raddle guard")

		if len(failures) > 0 {
			t.Errorf("found _raddle reference in production files: %v", failures)
		}
	})

	// Sub-test: verify the predicate itself on synthetic strings.
	t.Run("predicate", func(t *testing.T) {
		tests := []struct {
			name    string
			content string
			want    bool
		}{
			{
				name:    "contains _raddle",
				content: "path := filepath.Join(dir, _raddle, slug)",
				want:    true,
			},
			{
				name:    "clean",
				content: "return filepath.Join(l.Container, slug)",
				want:    false,
			},
		}

		containsRaddle := func(content string) bool {
			return strings.Contains(content, "_raddle")
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := containsRaddle(tt.content)
				if got != tt.want {
					t.Errorf("containsRaddle(%q) = %v, want %v", tt.content, got, tt.want)
				}
			})
		}
	})
}
