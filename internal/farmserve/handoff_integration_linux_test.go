// handoff_integration_linux_test.go starts a second built farm server over the install directory of one that runs.

package farmserve

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// startSecond starts the server installed at binary over the running one's install directory, with flags.
// It hands the server a pairing of hub "two" and version with a listener of its own.
// It returns that listener's files, the started server and a reader of its stderr.
func startSecond(t *testing.T, binary string, version int, flags ...string) (farmlisten.Paths, *exec.Cmd, func() string) {
	t.Helper()
	second, _ := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t))
	pairing, err := json.Marshal(farmwire.Pairing{
		Hub: "two", Token: hex.EncodeToString(farmkit.Token), SHA256: strings.Repeat("a", 64), HandshakeVersion: version,
		InstallDir: filepath.Dir(binary), Candidates: []string{second.Addr}, Peer: farmkit.Peer, Origin: farmkit.Origin,
	})
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stderr.Close() })
	argv := append(append([]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", farmkit.ShortDir(t)}, farmkit.ProbeFlags(t)...), flags...)
	server := lymbin.StartFarm(t, argv, pairing, stderr)
	return second.Paths, server, func() string {
		data, err := os.ReadFile(stderr.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

// running reports whether the process cmd started has not exited.
func running(cmd *exec.Cmd) bool {
	return syscall.Kill(cmd.Process.Pid, 0) == nil
}

// exitCode waits for cmd, bounded by sessionDeadline, and returns its exit code.
func exitCode(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	select {
	case <-done:
		return cmd.ProcessState.ExitCode()
	case <-time.After(sessionDeadline):
		t.Fatal("the farm server did not exit")
		return -1
	}
}

func TestHandoff(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.Build(t)
	connected := func(s farmlisten.State) bool { return len(s.Farms) == 1 }

	t.Run("ASecondStartJoinsItsPairingToTheRunningServerAndExitsLeavingItsLiveRun", func(t *testing.T) {
		t.Parallel()
		binary := lymbin.InstallFarm(t, bin)
		// The second start names fewer slots than the first server offers, so the larger count holds and the server stays.
		first := farmkit.ConnectFarm(t, binary, 2, lymbin.StartFarm)
		lease := leaseOn(t, first)
		runDir := filepath.Dir(lease.Answer().Tree)
		marker := filepath.Join(t.TempDir(), "live")
		request := commandRequest(lease.Answer().Tree, heldSleep("live", marker)+` wait`)
		request.TimeoutSeconds, request.GraceSeconds = 600, 600
		runOn(lease, request, noTree)
		live := startedAs(readMarker(t, marker))
		waitUntil(t, "the live run's start", func() bool { return len(farmkit.ProcessesWhere(t, live)) > 0 })

		secondPaths, second, read := startSecond(t, binary, farmwire.HandshakeVersion, farmwire.SlotsFlag, "1")

		if code := exitCode(t, second); code != 0 || !strings.Contains(read(), "serves the pairing of hub two") {
			t.Errorf("second start = exit %d, stderr %q; want exit 0 naming the joined pairing", code, read())
		}
		if record := farmkit.WaitState(t, secondPaths, connected); record.Farms[0].Slots != 2 {
			t.Errorf("second listener's farm slots = %d; want the running server's 2", record.Farms[0].Slots)
		}
		if info, err := os.Stat(handoffSocket(filepath.Dir(binary))); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("stat of the handoff socket = %v, %v; want mode 0600", info, err)
		}
		// The run directory sits in the RAM root, which the running server's mount namespace alone holds.
		// The server keeps it in its peer's directory, while the lease names the path at which the run sees it.
		held := filepath.Join(filepath.Dir(runDir), lymdirs.FarmPeersDirName, farmkit.Peer, filepath.Base(runDir))
		if _, err := os.Stat(filepath.Join("/proc", strconv.Itoa(first.Server.Process.Pid), "root", held)); err != nil {
			t.Errorf("stat of the live run's directory = %v; want it kept", err)
		}
		if len(farmkit.ProcessesWhere(t, live)) == 0 {
			t.Error("the live run's command ended at the second start")
		}
	})

	// The first server offers 1 slot, so the version row's second start names that count and the slot row's more.
	drains := []struct {
		name    string
		version int
		flags   []string
		// wantSlots is the slot count the second server offers its listener once it serves.
		wantSlots int
	}{
		{
			"AHandoffOfAnotherHandshakeVersionDrainsTheRunningServerAndStartsOnceItExits", farmwire.HandshakeVersion + 1,
			[]string{"-test-handshake-version", strconv.Itoa(farmwire.HandshakeVersion + 1), farmwire.SlotsFlag, "1"}, 1,
		},
		{
			"AHandoffOfMoreSlotsDrainsTheRunningServerAndStartsOnceItExitsOfferingTheNewCount", farmwire.HandshakeVersion,
			[]string{farmwire.SlotsFlag, "2"}, 2,
		},
	}
	for _, tt := range drains {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			binary := lymbin.InstallFarm(t, bin)
			first := farmkit.ConnectFarm(t, binary, 1, lymbin.StartFarm)
			lease := leaseOn(t, first)

			secondPaths, second, read := startSecond(t, binary, tt.version, tt.flags...)

			waitUntil(t, "the second start's wait for the drain", func() bool {
				return strings.Contains(read(), "so it drains")
			})
			// The running server's granted lease holds a slot, so it goes on and the second start waits.
			if record, _, err := farmlisten.ReadState(secondPaths); err != nil || len(record.Farms) != 0 || !running(first.Server) {
				t.Errorf("second listener state = %+v, %v, first server running %v; want no farm while the first server drains",
					record, err, running(first.Server))
			}
			// A draining server turns a start of its own handshake version and slot count away as well.
			_, third, readThird := startSecond(t, binary, farmwire.HandshakeVersion, farmwire.SlotsFlag, "1")
			if code := exitCode(t, third); code != 1 || !strings.Contains(readThird(), "the farm server is ending") {
				t.Errorf("third start = exit %d, stderr %q; want exit 1 naming that the farm server is ending", code, readThird())
			}
			if err := lease.Release(); err != nil {
				t.Fatalf("Release() error = %v", err)
			}
			if code := exitCode(t, first.Server); code != 0 {
				t.Errorf("drained server = exit %d; want 0", code)
			}
			if record := farmkit.WaitState(t, secondPaths, connected); record.Farms[0].Slots != tt.wantSlots {
				t.Errorf("second listener's farm slots = %d; want %d", record.Farms[0].Slots, tt.wantSlots)
			}
			if !running(second) {
				t.Errorf("second server ended; stderr %q", read())
			}
		})
	}
}
