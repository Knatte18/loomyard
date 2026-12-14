// Package lymbin builds the `lym` binary from `./cmd/lym` for `integration`, `tmux` and `llm` tests.
// It also builds and starts the farm server `lymfarm` for tests.
//
// It is exempt from the Testkit Invariant's spawn-import rule, within these bounds.
// It runs the `go build` of ./cmd/lym and of ./cmd/lymfarm.
// It runs the built `lym` under group kill.
// It approves a tenter config directory with a copy of `lym` named `tenter`, on a pseudo-terminal and under group kill.
// It starts a built `lymfarm` or its start script and ends it at cleanup.
// That start runs in an unprivileged user and mount namespace, or as the test's own user with no capability.
// A test binary builds `lym` at most once.
// Without ldflags it skips the build when `gateslot.PrebuiltLymEnv` names a gate-run binary built from the same tree.
// Only tagged test files may call it; Test Tier Purity bans the `lymbin.` token elsewhere.
// Test files of tier 1 and above alone call the farm functions.
package lymbin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
)

// ErrStalePrebuilt marks a `gateslot.PrebuiltLymEnv` value that names a missing or non-executable file.
var ErrStalePrebuilt = errors.New("lymbin: the prebuilt lym binary is missing or not executable")

// buildResult is one cached build, filled by the first caller of its key.
type buildResult struct {
	once sync.Once
	path string
	err  error
}

var (
	// buildsMu guards builds.
	buildsMu sync.Mutex
	// builds holds one result per prebuilt-variable value and ldflags pair, for the life of the test binary.
	builds = map[string]*buildResult{}
)

// prebuilt reads `gateslot.PrebuiltLymEnv`.
// Unset answers ("", false, nil).
// An existing executable file answers (path, true, nil).
// Anything else answers ErrStalePrebuilt wrapped with the path.
func prebuilt() (string, bool, error) {
	path := os.Getenv(gateslot.PrebuiltLymEnv)
	if path == "" {
		return "", false, nil
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
		return "", false, fmt.Errorf("%w: %s", ErrStalePrebuilt, path)
	}
	return path, true, nil
}

// compile builds `./cmd/lym` from the module root into dir and returns the binary path.
// It creates dir first, so a dir that cannot be created fails before the build starts.
// scankit.ModuleRoot finds the module root from the test binary's starting directory.
// An empty ldflags omits the `-ldflags` argument.
func compile(dir, ldflags string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("lymbin: create the output directory: %w", err)
	}
	root, err := scankit.ModuleRoot()
	if err != nil {
		return "", fmt.Errorf("lymbin: locate the module root: %w", err)
	}

	bin := filepath.Join(dir, "lym")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	args := []string{"build", "-o", bin}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	args = append(args, "./cmd/lym")

	cmd := exec.Command("go", args...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build ./cmd/lym: %w\n%s", err, out)
	}
	return bin, nil
}

// BuildInto returns the binary `gateslot.PrebuiltLymEnv` names when ldflags is empty and the variable is set.
// Otherwise it builds `./cmd/lym` from the module root into dir, creating dir when it is missing.
// It passes ldflags as `-ldflags` when non-empty, and returns the binary path.
// The error carries the build's combined output, or wraps ErrStalePrebuilt when the variable names no executable file.
// A dir that cannot be created fails before the build with the *fs.PathError of the attempt.
func BuildInto(dir, ldflags string) (string, error) {
	if ldflags == "" {
		path, ok, err := prebuilt()
		if err != nil || ok {
			return path, err
		}
	}
	return compile(dir, ldflags)
}

