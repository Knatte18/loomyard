// provision_caller_test.go covers finding the toolchain distribution of this machine that a farm is sent.

package farmlisten_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCallerToolchain(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name           string
		language       farmwire.Language
		versionPattern string
		// program is the file below the root that a distribution holds.
		program string
	}{
		{"Go", farmwire.LanguageGo, `^go[0-9]`, filepath.Join("bin", "go")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			toolchain, root, err := farmlisten.CallerToolchain(context.Background(), langtable.Shipped(), tt.language, "")

			if err != nil {
				t.Fatal(err)
			}
			if toolchain.Language != tt.language {
				t.Errorf("CallerToolchain(%q) language = %q; want %q", tt.language, toolchain.Language, tt.language)
			}
			if !regexp.MustCompile(tt.versionPattern).MatchString(toolchain.Version) {
				t.Errorf("CallerToolchain(%q) version = %q; want one matching %s", tt.language, toolchain.Version, tt.versionPattern)
			}
			program := tt.program
			if runtime.GOOS == "windows" {
				program += ".exe"
			}
			if info, err := os.Stat(filepath.Join(root, program)); err != nil || !info.Mode().IsRegular() {
				t.Errorf("CallerToolchain(%q) root = %q; want a directory holding %s: %v", tt.language, root, program, err)
			}
		})
	}
}
