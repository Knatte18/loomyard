//go:build !windows

// wrapped_unix_test.go drives real git through a wrapper, the `env` program, and with reflogs stopped.

package gitexec_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/tenting"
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

func TestRunner_StartsGitThroughTheWrapperWithLymsOverrides(t *testing.T) {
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
	t.Run("ARunnerRunsEveryCommandThroughOneWrapperStart", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS != "linux" {
			t.Skip("a runner opens its spool files without following a link, which needs Linux")
		}
		var starts atomic.Int32
		counted := func(program string, args []string) (string, []string, []string) {
			starts.Add(1)
			return wrap(program, args)
		}
		dropPager := func(env []string) []string {
			return slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return strings.HasPrefix(entry, "GIT_PAGER=") })
		}
		runner := gitexec.NewRunner(counted, dropPager, repo, t.TempDir(), time.Minute)
		t.Cleanup(func() {
			if err := runner.Close(); err != nil {
				t.Errorf("Close() = %v; want nil", err)
			}
		})
		for _, tt := range tests {
			out, err := runner.Run(tt.args, repo, "", nil)
			if err != nil || strings.TrimSpace(out) != tt.want {
				t.Errorf("Runner.Run(%q) = %q, %v; want %q, nil", tt.args, out, err, tt.want)
			}
		}
		if out, err := runner.Run([]string{"hash-object", "--stdin"}, repo, "fed\n", nil); err != nil || strings.TrimSpace(out) != "3b63050a8529c2e5d269afac7290cd4d81a2c393" {
			t.Errorf("Runner.Run(hash-object --stdin) = %q, %v; want the blob of its input, nil", out, err)
		}
		extra := []string{"GIT_EDITOR=it's-extra", "GIT_PAGER=dropped"}
		if out, err := runner.Run([]string{"var", "GIT_EDITOR"}, repo, "", extra); err != nil || strings.TrimSpace(out) != "it's-extra" {
			t.Errorf("Runner.Run(var GIT_EDITOR) with an extra variable = %q, %v; want %q, nil", out, err, "it's-extra")
		}
		if out, err := runner.Run([]string{"var", "GIT_PAGER"}, repo, "", extra); err != nil || strings.TrimSpace(out) != "wrapper-marker" {
			t.Errorf("Runner.Run(var GIT_PAGER) with an extra variable the filter drops = %q, %v; want %q, nil", out, err, "wrapper-marker")
		}
		_, err := runner.Run([]string{"rev-parse", "--verify", "--quiet", "refs/heads/none"}, repo, "", nil)
		var gitErr *gitexec.GitError
		if !errors.As(err, &gitErr) || gitErr.ExitCode != 1 {
			t.Errorf("Runner.Run(rev-parse of a missing ref) = %v; want a *GitError with exit code 1", err)
		}
		if _, err := runner.Run([]string{"fetch"}, repo, "", nil); err == nil || !strings.Contains(err.Error(), "unwrapped with gitexec.Run") {
			t.Errorf("Runner.Run(fetch) = %v; want a refusal naming the unwrapped run", err)
		}
		// A config call reads no repository config first, so nothing but the Runner meets the missing directory.
		_, err = runner.Run([]string{"config", "--list"}, filepath.Join(repo, "missing"), "", nil)
		if !errors.Is(err, fs.ErrNotExist) || errors.As(err, &gitErr) && gitErr.ExitCode == 126 {
			t.Errorf("Runner.Run in a missing directory = %v; want the start's own error", err)
		}
		if got := starts.Load(); got != 1 {
			t.Errorf("wrapper starts = %d; want 1", got)
		}
		if err := runner.Suspend(); err != nil {
			t.Fatalf("Suspend() = %v; want nil", err)
		}
		if out, err := runner.Run(tests[1].args, repo, "", nil); err != nil || strings.TrimSpace(out) != tests[1].want {
			t.Errorf("Runner.Run after Suspend = %q, %v; want %q, nil", out, err, tests[1].want)
		}
		if got := starts.Load(); got != 2 {
			t.Errorf("wrapper starts after Suspend and a run = %d; want 2", got)
		}
	})
	t.Run("ALineAGitsChildWritesOnTheShellsPipesFailsTheRunner", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS != "linux" {
			t.Skip("the alias reaches the shell's pipes through /proc")
		}
		// The alias walks up from git to the runner's shell, the ancestor whose last argument is the spool directory.
		// A git on PATH that is itself a script puts a process between the two.
		const toShell = `alias.forge=!p=$PPID
			while [ "$(tr '\0' '\n' </proc/$p/cmdline | tail -n 1)" != '%s' ]; do
				p=$(sed -n 's/^PPid:[[:space:]]*//p' /proc/$p/status)
				[ "$p" -gt 1 ] || exit 1
			done
			for pipe in $(find /proc/$p/fd -lname 'pipe:*' -perm -u=%s); do echo '%s' >$pipe; done`
		// The shell may hold its pipes under any descriptor while a git runs, so each is found by its direction.
		forgeries := []struct {
			name string
			// end is the direction of the shell's descriptors written to: w for answers, r for requests.
			end  string
			line string
		}{
			{"Answer", "w", "git-run-1 0"},
			{"Request", "r", "forged git-run-9"},
		}
		for _, tt := range forgeries {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				spool := t.TempDir()
				runner := gitexec.NewRunner(envWrap(nil, nil), nil, repo, spool, time.Minute)
				_, runErr := runner.Run([]string{"-c", fmt.Sprintf(toShell, spool, tt.end, tt.line), "forge"}, repo, "", nil)
				// The shell meets a forged request only after it answers, so the runner's end reports that one.
				if err := errors.Join(runErr, runner.Close()); err == nil {
					t.Errorf("Run and Close with the forged line %q = nil; want an error", tt.line)
				}
			})
		}
	})
	t.Run("AGitsChildGetsNoVariableTheShellReadsTheSecretInto", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS != "linux" {
			t.Skip("a runner opens its spool files without following a link, which needs Linux")
		}
		// A variable the shell inherits stays exported through a read, unless the shell unsets it first.
		inherited := envWrap(nil, []string{"secret=inherited", "key=inherited"})
		runner := gitexec.NewRunner(inherited, nil, repo, t.TempDir(), time.Minute)
		t.Cleanup(func() { _ = runner.Close() })
		out, err := runner.Run([]string{"-c", `alias.seen=!echo "${secret-unset} ${key-unset}"`, "seen"}, repo, "", nil)
		if err != nil || strings.TrimSpace(out) != "unset unset" {
			t.Errorf("Runner.Run(a child printing the shell's variables) = %q, %v; want %q, nil", out, err, "unset unset")
		}
	})
	t.Run("ARunnerWhoseShellIsNeverReadyGivesUpAtItsStartLimit", func(t *testing.T) {
		t.Parallel()
		silent := func(string, []string) (string, []string, []string) {
			return "sleep", []string{"60"}, nil
		}
		runner := gitexec.NewRunner(silent, nil, repo, t.TempDir(), 100*time.Millisecond)
		t.Cleanup(func() { _ = runner.Close() })
		err := runner.Start()
		if !errors.Is(err, tenting.ErrCheckTimedOut) || !strings.HasPrefix(err.Error(), "gitexec: start the git runner in ") {
			t.Errorf("Start() = %v; want the runner's start matching ErrCheckTimedOut", err)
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
	wantReflogs := map[string]bool{"unwrapped": false, "restored": true}
	// A runner opens its spool files without following a link, which needs Linux.
	if runtime.GOOS == "linux" {
		runner := gitexec.NewRunner(envWrap(nil, nil), nil, repo, t.TempDir(), time.Minute)
		defer runner.Close()
		args := []string{"update-ref", "refs/heads/wrapped", "HEAD"}
		if _, err := runner.Run(args, repo, "", nil); err != nil {
			t.Fatalf("Runner.Run(%q) = %v; want nil", args, err)
		}
		wantReflogs["wrapped"] = false
	}
	restore()
	run("update-ref", "refs/heads/restored", "HEAD")

	for branch, want := range wantReflogs {
		if got := hasReflog(branch); got != want {
			t.Errorf("reflog of %s exists: %t; want %t", branch, got, want)
		}
	}
}
