// entry_integration_linux_test.go runs an installed farm server as the forced command of the farm user's login.
// It checks the words the entry serves, and the login key's line that the keys mode prints.

package farmserve

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// entryFlags returns the serve flags of an entry that runs in a test: its own root, the probe recordings and the policy.
func entryFlags(t *testing.T) []string {
	t.Helper()
	return append([]string{"-test-root", farmkit.ShortDir(t)}, farmkit.ProbeFlags(t)...)
}

// entryArgs returns the arguments of the entry with flags.
func entryArgs(flags []string) []string {
	return append([]string{farmwire.FarmCommand, peerengine.FarmEntryMode}, flags...)
}

// flagValue returns the value that follows name in flags.
func flagValue(t *testing.T, flags []string, name string) string {
	t.Helper()
	index := slices.Index(flags, name)
	if index < 0 || index+1 >= len(flags) {
		t.Fatalf("flags %q hold no %s", flags, name)
	}
	return flags[index+1]
}

// runEntryInNamespaces runs binary as the entry for command, in namespaces a farm server it starts can mount in.
// It returns what the entry printed and its exit code.
func runEntryInNamespaces(t *testing.T, binary, command string, flags []string) (stdout, stderr string, code int) {
	t.Helper()
	// The entry's stdout goes to a file, since starting it in namespaces drops its stdout.
	out := filepath.Join(t.TempDir(), "stdout")
	var errors bytes.Buffer
	argv := append([]string{
		"sh", "-c", `out=$1; SSH_ORIGINAL_COMMAND=$2; export SSH_ORIGINAL_COMMAND; shift 2; exec "$@" >"$out"`,
		"sh", out, command, binary,
	}, entryArgs(flags)...)
	cmd := farmstart.StartFarm(t, argv, &errors)
	_ = cmd.Wait()
	printed, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(printed), errors.String(), cmd.ProcessState.ExitCode()
}

// serverPid returns the pid the farm server of installDir recorded, 0 while it recorded none.
func serverPid(installDir string) int {
	data, err := os.ReadFile(filepath.Join(installDir, netdirs.FarmServerPidName))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0
	}
	return pid
}

func TestFarmKeysPrintsTheLoginKeysLineForTheFarmUserAlone(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	bin := farmstart.Install(t)

	// A policy as an earlier build wrote it, which holds no login key.
	earlier := filepath.Join(t.TempDir(), "policy.json")
	const earlierPolicy = `{"serving_off":false,"peers":[{"name":"peer","hubs":[],"slots":1}]}`
	if err := os.WriteFile(earlier, []byte(earlierPolicy), 0o600); err != nil {
		t.Fatal(err)
	}
	earlierFlags := append([]string{"-test-root", farmkit.ShortDir(t)}, farmkit.ProbeFlagsWithPolicy(t, earlier)...)

	tests := []struct {
		name  string
		user  string
		flags []string
		// printed says the one line of the login key is printed; nothing is otherwise.
		printed bool
	}{
		{"TheFarmUserGetsTheOneLine", netdirs.FarmUserName, entryFlags(t), true},
		{"AnotherUserGetsNothing", "root", entryFlags(t), false},
		{"APolicyWithoutALoginKeyGivesNoLine", netdirs.FarmUserName, earlierFlags, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stdout, stderr, code, err := farmstart.Run(bin, t.TempDir(), nil, sessionDeadline,
				append([]string{farmwire.FarmCommand, peerengine.FarmKeysMode, tt.user}, tt.flags...)...)

			if err != nil || code != 0 {
				t.Fatalf("keys %s = exit %d, stderr %q, error %v; want exit 0", tt.user, code, stderr, err)
			}
			if !tt.printed {
				if stdout != "" {
					t.Errorf("keys %s printed %q; want nothing", tt.user, stdout)
				}
				return
			}
			if strings.Count(stdout, "\n") != 1 || !strings.HasPrefix(stdout, "restrict,from=") {
				t.Errorf("keys %s printed %q; want the login key's one line", tt.user, stdout)
			}
		})
	}
}

