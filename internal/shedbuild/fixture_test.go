// fixture_test.go holds writeStencilFile, a helper shedbuild's tests keep to themselves.
// Take the full Env from envkit.FullEnv.

package shedbuild

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// writeStencilFile writes content to the file at stencilstore.Path(dir, name) and creates its parent directory.
func writeStencilFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := stencilstore.Path(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir stencil parent %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write stencil %s: %v", path, err)
	}
}
