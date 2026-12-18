// run_test.go drives the shim over a real repository with a linked worktree:
// the request a forwarded operation sends, and the calls that reach no broker.

package gitshim_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitshim"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeHook writes an executable shell hook called name into dir.
func writeHook(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Not parallel: it sets the session's environment, changes the working directory and swaps the exec of git.
func TestRun_RunsTheHooksAndForwardsOrPasses(t *testing.T) {
	tiergate.Require(t, 1)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, worktree, scratch := filepath.Join(root, "store"), filepath.Join(root, "wt"), filepath.Join(root, "scratch")
	bare := filepath.Join(root, "bare.git")
	gitkit.MustRun(t, root, "git", "init", store)
	gitkit.CommitFile(t, store, "base.txt", "base", "base")
	gitkit.MustRun(t, store, "git", "worktree", "add", "-b", "task", worktree)
	first := gitkit.CommitFile(t, worktree, "a.txt", "a", "first subject")
	head := gitkit.CommitFile(t, worktree, "b.txt", "b", "second subject")
	gitkit.MustRun(t, root, "git", "init", scratch)
	gitkit.CommitFile(t, scratch, "s.txt", "s", "scratch")
	gitkit.MustRun(t, root, "git", "init", "--bare", bare)

	storeGit := filepath.Join(store, ".git")
	adminDir := filepath.Join(storeGit, "worktrees", "wt")
	hooks := filepath.Join(storeGit, "hooks")
	seen := filepath.Join(root, "seen")
	env := gitshim.Env{Cwd: worktree, CodeStore: storeGit, Worktree: worktree, AdminDir: adminDir}
	t.Setenv(tenting.CodeStoreEnv, storeGit)
	t.Setenv(tenting.WorktreeEnv, worktree)
	t.Chdir(worktree)
	realExec := *gitshim.ExecGit
	*gitshim.ExecGit = func(_ string, argv, _ []string) error {
		t.Errorf("the call %v passed to the real git", argv)
		return errors.New("a test binary is not replaced")
	}
	t.Cleanup(func() { *gitshim.ExecGit = realExec })

	commit := func(message string) strandbroker.GitRequest {
		return strandbroker.GitRequest{Op: "commit", Message: message}
	}
	commitOp := gitshim.Operation{Op: "commit", Messages: []string{"x"}}
	requests := []struct {
		name  string
		op    gitshim.Operation
		stdin string
		hooks map[string]string
		// setup runs before the request is built.
		setup      func()
		wantStatus int
		// want is the request of a row whose status is 0.
		want strandbroker.GitRequest
		// wantSeen is what a hook of the row wrote to the seen file.
		wantSeen string
	}{
		{
			name: "CommitMessage", op: gitshim.Operation{Op: "commit", Messages: []string{"one"}},
			want: commit("one\n"),
		},
		{
			name: "CommitStdin", op: gitshim.Operation{Op: "commit", MessageFile: "-"}, stdin: "\nfrom stdin  \n\n\n",
			want: commit("from stdin\n"),
		},
		{
			name: "ResetBySubject", op: gitshim.Operation{Op: "reset", Mode: "mixed", Rev: ":/first subject"},
			want: strandbroker.GitRequest{Op: "reset", Mode: "mixed", Target: first},
		},
		{
			name: "HooksReadTheSessionsIndex", op: commitOp,
			hooks:    map[string]string{"pre-commit": `echo "$GIT_DIR $GIT_INDEX_FILE" > "` + seen + `"`},
			want:     commit("x\n"),
			wantSeen: adminDir + " " + filepath.Join(adminDir, "index") + "\n",
		},
		{name: "FailingPreCommit", op: commitOp, hooks: map[string]string{"pre-commit": "exit 3"}, wantStatus: 3},
		{
			name: "NoVerify", op: gitshim.Operation{Op: "commit", Messages: []string{"x"}, NoVerify: true},
			hooks: map[string]string{
				"pre-commit":         "exit 3",
				"prepare-commit-msg": `printf '%s %s' "$1" "$2" > "` + seen + `"`,
			},
			want:     commit("x\n"),
			wantSeen: filepath.Join(adminDir, "COMMIT_EDITMSG") + " message",
		},
		{
			name: "CommitMsgRewrites", op: commitOp,
			hooks: map[string]string{"commit-msg": `echo rewritten > "$1"`},
			want:  commit("rewritten\n"),
		},
		{
			name: "RelativeHooksPath", op: commitOp,
			setup: func() {
				gitkit.MustRun(t, store, "git", "config", "core.hooksPath", "githooks")
				writeHook(t, filepath.Join(worktree, "githooks"), "pre-commit", "exit 7")
			},
			wantStatus: 7,
		},
		{
			name: "HooksTurnedOff", op: commitOp,
			setup: func() { gitkit.MustRun(t, store, "git", "config", "core.hooksPath", "/dev/null") },
			want:  commit("x\n"),
		},
	}
	// resetHooks leaves the repository with the given hooks alone and no seen file.
	resetHooks := func(t *testing.T, scripts map[string]string) {
		t.Helper()
		for _, path := range []string{hooks, seen} {
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
		}
		for name, script := range scripts {
			writeHook(t, hooks, name, script)
		}
	}
	// Sequential: the rows share the repository's hooks and its core.hooksPath.
	for _, tt := range requests {
		t.Run(tt.name, func(t *testing.T) {
			resetHooks(t, tt.hooks)
			if tt.setup != nil {
				tt.setup()
			}
			var stderr bytes.Buffer
			streams := gitshim.Streams{Stdin: strings.NewReader(tt.stdin), Stdout: &bytes.Buffer{}, Stderr: &stderr}
			message := ""
			if tt.op.Op == "commit" {
				var err error
				if message, err = gitshim.CommitMessage(tt.op, worktree, streams.Stdin); err != nil {
					t.Fatalf("CommitMessage(%+v) error = %v", tt.op, err)
				}
			}

			got, status := gitshim.RequestFor(env, tt.op, message, streams)

			if status != tt.wantStatus {
				t.Errorf("RequestFor(%+v) status = %d; want %d, stderr: %s", tt.op, status, tt.wantStatus, stderr.String())
			}
			if tt.wantStatus == 0 && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RequestFor(%+v) = %+v; want %+v", tt.op, got, tt.want)
			}
			if tt.wantSeen != "" {
				got, err := os.ReadFile(seen)
				if err != nil || string(got) != tt.wantSeen {
					t.Errorf("RequestFor(%+v) hook saw %q, %v; want %q", tt.op, got, err, tt.wantSeen)
				}
			}
		})
	}

	unsent := []struct {
		name string
		args []string
		// setup runs before the call, and answers what undoes it.
		setup      func(t *testing.T) func()
		wantStderr string
	}{
		{name: "RefusedBranchDelete", args: []string{"branch", "-D", "main"}, wantStderr: "host shell"},
		{
			name: "CommitAllInAMerge", args: []string{"commit", "-am", "x"},
			setup: func(t *testing.T) func() {
				gitkit.MustRun(t, worktree, "git", "switch", "-c", "side")
				gitkit.CommitFile(t, worktree, "side.txt", "side", "side")
				gitkit.MustRun(t, worktree, "git", "switch", "task")
				gitkit.MustRun(t, worktree, "git", "merge", "--no-commit", "--no-ff", "side")
				return func() { gitkit.MustRun(t, worktree, "git", "merge", "--abort") }
			},
			wantStderr: "lym fabric merge --continue",
		},
		{
			name: "CommitAllOnADetachedHead", args: []string{"commit", "-am", "x"},
			setup: func(t *testing.T) func() {
				gitkit.MustRun(t, worktree, "git", "switch", "--detach")
				return func() { gitkit.MustRun(t, worktree, "git", "switch", "task") }
			},
			wantStderr: "HEAD is detached",
		},
		{
			name: "CommitAllWithAnEmptyMessage", args: []string{"commit", "-a", "-m", ""},
			wantStderr: "empty commit message",
		},
		{
			name: "CommitAllWithNoMessageFile", args: []string{"commit", "-a", "-F", "absent"},
			wantStderr: "read the commit message",
		},
	}
	// Sequential: the rows share the worktree.
	for _, tt := range unsent {
		t.Run(tt.name, func(t *testing.T) {
			resetHooks(t, nil)
			if tt.setup != nil {
				t.Cleanup(tt.setup(t))
			}
			var stderr bytes.Buffer
			streams := gitshim.Streams{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &stderr}

			status := gitshim.Run(tt.args, streams, func() (gitshim.Broker, error) {
				t.Errorf("Run(%v) dialed the broker; want nothing sent", tt.args)
				return dialOutsideAHub()
			})

			if status != 1 || !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("Run(%v) = %d, stderr %q; want 1 naming %q", tt.args, status, stderr.String(), tt.wantStderr)
			}
		})
	}

	t.Run("FailingDial", func(t *testing.T) {
		var stderr bytes.Buffer
		streams := gitshim.Streams{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &stderr}

		status := gitshim.Run([]string{"commit", "-m", "x"}, streams, dialOutsideAHub)

		if status != 1 || !strings.Contains(stderr.String(), "needs a hub") {
			t.Errorf("Run() = %d, stderr %q; want 1 naming the dial's error", status, stderr.String())
		}
		if got := gitkit.RevParse(t, worktree, "HEAD"); got != head {
			t.Errorf("HEAD = %s after a failed dial; want %s", got, head)
		}
	})

	// runShim runs the test binary as the shim in dir, so a passed call can replace the process with git.
	runShim := func(t *testing.T, dir string, extraEnv []string, args ...string) (string, int) {
		t.Helper()
		binary, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := execkit.Command(binary, append([]string{shimMarker}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), extraEnv...)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return string(out), exit.ExitCode()
		}
		if err != nil {
			t.Fatalf("run the shim: %v", err)
		}
		return string(out), 0
	}

	t.Run("PassesOutsideTheStore", func(t *testing.T) {
		out, status := runShim(t, scratch, nil, "rev-parse", "HEAD")

		if want := gitkit.RevParse(t, scratch, "HEAD") + "\n"; status != 0 || out != want {
			t.Errorf("rev-parse HEAD = %d %q; want 0 %q", status, out, want)
		}
	})

	t.Run("PassesACommitTheVariablesMoveElsewhere", func(t *testing.T) {
		env := []string{"GIT_DIR=" + filepath.Join(scratch, ".git"), "GIT_WORK_TREE=" + scratch}

		out, status := runShim(t, worktree, env, "commit", "--allow-empty", "-m", "x")

		if got := gitkit.Git(t, scratch, "log", "-1", "--format=%s"); status != 0 || got != "x" {
			t.Errorf("commit = %d %q, scratch subject %q; want 0 and subject x", status, out, got)
		}
	})

	t.Run("PassesInABareRepository", func(t *testing.T) {
		out, status := runShim(t, bare, nil, "symbolic-ref", "HEAD", "refs/heads/x")

		content, err := os.ReadFile(filepath.Join(bare, "HEAD"))
		if status != 0 || err != nil || string(content) != "ref: refs/heads/x\n" {
			t.Errorf("symbolic-ref = %d %q, HEAD %q, %v; want 0 and HEAD on refs/heads/x", status, out, content, err)
		}
	})

	t.Run("RefusesInTheStoresGitDirectory", func(t *testing.T) {
		out, status := runShim(t, storeGit, nil, "update-ref", "refs/heads/x", "HEAD")

		if status != 1 || !strings.Contains(out, "host shell") {
			t.Errorf("update-ref = %d %q; want 1 naming the host shell", status, out)
		}
		if gitkit.BranchExists(t, store, "x") {
			t.Error("update-ref created refs/heads/x in the code store")
		}
	})
}
