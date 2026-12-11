// changed_integration_test.go drives LintCommitRange and StripChanged over a real repository.

package notebooklint_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/notebooklint"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	notebookWithOutputs = "{\n \"cells\": [\n  {\n   \"cell_type\": \"code\",\n   \"execution_count\": 2,\n   \"metadata\": {},\n   \"outputs\": [\n    {\n     \"name\": \"stdout\",\n     \"output_type\": \"stream\",\n     \"text\": [\n      \"4\\n\"\n     ]\n    }\n   ],\n   \"source\": [\n    \"print(2 + 2)\"\n   ]\n  }\n ],\n \"metadata\": {},\n \"nbformat\": 4,\n \"nbformat_minor\": 5\n}\n"
	notebookLean        = "{\n \"cells\": [\n  {\n   \"cell_type\": \"code\",\n   \"execution_count\": null,\n   \"metadata\": {},\n   \"outputs\": [],\n   \"source\": [\n    \"print(2 + 2)\"\n   ]\n  }\n ],\n \"metadata\": {},\n \"nbformat\": 4,\n \"nbformat_minor\": 5\n}\n"
)

// TestLintCommitRange_ReadsTheNotebookThroughTheOperatorsFilter commits a stand-in blob that a smudge filter expands.
// The filter is the operator's own, set in the command scope:
// a filter the repository's config defines runs no program.
// The lint judges the expanded notebook, the form a checkout gives, and not the stored stand-in.
// It sets GIT_CONFIG_PARAMETERS, process-global state, so it runs without t.Parallel.
func TestLintCommitRange_ReadsTheNotebookThroughTheOperatorsFilter(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("GIT_CONFIG_PARAMETERS", "'filter.expand.smudge=cat expanded.json'")

	dir := t.TempDir()
	gitkit.Git(t, dir, "init", "-q")
	files := map[string]string{
		"base.txt":         "base\n",
		"expanded.json":    notebookWithOutputs,
		".gitattributes":   "*.ipynb filter=expand\n",
		"work/stand.ipynb": "stand-in\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", name, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	gitkit.Git(t, dir, "add", "base.txt", "expanded.json", ".gitattributes")
	gitkit.Git(t, dir, "commit", "-q", "-m", "base")
	base := gitkit.Git(t, dir, "rev-parse", "HEAD")
	gitkit.Git(t, dir, "add", "work/stand.ipynb")
	gitkit.Git(t, dir, "commit", "-q", "-m", "branch")

	findings, err := notebooklint.LintCommitRange(dir, base)
	if err != nil {
		t.Fatalf("LintCommitRange() error = %v", err)
	}
	if len(findings) != 1 || findings[0].String() != "work/stand.ipynb: holds outputs or execution counts" {
		t.Errorf("LintCommitRange() = %v; want the expanded notebook's outputs finding", findings)
	}
}

// TestChangedNotebooks_OverARepository walks one repository from a base that holds another notebook's outputs.
// A branch then commits a notebook with outputs, makes an uncommitted edit and strips.
// The steps share the repository and run in order, so the test is parallel as a whole and no step is.
func TestChangedNotebooks_OverARepository(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := t.TempDir()
	gitkit.Git(t, dir, "init", "-q")
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", name, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", name, err)
		}
		return string(data)
	}
	commit := func(message string) {
		t.Helper()
		gitkit.Git(t, dir, "add", "-A")
		gitkit.Git(t, dir, "commit", "-q", "-m", message)
	}

	write("theirs/other.ipynb", notebookWithOutputs)
	write("work/edited.ipynb", notebookLean)
	commit("base")
	base := gitkit.Git(t, dir, "rev-parse", "HEAD")

	write("work/edited.ipynb", notebookWithOutputs)
	write("work/zbroken.ipynb", "not json")
	write("work/notes.md", "notes\n")
	commit("branch")

	t.Run("the lint names each changed notebook that holds outputs or is no notebook, and none the branch left alone", func(t *testing.T) {
		findings, err := notebooklint.LintCommitRange(dir, base)
		if err != nil {
			t.Fatalf("LintCommitRange() error = %v", err)
		}
		var files []string
		for _, f := range findings {
			files = append(files, f.File)
		}
		if want := []string{"work/edited.ipynb", "work/zbroken.ipynb"}; !slices.Equal(files, want) {
			t.Errorf("LintCommitRange() files = %v; want %v", files, want)
		}
		if len(findings) == 2 && findings[0].String() != "work/edited.ipynb: holds outputs or execution counts" {
			t.Errorf("findings[0] = %q; want the outputs finding", findings[0].String())
		}
	})

	t.Run("a strip refuses a changed notebook that is no notebook and rewrites nothing", func(t *testing.T) {
		if _, err := notebooklint.StripChanged(dir, base); err == nil {
			t.Fatal("StripChanged() error = nil; want the broken notebook named")
		}
		if got := read("work/edited.ipynb"); got != notebookWithOutputs {
			t.Errorf("work/edited.ipynb = %q; want it untouched", got)
		}
	})

	write("work/zbroken.ipynb", notebookLean)
	write("work/new.ipynb", notebookWithOutputs)
	t.Run("a strip from the base clears the committed and untracked notebooks alone", func(t *testing.T) {
		stripped, err := notebooklint.StripChanged(dir, base)
		if err != nil {
			t.Fatalf("StripChanged() error = %v", err)
		}
		if want := []string{"work/edited.ipynb", "work/new.ipynb"}; !slices.Equal(stripped, want) {
			t.Errorf("StripChanged() = %v; want %v", stripped, want)
		}
		for _, name := range []string{"work/edited.ipynb", "work/new.ipynb", "work/zbroken.ipynb"} {
			if got := read(name); got != notebookLean {
				t.Errorf("%s = %q; want the lean notebook", name, got)
			}
		}
		if got := read("theirs/other.ipynb"); got != notebookWithOutputs {
			t.Errorf("theirs/other.ipynb = %q; want the notebook the branch left alone untouched", got)
		}
	})

	commit("stripped")
	t.Run("the lint passes the committed lean notebooks", func(t *testing.T) {
		findings, err := notebooklint.LintCommitRange(dir, base)
		if err != nil || len(findings) != 0 {
			t.Errorf("LintCommitRange() = %v, %v; want no findings", findings, err)
		}
	})
}
