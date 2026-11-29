// lint_integration_test.go drives Lint over a real repository.

package tierlint_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/tierlint"
)

// TestLint_UnreadableChangedFileIsAnError replaces a committed test file with a directory.
// Git lists that path as changed, and it cannot be read as a file.
func TestLint_UnreadableChangedFileIsAnError(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "a_test.go")
	gitkit.Git(t, dir, "init", "-q")
	if err := os.WriteFile(file, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitkit.Git(t, dir, "add", "-A")
	gitkit.Git(t, dir, "commit", "-q", "-m", "base")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o755); err != nil {
		t.Fatal(err)
	}

	const wantPrefix = "tierlint: read a_test.go: "
	if _, err := tierlint.Lint(dir, ""); err == nil || !strings.HasPrefix(err.Error(), wantPrefix) {
		t.Errorf("Lint() error = %v; want it to open with %q", err, wantPrefix)
	}
}

// TestLint_ChangedTestFiles lints a working tree that edits, adds, deletes and leaves test files.
// It lints against HEAD and against an older base.
// Only a changed `_test.go` file outside the unchecked directories that breaks the rule is a finding.
func TestLint_ChangedTestFiles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const good = "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n" +
		"func TestGood(t *testing.T) {\n\ttiergate.Require(t, 0)\n}\n"
	const twoTiers = good + "\nfunc TestHigher(t *testing.T) {\n\ttiergate.Require(t, 1)\n}\n"
	const bare = "package p\n\nimport \"testing\"\n\nfunc TestBare(t *testing.T) {}\n"

	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commitAll := func(message string) string {
		t.Helper()
		gitkit.Git(t, dir, "add", "-A")
		gitkit.Git(t, dir, "commit", "-q", "-m", message)
		return gitkit.Git(t, dir, "rev-parse", "HEAD")
	}
	gitkit.Git(t, dir, "init", "-q")
	write("a_test.go", good)
	write("gone_test.go", good)
	base := commitAll("good tests")
	write("old_test.go", bare)
	commitAll("a committed break")

	write("a_test.go", twoTiers)
	write("new_test.go", bare)
	write("testdata/fixture_test.go", bare)
	write(lymdirs.LymDirName+"/fixture_test.go", bare)
	write("helper.go", bare)
	if err := os.Remove(filepath.Join(dir, "gone_test.go")); err != nil {
		t.Fatal(err)
	}

	const editedFailure = "a_test.go: its test functions name tier0 and tier1; keep one tier per file and move the others to a file of their own"
	const untrackedFailure = "new_test.go: TestBare does not open with tiergate.Require(t, N) naming its tier"
	const committedFailure = "old_test.go: TestBare does not open with tiergate.Require(t, N) naming its tier"
	tests := []struct {
		name string
		base string
		want []string
	}{
		{"AgainstHEAD", "", []string{editedFailure, untrackedFailure}},
		{"AgainstAnOlderBase", base, []string{editedFailure, untrackedFailure, committedFailure}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tierlint.Lint(dir, tt.base)
			if err != nil {
				t.Fatalf("Lint(%q) error = %v", tt.base, err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Lint(%q) = %q; want %q", tt.base, got, tt.want)
			}
		})
	}
}
