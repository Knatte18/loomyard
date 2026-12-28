// modules_test.go covers the read of the nested modules a go.mod builds with.

package farmcaller_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestNestedModules(t *testing.T) {
	tiercheck.Require(t, 0)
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

	got, err := farmcaller.NestedModules(root)
	if want := []string{"deep/a", "z"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("NestedModules(root) = %q, %v; want %q", got, err, want)
	}
	if got, err := farmcaller.NestedModules(filepath.Join(root, "bare")); err != nil || len(got) != 0 {
		t.Errorf("NestedModules(a directory with no go.mod) = %q, %v; want none", got, err)
	}
	write(root, "not a go.mod\n")
	if _, err := farmcaller.NestedModules(root); err == nil {
		t.Error("NestedModules(an unparsable go.mod) error = nil; want one")
	}
}
