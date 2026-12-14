//go:build !windows

// realgit_spawn_test.go drives the package's git spawns with a git shim first on PATH.

package gitexec_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRun_NeverStartsAShimDirectorysGit is not parallel: it sets environment variables.
func TestRun_NeverStartsAShimDirectorysGit(t *testing.T) {
	tiergate.Require(t, 1)
	origin := t.TempDir()
	gitkit.MustRun(t, origin, "git", "init", "-q", "--bare")
	repo := t.TempDir()
	gitkit.MustRun(t, repo, "git", "init", "-q")
	gitkit.MustRun(t, repo, "git", "remote", "add", "origin", origin)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LYM_STATE_HOME", "")
	root, err := tenting.GitShimRoot()
	if err != nil {
		t.Fatalf("GitShimRoot() error = %v", err)
	}
	shim := filepath.Join(root, "recorder")
	if err := os.MkdirAll(shim, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "shim-ran")
	script := "#!/bin/sh\n: > '" + marker + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(shim, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+filepath.Dir(realGit))

	// VersionLine probes anew, where the floor check of a Run may answer from an earlier test's probe.
	if _, err := gitexec.VersionLine(); err != nil {
		t.Errorf("VersionLine() error = %v", err)
	}
	for _, args := range [][]string{{"status"}, {"ls-remote", "origin"}} {
		if _, err := gitexec.Run(args, repo); err != nil {
			t.Errorf("Run(%v) error = %v", args, err)
		}
	}
	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat(%q) error = %v; want the shim never run", marker, err)
	}
}
