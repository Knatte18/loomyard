// step_integration_test.go drives Step.Run over a real git repository:
// the commit of the formatted files, the formatted-trees record, and the cases that commit nothing.

package sourceformat_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStepRun(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// newBranch returns a repository whose base commit holds a formatted file, with the base's SHA,
	// and a step over it whose gate directory lies outside the worktree.
	newBranch := func(t *testing.T) (root, base string, step sourceformat.Step) {
		t.Helper()
		root = t.TempDir()
		gitkit.Git(t, root, "init", "-b", "main")
		gitkit.Git(t, root, "config", "user.email", "test@test.com")
		gitkit.Git(t, root, "config", "user.name", "Test")
		gitkit.CommitFile(t, root, "base.go", formattedGo, "base")
		base = gitkit.RevParse(t, root, "HEAD")
		return root, base, sourceformat.Step{Root: root, GateDir: t.TempDir(), Languages: langtable.Shipped()}
	}
	read := func(t *testing.T, root, name string) string {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", name, err)
		}
		return string(got)
	}

	for _, tt := range []struct {
		name, file, source, want string
		// wantRecorded is true when the formatted tree is recorded as made from the tree before it.
		wantRecorded bool
	}{
		{"CommitsTheFormattedFiles_AndRecordsTheTreeItFormatted", "a.go", misformattedGo, formattedGo, true},
		{
			"NewLineBreaksInACSharpString_AreNotRecorded", "A.cs",
			"class A\n{\n    string s = \"\"\"\n        a\n        b\n        \"\"\";\n}\n",
			"class A\r\n{\r\n    string s = \"\"\"\r\n        a\r\n        b\r\n        \"\"\";\r\n}\r\n", false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(sourceformat.DotnetProgram); err != nil && filepath.Ext(tt.file) == ".cs" {
				t.Skip("dotnet is not on PATH")
			}
			root, base, step := newBranch(t)
			if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte(".editorconfig\n"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			if err := os.WriteFile(filepath.Join(root, ".editorconfig"), []byte("root = true\n\n[*.cs]\nend_of_line = crlf\n"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			gitkit.CommitFile(t, root, tt.file, tt.source, "add the file")
			before := gitkit.RevParse(t, root, "HEAD^{tree}")

			report, err := step.Run(context.Background(), base)

			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if head := gitkit.RevParse(t, root, "HEAD"); report.Commit != head {
				t.Errorf("Run().Commit = %q; want HEAD %q", report.Commit, head)
			}
			if !slices.Equal(report.Rewritten, []string{tt.file}) {
				t.Errorf("Run().Rewritten = %v; want [%s]", report.Rewritten, tt.file)
			}
			if subject := strings.TrimSpace(gitkit.Git(t, root, "log", "-1", "--format=%s")); subject != sourceformat.CommitMessage {
				t.Errorf("HEAD's subject = %q; want %q", subject, sourceformat.CommitMessage)
			}
			if got := read(t, root, tt.file); got != tt.want {
				t.Errorf("%s = %q; want %q", tt.file, got, tt.want)
			}
			if status := gitkit.GitStatusPorcelain(t, root); status != "" {
				t.Errorf("git status after Run = %q; want a clean worktree", status)
			}
			var wantFrom []string
			if tt.wantRecorded {
				wantFrom = []string{before}
			}
			after := gitkit.RevParse(t, root, "HEAD^{tree}")
			if got := sourceformat.TreesFormattedInto(step.GateDir, after); !slices.Equal(got, wantFrom) {
				t.Errorf("TreesFormattedInto(HEAD's tree) = %v; want %v", got, wantFrom)
			}
		})
	}

	t.Run("AFormattedBranch_GetsNoCommit", func(t *testing.T) {
		t.Parallel()
		root, base, step := newBranch(t)
		head := gitkit.CommitFile(t, root, "a.go", formattedGo, "add a")

		report, err := step.Run(context.Background(), base)

		if err != nil || report.Commit != "" {
			t.Fatalf("Run() = commit %q, error %v; want no commit and no error", report.Commit, err)
		}
		if got := gitkit.RevParse(t, root, "HEAD"); got != head {
			t.Errorf("HEAD = %q; want it unmoved at %q", got, head)
		}
	})

	t.Run("AFailedCommit_LeavesTheWorktreeAsItFoundIt", func(t *testing.T) {
		t.Parallel()
		root, base, step := newBranch(t)
		gitkit.CommitFile(t, root, "a.go", misformattedGo, "add a")
		// A held branch lock lets the staging through and fails the commit.
		if err := os.WriteFile(filepath.Join(root, ".git", "refs", "heads", "main.lock"), nil, 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		_, err := step.Run(context.Background(), base)

		if err == nil {
			t.Fatalf("Run() error = nil; want the commit failure")
		}
		if got := read(t, root, "a.go"); got != misformattedGo {
			t.Errorf("a.go = %q; want %q put back", got, misformattedGo)
		}
		if status := gitkit.GitStatusPorcelain(t, root); status != "" {
			t.Errorf("git status after Run = %q; want a clean worktree", status)
		}
	})

	t.Run("AFailedProgramsNote_QuotesNoneOfItsOutput", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("the stand-in formatter is a shell script")
		}
		root, base, step := newBranch(t)
		gitkit.CommitFile(t, root, "a.py", "x=1\n", "add a")
		program := filepath.Join(root, ".venv", "bin", "ruff")
		if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(program, []byte("#!/bin/sh\necho text of a file\nexit 2\n"), 0o755); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte(".venv/\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		report, err := step.Run(context.Background(), base)

		if want := []string{"python: " + program + " exited 2"}; err != nil || !slices.Equal(report.Notes, want) {
			t.Errorf("Run() = notes %q, error %v; want %q and no error", report.Notes, err, want)
		}
	})

	// The stand-in formatter is a shell script, so the subtest is not generated on Windows.
	if runtime.GOOS != "windows" {
		t.Run("AProjectOfVeryManyFilesInASubfolder_IsFormattedByItsOwnRuff", func(t *testing.T) {
			t.Parallel()
			root, base, step := newBranch(t)
			gitkit.CommitFile(t, root, "top.py", "x=1\n", "add top")
			gitkit.CommitFile(t, root, "app/pyproject.toml", "[project]\nname = \"app\"\n", "add the project")
			// Linux starts no process with an argument of 128 KiB, and the paths of these files are longer together.
			var files []string
			for i := range 400 {
				file := fmt.Sprintf("app/src/%s/%s_%03d.py", strings.Repeat("d", 200), strings.Repeat("f", 180), i)
				filekit.WriteIn(t, root, file, "x=1\n")
				files = append(files, file)
			}
			gitkit.Git(t, root, "add", "-A")
			gitkit.Git(t, root, "commit", "-q", "-m", "add the project's files")
			program := filepath.Join(root, "app", ".venv", "bin", "ruff")
			if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			// The stand-in rewrites the files it is given after its `format --force-exclude` arguments.
			if err := os.WriteFile(program, []byte("#!/bin/sh\nshift 2\nfor file in \"$@\"; do echo 'x = 1' > \"$file\"; done\n"), 0o755); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte(".venv/\n"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			report, err := step.Run(context.Background(), base)

			if err != nil || !slices.Equal(report.Rewritten, files) {
				t.Errorf("Run() = %d files rewritten, error %v; want the project's %d files and no error", len(report.Rewritten), err, len(files))
			}
			if want := []string{"python: .venv/bin/ruff is absent, so 1 of 401 python files were not formatted"}; !slices.Equal(report.Notes, want) {
				t.Errorf("Run().Notes = %.500q; want %q", report.Notes, want)
			}
			for _, file := range files {
				if got := read(t, root, file); got != "x = 1\n" {
					t.Fatalf("%s = %q; want %q", file, got, "x = 1\n")
				}
			}
		})
	}

	for _, tt := range []struct {
		name string
		// script writes files from the worktree root.
		// Its b.py is one the branch never changed.
		// The stand-in also writes notes.txt, which no formatter's language holds.
		script        string
		wantRewritten []string
	}{
		{"AFileRewrittenUnaskedBesideTheRequest_IsPutBack", "echo 'x = 1' > a.py\necho 'y = 2' > b.py\n", []string{"a.py"}},
		{"AFileRewrittenUnaskedWithTheRequestUnchanged_IsPutBack", "echo 'y = 2' > b.py\n", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if runtime.GOOS == "windows" {
				t.Skip("the stand-in formatter is a shell script")
			}
			root, _, step := newBranch(t)
			base := gitkit.CommitFile(t, root, "b.py", "y=2\n", "add b")
			gitkit.CommitFile(t, root, "a.py", "x=1\n", "add a")
			program := filepath.Join(root, ".venv", "bin", "ruff")
			if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(program, []byte("#!/bin/sh\necho n > notes.txt\n"+tt.script), 0o755); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte(".venv/\n"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			report, err := step.Run(context.Background(), base)

			if err != nil || !slices.Equal(report.Rewritten, tt.wantRewritten) {
				t.Errorf("Run() = rewritten %v, error %v; want %v and no error", report.Rewritten, err, tt.wantRewritten)
			}
			if len(report.Notes) != 0 {
				t.Errorf("Run().Notes = %q; want none for a file put back", report.Notes)
			}
			if got := read(t, root, "b.py"); got != "y=2\n" {
				t.Errorf("b.py = %q; want %q", got, "y=2\n")
			}
			if status := strings.TrimSpace(gitkit.GitStatusPorcelain(t, root)); status != "?? notes.txt" {
				t.Errorf("git status after Run = %q; want notes.txt alone left", status)
			}
		})
	}

	t.Run("ADirtyWorktree_IsNotFormatted", func(t *testing.T) {
		t.Parallel()
		root, base, step := newBranch(t)
		gitkit.CommitFile(t, root, "a.go", misformattedGo, "add a")
		edited := misformattedGo + "func  G( ) {}\n"
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(edited), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		report, err := step.Run(context.Background(), base)

		if err != nil || report.Commit != "" {
			t.Fatalf("Run() = commit %q, error %v; want no commit and no error", report.Commit, err)
		}
		if got := read(t, root, "a.go"); got != edited {
			t.Errorf("a.go = %q; want the uncommitted edit %q left as it is", got, edited)
		}
	})
}
