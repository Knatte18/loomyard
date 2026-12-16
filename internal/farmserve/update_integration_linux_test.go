// update_integration_linux_test.go updates a built farm server from a listener holding a binary of another build.

package farmserve

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/releasekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// buildOf writes the farm server binary bin with extra appended to a file of its own, and returns its path and build id.
// Bytes past the program change the build id and nothing else, as a dirty tree changes a build's recorded state alone.
func buildOf(t *testing.T, bin, extra string) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lymfarm")
	// The copy streams, since a binary held whole in memory by each parallel test passes the run's memory limit.
	lymbin.CopyExecutable(t, bin, path)
	// No process forks while the file is open for writing, or a start of it could find it busy.
	syscall.ForkLock.RLock()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err == nil {
		_, err = file.WriteString(extra)
		err = errors.Join(err, file.Close())
	}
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

// releaseMachine returns a machine that signs releases and holds one with serial of the binary at path lym.
func releaseMachine(t *testing.T, lym string, serial uint64) lymrelease.Machine {
	t.Helper()
	signer := releasekit.Signer(1)
	machine := releasekit.Machine(t, lym)
	releasekit.OwnKey(t, machine, signer)
	ref, tar := releasekit.Plugin(t, "the plugin of the release")
	releasekit.Hold(t, machine, releasekit.Release(t, signer, serial, "c0ffee", lym, ref, tar), tar)
	return machine
}

// storeOnFarm pins the release machines' key in installDir and stores there a release with serial of the binary at lym.
func storeOnFarm(t *testing.T, installDir, lym string, serial uint64) {
	t.Helper()
	signer := releasekit.Signer(1)
	pinRelease(t, installDir, signer)
	ref, tar := releasekit.Plugin(t, "the plugin of the release")
	farm := lymrelease.Machine{Dirs: releaseDirs(installDir)}
	releasekit.Hold(t, farm, releasekit.Release(t, signer, serial, "c0ffee", lym, ref, tar), tar)
}

// holding returns the option change of a listener whose lym is machine's and which holds machine's release.
func holding(machine lymrelease.Machine) func(*farmlisten.Options) {
	return func(opts *farmlisten.Options) { opts.FarmBinary, opts.Release = machine.Lym, &machine }
}

// startUpdatingFarm starts a listener and the farm server installed at installed, paired with it.
// The listener's farm server binary is callerBinary, of which its machine holds a release with serial.
// The server's stderr is logged when the test fails.
func startUpdatingFarm(t *testing.T, installed, callerBinary string, serial uint64) updatingFarm {
	t.Helper()
	opts, stop := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t), holding(releaseMachine(t, callerBinary, serial)))
	return serveUpdatingFarm(t, opts, stop, installed)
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

// joinHub hands the server running in installed's directory a pairing of hub with a listener of its own.
// That listener's lym is machine's, and it holds machine's release, unless configure changes its options.
// It returns that listener's files once the handing start exited.
func joinHub(
	t *testing.T, installed, hub string, machine lymrelease.Machine, configure ...func(*farmlisten.Options),
) farmlisten.Paths {
	t.Helper()
	configure = append([]func(*farmlisten.Options){holding(machine)}, configure...)
	opts, _ := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t), configure...)
	handPairing(t, installed, hub, opts.Addr)
	return opts.Paths
}

