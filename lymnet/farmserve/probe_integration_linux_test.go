// probe_integration_linux_test.go starts an installed farm server, and its probe mode, over recorded machines.
// It also holds the start probes' readers to this host's own swap table, mount table and kernel release.

package farmserve_test

import (
	"bytes"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// hangingAddress returns a loopback address whose connects hang.
// Its listener's accept queue holds one connection, which a connect made here fills, so the kernel drops every later SYN.
func hangingAddress(t *testing.T) string {
	t.Helper()
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(fd) })
	if err := unix.Bind(fd, &unix.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	// A backlog of 0 leaves room for one connection in the accept queue.
	if err := unix.Listen(fd, 0); err != nil {
		t.Fatal(err)
	}
	bound, err := unix.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(bound.(*unix.SockaddrInet4).Port))
	filler, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { filler.Close() })
	return address
}

// listeningAddress returns a loopback address a listener of the test accepts connects on.
func listeningAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener.Addr().String()
}

// farmExit waits for cmd, bounded at a minute, and returns its exit code.
func farmExit(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			t.Fatalf("Wait() error = %v", err)
		}
		return cmd.ProcessState.ExitCode()
	case <-time.After(time.Minute):
		t.Fatalf("the farm process did not exit")
		return -1
	}
}

// A server over the passing machine starts and connects in every test that connects one through farmkit,
// so the passing row runs the probe mode alone.
func TestStartProbes(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	binary := farmstart.Install(t)
	recordings := farmkit.Probes(t)
	pairing := farmkit.Pairing(t, farmkit.Token, filepath.Dir(binary), farmkit.FreeAddress(t))
	tests := []struct {
		name string
		// flags point the probes at the machine.
		flags []string
		// wantCause is part of the line naming why the machine is refused; empty for a machine that passes.
		wantCause string
		// unprivileged runs the probe as the test's own user with no capability, as a farm machine runs it.
		unprivileged bool
	}{
		{"SeptimsSetupPasses", farmkit.ProbeFlags(t), "", false},
		{name: "SeptimsSetupPassesForAServerWithNoCapability", flags: farmkit.ProbeFlags(t), unprivileged: true},
		{
			"AListedSwapRefuses",
			append(farmkit.ProbeFlags(t), "-test-swaps", recordings.NeveSwaps),
			"lists the swap /swapfile",
			false,
		},
		{
			"AMissingWSLSettingsFileRefuses",
			append(farmkit.ProbeFlags(t), "-test-wsl-conf", filepath.Join(t.TempDir(), "wsl.conf")),
			"lacks [interop] enabled=false",
			false,
		},
		{
			"AClosedPortConnectThatHangsRefuses",
			append(farmkit.ProbeFlags(t), "-test-closed-port", hangingAddress(t), "-test-refuse-within", "100ms"),
			"was not refused within 100ms",
			false,
		},
		{
			"AClosedPortThatAcceptsRefuses",
			append(farmkit.ProbeFlags(t), "-test-closed-port", listeningAddress(t)),
			"was accepted",
			false,
		},
		{
			"ANamespaceStepThatFailsRefuses",
			append(farmkit.ProbeFlags(t), "-test-read-only", filepath.Join(t.TempDir(), "missing")),
			"a runner's namespaces, mount steps or seccomp filter failed",
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			testFlags := append([]string{"-test-root", t.TempDir()}, tt.flags...)
			start := farmstart.StartFarm
			if tt.unprivileged {
				start = farmstart.StartUnprivilegedFarm
			}
			var probeOutput bytes.Buffer
			// The shell sends the probe mode's standard output to its standard error, which the buffer takes.
			probe := start(t,
				append([]string{"bash", "-c", `exec "$@" >&2`, "bash", binary, farmwire.FarmCommand, farmwire.ProbeMode}, testFlags...), nil, &probeOutput)
			code := farmExit(t, probe)

			if tt.wantCause == "" {
				lines := strings.Split(probeOutput.String(), "\n")
				if code != 0 || !slices.Contains(lines, "1") {
					t.Errorf("lym farm --probe = exit %d, output %q; want exit 0 and the handshake version 1 on a line",
						code, probeOutput.String())
				}
				return
			}
			if code != 4 || !strings.Contains(probeOutput.String(), tt.wantCause) {
				t.Errorf("lym farm --probe = exit %d, output %q; want exit 4 naming %q", code, probeOutput.String(), tt.wantCause)
			}
			var serveOutput bytes.Buffer
			server := farmstart.StartFarm(t, append([]string{binary, farmwire.FarmCommand, farmwire.ServeMode}, testFlags...), pairing, &serveOutput)
			if code := farmExit(t, server); code != 4 || !strings.Contains(serveOutput.String(), tt.wantCause) {
				t.Errorf("lym farm serve = exit %d, stderr %q; want exit 4 naming %q", code, serveOutput.String(), tt.wantCause)
			}
		})
	}
}

