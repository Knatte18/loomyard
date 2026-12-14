// gitshim_test.go covers where the git shim directories sit and which PATH entries are stripped as such.

package tenting_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestGitShimDirs is not parallel: it sets environment variables.
func TestGitShimDirs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LYM_STATE_HOME", "")

	root, err := tenting.GitShimRoot()
	if err != nil {
		t.Fatalf("GitShimRoot() error = %v", err)
	}
	// The hashes are those of the two literal binary paths.
	binaries := map[string]string{"/opt/lym/a/lym": "eedba050", "/opt/lym/b/lym": "0951a917"}
	for binary, hash := range binaries {
		for range 2 {
			got, err := tenting.GitShimDir(binary)
			if want := filepath.Join(root, hash); err != nil || got != want {
				t.Errorf("GitShimDir(%q) = %q, %v; want %q", binary, got, err, want)
			}
		}
	}

	outside := t.TempDir()
	writeGit := func(dir, content string) string {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "git"), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	shimA := writeGit(filepath.Join(root, "eedba050"), "#!/bin/sh\n")
	shimB := filepath.Join(root, "0951a917")
	linkIntoRoot := filepath.Join(outside, "link")
	if err := os.Symlink(shimA, linkIntoRoot); err != nil {
		t.Fatal(err)
	}
	headed := writeGit(filepath.Join(outside, "headed"), tenting.GitShimScriptHeader+"exec lym\n")
	otherScript := writeGit(filepath.Join(outside, "other"), "#!/bin/sh\nexec git\n")

	separator := string(os.PathListSeparator)
	pathValue := strings.Join([]string{shimA, "/usr/bin", shimB, root + "-other", linkIntoRoot, headed, otherScript, "/bin"}, separator)
	want := strings.Join([]string{"/usr/bin", root + "-other", otherScript, "/bin"}, separator)
	if got := tenting.StripGitShimDirs(pathValue, root); got != want {
		t.Errorf("StripGitShimDirs(%q) = %q; want %q", pathValue, got, want)
	}
}
