//go:build !windows

// wrapped_unix_test.go drives real git through a wrapper, the `env` program, and with reflogs stopped.

package gitexec_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// envWrap answers `env` ahead of the program and its arguments, with assignments for env to make.
// wrapperEnv is returned as the wrapper's own variables.
func envWrap(assignments, wrapperEnv []string) gitexec.Wrap {
	return func(program string, args []string) (string, []string, []string) {
		line := append(append(append([]string(nil), assignments...), program), args...)
		return "env", line, wrapperEnv
	}
}

func TestRunWrapped_StartsGitThroughTheWrapperWithLymsOverrides(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	repo := t.TempDir()
	if _, err := gitexec.Run([]string{"init", "-q"}, repo); err != nil {
		t.Fatalf("Run(init) = %v; want nil", err)
	}
	hooksDir, err := gitexec.HooksDir()
	if err != nil {
		t.Fatalf("HooksDir() = %v; want nil", err)
	}
	wrap := envWrap([]string{"GIT_EDITOR=argument-marker"}, []string{"GIT_PAGER=wrapper-marker"})

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"TakesLymsHooksDirectory", []string{"rev-parse", "--git-path", "hooks"}, hooksDir},
		{"RunsTheWrappersArgumentList", []string{"var", "GIT_EDITOR"}, "argument-marker"},
		{"TakesTheWrappersVariables", []string{"var", "GIT_PAGER"}, "wrapper-marker"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := gitexec.RunWrapped(wrap, tt.args, repo, "", nil)
			if err != nil || strings.TrimSpace(out) != tt.want {
				t.Errorf("RunWrapped(%q) = %q, %v; want %q, nil", tt.args, out, err, tt.want)
			}
		})
	}
	t.Run("RefusesARemoteSubcommand", func(t *testing.T) {
		t.Parallel()
		_, err := gitexec.RunWrapped(wrap, []string{"fetch"}, repo, "", nil)
		if err == nil || !strings.Contains(err.Error(), "unwrapped with gitexec.Run") {
			t.Errorf("RunWrapped(fetch) = %v; want a refusal naming the unwrapped run", err)
		}
	})
}

// TestStopReflogs_LaterGitWritesNoReflog is not parallel: the switch it turns on is process-wide.
func TestStopReflogs_LaterGitWritesNoReflog(t *testing.T) {
	tiergate.Require(t, 1)
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if _, err := gitexec.Run(args, repo); err != nil {
			t.Fatalf("Run(%q) = %v; want nil", args, err)
		}
	}
	hasReflog := func(branch string) bool {
		t.Helper()
		_, err := os.Stat(filepath.Join(repo, ".git", "logs", "refs", "heads", branch))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		return err == nil
	}
	run("init", "-q")
	run("commit", "--allow-empty", "-q", "-m", "first")

	restore := gitexec.StopReflogs()
	defer restore()
	run("update-ref", "refs/heads/unwrapped", "HEAD")
	args := []string{"update-ref", "refs/heads/wrapped", "HEAD"}
	if _, err := gitexec.RunWrapped(envWrap(nil, nil), args, repo, "", nil); err != nil {
		t.Fatalf("RunWrapped(%q) = %v; want nil", args, err)
	}
	restore()
	run("update-ref", "refs/heads/restored", "HEAD")

	for branch, want := range map[string]bool{"unwrapped": false, "wrapped": false, "restored": true} {
		if got := hasReflog(branch); got != want {
			t.Errorf("reflog of %s exists: %t; want %t", branch, got, want)
		}
	}
}
