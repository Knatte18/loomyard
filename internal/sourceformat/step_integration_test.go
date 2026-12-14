// step_integration_test.go drives Step.Run over a real git repository:
// the commit of the formatted files, the formatted-trees record, and the cases that commit nothing.

package sourceformat_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/sourceformat"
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

	t.Run("CommitsTheFormattedFiles_AndRecordsTheTreeItFormatted", func(t *testing.T) {
		t.Parallel()
		root, base, step := newBranch(t)
		gitkit.CommitFile(t, root, "a.go", misformattedGo, "add a")
		before := gitkit.RevParse(t, root, "HEAD^{tree}")

		report, err := step.Run(context.Background(), base)

		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if head := gitkit.RevParse(t, root, "HEAD"); report.Commit != head {
			t.Errorf("Run().Commit = %q; want HEAD %q", report.Commit, head)
		}
		if !slices.Equal(report.Rewritten, []string{"a.go"}) {
			t.Errorf("Run().Rewritten = %v; want [a.go]", report.Rewritten)
		}
		if subject := strings.TrimSpace(gitkit.Git(t, root, "log", "-1", "--format=%s")); subject != sourceformat.CommitMessage {
			t.Errorf("HEAD's subject = %q; want %q", subject, sourceformat.CommitMessage)
		}
		if got := read(t, root, "a.go"); got != formattedGo {
			t.Errorf("a.go = %q; want %q", got, formattedGo)
		}
		if status := gitkit.GitStatusPorcelain(t, root); status != "" {
			t.Errorf("git status after Run = %q; want a clean worktree", status)
		}
		after := gitkit.RevParse(t, root, "HEAD^{tree}")
		if got := sourceformat.TreesFormattedInto(step.GateDir, after); !slices.Equal(got, []string{before}) {
			t.Errorf("TreesFormattedInto(HEAD's tree) = %v; want [%s]", got, before)
		}
	})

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
