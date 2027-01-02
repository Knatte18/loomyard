// lint_realtool_test.go runs the golangci-lint this repository pins, with its config, over a repository of its own.
// It needs the network on a machine whose module cache lacks the program.

package golint_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/golint"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The test sets environment variables of the process, so it is not parallel.
func TestLint_JudgesChangedLinesAloneWithThePinnedProgram(t *testing.T) {
	tiergate.Require(t, 4)
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{".golangci.yml", ".golangci.mod", ".golangci.sum"} {
		content, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		write(name, string(content))
	}
	const oldCall = "package a\n\nimport \"os/exec\"\n\nfunc Old() error { return exec.Command(\"true\").Run() }\n"
	write("go.mod", "module example.com/m\n\ngo 1.26\n")
	write("a/a.go", oldCall)
	write("nested/go.mod", "module example.com/m/nested\n\ngo 1.26\n")
	gitkit.Git(t, root, "init", "-q")
	gitkit.Git(t, root, "add", "-A")
	gitkit.Git(t, root, "commit", "-q", "-m", "base")
	base := gitkit.Git(t, root, "rev-parse", "HEAD")

	lint := func() ([]string, error) {
		return golint.Lint(t.Context(), golint.Request{Worktree: root, Base: base})
	}
	if findings, err := lint(); err != nil || len(findings) != 0 {
		t.Fatalf("Lint() of an unchanged tree = %q, %v; want no finding", findings, err)
	}

	write("a/a.go", oldCall+`
func New() error { return exec.Command("true").Run() }

func Detached() error {
	return exec.Command("true").Start() //nolint:noctx // the process outlives its starter
}

func IgnoresAnError() { New() }
`)
	gitkit.Git(t, root, "commit", "-q", "-a", "-m", "a committed change")
	write("b/b.go", "package b\n\nfunc Same(x int) bool { return x == x }\n")
	write("b/testdata/c.go", oldCall)
	write("other/other_plan9.go", "package other\n\nimport \"os/exec\"\n\nfunc Other() error { return exec.Command(\"true\").Run() }\n")
	write("nested/n/n.go", "package n\n\nimport \"net/http\"\n\nfunc Get() (*http.Response, error) { return http.Get(\"http://localhost\") }\n")

	findings, err := lint()
	if err != nil {
		t.Fatalf("Lint() error = %v", err)
	}
	// The place and the linter are what a reader acts on; the text between them is the program's own.
	var places []string
	for _, finding := range findings {
		place, _, _ := strings.Cut(finding, ": ")
		places = append(places, place+finding[strings.LastIndex(finding, " "):])
	}
	want := []string{"a/a.go:7 (noctx)", "b/b.go:3 (staticcheck)", "nested/n/n.go:5 (noctx)"}
	if !slices.Equal(places, want) {
		t.Errorf("Lint() = %q; want findings at %q", findings, want)
	}

	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOPROXY", "off")
	if _, err := lint(); !errors.Is(err, golint.ErrProgramMissing) {
		t.Errorf("Lint() on a machine without the program = %v; want ErrProgramMissing", err)
	}

	write(".golangci.mod", "not a module file\n")
	if _, err := lint(); err == nil || errors.Is(err, golint.ErrProgramMissing) {
		t.Errorf("Lint() with a pin the change broke = %v; want an error that is not ErrProgramMissing", err)
	}
}
