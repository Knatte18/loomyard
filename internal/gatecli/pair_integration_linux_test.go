// pair_integration_linux_test.go runs the rendered install program, the start script and `lym gate farm pair`.
// The start script's steps share one listener and install directory and run in turn.
// Each step starts from the install directory its reset leaves.

package gatecli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/releasekit"
	"github.com/Knatte18/loomyard/internal/testkit/sshkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// runInstallProgram pipes the install program of pairing into bash with a carriage return on every line.
func runInstallProgram(t *testing.T, pairing farmwire.Pairing) {
	t.Helper()
	cmd := exec.Command("bash")
	cmd.Stdin = strings.NewReader(strings.ReplaceAll(renderInstallProgram(pairing, 0), "\n", "\r\n"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install program: %v: %s", err, out)
	}
}

// requireMode checks that path has the permission bits want.
func requireMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("mode of %s = %o; want %o", path, got, want)
	}
}

// writeExecutable writes data to path as an executable file.
// No process forks while the file is open for writing:
// a child forked then holds the write until it execs, and a start of the file fails with "text file busy".
func writeExecutable(t *testing.T, path string, data []byte) {
	t.Helper()
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, data, 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
}

// startScriptRig is a listener on loopback that answers the bootstrap request with the built farm server,
// and the start script of a pairing with it over an install directory that holds no server.
type startScriptRig struct {
	paths   farmlisten.Paths
	pairing farmwire.Pairing
	// built is the farm server binary, whose SHA-256 the pairing names.
	built []byte
	// kept is the file the listener answers the bootstrap request of the pairing's digest from.
	kept string
	// script is the start script the install program wrote.
	script string
}

// newStartScriptRig starts the listener and writes the start script through the install program.
// It holds light heavy-tree units for t: every start of the script runs a farm server, which takes no run.
func newStartScriptRig(t *testing.T) startScriptRig {
	t.Helper()
	holdHeavyTree(t, lightTreeUnits)
	built, err := os.ReadFile(lymbin.Build(t))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(built)
	binaries := t.TempDir()
	kept := filepath.Join(binaries, hex.EncodeToString(digest[:]))
	if err := os.WriteFile(kept, built, 0o600); err != nil {
		t.Fatal(err)
	}
	token := bytes.Repeat([]byte{7}, 32)
	paths := farmkit.ShortPaths(t)
	opts, _ := farmkit.StartOnFreePort(t, paths, func(opts *farmlisten.Options) {
		own := opts.Addr
		opts.Token = token
		opts.Candidates = func() []string { return []string{own} }
		opts.Binaries = binaries
	})
	pairing := farmwire.Pairing{
		Hub: "hub", Token: hex.EncodeToString(token), SHA256: hex.EncodeToString(digest[:]),
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: farmkit.ShortDir(t), Candidates: []string{opts.Addr},
		Peer: farmkit.Peer, Origin: farmkit.Origin,
	}
	runInstallProgram(t, pairing)
	script := farmStartScriptPath(pairing)
	return startScriptRig{paths: paths, pairing: pairing, built: built, kept: kept, script: script}
}

// start runs the start script in the test mode, with start probes that pass unless flags points them elsewhere.
// The script hands its arguments to the server's probe and serve modes.
// It returns the started script and a reader of its stderr.
func (r startScriptRig) start(t *testing.T, flags ...string) (*exec.Cmd, func() string) {
	t.Helper()
	stderr, read := captureStderr(t)
	argv := append(append([]string{"bash", r.script, "-test-root", t.TempDir()}, farmkit.ProbeFlags(t)...), flags...)
	return lymbin.StartFarm(t, argv, nil, stderr), read
}

// installed returns the path of the server the script installs.
func (r startScriptRig) installed() string {
	return filepath.Join(r.pairing.InstallDir, lymdirs.FarmServerName)
}

// requireInstalled checks that the installed server is the built one and no fetched file is left beside it.
func (r startScriptRig) requireInstalled(t *testing.T) {
	t.Helper()
	if data, err := os.ReadFile(r.installed()); err != nil || !bytes.Equal(data, r.built) {
		t.Errorf("installed server = %d bytes, %v; want the %d bytes of the built one", len(data), err, len(r.built))
	}
	requireNoFetch(t, r.pairing.InstallDir)
}

// requireNoFetch checks that no fetched file is left in installDir.
func requireNoFetch(t *testing.T, installDir string) {
	t.Helper()
	if fetched, _ := filepath.Glob(filepath.Join(installDir, lymdirs.FarmFetchPrefix+"*")); len(fetched) != 0 {
		t.Errorf("files left of a fetch = %q; want none", fetched)
	}
}

