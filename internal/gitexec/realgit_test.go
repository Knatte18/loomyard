// realgit_test.go covers which git on PATH RealGit answers.
// It starts none of the files it writes.

package gitexec_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRealGit_SkipsEveryShimDirectory is not parallel, nor are its rows: they set environment variables.
func TestRealGit_SkipsEveryShimDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("LYM_STATE_HOME", "")
	root, err := tenting.GitShimRoot()
	if err != nil {
		t.Fatalf("GitShimRoot() error = %v", err)
	}
	writeGit := func(dir, content string) string {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "git"), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	shimA := writeGit(filepath.Join(root, "a"), "#!/bin/sh\n")
	shimB := writeGit(filepath.Join(root, "b"), "#!/bin/sh\n")
	plain := writeGit(t.TempDir(), "#!/bin/sh\n")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(shimA, link); err != nil {
		t.Fatal(err)
	}
	headed, err := tenting.EnsureGitShimDir(filepath.Join(stateHome, "bin", "lym"))
	if err != nil {
		t.Fatalf("EnsureGitShimDir() error = %v", err)
	}
	movedStateHome := map[string]string{"XDG_STATE_HOME": t.TempDir()}
	noStateHome := map[string]string{"HOME": "", "XDG_STATE_HOME": ""}

	tests := []struct {
		name string
		path []string
		env  map[string]string
		// wantErr, when true, expects no git and an error naming the shim root.
		wantErr bool
	}{
		{name: "AShimDirectory", path: []string{shimA, plain}},
		{name: "AnotherBinarysShimDirectory", path: []string{shimB, plain}},
		{name: "ALinkIntoTheShimRoot", path: []string{link, plain}},
		{name: "OnlyShimDirectories", path: []string{shimA, shimB}, wantErr: true},
		{name: "AShimUnderAMovedStateHome", path: []string{headed, plain}, env: movedStateHome},
		{name: "AShimWithNoStateDirectory", path: []string{headed, plain}, env: noStateHome},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PATH", strings.Join(tt.path, string(os.PathListSeparator)))
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			got, err := gitexec.RealGit()
			if tt.wantErr {
				if !errors.Is(err, exec.ErrNotFound) || !strings.Contains(err.Error(), root) {
					t.Errorf("RealGit() = %q, %v; want exec.ErrNotFound naming %q", got, err, root)
				}
				return
			}
			if want := filepath.Join(plain, "git"); err != nil || got != want {
				t.Errorf("RealGit() = %q, %v; want %q", got, err, want)
			}
		})
	}
}