// buildOnce returns the binary for ldflags.
// It builds at most once per test binary and per pair of prebuilt-variable value and ldflags.
// An empty ldflags returns the prebuilt binary when one is set;
// every other build goes into a fresh `lymtemp.MkdirTemp("lymbin-")` in the process run directory.
// A non-empty ldflags always builds, since a stamped build can never be the prebuilt one.
func buildOnce(ldflags string) (string, error) {
	key := os.Getenv(gateslot.PrebuiltLymEnv) + "\x00" + ldflags
	buildsMu.Lock()
	result, ok := builds[key]
	if !ok {
		result = &buildResult{}
		builds[key] = result
	}
	buildsMu.Unlock()

	result.once.Do(func() {
		if ldflags == "" {
			if path, ok, err := prebuilt(); err != nil || ok {
				result.path, result.err = path, err
				return
			}
		}
		dir, err := lymtemp.MkdirTemp("lymbin-")
		if err != nil {
			result.err = err
			return
		}
		result.path, result.err = compile(dir, ldflags)
	})
	return result.path, result.err
}

// ErrTimeout is returned, wrapped with the arguments, when the command outlives its timeout.
var ErrTimeout = errors.New("lymbin: the command outlived its timeout")

// Run runs bin with args in dir, bounded by timeout, in its own process group.
// It returns the combined output and exit code.
// The process environment is inherited, so the hermetic git variables reach the child.
// A deadline kills the whole group, so no descendant outlives the command, and answers exit code -1 with ErrTimeout.
// Any exit of the command answers a nil error; the error is otherwise the start failure.
// It calls no testing.TB method, so a concurrent caller can use it.
func Run(bin, dir string, timeout time.Duration, args ...string) (output string, exitCode int, err error) {
	return RunWithEnv(bin, dir, nil, timeout, args...)
}

// RunWithEnv runs bin with args in dir, bounded by timeout, in its own process group.
// extraEnv is appended to the inherited environment of the child alone,
// so a parallel test can set a variable for one invocation without t.Setenv.
func RunWithEnv(bin, dir string, extraEnv []string, timeout time.Duration, args ...string) (output string, exitCode int, err error) {
	ctx, cancel := context.WithTimeoutCause(context.Background(), timeout, fmt.Errorf("%w after %s", ErrTimeout, timeout))
	defer cancel()
	return runUntilDone(ctx, bin, dir, extraEnv, args...)
}

// RunWithEnvSplit runs bin with args in dir, bounded by timeout, in its own process group.
// It returns the command's stdout and stderr apart, with its exit code.
// A caller decodes the one JSON envelope a verb prints on stdout.
// Log lines the verb writes to stderr would otherwise break that decoding.
// extraEnv is appended to the inherited environment of the child alone.
// A deadline kills the whole group and answers exit code -1 with ErrTimeout;
// any exit of the command answers a nil error, and the error is otherwise the start failure.
func RunWithEnvSplit(bin, dir string, extraEnv []string, timeout time.Duration, args ...string) (stdout, stderr string, exitCode int, err error) {
	ctx, cancel := context.WithTimeoutCause(context.Background(), timeout, fmt.Errorf("%w after %s", ErrTimeout, timeout))
	defer cancel()
	var stdoutBuffer, stderrBuffer bytes.Buffer
	exitCode, err = runInto(ctx, bin, dir, extraEnv, &stdoutBuffer, &stderrBuffer, args...)
	return stdoutBuffer.String(), stderrBuffer.String(), exitCode, err
}

// runUntilDone runs bin with args in dir, in its own process group, until it exits or ctx ends.
// It returns the combined output and exit code.
// extraEnv, when non-nil, is appended to the inherited environment.
// A ctx whose cause wraps ErrTimeout kills the whole group and answers exit code -1 with that cause,
// so the caller decides when the timeout starts.
// Any exit of the command answers a nil error; the error is otherwise the start failure.
func runUntilDone(ctx context.Context, bin, dir string, extraEnv []string, args ...string) (output string, exitCode int, err error) {
	var combined bytes.Buffer
	exitCode, err = runInto(ctx, bin, dir, extraEnv, &combined, &combined, args...)
	return combined.String(), exitCode, err
}

