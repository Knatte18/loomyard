// overview_test.go runs the format checker against loomyard's own PATTERN.

package pattern

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOverview_RealFilePassesCheck runs the format checker over the repository's own PATTERN.md.
//
//lym:only card batch webster webster-fix darn-write code-burler-fix harden-burler-fix harden-live pr-review adopt darn-guards parent-align finalize
func TestOverview_RealFilePassesCheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod found above the test's working directory")
		}
		dir = parent
	}

	findings := Check(os.DirFS(dir))
	for _, f := range findings {
		t.Errorf("%s %s (line %d): %s", f.Kind, f.Subject, f.Line, f.Message)
	}
}