// handPairing hands the server running in installed's directory a pairing of hub with the listener at address.
// It returns once the handing start exited.
func handPairing(t *testing.T, installed, hub, address string) {
	t.Helper()
	pairing, err := json.Marshal(farmwire.Pairing{
		Hub: hub, Token: hex.EncodeToString(farmkit.Token), SHA256: strings.Repeat("a", 64),
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: filepath.Dir(installed), Candidates: []string{address},
		Peer: farmkit.Peer, Origin: farmkit.Origin,
	})
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	argv := append([]string{installed, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", farmkit.ShortDir(t)}, farmkit.ProbeFlags(t)...)
	if code := exitCode(t, lymbin.StartFarm(t, argv, pairing, &stderr)); code != 0 {
		t.Fatalf("the handing start = exit %d, stderr %q; want exit 0", code, stderr.String())
	}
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

// farmHolding returns a state check for a provisioned farm of build whose Hello names the release with serial.
func farmHolding(build string, serial uint64) func(farmlisten.State) bool {
	provisioned := farmOf(build, "")
	return func(s farmlisten.State) bool {
		return provisioned(s) && slices.Contains(s.Farms[0].ReleaseSerials, serial)
	}
}

// checkRefused checks that the farm's update record of installed refuses the release with serial whose lym is of build.
func checkRefused(t *testing.T, installed, build string, serial uint64) {
	t.Helper()
	refused := readUpdateRecord(filepath.Dir(installed)).Refused
	named := func(entry refusedBuild) bool { return entry.Build == build && entry.Serial == serial }
	if !slices.ContainsFunc(refused, named) {
		t.Errorf("refused builds = %v; want build %s with serial %d", refused, build, serial)
	}
}

// checkKeptPrevious checks that the server's binary in installed is of build,
// and that the previous binary, of previousBuild, is kept with the record of its release, whose serial is 1.
func checkKeptPrevious(t *testing.T, installed, build, previousBuild string) {
	t.Helper()
	installDir := filepath.Dir(installed)
	if got := buildIDOf(t, installed); got != build {
		t.Errorf("installed build = %s; want %s", got, build)
	}
	if got := buildIDOf(t, filepath.Join(installDir, lymdirs.FarmPreviousServerName)); got != previousBuild {
		t.Errorf("previous build = %s; want %s", got, previousBuild)
	}
	if got := storedSerial(t, previousReleaseDir(installDir)); got != 1 {
		t.Errorf("previous release serial = %d; want 1", got)
	}
}

// checkRuns checks that a run leased through the listener of paths gives its result.
func checkRuns(t *testing.T, paths farmlisten.Paths) {
	t.Helper()
	lease := leaseThrough(t, paths)
	if got := outcomeOf(t, runOn(lease, commandRequest(lease.Answer().Tree, "true"), noTree)); !got.ok || got.err != nil {
		t.Errorf("Run() = %+v; want a result", got)
	}
}

// releaseOfScript returns the script at path as a pushed release with serial that arrived whole and checked.
// Its plugin spool is in installDir.
func releaseOfScript(t *testing.T, installDir, path string, serial uint64) *incomingRelease {
	t.Helper()
	signer := releasekit.Signer(1)
	ref, pluginTar := releasekit.Plugin(t, "plugin")
	signed := releasekit.Release(t, signer, serial, "commit", path, ref, pluginTar)
	manifest, err := lymrelease.Verify(signed, signer.Public().(ed25519.PublicKey), lymrelease.ThisPlatform())
	mustDo(t, err)
	tarPath := filepath.Join(installDir, lymdirs.FarmUpdatePrefix+"plugin")
	mustDo(t, os.WriteFile(tarPath, pluginTar, 0o600))
	return &incomingRelease{signed: signed, manifest: manifest, tarPath: tarPath, whole: true}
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
	// A directory at the installed server's path fails the step that puts the update in place.
	// The server's own binary is kept as the previous one by then.
	u.opts.RunnerBinary = filepath.Join(installDir, "own-lymfarm")
	mustDo(t, os.WriteFile(u.opts.RunnerBinary, []byte("own lym"), 0o600))
	mustDo(t, os.MkdirAll(filepath.Join(installDir, lymdirs.FarmServerName, "blocking"), 0o700))
	// An earlier release and its binary are kept, which the failed swap must leave.
	storeRelease(t, previousReleaseDir(installDir), releasekit.Signer(1), 3, "earlier lym")
	previous := filepath.Join(installDir, lymdirs.FarmPreviousServerName)
	mustDo(t, os.WriteFile(previous, []byte("earlier lym"), 0o600))
	// The farm runs a release of its own, whose record the swap copies before the rename fails.
	ownLym := filepath.Join(t.TempDir(), "lym")
	mustDo(t, os.WriteFile(ownLym, []byte("own lym"), 0o600))
	storeOnFarm(t, installDir, ownLym, 1)
	ownID, err := lymrelease.FileSHA256(ownLym)
	mustDo(t, err)
	u.releases = newReleaseStore(installDir, ownID)
	script := scriptRunner(t, "echo "+strconv.Itoa(u.opts.HandshakeVersion))
	binary, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(binary)
	release := releaseOfScript(t, installDir, script, 2)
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
	u.mu.Lock()
	p.release = release
	u.mu.Unlock()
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
	kept, err := os.ReadFile(previous)
	if got := storedSerial(t, previousReleaseDir(installDir)); err != nil || string(kept) != "earlier lym" || got != 3 {
		t.Errorf("previous binary = %q, %v, its release's serial %d; want the earlier one and 3", kept, err, got)
	}
	select {
	case <-closed:
		t.Fatal("the caller's connection closed before the refusal lifted; want it open")
	default:
	}
	lifted <- now.Add(updateRetryAfter)
	awaited(t, closed, "close of the caller's connection")
}

// TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn drives one server through a release's whole route.
// Its steps run in order, each on what the ones before it left.
func TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	r0 := lymbin.BuildWithLDFlags(t,
		"-X github.com/Knatte18/loomyard/internal/buildinfo.Channel="+buildinfo.ChannelProduction)
	r0Build := buildIDOf(t, r0)
	r1, r1Build := buildOf(t, r0, "R1")
	r3, r3Build := buildOf(t, r0, "R3")
	commit := releasekit.ProbedCommit(t, r0)

	signer, second, stranger := releasekit.Signer(1), releasekit.Signer(2), releasekit.Signer(3)
	const content = "the plugin of the release"
	ref, pluginTar := releasekit.Plugin(t, content)
	release := func(key ed25519.PrivateKey, serial uint64, lym, commit string) lymrelease.Signed {
		return releasekit.Release(t, key, serial, commit, lym, ref, pluginTar)
	}
	signs := func(key ed25519.PrivateKey, lym string, held lymrelease.Signed) lymrelease.Machine {
		machine := releasekit.Machine(t, lym)
		releasekit.OwnKey(t, machine, key)
		releasekit.Hold(t, machine, held, pluginTar)
		return machine
	}
	// receives returns a machine that trusts key, whose lym is a file of its own for an install to replace.
	// That file is the build at path with extra appended.
	receives := func(key ed25519.PrivateKey, path, extra string) lymrelease.Machine {
		lym, _ := buildOf(t, path, extra)
		machine := releasekit.Machine(t, lym)
		releasekit.Pin(t, machine, key)
		return machine
	}
	installs := func(machine lymrelease.Machine, build string) {
		t.Helper()
		waitUntil(t, "the install of lym build "+build[:12], func() bool { return buildIDOf(t, machine.Lym) == build })
	}
	cached := func(machine lymrelease.Machine) string {
		return filepath.Join(lymrelease.PluginCacheDir(machine.Home, ref), "content")
	}
	checkPlugin := func(machine lymrelease.Machine) {
		t.Helper()
		got, err := os.ReadFile(cached(machine))
		if err != nil || string(got) != content {
			t.Errorf("plugin cache file = %q, %v; want %q", got, err, content)
		}
	}

	installed := lymbin.InstallFarm(t, r0)
	installDir := filepath.Dir(installed)
	storedDir := releaseDirs(installDir).ReleaseDir()
	pins := func(key ed25519.PrivateKey) bool {
		pin, pinned, err := lymrelease.ReadPin(releaseDirs(installDir))
		return err == nil && pinned && pin.PublicKey.Equal(key.Public())
	}
	checkFarm := func(build string, serial uint64) {
		t.Helper()
		if got := buildIDOf(t, installed); got != build {
			t.Errorf("installed build = %s; want %s", got, build)
		}
		if got := storedSerial(t, storedDir); got != serial {
			t.Errorf("stored release serial = %d; want %d", got, serial)
		}
	}

	// The first listener restarts on its address below, so the address must stay free while it is down.
	first, stopFirst := farmkit.StartOnAddressFrom(t, addressBelowEphemeralPorts, farmkit.ShortPaths(t),
		holding(releasekit.Machine(t, r0)))
	farm := serveUpdatingFarm(t, first, stopFirst, installed)
	farmkit.WaitState(t, first.Paths, farmOf(r0Build, ""))
	restartFirst := func(machine lymrelease.Machine) {
		t.Helper()
		stopFirst()
		holding(machine)(&first)
		stopFirst = farmkit.RestartListener(t, first)
	}

	pinning := receives(signer, r0, "older")
	joinHub(t, installed, "pinning", pinning)
	waitUntil(t, "the pin of the signer's key", func() bool { return pins(signer) })

	signed0 := release(signer, 5, r0, commit)
	restartFirst(signs(signer, r0, signed0))
	farmkit.WaitState(t, first.Paths, farmHolding(r0Build, 5))
	cmdline, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(farm.server.Process.Pid), "cmdline"))
	mustDo(t, err)
	if slices.Contains(strings.Split(string(cmdline), "\x00"), farmwire.SwappedFlag) {
		t.Error("the server restarted to store the release it runs; want the process that was started")
	}
	installs(pinning, r0Build)

	signed1 := release(signer, 10, r1, commit)
	restartFirst(signs(signer, r1, signed1))
	farmkit.WaitState(t, first.Paths, farmHolding(r1Build, 10))
	checkFarm(r1Build, 10)
	if got := buildIDOf(t, filepath.Join(installDir, lymdirs.FarmPreviousServerName)); got != r0Build {
		t.Errorf("previous build = %s; want %s", got, r0Build)
	}
	if got := storedSerial(t, previousReleaseDir(installDir)); got != 5 {
		t.Errorf("previous release serial = %d; want 5", got)
	}
	if !pins(signer) {
		t.Error("the farm's pin does not name the signer's key")
	}
	checkRuns(t, first.Paths)

	receiver := receives(signer, r0, "receiver")
	releasekit.RecordPlugin(t, receiver.Home)
	receiverPaths := joinHub(t, installed, "receiver", receiver)
	installs(receiver, r1Build)
	checkPlugin(receiver)
	if got := storedSerial(t, receiver.Dirs.ReleaseDir()); got != 10 {
		t.Errorf("receiver's release serial = %d; want 10", got)
	}

	matching := receives(signer, r1, "")
	releasekit.RecordPlugin(t, matching.Home)
	mustDo(t, os.MkdirAll(filepath.Dir(cached(matching)), 0o700))
	mustDo(t, os.WriteFile(cached(matching), []byte("other content"), 0o600))
	joinHub(t, installed, "matching", matching)
	// The release record is written after the plugin, and the lym needs no change.
	waitUntil(t, "the install on the machine of the farm's build", func() bool {
		return storedSerial(t, matching.Dirs.ReleaseDir()) == 10
	})
	checkPlugin(matching)

	signedByStranger := release(stranger, 30, r1, commit)
	strangerPaths := joinHub(t, installed, "stranger", signs(stranger, r1, signedByStranger))
	farmkit.WaitState(t, strangerPaths, func(s farmlisten.State) bool {
		reason := s.DownReason(true)
		return strings.Contains(reason, encodedKey(signer)) && strings.Contains(reason, encodedKey(stranger))
	})

	behind := receives(signer, r0, "")
	releasekit.Hold(t, behind, signed0, pluginTar)
	behindPaths := joinHub(t, installed, "behind", behind)
	installs(behind, r1Build)
	behindState := farmkit.WaitState(t, behindPaths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	if down := behindState.Farms[0].Down; strings.Contains(down, "release") {
		t.Errorf("down cause of the listener behind = %q; want no push of its release", down)
	}

	other, _ := buildOf(t, r0, "no release")
	bare := joinHub(t, installed, "bare", releasekit.Machine(t, other),
		func(opts *farmlisten.Options) { opts.Release = nil })
	farmkit.WaitState(t, bare, func(s farmlisten.State) bool { return len(s.Farms) == 1 && s.Farms[0].BuildDown != "" })
	checkFarm(r1Build, 10)
	if got := buildIDOf(t, receiver.Lym); got != r1Build {
		t.Errorf("receiver's lym build = %s; want %s", got, r1Build)
	}

	broken := scriptRunner(t, "echo "+strconv.Itoa(farmwire.HandshakeVersion+1))
	restartFirst(signs(signer, broken, release(signer, 20, broken, commit)))
	farmkit.WaitState(t, first.Paths, func(s farmlisten.State) bool {
		return strings.Contains(s.DownReason(true), "the farm refused lym build")
	})
	stopFirst()
	stopFirst = farmkit.RestartListener(t, first)
	refused := farmkit.WaitState(t, first.Paths, func(s farmlisten.State) bool {
		return len(s.Farms) == 1 && slices.Contains(s.Farms[0].ReleaseSerials, 20) && s.Farms[0].ReleaseDown != ""
	})
	for _, want := range []string{"refused release 20", "handshake version"} {
		if !strings.Contains(refused.DownReason(true), want) {
			t.Errorf("DownReason() = %q; want it to name %q", refused.DownReason(true), want)
		}
	}
	if refused.Farms[0].Down != "" {
		t.Errorf("down cause = %q; want no second push of the refused release", refused.Farms[0].Down)
	}
	checkFarm(r1Build, 10)

	// The second key's listener first joins with the repin mark and no release,
	// so the farm is seen between the repin and that key's release.
	unreleased := releasekit.Machine(t, r3)
	releasekit.OwnKey(t, unreleased, second)
	secondListener, stopSecond := farmkit.StartOnAddressFrom(t, addressBelowEphemeralPorts, farmkit.ShortPaths(t),
		holding(unreleased), func(opts *farmlisten.Options) { mustDo(t, farmlisten.MarkRepin(opts.Paths)) })
	handPairing(t, installed, "second", secondListener.Addr)
	waitUntil(t, "the pin of the second key", func() bool { return pins(second) })
	if got := storedSerial(t, storedDir); got != 0 {
		t.Errorf("stored release serial after the repin = %d; want the old key's release dropped", got)
	}
	follower := receives(second, r0, "follower")
	followerBuild := buildIDOf(t, follower.Lym)
	followerPaths := joinHub(t, installed, "follower", follower)
	farmkit.WaitState(t, followerPaths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	if got := buildIDOf(t, follower.Lym); got != followerBuild || storedSerial(t, follower.Dirs.ReleaseDir()) != 0 {
		t.Errorf("follower's lym build = %s; want nothing installed before the second key's release", got)
	}

	signed3 := release(second, 30, r3, commit)
	stopSecond()
	holding(signs(second, r3, signed3))(&secondListener)
	farmkit.RestartListener(t, secondListener)
	farmkit.WaitState(t, secondListener.Paths, farmHolding(r3Build, 30))
	checkFarm(r3Build, 30)
	if !pins(second) {
		t.Error("the farm's pin does not name the second key")
	}
	if got := readUpdateRecord(installDir).Refused; len(got) != 0 {
		t.Errorf("refused builds = %v; want none after the repin", got)
	}
	// The restart reconnects every listener, and the farm now pins a key the receiver does not trust.
	farmkit.WaitState(t, receiverPaths, func(s farmlisten.State) bool {
		return len(s.Farms) == 1 && s.Farms[0].BuildID == r3Build &&
			strings.Contains(s.DownReason(true), encodedKey(second))
	})
	if got := storedSerial(t, receiver.Dirs.ReleaseDir()); got != 10 {
		t.Errorf("receiver's release serial = %d; want the 10 it installed", got)
	}
	installs(follower, r3Build)
	if !running(farm.server) {
		t.Error("the server's process ended; want it replaced in place")
	}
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
			holding(releaseMachine(t, own, 1)))
		first := serveUpdatingFarm(t, firstListener, stopFirst, installed)
		// The farm runs own's lym, so it stores the pushed release and connects again.
		farmkit.WaitState(t, first.listener.Paths, farmHolding(built, 1))
		active := leaseThrough(t, first.listener.Paths)
		marker := filepath.Join(t.TempDir(), "active")
		request := commandRequest(active.Answer().Tree, heldSleep("active", marker)+` wait`)
		request.TimeoutSeconds, request.GraceSeconds = 600, 600
		runOn(active, request, noTree)
		readMarker(t, marker)

		dirtyMachine := releaseMachine(t, dirty, 2)
		second := joinHub(t, installed, "two", dirtyMachine)

		farmkit.WaitState(t, second, farmOf(built, "the farm takes this machine's release 2 once its active runs end"))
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
		// The first hub's build changes to the second hub's, as a deploy does.
		first.stopListener()
		redeployed := first.listener
		holding(dirtyMachine)(&redeployed)
		farmkit.RestartListener(t, redeployed)
		farmkit.WaitState(t, second, farmOf(dirtyBuild, ""))
		farmkit.WaitState(t, redeployed.Paths, farmOf(dirtyBuild, ""))
		if !running(first.server) {
			t.Error("the server's process ended; want it replaced in place")
		}
		checkKeptPrevious(t, installed, dirtyBuild, built)
		checkRuns(t, second)
	})

	t.Run("AnUpdateWhoseProbeFailsLeavesTheServerServingAndTheFarmDownWithTheCause", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		broken := scriptRunner(t, "echo the binary is broken >&2\nexit 5")

		farm := startUpdatingFarm(t, installed, broken, 1)

		record := farmkit.WaitState(t, farm.listener.Paths, farmOf(built, "the farm refused lym build"))
		for _, want := range []string{"its probe failed: exit status 5: the binary is broken", "way forward"} {
			if !strings.Contains(record.Farms[0].Down, want) {
				t.Errorf("down cause = %q; want it to name %q", record.Farms[0].Down, want)
			}
		}
		if !running(farm.server) {
			t.Error("the server ended; want the old one serving")
		}
		checkRefused(t, installed, buildIDOf(t, broken), 1)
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

			script := scriptRunner(t, tt.script)

			farm := startUpdatingFarm(t, installed, script, 1)

			record := farmkit.WaitState(t, farm.listener.Paths, farmOf(built, tt.want))
			if !strings.Contains(record.Farms[0].Down, "way forward") {
				t.Errorf("down cause = %q; want it to name a way forward", record.Farms[0].Down)
			}
			checkRefused(t, installed, buildIDOf(t, script), 1)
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
		storeOnFarm(t, filepath.Dir(installed), previous, 1)

		farm := startUpdatingFarm(t, previous, dirty, 2)

		farmkit.WaitState(t, farm.listener.Paths, farmOf(dirtyBuild, ""))
		checkKeptPrevious(t, installed, dirtyBuild, built)
		checkRuns(t, farm.listener.Paths)
	})

	t.Run("AnUpdateOfAFarmRunningNoReleaseKeepsNoPreviousBinary", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		dirty, dirtyBuild := buildOf(t, bin, "dirty")

		farm := startUpdatingFarm(t, installed, dirty, 1)

		farmkit.WaitState(t, farm.listener.Paths, farmOf(dirtyBuild, ""))
		if previous := filepath.Join(filepath.Dir(installed), lymdirs.FarmPreviousServerName); exists(previous) {
			t.Errorf("%s exists; want no previous binary", previous)
		}
	})

	t.Run("AnUpdatedServerWhoseStartProbesFailPutsThePreviousBackWhichServesTheNextRun", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		own, _ := buildOf(t, bin, "")
		failing, failingBuild := buildOf(t, bin, "fails its start")
		// The listener restarts on its address below, so the address must stay free while it is down.
		listener, stop := farmkit.StartOnAddressFrom(t, addressBelowEphemeralPorts, farmkit.ShortPaths(t),
			holding(releaseMachine(t, failing, 2)))
		storeOnFarm(t, filepath.Dir(installed), installed, 1)
		farm := serveUpdatingFarm(t, listener, stop, installed, "-test-fail-start", failingBuild)

		farmkit.WaitState(t, farm.listener.Paths, func(s farmlisten.State) bool {
			return len(s.Farms) == 1 && s.Farms[0].BuildID == built &&
				strings.Contains(s.DownReason(true), "its start probes failed once it was put in place")
		})

		checkInstalled(t, installed, built)
		checkRefused(t, installed, failingBuild, 2)
		if got := storedSerial(t, releaseDirs(filepath.Dir(installed)).ReleaseDir()); got != 1 {
			t.Errorf("stored release serial = %d; want the restored release's 1", got)
		}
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
		holding(releaseMachine(t, own, 1))(&opts)
		farmkit.RestartListener(t, opts)
		farmkit.WaitState(t, opts.Paths, farmOf(built, ""))
		checkRuns(t, opts.Paths)
	})

	t.Run("AListenerOfAnotherBuildWithNoReleaseLeavesTheFarmOnItsBuild", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		other, otherBuild := buildOf(t, bin, "other")
		listener, stop := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t),
			func(opts *farmlisten.Options) { opts.FarmBinary = other })
		farm := serveUpdatingFarm(t, listener, stop, installed)

		record := farmkit.WaitState(t, listener.Paths, func(s farmlisten.State) bool {
			return len(s.Farms) == 1 && s.Farms[0].BuildDown != ""
		})

		reason := record.DownReason(true)
		for _, want := range []string{built[:12], otherBuild[:12], "this machine holds no verified release"} {
			if !strings.Contains(reason, want) {
				t.Errorf("DownReason() = %q; want it to name %q", reason, want)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
		defer cancel()
		lease, err := gateslot.RequestFarmLease(ctx, listener.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
		if err == nil {
			_ = lease.Release()
			t.Fatal("RequestFarmLease() granted a lease of a farm of another build; want it refused")
		}
		for _, want := range []string{built[:12], otherBuild[:12]} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("RequestFarmLease() error = %v; want it to name %q", err, want)
			}
		}
		if !running(farm.server) {
			t.Error("the server's process ended; want it serving its build")
		}
		checkInstalled(t, installed, built)
	})
}