// runInto runs bin with args in dir, in its own process group, until it exits or ctx ends.
// It writes the command's stdout and stderr into the given buffers.
// One buffer passed as both receives the two streams interleaved in the order the command wrote them.
// A ctx whose cause wraps ErrTimeout kills the whole group and answers exit code -1 with that cause.
// Any exit of the command answers a nil error; the error is otherwise the start failure.
func runInto(ctx context.Context, bin, dir string, extraEnv []string, stdout, stderr *bytes.Buffer, args ...string) (exitCode int, err error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	if extraEnv != nil {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	proc.ConfigureGroupKill(cmd, func(int, error) {})
	runErr := cmd.Run()
	if cause := context.Cause(ctx); errors.Is(cause, ErrTimeout) {
		soFar := stdout.String()
		if stderr != stdout {
			soFar += stderr.String()
		}
		return -1, fmt.Errorf("%w: %v in %s; output so far:\n%s", cause, args, dir, soFar)
	}
	if runErr == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, fmt.Errorf("lymbin: start %s %v: %w", bin, args, runErr)
}

// Build returns the `lym` binary, built at most once per test binary.
// The binary outlives the calling test.
func Build(tb testing.TB) string {
	tb.Helper()
	return BuildWithLDFlags(tb, "")
}

// PutFirstOnPath copies the built `lym` binary into a temp directory under the name `lym`.
// It puts that directory first on `PATH` for the test.
// The built binary may carry a content-derived name, which a shell looking up `lym` would not find.
// It sets process-global state through t.Setenv, so the calling test is not parallel.
func PutFirstOnPath(t *testing.T) {
	t.Helper()
	built := Build(t)
	dir := t.TempDir()
	name := "lym"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	CopyExecutable(t, built, filepath.Join(dir, name))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// farmBuild is the one cached build of the farm server, for the life of the test binary.
var farmBuild buildResult

// BuildFarm returns the farm server binary, built static from `./cmd/lymfarm` at most once per test binary.
// The binary outlives the calling test.
func BuildFarm(tb testing.TB) string {
	tb.Helper()
	farmBuild.once.Do(func() {
		farmBuild.path, farmBuild.err = compileFarm()
	})
	if farmBuild.err != nil {
		tb.Fatalf("%v", farmBuild.err)
	}
	return farmBuild.path
}

// compileFarm builds the farm server into a fresh temp directory, with CGO_ENABLED=0 and -trimpath.
func compileFarm() (string, error) {
	dir, err := lymtemp.MkdirTemp("lymbin-")
	if err != nil {
		return "", err
	}
	root, err := scankit.ModuleRoot()
	if err != nil {
		return "", fmt.Errorf("lymbin: locate the module root: %w", err)
	}
	bin := filepath.Join(dir, selfexec.FarmBinaryName)
	cmd := exec.Command("go", "build", "-trimpath", "-o", bin, "./cmd/lymfarm")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build ./cmd/lymfarm: %w\n%s", err, out)
	}
	return bin, nil
}

// InstallFarm copies the farm server binary bin into a fresh temp install directory and returns the installed path.
// The directory's path is short, so the server's handoff socket in it stays within the system's limit.
func InstallFarm(tb testing.TB, bin string) string {
	tb.Helper()
	dir, err := lymtemp.MkdirTemp("f")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { os.RemoveAll(dir) })
	installed := filepath.Join(dir, filepath.Base(bin))
	CopyExecutable(tb, bin, installed)
	return installed
}

// CopyExecutable copies the file src to dst, creating dst with mode 0o755 or truncating an existing dst in place.
// It streams the file, so a parallel test that installs a binary holds no copy of it in memory.
// No process forks while dst is open for writing:
// a child forked then holds the write until it execs, and a start of dst fails with "text file busy".
func CopyExecutable(tb testing.TB, src, dst string) {
	tb.Helper()
	if err := copyExecutable(src, dst); err != nil {
		tb.Fatal(err)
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
		return fmt.Errorf("lymbin: copy %s to %s: %w", src, dst, err)
	}
	return out.Close()
}

// BuildWithLDFlags returns the `lym` binary built with the given linker flags.
// It is built at most once per test binary and per ldflags value.
func BuildWithLDFlags(tb testing.TB, ldflags string) string {
	tb.Helper()
	bin, err := buildOnce(ldflags)
	if err != nil {
		tb.Fatalf("%v", err)
	}
	return bin
}