// holdRelease writes into dir a release with serial whose lym is the file at path lym, and returns that lym's SHA-256.
func holdRelease(t *testing.T, dir string, serial uint64, lym string) string {
	t.Helper()
	ref, pluginTar := releasekit.Plugin(t, "plugin")
	signed := releasekit.Release(t, releasekit.Signer(1), serial, "commit", lym, ref, pluginTar)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := lymrelease.WriteRelease(dir, signed, bytes.NewReader(pluginTar)); err != nil {
		t.Fatal(err)
	}
	sum, err := lymrelease.FileSHA256(lym)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

// releaseSerial returns the serial of the release in dir, 0 when it holds none.
func releaseSerial(t *testing.T, dir string) uint64 {
	t.Helper()
	serial, _, err := lymrelease.ReleaseSerial(dir)
	if err != nil {
		t.Fatal(err)
	}
	return serial
}

// refusedRelease is one entry of the farm's update record, without its cause.
type refusedRelease struct {
	Build  string `json:"build"`
	Serial uint64 `json:"serial"`
}

// refusedReleases returns what the update record of installDir names as refused.
func refusedReleases(t *testing.T, installDir string) []refusedRelease {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(installDir, lymdirs.FarmUpdateRecordName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var record struct {
		Refused []refusedRelease `json:"refused_builds"`
	}
	if err == nil {
		err = json.Unmarshal(data, &record)
	}
	if err != nil {
		t.Fatal(err)
	}
	return record.Refused
}

// waitExit waits for cmd, bounded at a minute, and returns its exit code.
func waitExit(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	select {
	case <-done:
		return cmd.ProcessState.ExitCode()
	case <-time.After(time.Minute):
		t.Fatal("the start script did not exit")
		return -1
	}
}

func TestStartScript(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	connected := func(s farmlisten.State) bool { return len(s.Farms) == 1 }
	// One listener and one install directory serve every start in turn, each step on the state its reset leaves.
	rig := newStartScriptRig(t)

	// reset empties the install directory but for the pairing's peer directory, which holds the start script.
	// It also gives the listener its answer again.
	reset := func(t *testing.T) {
		t.Helper()
		entries, err := os.ReadDir(rig.pairing.InstallDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() == rig.pairing.Peer {
				continue
			}
			if err := os.RemoveAll(filepath.Join(rig.pairing.InstallDir, entry.Name())); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(rig.kept, rig.built, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// stop ends the started server with every process it started, and waits until the listener holds no farm.
	stop := func(t *testing.T, started *exec.Cmd) {
		t.Helper()
		// The server leads its session, so its group takes every process it started.
		_ = syscall.Kill(-started.Process.Pid, syscall.SIGKILL)
		_ = started.Wait()
		farmkit.WaitState(t, rig.paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })
	}
	// withoutAnswer deletes the file the listener answers the bootstrap request from.
	withoutAnswer := func(t *testing.T) {
		t.Helper()
		if err := os.Remove(rig.kept); err != nil {
			t.Fatal(err)
		}
	}
	// A cut copy of the server fails to start at all, as a crashed binary does.
	cut := rig.built[:len(rig.built)/2]

	t.Run("AStartWithNoServerFetchesAndStartsItAndALaterStartReusesIt", func(t *testing.T) {
		requireMode(t, rig.script, 0o700)
		if data, err := os.ReadFile(rig.script); err != nil || bytes.ContainsRune(data, '\r') {
			t.Errorf("start script = %q, %v; want no carriage return", data, err)
		}
		if _, err := os.Stat(filepath.Join(rig.pairing.InstallDir, lymdirs.FarmServerPidName)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of the pid file = %v; want no server started by the install program", err)
		}

		first, read := rig.start(t)
		farmkit.WaitState(t, rig.paths, connected)

		rig.requireInstalled(t)
		cmdline, err := os.ReadFile("/proc/" + strconv.Itoa(first.Process.Pid) + "/cmdline")
		if err != nil {
			t.Fatalf("read the command line: %v; stderr %s", err, read())
		}
		if !strings.Contains(string(cmdline), farmwire.ServeMode) || strings.Contains(string(cmdline), rig.pairing.Token) {
			t.Errorf("server command line = %q; want the serve mode and no token", cmdline)
		}

		stop(t, first)
		// With no binary to answer the bootstrap request, only the installed server can connect.
		withoutAnswer(t)
		second, readAgain := rig.start(t)
		farmkit.WaitState(t, rig.paths, connected)
		if text := readAgain(); strings.Contains(text, "no candidate answered") {
			t.Errorf("second start stderr = %q; want the installed server started", text)
		}
		stop(t, second)
	})

	t.Run("AnInstalledServerThatFailsItsProbeOnTheBinaryIsFetchedAgain", func(t *testing.T) {
		reset(t)
		writeExecutable(t, rig.installed(), cut)

		started, _ := rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		rig.requireInstalled(t)
		stop(t, started)
	})

	t.Run("AnInstalledServerThatFailsItsProbeStartsTheKeptPreviousOne", func(t *testing.T) {
		reset(t)
		writeExecutable(t, rig.installed(), cut)
		writeExecutable(t, filepath.Join(rig.pairing.InstallDir, lymdirs.FarmPreviousServerName), rig.built)
		// With no binary to answer the bootstrap request, only the kept previous server can connect.
		withoutAnswer(t)

		started, read := rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		if text := read(); strings.Contains(text, "no candidate answered") {
			t.Errorf("start stderr = %q; want the kept previous server started with no fetch", text)
		}
		stop(t, started)
	})

	t.Run("AnInstalledServerWhoseProbePrintsAnotherHandshakeVersionIsFetchedAgain", func(t *testing.T) {
		reset(t)
		// The probe passes, but names a version the pairing does not.
		writeExecutable(t, rig.installed(), []byte("#!/bin/sh\necho "+strconv.Itoa(farmwire.HandshakeVersion+1)+"\n"))

		started, _ := rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		rig.requireInstalled(t)
		stop(t, started)
	})

	t.Run("AnInstalledServerThatFailsItsProbeOnTheMachineStopsTheScriptWithNoFetch", func(t *testing.T) {
		reset(t)
		writeExecutable(t, rig.installed(), rig.built)
		// A fetch would now end in a refusal of its own, which the stderr would name.
		withoutAnswer(t)

		script, read := rig.start(t, "-test-swaps", farmkit.Probes(t).NeveSwaps)

		code := waitExit(t, script)
		text := read()
		if code != farmwire.ProbeMachineExit || !strings.Contains(text, "lists the swap /swapfile") ||
			!strings.Contains(text, "failed a start probe of "+rig.installed()) || strings.Contains(text, "no candidate answered") {
			t.Errorf("start script = exit %d, stderr %q; want exit %d naming the swap and the installed server, and no fetch",
				code, text, farmwire.ProbeMachineExit)
		}
	})

	t.Run("AnInstalledServerOfAnotherBuildTakesTheHubsBuildUnlessTheFarmRefusedIt", func(t *testing.T) {
		reset(t)
		// An older build whose start probe fails on the machine, which the hub's build passes.
		older := []byte("#!/bin/sh\necho 'lymfarm: a runner cannot make its namespaces' >&2\nexit " + strconv.Itoa(farmwire.ProbeMachineExit) + "\n")
		writeExecutable(t, rig.installed(), older)
		record := filepath.Join(rig.pairing.InstallDir, lymdirs.FarmUpdateRecordName)
		refused := `{"refused_builds":[{"build":"` + rig.pairing.SHA256 + `","cause":"its start probes fail on this machine"}]}`
		if err := os.WriteFile(record, []byte(refused), 0o600); err != nil {
			t.Fatal(err)
		}

		script, read := rig.start(t)

		if code, text := waitExit(t, script), read(); code != farmwire.ProbeMachineExit || !strings.Contains(text, "failed a start probe of "+rig.installed()) {
			t.Errorf("start script with the hub's build refused = exit %d, stderr %q; want exit %d naming the installed server",
				code, text, farmwire.ProbeMachineExit)
		}

		if err := os.Remove(record); err != nil {
			t.Fatal(err)
		}
		started, _ := rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		rig.requireInstalled(t)
		previous := filepath.Join(rig.pairing.InstallDir, lymdirs.FarmPreviousServerName)
		if data, err := os.ReadFile(previous); err != nil || !bytes.Equal(data, older) {
			t.Errorf("previous server = %q, %v; want the older build kept", data, err)
		}

		// Another build lands under the running server, which holds the lock, as an update would leave it.
		// A rename replaces the running binary, where a write in place fails with text file busy.
		stub := []byte("#!/bin/sh\necho " + strconv.Itoa(farmwire.HandshakeVersion) + "\n")
		staged := filepath.Join(rig.pairing.InstallDir, "staged")
		writeExecutable(t, staged, stub)
		if err := os.Rename(staged, rig.installed()); err != nil {
			t.Fatal(err)
		}
		third, readThird := rig.start(t)
		if code := waitExit(t, third); code != 0 {
			t.Errorf("start script beside a running server = exit %d, stderr %q; want exit 0", code, readThird())
		}
		if data, err := os.ReadFile(rig.installed()); err != nil || !bytes.Equal(data, stub) {
			t.Errorf("installed server = %q, %v; want the stub left in place while a server runs", data, err)
		}
		if data, err := os.ReadFile(previous); err != nil || !bytes.Equal(data, older) {
			t.Errorf("previous server = %q, %v; want the older build still kept", data, err)
		}
		stop(t, started)
	})

	install := rig.pairing.InstallDir
	storedDir := filepath.Join(install, lymdirs.ReleaseDirName)
	previousDir := filepath.Join(install, lymdirs.FarmPreviousReleaseDirName)
	previousServer := filepath.Join(install, lymdirs.FarmPreviousServerName)
	// failingRelease installs and stores a release of that serial, and returns its build id.
	// The release's probe fails, and its refuse mode is the built server's.
	failingRelease := func(t *testing.T, serial uint64) string {
		t.Helper()
		refusing := filepath.Join(install, "refusing-lym")
		writeExecutable(t, refusing, rig.built)
		writeExecutable(t, rig.installed(), []byte("#!/bin/sh\n[ \"$2\" = "+farmwire.RefuseReleaseMode+" ] && exec '"+
			refusing+"' \"$@\"\nexit 1\n"))
		return holdRelease(t, storedDir, serial, rig.installed())
	}

	t.Run("AnInstalledReleaseWhoseProbePrintsAnotherHandshakeVersionStopsAndRecordsNothing", func(t *testing.T) {
		reset(t)
		other := []byte("#!/bin/sh\necho " + strconv.Itoa(farmwire.HandshakeVersion+1) + "\n")
		writeExecutable(t, rig.installed(), other)
		holdRelease(t, storedDir, 1, rig.installed())

		script, read := rig.start(t)

		code, text := waitExit(t, script), read()
		want := "speaks handshake version " + strconv.Itoa(farmwire.HandshakeVersion)
		if code != 1 || !strings.Contains(text, want) {
			t.Errorf("start script = exit %d, stderr %q; want exit 1 naming %q", code, text, want)
		}
		if data, err := os.ReadFile(rig.installed()); err != nil || !bytes.Equal(data, other) {
			t.Errorf("installed server = %q, %v; want it unchanged", data, err)
		}
		if got := releaseSerial(t, storedDir); got != 1 {
			t.Errorf("stored release serial = %d; want 1", got)
		}
		if got := refusedReleases(t, install); len(got) != 0 {
			t.Errorf("refused builds = %v; want none", got)
		}
		requireNoFetch(t, install)
	})

	t.Run("AFarmHoldingAReleaseRunsItsInstalledServerAndFetchesNothing", func(t *testing.T) {
		reset(t)
		// Bytes past the program change the build id and nothing else.
		own := append(slices.Clone(rig.built), "own"...)
		writeExecutable(t, rig.installed(), own)
		holdRelease(t, storedDir, 1, rig.installed())

		started, _ := rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		if data, err := os.ReadFile(rig.installed()); err != nil || !bytes.Equal(data, own) {
			t.Errorf("installed server = %d bytes, %v; want the release's kept", len(data), err)
		}
		requireNoFetch(t, install)
		stop(t, started)
	})

	t.Run("AnInstalledReleaseThatFailsItsProbeStartsThePreviousReleaseAndRecordsTheFailure", func(t *testing.T) {
		reset(t)
		failed := failingRelease(t, 2)
		writeExecutable(t, previousServer, rig.built)
		holdRelease(t, previousDir, 1, previousServer)
		want := []refusedRelease{{Build: failed, Serial: 2}}

		// The second start finds the earlier release stored and installed.
		for range 2 {
			started, _ := rig.start(t)
			farmkit.WaitState(t, rig.paths, connected)

			rig.requireInstalled(t)
			if _, err := os.Stat(previousServer); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat of the previous server = %v; want it put at the installed path", err)
			}
			if got := releaseSerial(t, storedDir); got != 1 {
				t.Errorf("stored release serial = %d; want the previous release's 1", got)
			}
			if got := refusedReleases(t, install); !slices.Equal(got, want) {
				t.Errorf("refused builds = %v; want %v", got, want)
			}
			stop(t, started)
		}
	})

	notTheStoredLym := []struct {
		name string
		// installed is the installed server, nil for none.
		installed []byte
		// previousIsStored says the previous server is the stored release's lym, and not the previous release's.
		previousIsStored bool
	}{
		// A swap cut between its two renames leaves the running release's lym as the previous server alone.
		{"AStartWithNoInstalledServerRunsTheStoredReleasesLymAndRecordsNothing", nil, true},
		{"AStartWithADamagedServerRunsThePreviousReleasesLymAndRecordsNothing", cut, false},
	}
	for _, tt := range notTheStoredLym {
		t.Run(tt.name, func(t *testing.T) {
			reset(t)
			if tt.installed != nil {
				writeExecutable(t, rig.installed(), tt.installed)
			}
			writeExecutable(t, previousServer, rig.built)
			other := filepath.Join(t.TempDir(), "lym")
			writeExecutable(t, other, []byte("another lym"))
			stored, earlier := previousServer, other
			if !tt.previousIsStored {
				stored, earlier = other, previousServer
			}
			holdRelease(t, storedDir, 2, stored)
			holdRelease(t, previousDir, 1, earlier)

			started, _ := rig.start(t)

			farmkit.WaitState(t, rig.paths, connected)
			rig.requireInstalled(t)
			if got := releaseSerial(t, storedDir); got != 2 {
				t.Errorf("stored release serial = %d; want the 2 it held", got)
			}
			if got := refusedReleases(t, install); len(got) != 0 {
				t.Errorf("refused builds = %v; want none", got)
			}
			stop(t, started)
		})
	}

	t.Run("AnInstalledReleaseThatFailsWithNoPreviousIsRecordedAndItsBuildNotFetched", func(t *testing.T) {
		reset(t)
		failed := failingRelease(t, 1)
		pairing := rig.pairing
		pairing.SHA256 = failed
		// The script path derives from the hub and the install directory, so the new script replaces the rig's.
		runInstallProgram(t, pairing)
		t.Cleanup(func() { runInstallProgram(t, rig.pairing) })

		script, read := rig.start(t)

		code, text := waitExit(t, script), read()
		if code != 1 || !strings.Contains(text, "a newer signed deploy on the key-holding machine") {
			t.Errorf("start script = exit %d, stderr %q; want exit 1 naming a newer signed deploy", code, text)
		}
		if got, want := refusedReleases(t, install), []refusedRelease{{Build: failed, Serial: 1}}; !slices.Equal(got, want) {
			t.Errorf("refused builds = %v; want %v", got, want)
		}
		if got := releaseSerial(t, storedDir); got != 0 {
			t.Errorf("stored release serial = %d; want no release", got)
		}
		requireNoFetch(t, install)
	})

	t.Run("ABootstrapAnswerOfAnotherDigestIsDeletedAndNeverExecuted", func(t *testing.T) {
		reset(t)
		marker := filepath.Join(t.TempDir(), "executed")
		writeExecutable(t, rig.kept, []byte("#!/bin/sh\ntouch '"+marker+"'\n"))

		script, read := rig.start(t)

		if code, text := waitExit(t, script), read(); code != 1 || !strings.Contains(text, "no candidate answered") {
			t.Errorf("start script = exit %d, stderr %q; want exit 1 naming that no candidate answered", code, text)
		}
		if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of the marker = %v; want the answer never executed", err)
		}
		entries, err := os.ReadDir(rig.pairing.InstallDir)
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		// The script takes the server's lock before it fetches, which leaves the lock's file.
		if want := []string{lymdirs.FarmServerLockName, rig.pairing.Peer}; err != nil || !slices.Equal(names, want) {
			t.Errorf("install directory = %q, %v; want %q", names, err, want)
		}
	})

	t.Run("AFetchedAnswerThatFailsItsCheckGivesWayToTheNextCandidate", func(t *testing.T) {
		reset(t)
		decoyBinaries := t.TempDir()
		if err := os.WriteFile(filepath.Join(decoyBinaries, rig.pairing.SHA256), []byte("other bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		decoy, _ := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t), func(opts *farmlisten.Options) {
			opts.Binaries = decoyBinaries
		})
		// The script path derives from the hub and the install directory, so the new script replaces the rig's.
		pairing := rig.pairing
		pairing.Candidates = append([]string{decoy.Addr}, pairing.Candidates...)
		runInstallProgram(t, pairing)

		started, _ := rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		rig.requireInstalled(t)
		stop(t, started)
	})

	t.Run("TheSSHStartProgramStartsTheScriptInItsOwnSessionWithItsOutputInALog", func(t *testing.T) {
		t.Parallel()
		// The install program makes a missing install directory for root alone.
		missing := farmwire.Pairing{
			Hub: "hub", Token: strings.Repeat("07", 32), SHA256: strings.Repeat("a", 64),
			HandshakeVersion: farmwire.HandshakeVersion, InstallDir: filepath.Join(t.TempDir(), "missing"),
			Candidates: []string{"127.0.0.1:1"}, Peer: farmkit.Peer, Origin: farmkit.Origin,
		}
		runInstallProgram(t, missing)
		requireMode(t, missing.InstallDir, 0o700)

		pairing := farmwire.Pairing{
			Hub: "hub", Token: strings.Repeat("07", 32), SHA256: strings.Repeat("a", 64),
			HandshakeVersion: farmwire.HandshakeVersion, InstallDir: farmkit.ShortDir(t),
			Candidates: []string{"127.0.0.1:" + strconv.Itoa(freePort(t))}, Peer: farmkit.Peer, Origin: farmkit.Origin,
		}
		stderr, read := captureStderr(t)

		// The program reaches bash on its stdin, as over SSH.
		program := lymbin.StartFarm(t, []string{"bash"}, []byte(renderFarmStartProgram(pairing, 0)), stderr)

		if code := waitExit(t, program); code != 0 {
			t.Fatalf("start program = exit %d, stderr %q; want exit 0", code, read())
		}

		// With no server installed and no candidate answering, the started script stops naming that.
		logPath := farmStartScriptPath(pairing) + lymdirs.FarmStartLogSuffix
		deadline := time.Now().Add(time.Minute)
		for {
			data, err := os.ReadFile(logPath)
			if err == nil && strings.Contains(string(data), "no candidate answered") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("start log %s = %q, %v; want the started script's stop naming that no candidate answered", logPath, data, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// isolatedSSH writes an ssh program that reads an empty config file and reaches no agent.
// It returns the program's path and the environment entry that makes a started process find it as ssh.
// ssh finds the running user's own config through the password database, whatever HOME says.
func isolatedSSH(t *testing.T) (program, pathEntry string) {
	t.Helper()
	installed, err := exec.LookPath(sshProgram)
	if err != nil {
		t.Fatal(err)
	}
	return sshkit.Isolated(t, installed)
}

// answeringSSH writes an ssh program that stands in for a farm machine that trusts this machine's key.
// It answers the package probe with the content of the file answer, and refuses every other connection as unreachable.
// It resolves a destination as isolatedSSH's program does.
// It returns the environment entry that makes a started process find it as ssh.
func answeringSSH(t *testing.T, answer string) (pathEntry string) {
	t.Helper()
	resolver, _ := isolatedSSH(t)
	dir := t.TempDir()
	quote := shell.Posix().Quote
	writeExecutable(t, filepath.Join(dir, sshProgram), []byte("#!/bin/sh\n"+
		"[ \"$1\" = -G ] && exec "+quote(resolver)+" \"$@\"\n"+
		"program=$(cat)\n"+
		"case $program in "+quote(farmPackagesProbeHeader)+"*) exec cat "+quote(answer)+" ;; esac\n"+
		"echo 'ssh: connect to host 127.0.0.1: Connection refused' >&2\n"+
		"exit 255\n"))
	return "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

// sshHome returns the environment entries of a process that pairs over SSH, and the public key its home holds.
// The home directory holds a public key file beside each identity file under `~`.
// Those are the identity files ssh offers at destination under those entries, which keep the operator's ssh config out.
func sshHome(t *testing.T, destination string) (env []string, publicKey string) {
	t.Helper()
	program, pathEntry := isolatedSSH(t)
	printed, err := exec.Command(program, "-G", "--", destination).Output()
	if err != nil {
		t.Fatalf("ssh -G %s: %v", destination, err)
	}
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPwObLPT7jgyH"
	home := t.TempDir()
	for _, file := range parseSSHConfig(string(printed)).identityFiles {
		rest, found := strings.CutPrefix(file, "~/")
		if !found {
			continue
		}
		pub := filepath.Join(home, rest) + ".pub"
		if err := os.MkdirAll(filepath.Dir(pub), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pub, []byte(key+" test\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"HOME=" + home, pathEntry}, key
}

// sshPairing returns the environment entries and the arguments after `lym gate farm pair` that pair h's farm over SSH.
// The destination is a loopback port where nothing listens, so pair's start over SSH finds the farm machine unreachable.
// A start stamp dated a day ahead keeps the hub's gate calls from starting the farm in the background.
func sshPairing(t *testing.T, h *hubforge.Hub) (env, args []string) {
	t.Helper()
	destination := "ssh://lymfarm@127.0.0.1:" + strconv.Itoa(freePort(t))
	env, _ = sshHome(t, destination)
	stamp := filepath.Join(filepath.Dir(farmPaths(h.Location).Lock), lymdirs.FarmStartStampName)
	if err := os.MkdirAll(filepath.Dir(stamp), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stamp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ahead := time.Now().Add(24 * time.Hour)
	if err := os.Chtimes(stamp, ahead, ahead); err != nil {
		t.Fatal(err)
	}
	return env, []string{"--ssh", destination}
}

func TestFarmPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// No farm server answers the pairings, so no run builds anything.
	holdHeavyTree(t, lightTreeUnits)
	// The pairing sends the running lym as the farm server, so the installed copy is both.
	farm := lymbin.InstallFarm(t, lymbin.Build(t))
	lym := farm

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	tmuxkit.KillPushersOnCleanup(t, h.Path)
	prime := h.PrimeWorktree()
	tokenPath := farmTokenPath(h.Location)
	t.Cleanup(func() {
		if _, err := runproc.EndRole(fabriclayout.RunProcDir(h.Location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
			t.Errorf("EndRole() error = %v", err)
		}
	})

	requireRefusal(t, lym, t.TempDir(), "pair", "from a directory inside the hub's worktrees")
	requireRefusal(t, lym, prime, "pair", "lym config gate --set farm.enabled=true")
	setGateKey(t, h, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
	// An empty state directory holds no farm machine record, so a hub that names no farm machine has no destination to take.
	// Other tests' pairings write records into the shared one.
	emptyState := []string{standalonestate.StateHomeEnv + "=" + t.TempDir()}
	unnamedOut, unnamedCode, err := lymbin.RunWithEnv(lym, prime, emptyState, time.Minute, "gate", "farm", "pair")
	if err != nil {
		t.Fatal(err)
	}
	// The envelope escapes the angle brackets of the destination's placeholder, so the text before it is matched.
	unnamed := "gate.farm.ssh is empty, and no farm machine this machine is paired with records its SSH destination; " +
		"way forward: run `lym gate farm pair --ssh ssh://lymfarm@"
	if unnamedCode == 0 || !strings.Contains(unnamedOut, unnamed) {
		t.Errorf("gate farm pair with no destination = exit %d, %s; want a refusal naming %q", unnamedCode, unnamedOut, unnamed)
	}
	// A destination that logs in as root is refused before pair writes anything, whatever the operator's ssh config says.
	_, rootPathEntry := isolatedSSH(t)
	rootOut, rootCode, rootErr := lymbin.RunWithEnv(lym, prime, []string{rootPathEntry}, time.Minute, "gate", "farm", "pair", "--ssh", "ssh://root@127.0.0.1:1")
	if rootErr != nil {
		t.Fatal(rootErr)
	}
	if rootCode == 0 || !strings.Contains(rootOut, "logs in as \\\"root\\\", and the farm's server runs as the farm user lymfarm, never as root") {
		t.Errorf("gate farm pair --ssh ssh://root@... = exit %d, %s; want a refusal that the farm's server never runs as root", rootCode, rootOut)
	}
	if _, err := os.Stat(tokenPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the token after a refusal = %v; want no token file", err)
	}
	// Nothing answers on the destination's port, so each pair's start over SSH finds the farm machine unreachable.
	sshPort := strconv.Itoa(freePort(t))
	destination := "ssh://lymfarm@127.0.0.1:" + sshPort
	env, publicKey := sshHome(t, destination)
	// The hub's peer is the farm machine at destination, which this machine's own record approves.
	stateHome := t.TempDir()
	writeSenderRecord(t, stateHome, peerengine.Peer{Name: "farm-peer", SSH: destination, Mode: peerengine.ModeFarmUser})
	stateEntry := standalonestate.StateHomeEnv + "=" + stateHome
	env = append(env, stateEntry)

	// pair runs the verb and waits for a live listener on the address it leaves written.
	// It returns that address, the listener's record and the verb's output.
	pair := func() (string, farmlisten.State, string) {
		out, code, err := lymbin.RunWithEnv(lym, prime, env, time.Minute, "gate", "farm", "pair", "--ssh", destination)
		if err != nil || code != 0 {
			t.Fatalf("gate farm pair = exit %d, %v, %s", code, err, out)
		}
		cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location))
		if err != nil {
			t.Fatal(err)
		}
		var listen string
		for line := range strings.Lines(out) {
			var envelope struct {
				Listen string `json:"listen"`
			}
			if json.Unmarshal([]byte(line), &envelope) == nil && envelope.Listen != "" {
				listen = envelope.Listen
			}
		}
		if listen != cfg.Farm.Listen {
			t.Errorf("gate farm pair answered listen %q; the config holds %q", listen, cfg.Farm.Listen)
		}
		waitFarmStatus(t, lym, prime, func(s farmStatusDoc) bool { return s.Live && s.Address == cfg.Farm.Listen })
		record, _, err := farmlisten.ReadState(farmPaths(h.Location))
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Farm.Listen, record, out
	}

	address, first, printed := pair()
	if host, _, err := net.SplitHostPort(address); err != nil || host != "0.0.0.0" {
		t.Errorf("written address = %q; want 0.0.0.0 with a port", address)
	}
	machineFile, _ := configengine.LayerFile(fabricengine.ConfigDirs(h.Location), gateslot.ConfigSpec(), configengine.LayerMachine)
	if data, err := os.ReadFile(machineFile); err != nil || !strings.Contains(string(data), address) {
		t.Errorf("machine file = %q, %v; want it to hold %s", data, err, address)
	}
	requireMode(t, tokenPath, 0o600)
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := gaterun.FileSHA256(farm)
	if err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(filepath.Dir(tokenPath), lymdirs.FarmServerBinDirName, digest)
	if keptDigest, err := gaterun.FileSHA256(kept); err != nil || keptDigest != digest {
		t.Errorf("kept farm server %s = %q, %v; want digest %s", kept, keptDigest, err, digest)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != destination {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want %s", cfg.Farm.SSH, err, destination)
	}
	setupScript := filepath.Join(stateHome, "lym", lymdirs.FarmMachinesDirName, "127.0.0.1-"+sshPort, lymdirs.FarmSetupScriptName)
	script, err := os.ReadFile(setupScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), publicKey+" lymfarm") || !strings.Contains(string(script), `'Port `+sshPort+`\n`) || strings.Contains(string(script), string(token)) {
		t.Errorf("setup script = %q; want the public key and the SSH port, and no farm token", script)
	}
	if !strings.Contains(printed, "Run "+setupScript+" on the farm machine") ||
		!strings.Contains(printed, "the farm machine does not answer over SSH at "+destination) {
		t.Errorf("gate farm pair printed %q; want the setup script named and the farm machine found unreachable", printed)
	}

	again, second, _ := pair()
	secondToken, err := os.ReadFile(tokenPath)
	if err != nil || !bytes.Equal(secondToken, token) {
		t.Errorf("token after a second pair = %q, %v; want it unchanged", secondToken, err)
	}
	if again != address || second.PID != first.PID {
		t.Errorf("second pair: address %s pid %d; want %s pid %d", again, second.PID, address, first.PID)
	}

	moved := "0.0.0.0:" + strconv.Itoa(freePort(t))
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmListenKey, moved)
	third, listener, _ := pair()
	if third != moved || listener.PID == first.PID {
		t.Errorf("third pair: address %s pid %d; want %s and a new listener", third, listener.PID, moved)
	}
	if proc.IsRunning(first.PID) {
		t.Errorf("the listener on %s, pid %d, still runs", address, first.PID)
	}

	// A new token on the same address needs a new listener.
	if err := os.Remove(tokenPath); err != nil {
		t.Fatal(err)
	}
	fourth, renewed, _ := pair()
	if fourth != moved || renewed.PID == listener.PID {
		t.Errorf("pair after the token was removed: address %s pid %d; want %s and a new listener", fourth, renewed.PID, moved)
	}

	// A farm machine that answers over SSH already trusts this machine's key.
	// pair then asks for the script only for a lacking package.
	answer := filepath.Join(t.TempDir(), "answer")
	if err := os.WriteFile(answer, []byte("git installed\ntmux not-installed\ngcc installed\njq installed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env = []string{env[0], answeringSSH(t, answer), stateEntry}
	if _, _, lacking := pair(); !strings.Contains(lacking, "already trusts this machine's key, but lacks tmux") || !strings.Contains(lacking, "run "+setupScript+" on it once more") {
		t.Errorf("gate farm pair with tmux lacking printed %q; want the lacking tmux and the setup script named", lacking)
	}
	// The hub's gate calls warn of the lacking package until a pairing finds it held.
	notice := farmLackingPath(h.Location)
	if warning := farmLackingWarning(notice, destination); !strings.Contains(warning, "lacks tmux,") || !strings.Contains(warning, "run "+setupScript+" on it once more") {
		t.Errorf("farmLackingWarning() after a pairing with tmux lacking = %q; want the lacking tmux and the setup script named", warning)
	}
	if err := os.WriteFile(answer, []byte("git installed\ntmux installed\ngcc installed\njq installed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, held := pair(); !strings.Contains(held, "holds this hub's packages, so this hub needs no setup step there") {
		t.Errorf("gate farm pair with every package held printed %q; want no setup step asked for", held)
	}
	if warning := farmLackingWarning(notice, destination); warning != "" {
		t.Errorf("farmLackingWarning() after a pairing with every package held = %q; want \"\"", warning)
	}

	// A hub that names no farm machine and no peer takes the farm machine this machine is paired with.
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmSSHKey, "")
	if out, code, err := lymbin.RunWithEnv(lym, prime, env, time.Minute, "gate", "farm", "pair"); err != nil || code != 0 {
		t.Errorf("gate farm pair of a hub naming no farm machine = exit %d, %v, %s; want it paired", code, err, out)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != destination {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want the paired machine's %s", cfg.Farm.SSH, err, destination)
	}

	// A hub that lists only a peer no record approves is not paired with the farm machine this machine is paired with.
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmSSHKey, "")
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmPeersKey, "[rig-absent]")
	out, code, err := lymbin.RunWithEnv(lym, prime, env, time.Minute, "gate", "farm", "pair")
	if err != nil || code == 0 || !strings.Contains(out, "approves no peer of") {
		t.Errorf("gate farm pair with only an unapproved peer listed = exit %d, %v, %s; want a refusal naming that", code, err, out)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != "" {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want it left empty", cfg.Farm.SSH, err)
	}

	// An --ssh destination other than the chosen peer's is the one pair writes, and no server is started.
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmPeersKey, "[farm-peer]")
	other := "ssh://lymfarm@127.0.0.1:" + strconv.Itoa(freePort(t))
	out, code, err = lymbin.RunWithEnv(lym, prime, env, time.Minute, "gate", "farm", "pair", "--ssh", other)
	if err != nil || code != 0 || !strings.Contains(out, "while the hub's chosen peer is farm-peer") {
		t.Errorf("gate farm pair --ssh of another machine = exit %d, %v, %s; want no start, naming the chosen peer", code, err, out)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != other {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want %s", cfg.Farm.SSH, err, other)
	}
}
