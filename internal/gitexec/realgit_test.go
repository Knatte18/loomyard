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
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRealGit is not parallel, nor are its rows: they set PATH.
func TestRealGit(t *testing.T) {
	tiergate.Require(t, 0)
	withGit, empty := t.TempDir(), t.TempDir()
	git := filepath.Join(withGit, "git")
	if err := os.WriteFile(git, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		path []string
		// want is the git answered, empty for none.
		want string
	}{
		{"ADirectoryWithoutGitIsPassed", []string{empty, withGit}, git},
		{"ARelativeEntryIsSkipped", []string{".", withGit}, git},
		{"NoGit", []string{empty}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PATH", strings.Join(tt.path, string(os.PathListSeparator)))
			got, err := gitexec.RealGit()
			if got != tt.want || errors.Is(err, exec.ErrNotFound) != (tt.want == "") {
				t.Errorf("RealGit() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
