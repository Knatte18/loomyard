// update_integration_linux_test.go updates a built farm server from a listener holding a release of another build.

package farmlive_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// updatingFarm is a built farm server of one run slot and the listener it connected to.
// The listener's farm server binary may differ.
type updatingFarm struct {
	listener     farmlisten.Options
	stopListener func()
	server       *exec.Cmd
	installed    string
	// testRoot is the server's test root, which every server of installed shares so each takes over the hubs' connections.
	testRoot string
}

// releaseMachine returns a machine that signs releases and holds one with serial of the binary at path lym.
func releaseMachine(t *testing.T, lym string, serial uint64) lymrelease.Machine {
	t.Helper()
	signer := netkit.Signer(1)
	machine := netkit.Machine(t, lym)
	netkit.OwnKey(t, machine, signer)
	ref, tar := netkit.Plugin(t, "the plugin of the release")
	netkit.Hold(t, machine, netkit.Release(t, signer, serial, "c0ffee", lym, ref, tar), tar)
	return machine
}

// startUpdatingFarm starts a listener and the farm server installed at installed, connected to it.
// The server gets flags beside the kit's own.
// The listener's farm server binary is callerBinary, of which its machine holds a release with serial.
// The server's stderr is logged when the test fails.
func startUpdatingFarm(t *testing.T, installed, callerBinary string, serial uint64, flags ...string) updatingFarm {
	t.Helper()
	opts, stop := farmkit.Listen(t, farmkit.ShortPaths(t), holding(releaseMachine(t, callerBinary, serial)))
	return serveUpdatingFarm(t, opts, stop, installed, flags...)
}

// serveUpdatingFarm starts the farm server installed at installed with flags beside the kit's own.
// The server is connected to the running listener of opts that stop ends.
// The server's stderr is logged when the test fails.
func serveUpdatingFarm(t *testing.T, opts farmlisten.Options, stop func(), installed string, flags ...string) updatingFarm {
	t.Helper()
	testRoot := farmkit.ShortDir(t)
	server := startFarmServer(t, installed, testRoot, flags...)
	carryHub(t, testRoot, "hub", opts.Paths)
	return updatingFarm{listener: opts, stopListener: stop, server: server, installed: installed, testRoot: testRoot}
}

// startFarmServer starts the farm server installed at installed over testRoot, with flags beside the kit's own.
// The server's stderr is logged when the test fails.
func startFarmServer(t *testing.T, installed, testRoot string, flags ...string) *exec.Cmd {
	t.Helper()
	stderr := &bytes.Buffer{}
	// Registered before the start, so it runs once the server has ended and nothing writes the buffer.
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("farm server stderr:\n%s", stderr)
		}
	})
	argv := append(append([]string{installed, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", testRoot},
		farmkit.ProbeFlagsWithPolicy(t, farmkit.PolicyFile(t, farmkit.PeerPolicy(1)))...), flags...)
	return lymbin.StartFarm(t, argv, stderr)
}

// joinHub connects the server of testRoot to a listener of its own as the hub named hub.
// That listener's lym is machine's, and it holds machine's release, unless configure changes its options.
// It returns that listener's files.
func joinHub(
	t *testing.T, testRoot, hub string, machine lymrelease.Machine, configure ...func(*farmlisten.Options),
) farmlisten.Paths {
	t.Helper()
	configure = append([]func(*farmlisten.Options){holding(machine)}, configure...)
	opts, _ := farmkit.Listen(t, farmkit.ShortPaths(t), configure...)
	carryHub(t, testRoot, hub, opts.Paths)
	return opts.Paths
}

// carryHub connects the server of testRoot to the listener of paths as the hub named hub, until the test ends.
func carryHub(t *testing.T, testRoot, hub string, paths farmlisten.Paths) {
	t.Helper()
	pairing := farmkit.Pairing(farmkit.Token)
	pairing.Hub = hub
	farmkit.Carry(t, paths.Farms, lymbin.FarmServerAt(farmkit.StatusDir(testRoot)), pairing)
}

// running reports whether cmd's process still runs.
func running(cmd *exec.Cmd) bool {
	return syscall.Kill(cmd.Process.Pid, 0) == nil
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
	waitUntil(t, "the removal of the previous binary", filepath.Dir(previous), func() bool { return !exists(previous) })
}

