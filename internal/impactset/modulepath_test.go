// modulepath_test.go covers the reads of a directory's go.mod: its module path, for each kind of hub row,
// and the nested modules it builds with.

package impactset_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNestedModules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	write := func(dir, content string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(root, "module example.com/m\n\ngo 1.26\n\nreplace (\n"+
		"\texample.com/z => ./z\n"+
		"\texample.com/a => ./deep/a\n"+
		"\texample.com/outside => ../outside\n"+
		"\texample.com/bare => ./bare\n"+
		"\texample.com/remote => example.com/fork v1.0.0\n"+
		")\n")
	for _, dir := range []string{"z", "deep/a", "unreplaced"} {
		write(filepath.Join(root, dir), "module example.com/nested\n")
	}
	write(filepath.Join(parent, "outside"), "module example.com/outside\n")
	if err := os.Mkdir(filepath.Join(root, "bare"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := impactset.NestedModules(root)
	if want := []string{"deep/a", "z"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("NestedModules(root) = %q, %v; want %q", got, err, want)
	}
	if got, err := impactset.NestedModules(filepath.Join(root, "bare")); err != nil || len(got) != 0 {
		t.Errorf("NestedModules(a directory with no go.mod) = %q, %v; want none", got, err)
	}
	write(root, "not a go.mod\n")
	if _, err := impactset.NestedModules(root); err == nil {
		t.Error("NestedModules(an unparsable go.mod) error = nil; want one")
	}
}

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
