// modulepath_test.go covers the read of the module path a directory's go.mod declares, for each kind of hub row.

package impactset_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHubModulePath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const goMod = "// header\nmodule example.com/mod\n\ngo 1.22\n"
	tests := []struct {
		name  string
		row   string
		goMod string
		want  string
	}{
		{"AGoRowReadsTheModulePath", "go", goMod, "example.com/mod"},
		{"AGoRowWithNoGoModReadsNone", "go", "", ""},
		{"AGoModThatDeclaresNoModuleReadsNone", "go", "go 1.22\n", ""},
		{"ADotnetRowReadsNoGoMod", "dotnet", goMod, ""},
		{"APythonRowReadsNoGoMod", "python", goMod, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			row, ok := langtable.Shipped().Lookup(tt.row)
			if !ok {
				t.Fatalf("the shipped table holds no %q row", tt.row)
			}
			dir := t.TempDir()
			if tt.goMod != "" {
				if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(tt.goMod), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := impactset.HubModulePath(row, dir); got != tt.want {
				t.Errorf("HubModulePath(%s row, dir) = %q; want %q", tt.row, got, tt.want)
			}
		})
	}
}