// farmHolding returns a state check that holds once a provisioned farm of build names the release with serial.
func farmHolding(build string, serial uint64) func(farmlisten.State) bool {
	provisioned := farmOf(build, "")
	return func(s farmlisten.State) bool {
		return provisioned(s) && slices.Contains(s.Farms[0].ReleaseSerials, serial)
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
	if got := storedSerial(t, filepath.Join(installDir, lymdirs.FarmPreviousReleaseDirName), netkit.Signer(1)); got != 1 {
		t.Errorf("previous release serial = %d; want 1", got)
	}
}

// checkRuns checks that a run leased through the listener of paths gives its result.
func checkRuns(t *testing.T, paths farmlisten.Paths) {
	t.Helper()
	lease := leaseThrough(t, paths)
	if got := farmkit.OutcomeOf(t, runOn(lease, commandRequest(lease.Answer().Tree, "true"), noTree)); !got.ok || got.err != nil {
		t.Errorf("Run() = %+v; want a result", got)
	}
}

// scriptRunner writes a shell script of body as a farm server binary and returns its path.
func scriptRunner(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runner.sh")
	// No process forks while the file is open for writing, or the script's start could find it busy.
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// heldSleep returns a command piece that runs a shell sleeping in the background, under a path in the run named name.
// The shell, not the sleep, is copied: a multicall sleep refuses to run under another name.
// The piece writes that path to marker once the copy is made, and marker never holds only part of it.
func heldSleep(name, marker string) string {
	return `cp "$(command -v sh)" "$TMPDIR/` + name + `" && echo "$TMPDIR/` + name + `" >'` + marker + `.part' && ` +
		`mv '` + marker + `.part' '` + marker + `' && setsid "$TMPDIR/` + name + `" -c 'sleep 600; true' &`
}

func TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn(t *testing.T) {
	tiergate.Require(t, 5)
	t.Parallel()
	// The steps run in order on one server, each on what the ones before it left.
	r0 := lymbin.BuildWithLDFlags(t,
		"-X github.com/Knatte18/loomyard/internal/buildinfo.Channel="+buildinfo.ChannelProduction)
	r0Build := buildIDOf(t, r0)
	r1, r1Build := buildOf(t, r0, "R1")
	commit := netkit.ProbedCommit(t, r0)

	// The farm's policy names the signer's key as the one its machine trusts.
	signer, stranger := netkit.Signer(1), netkit.Signer(3)
	encodedKey := func(key ed25519.PrivateKey) string {
		return base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	}
	const content = "the plugin of the release"
	ref, pluginTar := netkit.Plugin(t, content)
	release := func(key ed25519.PrivateKey, serial uint64, lym, commit string) lymrelease.Signed {
		return netkit.Release(t, key, serial, commit, lym, ref, pluginTar)
	}
	signs := func(key ed25519.PrivateKey, lym string, held lymrelease.Signed) lymrelease.Machine {
		machine := netkit.Machine(t, lym)
		netkit.OwnKey(t, machine, key)
		netkit.Hold(t, machine, held, pluginTar)
		return machine
	}
	// receives returns a machine that trusts the signer, whose lym is a file of its own for an install to replace.
	// That file is the build at path with extra appended.
	receives := func(path, extra string) lymrelease.Machine {
		lym, _ := buildOf(t, path, extra)
		machine := netkit.Machine(t, lym)
		netkit.Pin(t, machine, signer)
		return machine
	}
	installs := func(machine lymrelease.Machine, build string) {
		t.Helper()
		waitUntil(t, "the install of lym build "+build[:12], filepath.Dir(machine.Lym), func() bool {
			return buildIDOf(t, machine.Lym) == build
		})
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
	storedDir := lymrelease.Dirs{State: installDir}.ReleaseDir()
	previousDir := filepath.Join(installDir, lymdirs.FarmPreviousReleaseDirName)
	checkFarm := func(build string, serial uint64) {
		t.Helper()
		if got := buildIDOf(t, installed); got != build {
			t.Errorf("installed build = %s; want %s", got, build)
		}
		if got := storedSerial(t, storedDir, signer); got != serial {
			t.Errorf("stored release serial = %d; want %d", got, serial)
		}
	}

	first, stopFirst := farmkit.Listen(t, farmkit.ShortPaths(t), holding(netkit.Machine(t, r0)))
	farm := serveUpdatingFarm(t, first, stopFirst, installed)
	farmkit.WaitState(t, first.Paths, farmOf(r0Build, ""))
	restartFirst := func(machine lymrelease.Machine) {
		t.Helper()
		stopFirst()
		holding(machine)(&first)
		stopFirst = farmkit.StartListener(t, first)
	}

	older := receives(r0, "older")
	olderPaths := joinHub(t, farm.testRoot, "older", older)
	farmkit.WaitState(t, olderPaths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })

	signed0 := release(signer, 5, r0, commit)
	restartFirst(signs(signer, r0, signed0))
	farmkit.WaitState(t, first.Paths, farmHolding(r0Build, 5))
	cmdline, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(farm.server.Process.Pid), "cmdline"))
	mustDo(t, err)
	if slices.Contains(strings.Split(string(cmdline), "\x00"), farmwire.SwappedFlag) {
		t.Error("the server restarted to store the release it runs; want the process that was started")
	}
	installs(older, r0Build)

	signed1 := release(signer, 10, r1, commit)
	restartFirst(signs(signer, r1, signed1))
	farmkit.WaitState(t, first.Paths, farmHolding(r1Build, 10))
	checkFarm(r1Build, 10)
	if got := buildIDOf(t, filepath.Join(installDir, lymdirs.FarmPreviousServerName)); got != r0Build {
		t.Errorf("previous build = %s; want %s", got, r0Build)
	}
	if got := storedSerial(t, previousDir, signer); got != 5 {
		t.Errorf("previous release serial = %d; want 5", got)
	}
	checkRuns(t, first.Paths)

	receiver := receives(r0, "receiver")
	netkit.RecordPlugin(t, receiver.Home)
	joinHub(t, farm.testRoot, "receiver", receiver)
	installs(receiver, r1Build)
	checkPlugin(receiver)
	if got := storedSerial(t, receiver.Dirs.ReleaseDir(), signer); got != 10 {
		t.Errorf("receiver's release serial = %d; want 10", got)
	}

	matching := receives(r1, "")
	netkit.RecordPlugin(t, matching.Home)
	mustDo(t, os.MkdirAll(filepath.Dir(cached(matching)), 0o700))
	mustDo(t, os.WriteFile(cached(matching), []byte("other content"), 0o600))
	joinHub(t, farm.testRoot, "matching", matching)
	// The release record is written after the plugin, and the lym needs no change.
	waitUntil(t, "the install on the machine of the farm's build", matching.Dirs.ReleaseDir(), func() bool {
		return storedSerial(t, matching.Dirs.ReleaseDir(), signer) == 10
	})
	checkPlugin(matching)

	signedByStranger := release(stranger, 30, r1, commit)
	strangerPaths := joinHub(t, farm.testRoot, "stranger", signs(stranger, r1, signedByStranger))
	farmkit.WaitState(t, strangerPaths, func(s farmlisten.State) bool {
		reason := s.DownReason(true)
		return strings.Contains(reason, encodedKey(signer)) && strings.Contains(reason, encodedKey(stranger))
	})

	behind := receives(r0, "")
	netkit.Hold(t, behind, signed0, pluginTar)
	behindPaths := joinHub(t, farm.testRoot, "behind", behind)
	installs(behind, r1Build)
	behindState := farmkit.WaitState(t, behindPaths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	if down := behindState.Farms[0].Down; strings.Contains(down, "release") {
		t.Errorf("down cause of the listener behind = %q; want no push of its release", down)
	}

	other, _ := buildOf(t, r0, "no release")
	bare := joinHub(t, farm.testRoot, "bare", netkit.Machine(t, other),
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
	stopFirst = farmkit.StartListener(t, first)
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
	if !running(farm.server) {
		t.Error("the server's process ended; want it replaced in place")
	}
}

func TestUpdate(t *testing.T) {
	tiergate.Require(t, 5)
	t.Parallel()
	bin := lymbin.Build(t)
	built := buildIDOf(t, bin)

	t.Run("ACallerOfAnotherBuildUpdatesTheFarmOnceItsActiveRunEndsAndHoldsEveryNewGrantTillThen", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		own, _ := buildOf(t, bin, "")
		dirty, dirtyBuild := buildOf(t, bin, "dirty")
		// The flag takes a path with no symlink.
		marks, err := filepath.EvalSymlinks(t.TempDir())
		mustDo(t, err)
		first := startUpdatingFarm(t, installed, own, 1, "-test-writable", marks)
		// The farm runs own's lym, so it stores the pushed release and connects again.
		farmkit.WaitState(t, first.listener.Paths, farmHolding(built, 1))
		active := leaseThrough(t, first.listener.Paths)
		marker := filepath.Join(marks, "active")
		request := commandRequest(active.Answer().Tree, heldSleep("active", marker)+` wait`)
		request.TimeoutSeconds, request.GraceSeconds = 600, 600
		runOn(active, request, noTree)
		waitUntil(t, "the marker "+marker, filepath.Dir(marker), func() bool { return exists(marker) })

		dirtyMachine := releaseMachine(t, dirty, 2)
		second := joinHub(t, first.testRoot, "two", dirtyMachine)

		farmkit.WaitState(t, second, farmOf(built, "the farm takes this machine's release 2 once its active runs end"))
		held := farmkit.WaitState(t, first.listener.Paths, func(s farmlisten.State) bool { return s.Queue != nil && s.Queue.Hold != "" })
		if !strings.HasPrefix(held.Queue.Hold, "update: the farm takes lym build "+dirtyBuild[:12]) {
			t.Errorf("queue report hold = %q; want the update", held.Queue.Hold)
		}
		next := farmkit.AskLease(context.Background(), first.listener.Paths.Socket)
		farmkit.WaitState(t, first.listener.Paths, func(s farmlisten.State) bool { return s.Queue != nil && len(s.Queue.Queued) == 1 })
		select {
		case got := <-next:
			t.Fatalf("the first hub's request was answered with %v while the update was pending; want it held", got.Err)
		default:
		}

		if err := active.Release(); err != nil {
			t.Fatalf("Release() error = %v", err)
		}

		// The held request is lost with the restart, so it is never granted.
		if got := farmkit.OutcomeOf(t, next); got.Err == nil {
			_ = got.Lease.Release()
			t.Error("the first hub's held request was granted; want it lost with the restart")
		}
		// The first hub's build changes to the second hub's, as a deploy does.
		first.stopListener()
		redeployed := first.listener
		holding(dirtyMachine)(&redeployed)
		farmkit.StartListener(t, redeployed)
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
		checkRefused(t, farm.listener, farm.stopListener, 1)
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
			checkRefused(t, farm.listener, farm.stopListener, 1)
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
		listener, stop := farmkit.Listen(t, farmkit.ShortPaths(t), holding(releaseMachine(t, failing, 2)))
		storeOnFarm(t, filepath.Dir(installed), installed, 1)
		farm := serveUpdatingFarm(t, listener, stop, installed, "-test-fail-start", failingBuild)

		farmkit.WaitState(t, farm.listener.Paths, func(s farmlisten.State) bool {
			return len(s.Farms) == 1 && s.Farms[0].BuildID == built &&
				strings.Contains(s.DownReason(true), "its start probes failed once it was put in place")
		})

		checkInstalled(t, installed, built)
		_, farm.stopListener = checkRefused(t, farm.listener, farm.stopListener, 2)
		releases := lymrelease.Dirs{State: filepath.Dir(installed)}
		if got := storedSerial(t, releases.ReleaseDir(), netkit.Signer(1)); got != 1 {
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
		farmkit.StartListener(t, opts)
		farmkit.WaitState(t, opts.Paths, farmOf(built, ""))
		checkRuns(t, opts.Paths)
	})

	t.Run("AListenerOfAnotherBuildWithNoReleaseLeavesTheFarmOnItsBuild", func(t *testing.T) {
		t.Parallel()
		installed := lymbin.InstallFarm(t, bin)
		other, otherBuild := buildOf(t, bin, "other")
		listener, stop := farmkit.Listen(t, farmkit.ShortPaths(t),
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
		lease, err := farmlisten.RequestFarmLease(ctx, listener.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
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
