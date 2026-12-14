// update_integration_linux_test.go updates a built farm server from a listener holding a binary of another build.

package farmserve

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// buildOf writes the farm server binary bin with extra appended to a file of its own, and returns its path and build id.
// Bytes past the program change the build id and nothing else, as a dirty tree changes a build's recorded state alone.
func buildOf(t *testing.T, bin, extra string) (string, string) {
	t.Helper()
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lymfarm")
	// No process forks while the file is open for writing, or a start of it could find it busy.
	syscall.ForkLock.RLock()
	err = os.WriteFile(path, append(data, extra...), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return path, buildIDOf(t, path)
}

// buildIDOf returns the build id of the binary at path.
func buildIDOf(t *testing.T, path string) string {
	t.Helper()
	id, err := BuildID(path)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// updatingFarm is a built farm server of one run slot and the listener it connected to.
// The listener's farm server binary may differ.
type updatingFarm struct {
	listener     farmlisten.Options
	stopListener func()
	server       *exec.Cmd
	installed    string
}

// startUpdatingFarm starts a listener whose farm server binary is callerBinary,
// and the farm server installed at installed with flags beside the kit's own, paired with that listener.
// The server's stderr is logged when the test fails.
func startUpdatingFarm(t *testing.T, installed, callerBinary string, flags ...string) updatingFarm {
	t.Helper()
	opts, stop := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t), func(opts *farmlisten.Options) { opts.FarmBinary = callerBinary })
	return serveUpdatingFarm(t, opts, stop, installed, flags...)
}

// serveUpdatingFarm starts the farm server installed at installed with flags beside the kit's own,
// paired with the running listener of opts that stop ends.
// The server's stderr is logged when the test fails.
func serveUpdatingFarm(t *testing.T, opts farmlisten.Options, stop func(), installed string, flags ...string) updatingFarm {
	t.Helper()
	stderr := &bytes.Buffer{}
	// Registered before the start, so it runs once the server has ended and nothing writes the buffer.
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("farm server stderr:\n%s", stderr)
		}
	})
	argv := append(append([]string{installed, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", farmkit.ShortDir(t), farmwire.SlotsFlag, "1"},
		farmkit.ProbeFlags(t)...), flags...)
	server := lymbin.StartFarm(t, argv, farmkit.Pairing(t, farmkit.Token, filepath.Dir(installed), opts.Addr), stderr)
	return updatingFarm{listener: opts, stopListener: stop, server: server, installed: installed}
}

// lowPortsHandedOut holds the ports addressBelowEphemeralPorts returned in this process, which it never returns again.
var lowPortsHandedOut sync.Map

