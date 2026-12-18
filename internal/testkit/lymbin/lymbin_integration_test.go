// These tests set the prebuilt-binary variable through t.Setenv, so none of them calls t.Parallel.
// The process environment is the global state they share.

package lymbin

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	helperRoleSleeper = "sleeper"
	helperRoleEcho    = "echo"

	// helperPidFileEnv names the file the sleeper role writes its own pid and its child's to.
	helperPidFileEnv = "LYMBIN_TEST_PIDFILE"
	// helperEchoEnv names the variable the echo role prints on stdout.
	helperEchoEnv = "LYMBIN_TEST_ECHO"
	// helperEchoLogLine is the line the echo role writes to stderr before its stdout.
	helperEchoLogLine = "level=WARN msg=a-log-line\n"
)

func init() {
	helperRoles[helperRoleSleeper] = runSleeper
	helperRoles[helperRoleEcho] = func() int {
		fmt.Fprint(os.Stderr, helperEchoLogLine)
		fmt.Print(os.Getenv(helperEchoEnv))
		return 0
	}
}

// runSleeper starts a `sleep` child, records its own pid and the child's in the pid file, and sleeps until killed.
// The pid file appears by rename, so a reader that sees it sees both pids.
func runSleeper() int {
	child := execkit.Command("sleep", "600")
	if err := child.Start(); err != nil {
		return 2
	}
	pidFile := os.Getenv(helperPidFileEnv)
	pids := fmt.Sprintf("%d\n%d\n", os.Getpid(), child.Process.Pid)
	if err := os.WriteFile(pidFile+".tmp", []byte(pids), 0o600); err != nil {
		return 2
	}
	if err := os.Rename(pidFile+".tmp", pidFile); err != nil {
		return 2
	}
	select {}
}

// cancelOnceFileExists cancels ctx with ErrTimeout once path exists, or once limit passes, checking every 20 ms.
// It returns early when ctx ends first.
func cancelOnceFileExists(ctx context.Context, cancel context.CancelCauseFunc, path string, limit time.Duration) {
	ctxEnded := false
	pollkit.Until(limit, 20*time.Millisecond, func() bool {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		select {
		case <-ctx.Done():
			ctxEnded = true
			return true
		default:
			return false
		}
	})
	if ctxEnded {
		return
	}
	cancel(ErrTimeout)
}

func requireExecutable(t *testing.T, bin string) {
	t.Helper()
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatalf("stat built binary: %v", err)
	}
	if info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		t.Errorf("built binary %s is not executable: mode %v", bin, info.Mode())
	}
}

func TestBuild_ProducesExecutableBinary(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(gateslot.PrebuiltLymEnv, "")
	built := Build(t)

	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"unset: two calls share one executable build that stamps no VCS information", func(t *testing.T) {
			t.Setenv(gateslot.PrebuiltLymEnv, "")
			first, second := Build(t), Build(t)
			if first != second {
				t.Errorf("second Build = %q; want the first call's %q", second, first)
			}
			requireExecutable(t, first)
			info, err := buildinfo.ReadFile(first)
			if err != nil {
				t.Fatalf("read the build info of %s: %v", first, err)
			}
			for _, setting := range info.Settings {
				if strings.HasPrefix(setting.Key, "vcs") {
					t.Errorf("build info setting %s=%q; want no vcs setting, since a stamping build runs git", setting.Key, setting.Value)
				}
			}
		}},
		{"set: Build returns the named binary", func(t *testing.T) {
			data, err := os.ReadFile(built)
			if err != nil {
				t.Fatal(err)
			}
			copyPath := filepath.Join(t.TempDir(), "prebuilt-lym")
			if err := os.WriteFile(copyPath, data, 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv(gateslot.PrebuiltLymEnv, copyPath)
			if got := Build(t); got != copyPath {
				t.Errorf("Build = %q; want the prebuilt %q", got, copyPath)
			}
		}},
		{"set to a missing path: BuildInto is stale", func(t *testing.T) {
			missing := filepath.Join(t.TempDir(), "gone")
			t.Setenv(gateslot.PrebuiltLymEnv, missing)
			_, err := BuildInto(t.TempDir(), "")
			if !errors.Is(err, ErrStalePrebuilt) || !strings.Contains(err.Error(), missing) {
				t.Errorf("BuildInto error = %v; want ErrStalePrebuilt naming %q", err, missing)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

// TestBuildWithLDFlags_ReachTheBuild checks the ldflags through their effect.
// The `-s -w` flags strip the symbol table and DWARF, so the binary is smaller than the unstripped Build one.
// The build info cannot show them: a `-trimpath` build, which a gate run's GOFLAGS makes, omits its `-ldflags` setting.
func TestBuildWithLDFlags_ReachTheBuild(t *testing.T) {
	tiergate.Require(t, 1)
	prebuiltPath := Build(t)
	unstripped, err := os.Stat(prebuiltPath)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		prebuilt string
	}{
		{"variable unset", ""},
		{"variable set", prebuiltPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(gateslot.PrebuiltLymEnv, tt.prebuilt)
			bin := BuildWithLDFlags(t, "-s -w")

			stripped, err := os.Stat(bin)
			if err != nil {
				t.Fatal(err)
			}
			if stripped.Size() >= unstripped.Size() {
				t.Errorf("the -s -w build is %d bytes, the unstripped build %d; want the -s -w build smaller", stripped.Size(), unstripped.Size())
			}
		})
	}
}

// TestBuildInto_UnwritableDirReturnsError checks that an output directory that cannot be created fails before the build.
// A failed build would answer its exit error instead of the directory's *fs.PathError.
func TestBuildInto_UnwritableDirReturnsError(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(gateslot.PrebuiltLymEnv, "")
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatalf("write blocker file: %v", err)
	}

	bin, err := BuildInto(filepath.Join(blocker, "out"), "")
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		t.Fatalf("BuildInto into a path under a regular file = (%q, %v); want the directory's *fs.PathError before any build", bin, err)
	}
}

// TestRun_PassesTheEnvironmentAndCapturesOutput checks the environment each runner passes and the output it returns.
// The combined runners return stderr and stdout in the order written;
// the split runner returns stdout alone, with stderr apart.
func TestRun_PassesTheEnvironmentAndCapturesOutput(t *testing.T) {
	tiergate.Require(t, 1)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(helperEnv, helperRoleEcho)
	t.Setenv(helperEchoEnv, "from-the-test")

	out, code, err := Run(self, t.TempDir(), 30*time.Second)

	if want := helperEchoLogLine + "from-the-test"; err != nil || code != 0 || out != want {
		t.Errorf("Run = (%q, %d, %v); want (%q, 0, nil)", out, code, err, want)
	}

	out, code, err = RunWithEnv(self, t.TempDir(), []string{helperEchoEnv + "=from-extra-env"}, 30*time.Second)

	if want := helperEchoLogLine + "from-extra-env"; err != nil || code != 0 || out != want {
		t.Errorf("RunWithEnv = (%q, %d, %v); want (%q, 0, nil)", out, code, err, want)
	}

	stdout, stderr, code, err := RunWithEnvSplit(self, t.TempDir(), []string{helperEchoEnv + "=from-split"}, 30*time.Second)

	if err != nil || code != 0 || stdout != "from-split" || stderr != helperEchoLogLine {
		t.Errorf("RunWithEnvSplit = (%q, %q, %d, %v); want (%q, %q, 0, nil)", stdout, stderr, code, err, "from-split", helperEchoLogLine)
	}
}