// A binary whose handshake self-check fails exits 5 and names the self-check, before any start probe runs.
func TestProbeSelfCheckThatFailsExitsFive(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	binary := farmstart.Install(t)
	var probeOutput bytes.Buffer
	probe := farmstart.StartFarm(t,
		append([]string{
			"bash", "-c", `exec "$@" >&2`, "bash", binary, farmwire.FarmCommand, farmwire.ProbeMode,
			"-test-root", t.TempDir(), "-test-self-check-mismatch",
		}, farmkit.ProbeFlags(t)...), nil, &probeOutput)
	const wantLine = "the farm server binary failed its handshake self-check"
	if code := farmExit(t, probe); code != 5 || !strings.Contains(probeOutput.String(), wantLine) {
		t.Errorf("lym farm --probe -test-self-check-mismatch = exit %d, output %q; want exit 5 naming %q",
			code, probeOutput.String(), wantLine)
	}
}

// hostTable copies the host's table at path into a file of the test's own, so one reading serves every check.
// It returns the copy's path and the table's lines.
func hostTable(t *testing.T, path string) (string, []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := os.WriteFile(copied, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return copied, strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// recordedLines returns the lines of the recording at path.
func recordedLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// The readers find the fields where the recordings have them.
// Those are a swap entry's file name, a mount's source, mount point and type, and the kernel release's one line.
// A host need not hold the recordings' swaps, mounts or release; one with no swap checks the header line alone.
func TestProbeReadersMatchThisHostsTables(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	recordings := farmkit.Probes(t)
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace

	t.Run("Swaps", func(t *testing.T) {
		t.Parallel()
		copied, lines := hostTable(t, "/proc/swaps")
		recorded := recordedLines(t, recordings.NeveSwaps)
		if !slices.Equal(strings.Fields(lines[0]), strings.Fields(recorded[0])) {
			t.Errorf("header of /proc/swaps = %q; want the recording's %q", lines[0], recorded[0])
		}
		var want []string
		for _, line := range lines[1:] {
			want = append(want, unescape(strings.Fields(line)[0]))
		}
		if got, err := farmserve.ReadSwaps(copied); err != nil || !slices.Equal(got, want) {
			t.Errorf("ReadSwaps(/proc/swaps) = %q, %v; want the first field of each line, %q", got, err, want)
		}
	})

	t.Run("KernelRelease", func(t *testing.T) {
		t.Parallel()
		copied, lines := hostTable(t, peerservice.KernelReleaseFile)
		recordedFields := len(strings.Fields(recordedLines(t, recordings.NeveKernelRelease)[0]))
		if len(lines) != 1 || len(strings.Fields(lines[0])) != recordedFields {
			t.Fatalf("%s = %q; want one line of the recording's %d field", peerservice.KernelReleaseFile, lines, recordedFields)
		}
		if got, err := farmserve.ReadKernelRelease(copied); err != nil || got != lines[0] {
			t.Errorf("ReadKernelRelease(%s) = %q, %v; want the file's line, %q", peerservice.KernelReleaseFile, got, err, lines[0])
		}
	})

	t.Run("Mounts", func(t *testing.T) {
		t.Parallel()
		copied, lines := hostTable(t, "/proc/mounts")
		recordedFields := len(strings.Fields(recordedLines(t, recordings.NeveMounts)[0]))
		got, err := farmserve.ReadMounts(copied)
		if err != nil || len(got) != len(lines) {
			t.Fatalf("ReadMounts(/proc/mounts) = %d mounts, %v; want one per line, %d", len(got), err, len(lines))
		}
		for i, line := range lines {
			fields := strings.Fields(line)
			if len(fields) != recordedFields {
				t.Errorf("line %q has %d fields; want the recording's %d", line, len(fields), recordedFields)
				continue
			}
			want := []string{unescape(fields[0]), unescape(fields[1]), fields[2]}
			if read := []string{got[i].Source, got[i].Target, got[i].Type}; !slices.Equal(read, want) {
				t.Errorf("ReadMounts() of line %q = source, mount point and type %q; want %q", line, read, want)
			}
		}
	})
}
