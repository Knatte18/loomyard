// freeze_linux_test.go drives git through tenter's real freeze verb, which this package's test binary runs.
// A registration file stands in tenter's registration directory, as a start that died without settling leaves it.

package gitexec_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRun_RunsGitUnderTenterFreezeWhileAStartIsRegistered runs a commit while a start's registration stands.
// A start whose trees hold the repository and whose watcher is gone makes the freeze verb refuse.
// git then commits nothing.
// A start over another tree lets the verb run git, and a process inside a tent runs git without the verb.
// Not parallel: it sets XDG_RUNTIME_DIR and the tent mark, and swaps the binary that runs the verb.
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
		wantRefused   bool
	}{
		{"StartOverTheRepository", true, false, true},
		{"StartOverAnotherTree", false, false, false},
		{"InsideATent", true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			registerStaleStart(t, runtimeDir, tree)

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

// TestRunWrapped_RunsTheWrapperUnderTenterFreeze runs a wrapped commit while a start's registration stands.
// Not parallel: it sets XDG_RUNTIME_DIR and the tent mark, and swaps the binary that runs the verb.
func TestRunWrapped_RunsTheWrapperUnderTenterFreeze(t *testing.T) {
	tiergate.Require(t, 1)
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() = %v; want nil", err)
	}
	gitexec.SetLymBinaryForTest(t, self)

	tests := []struct {
		name          string
		startOverRepo bool
		wantRefused   bool
	}{
		{"StartOverTheRepository", true, true},
		{"StartOverAnotherTree", false, false},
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
			registerStaleStart(t, runtimeDir, tree)

			_, err = gitexec.RunWrapped(envWrap(nil, nil), []string{"commit", "--allow-empty", "-q", "-m", "frozen"}, repo, "", nil)

			var refused *gitexec.FreezeRefusedError
			if refusedGot := errors.As(err, &refused); refusedGot != tt.wantRefused {
				t.Fatalf("RunWrapped(commit) = %v; want a *FreezeRefusedError: %t", err, tt.wantRefused)
			}
			if !tt.wantRefused && err != nil {
				t.Fatalf("RunWrapped(commit) = %v; want nil", err)
			}
			branches, err := os.ReadDir(filepath.Join(repo, ".git", "refs", "heads"))
			if err != nil {
				t.Fatal(err)
			}
			if committed := len(branches) > 0; committed == tt.wantRefused {
				t.Errorf("after RunWrapped(commit), a branch exists: %t; want %t", committed, !tt.wantRefused)
			}
		})
	}
}

// registerStaleStart writes the registration of a start over tree into tenter's registration directory under runtimeDir.
// The start's socket and cgroup do not exist and its file is unlocked, so it reads as a start that died unsettled.
func registerStaleStart(t *testing.T, runtimeDir, tree string) {
	t.Helper()
	dir := filepath.Join(runtimeDir, "tenter")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"Trees":  []string{tree},
		"Writes": []string{},
		"Cgroup": filepath.Join(runtimeDir, "tenter-gone"),
		"Socket": filepath.Join(runtimeDir, "tenter-gone.sock"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tenter-gone.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
}
