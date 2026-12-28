// resources_integration_test.go runs the -resources mode over a throwaway module outside every hub.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The test changes the working directory, which the whole process shares, so it does not run in parallel.
func TestRunResourcesAcceptsSpacesBetweenPatterns(t *testing.T) {
	tiergate.Require(t, 1)

	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/resources\n\ngo 1.22\n",
		"a/a.go": "package a\n",
		"b/b.go": "package b\n",
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	if err := runResources("", "./a, ./b"); err != nil {
		t.Errorf("runResources over two patterns with a space between them = %v; want no error", err)
	}
}