func TestFarmEntryServesItsCommandWordsAlone(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	bin := farmstart.Install(t)
	// entry runs binary as the entry for command, outside any namespace of its own.
	entry := func(t *testing.T, binary, command string, flags []string) (stdout, stderr string, code int) {
		t.Helper()
		stdout, stderr, code, err := farmstart.Run(binary, t.TempDir(),
			[]string{peerengine.OriginalCommandEnv + "=" + command}, sessionDeadline, entryArgs(flags)...)
		if err != nil {
			t.Fatal(err)
		}
		return stdout, stderr, code
	}

	t.Run("StartReturnsOnceADetachedServerServesAndStopEndsIt", func(t *testing.T) {
		t.Parallel()
		binary := farmstart.Install(t)
		installDir := filepath.Dir(binary)
		opts, _ := farmkit.Listen(t, farmkit.ShortPaths(t))
		t.Cleanup(func() {
			if pid := serverPid(installDir); pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})
		t.Cleanup(func() {
			if log, err := os.ReadFile(filepath.Join(installDir, netdirs.FarmStartLogName)); t.Failed() && err == nil {
				t.Logf("the started server's log:\n%s", log)
			}
		})
		flags := entryFlags(t)

		_, stderr, code := runEntryInNamespaces(t, binary, peerengine.EntryStart, flags)

		if code != 0 {
			t.Fatalf("start = exit %d, stderr %q; want exit 0", code, stderr)
		}
		server := serverAt(farmkit.StatusDir(flagValue(t, flags, "-test-root")))
		farmkit.Carry(t, opts.Paths.Farms, server, farmkit.Pairing(farmkit.Token))
		farmkit.WaitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		lease := farmkit.LeaseThrough(t, opts.Paths)
		ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
		defer cancel()
		result, ok, err := lease.Run(ctx, farmkit.CommandRequest(lease.Answer().Tree, "true"), farmkit.NoTree, io.Discard)
		if err != nil || !ok || result.ExitCode != 0 {
			t.Errorf("Run() = exit %d, ok %v, error %v; want the command to exit 0", result.ExitCode, ok, err)
		}

		pid := serverPid(installDir)
		if _, stderr, code := entry(t, binary, peerengine.EntryStart, flags); code != 0 || serverPid(installDir) != pid {
			t.Errorf("a second start = exit %d, stderr %q; want exit 0 with the same server serving", code, stderr)
		}
		if _, stderr, code := entry(t, binary, peerengine.EntryStop, flags); code != 0 || serverPid(installDir) != 0 {
			t.Errorf("stop = exit %d, stderr %q, server pid %d; want exit 0 and no server", code, stderr, serverPid(installDir))
		}
	})

	t.Run("AStartWhoseServerFailsNamesItsCause", func(t *testing.T) {
		t.Parallel()
		build, err := BuildID(bin)
		if err != nil {
			t.Fatal(err)
		}
		flags := append(entryFlags(t), "-"+testFailStartFlag, build)

		stdout, stderr, code := entry(t, bin, peerengine.EntryStart, flags)

		if code != 1 || stdout != "" || !strings.Contains(stderr, testFailStartFlag+" names this build") {
			t.Errorf("start = exit %d, stdout %q, stderr %q; want exit 1 naming the server's own cause", code, stdout, stderr)
		}
	})

	t.Run("ACommandOutsideItsWordsIsRefused", func(t *testing.T) {
		t.Parallel()
		for _, command := range []string{"bash -c 'echo hi'", "", "start now"} {
			stdout, stderr, code := entry(t, bin, command, entryFlags(t))

			if code != 1 || stdout != "" || !strings.Contains(stderr, "is neither `start` nor `stop`") {
				t.Errorf("entry for %q = exit %d, stdout %q, stderr %q; want exit 1 naming both words", command, code, stdout, stderr)
			}
		}
	})
}
