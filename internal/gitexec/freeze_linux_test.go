// freeze_linux_test.go drives git through tenter's real freeze verb, which this package's test binary runs.
// A registration file stands in tenter's registration directory, as a start that died without settling leaves it.

package gitexec_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tenterkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRun_RunsGitUnderTenterFreezeWhileAStartIsRegistered runs a commit while a start's registration stands.
// A start whose trees hold the repository and whose watcher is gone makes the freeze verb refuse.
// git then commits nothing.
// A start over another tree lets the verb run git.
// A process inside a tent, and one that skips the verb, run git without it.
// Not parallel: it sets XDG_RUNTIME_DIR and the tent mark, swaps the binary that runs the verb and skips it.
func TestRun_RunsGitUnderTenterFreezeWhileAStartIsRegistered(t *testing.T) {
	tiergate.Require(t, 1)
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v; want nil", err)
	}
	gitexec.SetLymBinaryForTest(t, self)

	tests := []struct {
		name          string
		startOverRepo bool
		tented        bool
		freezeSkipped bool
		wantRefused   bool
	}{
		{"StartOverTheRepository", true, false, false, true},
		{"StartOverAnotherTree", false, false, false, false},
		{"InsideATent", true, true, false, false},
		{"FreezeSkipped", true, false, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.freezeSkipped {
				gitexec.SkipFreezeForTest(t)
			}
			// The runtime directory is the test's own before any git runs, so no start of the machine's is frozen.
			runtimeDir := t.TempDir()
			t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
			tentMark := ""
			if tt.tented {
				tentMark = "1"
			}
			t.Setenv(tenting.InsideEnv, tentMark)
			repo, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := gitexec.Run([]string{"init", "-q"}, repo); err != nil {
				t.Fatalf("Run(init) = %v; want nil", err)
			}
			tree := t.TempDir()
			if tt.startOverRepo {
				tree = repo
			}
			tenterkit.RegisterStaleStart(t, runtimeDir, tree)

			_, err = gitexec.Run([]string{"commit", "--allow-empty", "-q", "-m", "frozen"}, repo)

			var refused *gitexec.FreezeRefusedError
			if refusedGot := errors.As(err, &refused); refusedGot != tt.wantRefused {
				t.Fatalf("Run(commit) = %v; want a *FreezeRefusedError: %t", err, tt.wantRefused)
			}
			if !tt.wantRefused && err != nil {
				t.Fatalf("Run(commit) = %v; want nil", err)
			}
			branches, err := os.ReadDir(filepath.Join(repo, ".git", "refs", "heads"))
			if err != nil {
				t.Fatal(err)
			}
			if committed := len(branches) > 0; committed == tt.wantRefused {
				t.Errorf("after Run(commit), a branch exists: %t; want %t", committed, !tt.wantRefused)
			}
		})
	}
}

// TestRunner_RunsTheWrapperUnderTenterFreeze runs a commit through a Runner while a start's registration stands.
// A shell started before the registration meets it too.
// Not parallel: it sets XDG_RUNTIME_DIR and the tent mark, and swaps the binary that runs the verb.
func TestRunner_RunsTheWrapperUnderTenterFreeze(t *testing.T) {
	tiergate.Require(t, 1)
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v; want nil", err)
	}
	gitexec.SetLymBinaryForTest(t, self)

	tests := []struct {
		name          string
		startOverRepo bool
		startedBefore bool
		wantRefused   bool
	}{
		{"StartOverTheRepository", true, false, true},
		{"StartOverAnotherTree", false, false, false},
		{"AShellStartedBeforeTheStart", true, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runtimeDir := t.TempDir()
			t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
			t.Setenv(tenting.InsideEnv, "")
			repo, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := gitexec.Run([]string{"init", "-q"}, repo); err != nil {
				t.Fatalf("Run(init) = %v; want nil", err)
			}
			tree := t.TempDir()
			if tt.startOverRepo {
				tree = repo
			}
			runner := gitexec.NewRunner(envWrap(nil, nil), nil, repo, t.TempDir(), time.Minute)
			t.Cleanup(func() { _ = runner.Close() })
			if tt.startedBefore {
				if err := runner.Start(); err != nil {
					t.Fatalf("Start() = %v; want nil", err)
				}
			}
			tenterkit.RegisterStaleStart(t, runtimeDir, tree)

			_, err = runner.Run([]string{"commit", "--allow-empty", "-q", "-m", "frozen"}, repo, "", nil)

			var refused *gitexec.FreezeRefusedError
			if refusedGot := errors.As(err, &refused); refusedGot != tt.wantRefused {
				t.Fatalf("Runner.Run(commit) = %v; want a *FreezeRefusedError: %t", err, tt.wantRefused)
			}
			if !tt.wantRefused && err != nil {
				t.Fatalf("Runner.Run(commit) = %v; want nil", err)
			}
			branches, err := os.ReadDir(filepath.Join(repo, ".git", "refs", "heads"))
			if err != nil {
				t.Fatal(err)
			}
			if committed := len(branches) > 0; committed == tt.wantRefused {
				t.Errorf("after Runner.Run(commit), a branch exists: %t; want %t", committed, !tt.wantRefused)
			}
		})
	}
}
