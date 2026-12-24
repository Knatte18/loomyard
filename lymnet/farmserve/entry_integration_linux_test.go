// entry_integration_linux_test.go runs an installed farm server as the forced command of a peer's login.
// It checks the words the entry serves.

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

// entryDpkgRecording is the dpkg status recording the entry's packages word reads.
const entryDpkgRecording = "testdata/dpkg/neve-status"

// entryFlags returns the serve flags of an entry that runs in a test: its own root, the probe recordings and the policy.
func entryFlags(t *testing.T) []string {
	t.Helper()
	recording, err := filepath.Abs(entryDpkgRecording)
	if err != nil {
		t.Fatal(err)
	}
	flags := append([]string{"-test-root", farmkit.ShortDir(t)}, farmkit.ProbeFlags(t)...)
	return append(flags, "-test-dpkg-status", recording)
}

// entryArgs returns the arguments of the entry of peer, with flags after the peer.
func entryArgs(peer string, flags []string) []string {
	return append([]string{farmwire.FarmCommand, peerengine.FarmEntryMode, peer}, flags...)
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

// runEntryInNamespaces runs binary as the entry of peer for command, in namespaces a farm server it starts can mount in.
// It returns what the entry printed and its exit code.
// The entry's stdout goes to a file, since the helper that gives it namespaces drops it.
func runEntryInNamespaces(t *testing.T, binary, peer, command string, flags []string) (stdout, stderr string, code int) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "stdout")
	var errors bytes.Buffer
	argv := append([]string{
		"sh", "-c", `out=$1; SSH_ORIGINAL_COMMAND=$2; export SSH_ORIGINAL_COMMAND; shift 2; exec "$@" >"$out"`,
		"sh", out, command, binary,
	}, entryArgs(peer, flags)...)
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

func TestFarmKeysPrintsTheKeyLinesForTheFarmUserAlone(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	bin := farmstart.Install(t)

	// A policy as an earlier build wrote it, whose peer has no public key.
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
		code  int
		// peer is the peer whose one line is printed, empty when nothing is.
		peer string
	}{
		{"TheFarmUserGetsALinePerPeer", netdirs.FarmUserName, entryFlags(t), 0, farmkit.Peer},
		{"AnotherUserGetsNothing", "root", entryFlags(t), 0, ""},
		{"APolicyWithoutAPeersKeyGivesNoKeys", netdirs.FarmUserName, earlierFlags, 1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stdout, stderr, code, err := farmstart.Run(bin, t.TempDir(), nil, sessionDeadline,
				append([]string{farmwire.FarmCommand, peerengine.FarmKeysMode, tt.user}, tt.flags...)...)

			if err != nil || code != tt.code {
				t.Fatalf("keys %s = exit %d, stderr %q, error %v; want exit %d", tt.user, code, stderr, err, tt.code)
			}
			if tt.peer == "" {
				if stdout != "" {
					t.Errorf("keys %s printed %q; want nothing", tt.user, stdout)
				}
				return
			}
			if strings.Count(stdout, "\n") != 1 || !strings.HasSuffix(stdout, " lym-peer-"+tt.peer+"\n") {
				t.Errorf("keys %s printed %q; want one line, the one of peer %s", tt.user, stdout, tt.peer)
			}
		})
	}
}

func TestFarmEntryServesItsCommandWordsAlone(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	bin := farmstart.Install(t)

	t.Run("StartRunsADetachedServerThatServesAHub", func(t *testing.T) {
		t.Parallel()
		binary := farmstart.Install(t)
		installDir := filepath.Dir(binary)
		startLog := filepath.Join(installDir, farmkit.Peer, netdirs.FarmStartLogName)
		opts, _ := farmkit.Listen(t, farmkit.ShortPaths(t))
		t.Cleanup(func() {
			if pid := serverPid(installDir); pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})
		t.Cleanup(func() {
			if log, err := os.ReadFile(startLog); t.Failed() && err == nil {
				t.Logf("the started server's log:\n%s", log)
			}
		})
		flags := entryFlags(t)

		stdout, stderr, code := runEntryInNamespaces(t, binary, farmkit.Peer, peerengine.EntryStart, flags)

		if code != 0 || !strings.Contains(stdout, startLog) {
			t.Fatalf("start = exit %d, stdout %q, stderr %q; want exit 0 naming the log %s", code, stdout, stderr, startLog)
		}
		server := serverAt(farmkit.StatusDir(flagValue(t, flags, "-test-root")))
		farmkit.Carry(t, opts.Paths.Farms, server, farmkit.Pairing(farmkit.Token))
		farmkit.WaitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		lease := leaseThrough(t, opts.Paths)
		ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
		defer cancel()
		result, ok, err := lease.Run(ctx, commandRequest(lease.Answer().Tree, "true"), noTree, io.Discard)
		if err != nil || !ok || result.ExitCode != 0 {
			t.Errorf("Run() = exit %d, ok %v, error %v; want the command to exit 0", result.ExitCode, ok, err)
		}
	})

	t.Run("PackagesPrintsTheNamedPackagesTheMachineLacks", func(t *testing.T) {
		t.Parallel()
		stdout, stderr, code, err := farmstart.Run(bin, t.TempDir(),
			[]string{peerengine.OriginalCommandEnv + "=" + peerengine.EntryPackages + " jq git-core tmux gcc"},
			sessionDeadline, entryArgs(farmkit.Peer, entryFlags(t))...)

		if err != nil || code != 0 || stdout != "jq\n" {
			t.Errorf("packages = exit %d, stdout %q, stderr %q, error %v; want exit 0 printing jq alone", code, stdout, stderr, err)
		}
	})

	t.Run("ACommandOrPeerOutsideItsWordsIsRefused", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			peer    string
			command string
			// want are the texts stderr names.
			want []string
		}{
			{"ABashProgram", farmkit.Peer, "bash -c 'echo hi'", []string{"`start`", "`packages <name>…`", "earlier build"}},
			{"AnEmptyCommand", farmkit.Peer, "", []string{"`start`", "`packages <name>…`"}},
			{"APeerThePolicyLacks", "stranger", peerengine.EntryStart,
				// The policy covers every sender, so the way forward links the machine and names no list.
				[]string{"holds no link with", "`lym peer list`", "`lym peer join --ssh <destination>`"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				stdout, stderr, code, err := farmstart.Run(bin, t.TempDir(),
					[]string{peerengine.OriginalCommandEnv + "=" + tt.command}, sessionDeadline, entryArgs(tt.peer, entryFlags(t))...)
				if err != nil {
					t.Fatal(err)
				}

				if code != 1 || stdout != "" {
					t.Errorf("entry = exit %d, stdout %q, stderr %q; want exit 1 and no stdout", code, stdout, stderr)
				}
				for _, want := range tt.want {
					if !strings.Contains(stderr, want) {
						t.Errorf("stderr = %q; want it to name %q", stderr, want)
					}
				}
			})
		}
	})
}
