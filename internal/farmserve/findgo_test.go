// findgo_test.go covers which go binary a run uses, and what it refuses when the farm holds none.

package farmserve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFindGo(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		version string
		// kept makes the version's go binary in the Go directory.
		kept bool
		// wantRefusal are the texts the refusal holds; none means the version's go binary is returned.
		wantRefusal []string
	}{
		{"AVersionTheFarmLacks", "go1.99.0", false, []string{"the farm holds no Go go1.99.0", "way forward"}},
		{"AVersionThatIsNoRelease", "devel go1.27-x", false, []string{"is no Go release the farm keeps", "way forward"}},
		{"AKeptVersion", "go1.99.0", true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			goDir := t.TempDir()
			if tt.kept {
				mustDo(t, os.MkdirAll(filepath.Join(goDir, tt.version, "bin"), 0o755))
				mustDo(t, os.WriteFile(goBinaryOf(goDir, tt.version), []byte("binary"), 0o755))
			}

			binary, refusal := findGo(goDir, tt.version)

			if len(tt.wantRefusal) == 0 {
				if want := goBinaryOf(goDir, tt.version); binary != want || refusal != "" {
					t.Errorf("findGo(%q) = %q, %q; want %q and no refusal", tt.version, binary, refusal, want)
				}
				return
			}
			if binary != "" {
				t.Errorf("findGo(%q) binary = %q; want none", tt.version, binary)
			}
			for _, want := range tt.wantRefusal {
				if !strings.Contains(refusal, want) {
					t.Errorf("findGo(%q) refusal = %q; want it to hold %q", tt.version, refusal, want)
				}
			}
		})
	}
}
