// entry_integration_linux_test.go runs an installed farm server as the forced command of a peer's login.
// It checks the words the entry serves.

package farmserve

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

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

// runEntryWithStdin runs binary as the entry of peer for command with stdin fed to it, in the server's namespaces.
// It returns what the entry printed and its exit code.
// The entry's stdout goes to a file, since the helper that gives it namespaces drops it.
func runEntryWithStdin(t *testing.T, binary, peer, command string, flags []string, stdin []byte) (stdout, stderr string, code int) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "stdout")
	var errors bytes.Buffer
	argv := append([]string{
		"sh", "-c", `out=$1; SSH_ORIGINAL_COMMAND=$2; export SSH_ORIGINAL_COMMAND; shift 2; exec "$@" >"$out"`,
		"sh", out, command, binary,
	}, entryArgs(peer, flags)...)
	cmd := farmstart.StartFarm(t, argv, stdin, &errors)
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

// handoffNaming returns handoff with its pairing's peer replaced by peer.
func handoffNaming(t *testing.T, handoff []byte, peer string) []byte {
	t.Helper()
	var decoded farmwire.Handoff
	if err := json.Unmarshal(handoff, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded.Pairing.Peer = peer
	renamed, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	return renamed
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

	t.Run("StartRunsADetachedServerThatServesTheHubsPairing", func(t *testing.T) {
		t.Parallel()
		binary := farmstart.Install(t)
		installDir := filepath.Dir(binary)
		opts, _ := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t))
		t.Cleanup(func() {
			if pid := serverPid(installDir); pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})
		t.Cleanup(func() {
			if log, err := os.ReadFile(filepath.Join(installDir, farmkit.Peer, netdirs.FarmStartScriptPrefix+"hub"+netdirs.FarmStartLogSuffix)); t.Failed() && err == nil {
				t.Logf("the started server's log:\n%s", log)
			}
		})

		handoff := farmkit.Handoff(t, farmkit.Token, installDir, opts.Addr)
		stdout, stderr, code := runEntryWithStdin(t, binary, farmkit.Peer, peerengine.EntryStart, entryFlags(t), handoff)

		if code != 0 || !strings.Contains(stdout, netdirs.FarmStartScriptPrefix+"hub"+netdirs.FarmStartLogSuffix) {
			t.Fatalf("start = exit %d, stdout %q, stderr %q; want exit 0 naming the log", code, stdout, stderr)
		}
		farmkit.WaitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		lease := leaseThrough(t, opts.Paths)
		ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
		defer cancel()
		result, ok, err := lease.Run(ctx, commandRequest(lease.Answer().Tree, "true"), noTree, io.Discard)
		if err != nil || !ok || result.ExitCode != 0 {
			t.Errorf("Run() = exit %d, ok %v, error %v; want the command to exit 0", result.ExitCode, ok, err)
		}
		pid := serverPid(installDir)
		cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			t.Fatalf("read the server's command line: %v", err)
		}
		argv := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
		if !slices.Contains(argv, farmwire.ServeMode) || strings.Contains(string(cmdline), hex.EncodeToString(farmkit.Token)) {
			t.Errorf("server command line = %q; want the serve mode and no token", argv)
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

	t.Run("ForwardPrintsTheReadyLineAndHoldsWhileStdinIsOpen", func(t *testing.T) {
		t.Parallel()
		cmd := exec.Command(bin, entryArgs(farmkit.Peer, entryFlags(t))...)
		cmd.Env = append(os.Environ(), peerengine.OriginalCommandEnv+"="+peerengine.EntryForward)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })

		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != farmwire.ForwardReadyLine {
			t.Fatalf("first line = %q, error %v; want %q", line, err, farmwire.ForwardReadyLine)
		}
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case err := <-exited:
			t.Fatalf("the forward ended while its stdin was open: %v", err)
		case <-time.After(200 * time.Millisecond):
		}
		_ = stdin.Close()
		select {
		case err := <-exited:
			if err != nil {
				t.Errorf("the forward ended with %v once its stdin closed; want exit 0", err)
			}
		case <-time.After(sessionDeadline):
			t.Fatal("the forward held after its stdin closed")
		}
	})

	t.Run("ForwardEndsOnceThePolicyDropsThePeer", func(t *testing.T) {
		t.Parallel()
		flags := append(entryFlags(t), "-test-policy-recheck", "1s")
		cmd := exec.Command(bin, entryArgs(farmkit.Peer, flags)...)
		cmd.Env = append(os.Environ(), peerengine.OriginalCommandEnv+"="+peerengine.EntryForward)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stdin.Close() })
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })

		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != farmwire.ForwardReadyLine {
			t.Fatalf("first line = %q, error %v; want %q", line, err, farmwire.ForwardReadyLine)
		}
		farmkit.WritePolicy(t, flagValue(t, flags, "-test-policy"), peerengine.Policy{})
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case <-exited:
		case <-time.After(sessionDeadline):
			t.Fatal("the forward held after the policy dropped its peer")
		}

		const want = "the forward of " + farmkit.Peer + " ends"
		if code := cmd.ProcessState.ExitCode(); code != 1 || !strings.Contains(stderr.String(), want) {
			t.Errorf("forward = exit %d, stderr %q; want exit 1 naming %q", code, stderr.String(), want)
		}
	})

	t.Run("PortPrintsThePortThePolicyPinsForTheHub", func(t *testing.T) {
		t.Parallel()
		flags := entryFlags(t)
		policy, err := peerengine.ReadPolicy(flagValue(t, flags, "-test-policy"))
		if err != nil {
			t.Fatal(err)
		}
		accepted, _ := policy.Accepts(farmkit.Peer)
		port := strconv.Itoa(accepted.Hubs[0].Port)

		stdout, stderr, code, err := farmstart.Run(bin, t.TempDir(),
			[]string{peerengine.OriginalCommandEnv + "=" + peerengine.EntryPort + " " + farmkit.Origin},
			sessionDeadline, entryArgs(farmkit.Peer, flags)...)

		if err != nil || code != 0 || stdout != port+"\n" {
			t.Errorf("port = exit %d, stdout %q, stderr %q, error %v; want exit 0 printing %s", code, stdout, stderr, err, port)
		}
	})

	t.Run("ACommandOrPeerOutsideItsWordsIsRefused", func(t *testing.T) {
		t.Parallel()
		const otherOrigin = "https://example.invalid/other.git"
		foreign := handoffNaming(t, farmkit.Handoff(t, farmkit.Token, t.TempDir(), "127.0.0.1:1"), "intruder")
		tests := []struct {
			name    string
			peer    string
			command string
			stdin   []byte
			// want are the texts stderr names.
			want []string
		}{
			{"ABashProgram", farmkit.Peer, "bash -c 'echo hi'", nil,
				[]string{"`forward`", "`port <origin>`", "`start`", "`packages <name>…`", "earlier build"}},
			{"AnEmptyCommand", farmkit.Peer, "", nil, []string{"`forward`", "`start`"}},
			{"AnOriginNotAccepted", farmkit.Peer, peerengine.EntryPort + " " + otherOrigin, nil,
				[]string{"has not named that hub yet", "gate.farm.peers"}},
			{"APeerThePolicyLacks", "stranger", peerengine.EntryForward, nil,
				// The policy covers every sender, so the way forward links the machine and names no list.
				[]string{"holds no link with", "`lym peer list`", "`lym peer join --ssh <destination>`"}},
			{"AHandoffNamingAnotherPeer", farmkit.Peer, peerengine.EntryStart, foreign,
				[]string{"peer intruder", "peer " + farmkit.Peer, "lym machine name " + farmkit.Peer}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var stdout, stderr string
				var code int
				if tt.stdin != nil {
					stdout, stderr, code = runEntryWithStdin(t, bin, tt.peer, tt.command, entryFlags(t), tt.stdin)
				} else {
					var err error
					stdout, stderr, code, err = farmstart.Run(bin, t.TempDir(),
						[]string{peerengine.OriginalCommandEnv + "=" + tt.command}, sessionDeadline, entryArgs(tt.peer, entryFlags(t))...)
					if err != nil {
						t.Fatal(err)
					}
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
