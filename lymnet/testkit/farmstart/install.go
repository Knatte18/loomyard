//go:build unix

// install.go installs the running test binary as a farm server and runs an installed binary to its end.

package farmstart

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/spawn"
)

// Install copies the running test binary into a fresh temp install directory as the farm server and returns its path.
// The copy takes the name a farm's install directory gives the server.
// The directory's path is short, so the server's handoff socket in it stays within the system's limit.
// Cleanup removes the directory.
func Install(tb testing.TB) string {
	tb.Helper()
	running, err := os.Executable()
	if err != nil {
		tb.Fatalf("farmstart: find the test binary: %v", err)
	}
	dir, err := tempdir.Make(os.TempDir(), "f")
	if err != nil {
		tb.Fatalf("farmstart: make the install directory: %v", err)
	}
	tb.Cleanup(func() { os.RemoveAll(dir) })
	installed := filepath.Join(dir, netdirs.FarmServerName)
	CopyExecutable(tb, running, installed)
	return installed
}

// CopyExecutable copies the file src to dst, creating dst with mode 0o755 or truncating an existing dst in place.
// It streams the file, so a parallel test that installs a binary holds no copy of it in memory.
// No process forks while dst is open for writing:
// a child forked then holds the write until it execs, and a start of dst fails with "text file busy".
func CopyExecutable(tb testing.TB, src, dst string) {
	tb.Helper()
	if err := copyExecutable(src, dst); err != nil {
		tb.Fatalf("farmstart: copy %s to %s: %v", src, dst, err)
	}
}

// copyExecutable copies src to dst with mode 0o755 under the fork lock.
func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Run runs bin with args in dir, bounded by timeout, in its own process group.
// It returns the command's stdout and stderr apart, with its exit code.
// extraEnv is appended to the inherited environment of the child alone.
// A deadline kills the whole group and answers exit code -1 with an error that wraps context.DeadlineExceeded.
// Any exit of the command answers a nil error, and the error is otherwise the start failure.
// It calls no testing.TB method, so a concurrent caller can use it.
func Run(bin, dir string, extraEnv []string, timeout time.Duration, args ...string) (stdout, stderr string, exitCode int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := spawn.Command(ctx, bin, args...)
	cmd.Dir = dir
	if extraEnv != nil {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var stdoutBuffer, stderrBuffer bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdoutBuffer, &stderrBuffer
	killGroupOnCancel(cmd)
	runErr := spawn.Run(cmd, "farmstart: command")
	stdout, stderr = stdoutBuffer.String(), stderrBuffer.String()

	var exitErr *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return stdout, stderr, -1, fmt.Errorf("farmstart: %v in %s outlived its timeout of %s: %w; output so far:\n%s%s",
			args, dir, timeout, ctx.Err(), stdout, stderr)
	case runErr == nil:
		return stdout, stderr, 0, nil
	case errors.As(runErr, &exitErr):
		return stdout, stderr, exitErr.ExitCode(), nil
	}
	return stdout, stderr, -1, fmt.Errorf("farmstart: start %s %v: %w", bin, args, runErr)
}

// killGroupOnCancel starts cmd in a process group of its own, which the end of its context kills whole.
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
