//go:build !windows

// token_unix_integration_test.go runs the token read against a real `gh` executable, a POSIX shell script.

package githubclient

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Not parallel: it sets the environment and the package's bound.
func TestCheckTokenEndsAtItsBoundWhenGHLeavesAChildBehind(t *testing.T) {
	tiergate.Require(t, 1)
	setCacheDir(t, t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	const childLife = time.Minute
	bin := t.TempDir()
	pidFile := filepath.Join(bin, "child-pid")
	t.Setenv("GH_CHILD_PID_FILE", pidFile)
	// The wrapper starts the real program as a child, and the child waits on a keyring that does not answer.
	wrapper := "#!/bin/sh\nsh -c 'echo $$ > \"$GH_CHILD_PID_FILE\"; exec sleep 60'\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() {
		content, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(content))); err == nil {
			_ = proc.KillPID(pid)
		}
	})
	bound := ghAuthTokenTimeout
	ghAuthTokenTimeout = 200 * time.Millisecond
	t.Cleanup(func() { ghAuthTokenTimeout = bound })

	start := time.Now()
	err := CheckToken()
	took := time.Since(start)

	if !errors.Is(err, ErrTokenUnresolvable) {
		t.Errorf("CheckToken() = %v; want ErrTokenUnresolvable", err)
	}
	if took >= childLife {
		t.Errorf("CheckToken() returned after %v; want it ended near its bound of %v, not at the end of the wrapper's child", took, ghAuthTokenTimeout)
	}
}