// addressBelowEphemeralPorts returns a free loopback address whose port lies below the machine's ephemeral port range.
// Neither an outgoing connection nor a bind to port 0 takes such a port,
// so a listener stopped there can start there again.
// The search starts at an offset taken from the process id, so test processes running at once probe apart,
// and it skips every port it returned before, so the tests of one process never share one.
func addressBelowEphemeralPorts(t testing.TB) string {
	t.Helper()
	const lowestUnprivileged = 1024
	data, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if err != nil {
		t.Fatal(err)
	}
	firstEphemeral, err := strconv.Atoi(strings.Fields(string(data))[0])
	if err != nil {
		t.Fatal(err)
	}
	span := firstEphemeral - lowestUnprivileged
	for i := range span {
		port := lowestUnprivileged + (os.Getpid()+i)%span
		if _, taken := lowPortsHandedOut.LoadOrStore(port, true); taken {
			continue
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		address := listener.Addr().String()
		listener.Close()
		return address
	}
	t.Fatalf("no free loopback port below the ephemeral range, which starts at %d", firstEphemeral)
	return ""
}

// joinHub hands the server running in installed's directory a pairing of hub "two" with a listener of its own.
// That listener's farm server binary is callerBinary.
// It returns that listener's files once the handing start exited.
func joinHub(t *testing.T, installed, callerBinary string) farmlisten.Paths {
	t.Helper()
	opts, _ := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t), func(opts *farmlisten.Options) { opts.FarmBinary = callerBinary })
	pairing, err := json.Marshal(farmwire.Pairing{
		Hub: "two", Token: hex.EncodeToString(farmkit.Token), SHA256: strings.Repeat("a", 64),
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: filepath.Dir(installed), Candidates: []string{opts.Addr},
	})
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	argv := append([]string{installed, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", farmkit.ShortDir(t)}, farmkit.ProbeFlags(t)...)
	if code := exitCode(t, lymbin.StartFarm(t, argv, pairing, &stderr)); code != 0 {
		t.Fatalf("the handing start = exit %d, stderr %q; want exit 0", code, stderr.String())
	}
	return opts.Paths
}

// farmOf returns a state check that holds once a farm of build is connected.
// The farm is down for a cause naming down, or provisioned when down is empty.
func farmOf(build, down string) func(farmlisten.State) bool {
	return func(s farmlisten.State) bool {
		if len(s.Farms) != 1 || (build != "" && s.Farms[0].BuildID != build) {
			return false
		}
		if down == "" {
			return s.Farms[0].Provisioned
		}
		return strings.Contains(s.Farms[0].Down, down)
	}
}

// checkInstalled checks that the server's binary in installed is of build and that no previous binary is kept.
func checkInstalled(t *testing.T, installed, build string) {
	t.Helper()
	if got := buildIDOf(t, installed); got != build {
		t.Errorf("installed build = %s; want %s", got, build)
	}
	previous := filepath.Join(filepath.Dir(installed), lymdirs.FarmPreviousServerName)
	waitUntil(t, "the removal of the previous binary", func() bool { return !exists(previous) })
}

// checkRuns checks that a run leased through the listener of paths gives its result.
func checkRuns(t *testing.T, paths farmlisten.Paths) {
	t.Helper()
	lease := leaseThrough(t, paths)
	if got := outcomeOf(t, runOn(lease, commandRequest(lease.Answer().Tree, "true"), noTree)); !got.ok || got.err != nil {
		t.Errorf("Run() = %+v; want a result", got)
	}
}

// TestACallerWhoseUpdateTheFarmCannotPutInPlaceIsClosedWhenTheRefusalLifts runs a real probe, a script that passes it,
// so the update reaches the renames that fail on the farm machine.
// The received binary is held open for writing through the probe's first five starts.
// A child forked meanwhile holds it so on a loaded machine.
// The update survives those refusals, with waits between the starts that grow to a second.
func TestACallerWhoseUpdateTheFarmCannotPutInPlaceIsClosedWhenTheRefusalLifts(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	installDir := t.TempDir()
	u := updaterIn(t, installDir)
	u.opts.Now = func() time.Time { return now }
	// The server's own binary is absent, so keeping it as the previous one fails after the probe passes.
	u.opts.RunnerBinary = filepath.Join(installDir, "absent-lymfarm")
	binary, err := os.ReadFile(scriptRunner(t, "echo "+strconv.Itoa(u.opts.HandshakeVersion)))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(binary)
	farmEnd, callerEnd := callerPair(t)
	c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
	c.dialer.updates = u
	c.dialer.opts.Now = u.opts.Now
	lifted, waits := make(chan time.Time), make(chan time.Duration, 1)
	c.dialer.opts.After = func(wait time.Duration) <-chan time.Time {
		waits <- wait
		return lifted
	}
	closed := closedBy(callerEnd)
	p, refusal := u.begin(c, hex.EncodeToString(digest[:]))
	if p == nil {
		t.Fatalf("begin() refused: %q; want the update taken", refusal)
	}
	body, err := json.Marshal(farmwire.UpdateChunk{Offset: 0, Data: binary, Last: true})
	if err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(p.path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	const heldStarts = 5
	var held []time.Duration
	released := make(chan []time.Duration, 1)
	u.opts.After = func(wait time.Duration) <-chan time.Time {
		if len(held) == heldStarts {
			// A child another test forked while the writer was open may hold the file a while longer.
			return time.After(wait)
		}
		held = append(held, wait)
		if len(held) == heldStarts {
			_ = writer.Close()
			released <- held
		}
		elapsed := make(chan time.Time, 1)
		elapsed <- now
		return elapsed
	}

	u.receive(p, body)

	want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, time.Second}
	if got := awaited(t, released, "fifth new start of the busy probe"); !slices.Equal(got, want) {
		t.Errorf("waits before the probe's new starts = %v; want %v", got, want)
	}
	if wait := awaited(t, waits, "wait for the refusal to lift"); wait != updateRetryAfter {
		t.Errorf("wait for the refusal to lift = %v; want %v", wait, updateRetryAfter)
	}
	select {
	case <-closed:
		t.Fatal("the caller's connection closed before the refusal lifted; want it open")
	default:
	}
	lifted <- now.Add(updateRetryAfter)
	awaited(t, closed, "close of the caller's connection")
}

func TestUpdate(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.Build(t)
	built := buildIDOf(t, bin)

	t.Run("ACallerOfAnotherBuildUpdatesTheFarmOnceItsActiveRunEndsAndHoldsEveryNewGrantTillThen", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		own, _ := buildOf(t, bin, "")
		dirty, dirtyBuild := buildOf(t, bin, "dirty")
		// The first hub's listener restarts on its address below, so the address must stay free while it is down.
		firstListener, stopFirst := farmkit.StartOnAddressFrom(t, addressBelowEphemeralPorts, farmkit.ShortPaths(t),
			func(opts *farmlisten.Options) { opts.FarmBinary = own })
		first := serveUpdatingFarm(t, firstListener, stopFirst, installed)
		farmkit.WaitState(t, first.listener.Paths, farmOf(built, ""))
		active := leaseThrough(t, first.listener.Paths)
		marker := filepath.Join(t.TempDir(), "active")
		request := commandRequest(active.Answer().Tree, heldSleep("active", marker)+` wait`)
		request.TimeoutSeconds, request.GraceSeconds = 600, 600
		runOn(active, request, noTree)
		readMarker(t, marker)

		second := joinHub(t, installed, dirty)

		farmkit.WaitState(t, second, farmOf(built, "takes this hub's build once its active runs end"))
		held := farmkit.WaitState(t, first.listener.Paths, func(s farmlisten.State) bool { return s.Queue != nil && s.Queue.Hold != "" })
		if !strings.HasPrefix(held.Queue.Hold, "update: the farm takes lym build "+dirtyBuild[:12]) {
			t.Errorf("queue report hold = %q; want the update", held.Queue.Hold)
		}
		type answered struct {
			lease *gateslot.FarmLease
			err   error
		}
		next := make(chan answered, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
			defer cancel()
			lease, err := gateslot.RequestFarmLease(ctx, first.listener.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
			next <- answered{lease, err}
		}()
		farmkit.WaitState(t, first.listener.Paths, func(s farmlisten.State) bool { return s.Queue != nil && len(s.Queue.Queued) == 1 })
		select {
		case got := <-next:
			t.Fatalf("the first hub's request was answered with %v while the update was pending; want it held", got.err)
		default:
		}

		if err := active.Release(); err != nil {
			t.Fatalf("Release() error = %v", err)
		}

		// The held request is lost with the restart, so it is never granted.
		if got := <-next; got.err == nil {
			_ = got.lease.Release()
			t.Error("the first hub's held request was granted; want it lost with the restart")
		}
		// The first hub's build changes to the second hub's, as a deploy does, so the two callers ask for one build.
		// Until its listener stops, the restarted farm may swap back to the first hub's old build;
		// the waits below hold once both callers ask for the second hub's.
		first.stopListener()
		redeployed := first.listener
		redeployed.FarmBinary = dirty
		farmkit.RestartListener(t, redeployed)
		farmkit.WaitState(t, second, farmOf(dirtyBuild, ""))
		farmkit.WaitState(t, redeployed.Paths, farmOf(dirtyBuild, ""))
		if !running(first.server) {
			t.Error("the server's process ended; want it replaced in place")
		}
		checkInstalled(t, installed, dirtyBuild)
		checkRuns(t, second)
	})

	t.Run("AnUpdateWhoseProbeFailsLeavesTheServerServingAndTheFarmDownWithTheCause", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		broken := scriptRunner(t, "echo the binary is broken >&2\nexit 5")

		farm := startUpdatingFarm(t, installed, broken)

		record := farmkit.WaitState(t, farm.listener.Paths, farmOf(built, "the farm refused lym build"))
		for _, want := range []string{"its probe failed: exit status 5: the binary is broken", "way forward"} {
			if !strings.Contains(record.Farms[0].Down, want) {
				t.Errorf("down cause = %q; want it to name %q", record.Farms[0].Down, want)
			}
		}
		if !running(farm.server) {
			t.Error("the server ended; want the old one serving")
		}
		checkInstalled(t, installed, built)
	})

	for _, tt := range []struct {
		name, script, want string
	}{
		{"AProbeThatPrintsAnotherHandshakeVersion", "echo " + strconv.Itoa(farmwire.HandshakeVersion+1), "handshake version"},
		{"AProbeThatFindsTheMachineWrong", "echo no swap table >&2\nexit 4", "start probes fail on this machine"},
	} {
		t.Run("AnUpdateWhoseProbeRefuses/"+tt.name, func(t *testing.T) {
			t.Parallel()
			installed := lymbin.InstallFarm(t, bin)

			farm := startUpdatingFarm(t, installed, scriptRunner(t, tt.script))

			record := farmkit.WaitState(t, farm.listener.Paths, farmOf(built, tt.want))
			if !strings.Contains(record.Farms[0].Down, "way forward") {
				t.Errorf("down cause = %q; want it to name a way forward", record.Farms[0].Down)
			}
			checkInstalled(t, installed, built)
		})
	}

	t.Run("AServerStartedAsThePreviousBinaryPutsTheUpdateAtTheInstalledPathAndServesTheNextRun", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		previous := filepath.Join(filepath.Dir(installed), lymdirs.FarmPreviousServerName)
		if err := os.Rename(installed, previous); err != nil {
			t.Fatal(err)
		}
		dirty, dirtyBuild := buildOf(t, bin, "dirty")

		farm := startUpdatingFarm(t, previous, dirty)

		farmkit.WaitState(t, farm.listener.Paths, farmOf(dirtyBuild, ""))
		checkInstalled(t, installed, dirtyBuild)
		checkRuns(t, farm.listener.Paths)
	})

	t.Run("AnUpdatedServerWhoseStartProbesFailPutsThePreviousBackWhichServesTheNextRun", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		own, _ := buildOf(t, bin, "")
		failing, failingBuild := buildOf(t, bin, "fails its start")
		// The listener restarts on its address below, so the address must stay free while it is down.
		listener, stop := farmkit.StartOnAddressFrom(t, addressBelowEphemeralPorts, farmkit.ShortPaths(t),
			func(opts *farmlisten.Options) { opts.FarmBinary = failing })
		farm := serveUpdatingFarm(t, listener, stop, installed, "-test-fail-start", failingBuild)

		farmkit.WaitState(t, farm.listener.Paths, farmOf(built, "its start probes failed once it was put in place"))

		checkInstalled(t, installed, built)
		// The restored binary may be of the separate lymfarm program, which takes the serve mode only as its first argument.
		cmdline, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(farm.server.Process.Pid), "cmdline"))
		if err != nil {
			t.Fatal(err)
		}
		if argv := strings.Split(string(cmdline), "\x00"); len(argv) < 2 || argv[1] != farmwire.ServeMode {
			t.Errorf("restored server command line = %q; want %q as its first argument", argv, farmwire.ServeMode)
		}
		// The caller's build changes back to the farm's, as a deploy of another build does.
		farm.stopListener()
		opts := farm.listener
		opts.FarmBinary = own
		farmkit.RestartListener(t, opts)
		farmkit.WaitState(t, opts.Paths, farmOf(built, ""))
		checkRuns(t, opts.Paths)
	})
}
