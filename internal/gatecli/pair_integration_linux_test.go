// pair_integration_linux_test.go runs the rendered install program, the start script and `lym gate farm pair`.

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
	"path"
	"path/filepath"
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
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runInstallProgram pipes the install program of pairing into bash with a carriage return on every line.
func runInstallProgram(t *testing.T, pairing farmwire.Pairing) {
	t.Helper()
	cmd := exec.Command("bash")
	cmd.Stdin = strings.NewReader(strings.ReplaceAll(renderInstallProgram(pairing), "\n", "\r\n"))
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
// It holds the heavy-tree units of a farm server for t, since every start of the script runs one.
func newStartScriptRig(t *testing.T) startScriptRig {
	t.Helper()
	holdHeavyTree(t, farmTreeUnits)
	built, err := os.ReadFile(lymbin.BuildFarm(t))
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
	}
	runInstallProgram(t, pairing)
	script := filepath.Join(pairing.InstallDir, lymdirs.FarmStartScriptPrefix+pairing.Hub)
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
	return filepath.Join(r.pairing.InstallDir, selfexec.FarmBinaryName)
}

// requireInstalled checks that the installed server is the built one and no fetched file is left beside it.
func (r startScriptRig) requireInstalled(t *testing.T) {
	t.Helper()
	if data, err := os.ReadFile(r.installed()); err != nil || !bytes.Equal(data, r.built) {
		t.Errorf("installed server = %d bytes, %v; want the %d bytes of the built one", len(data), err, len(r.built))
	}
	if fetched, _ := filepath.Glob(filepath.Join(r.pairing.InstallDir, lymdirs.FarmFetchPrefix+"*")); len(fetched) != 0 {
		t.Errorf("files left of a fetch = %q; want none", fetched)
	}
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

	t.Run("AStartWithNoServerFetchesAndStartsItAndALaterStartReusesIt", func(t *testing.T) {
		t.Parallel()
		rig := newStartScriptRig(t)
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

		// The server leads its session, so its group takes every process it started.
		_ = syscall.Kill(-first.Process.Pid, syscall.SIGKILL)
		_ = first.Wait()
		farmkit.WaitState(t, rig.paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })
		// With no binary to answer the bootstrap request, only the installed server can connect.
		if err := os.Remove(rig.kept); err != nil {
			t.Fatal(err)
		}
		_, readAgain := rig.start(t)
		farmkit.WaitState(t, rig.paths, connected)
		if text := readAgain(); strings.Contains(text, "no candidate answered") {
			t.Errorf("second start stderr = %q; want the installed server started", text)
		}
	})

	t.Run("AnInstalledServerThatFailsItsProbeOnTheBinaryIsFetchedAgain", func(t *testing.T) {
		t.Parallel()
		rig := newStartScriptRig(t)
		// A cut copy of the server fails to start at all, as a crashed binary does.
		writeExecutable(t, rig.installed(), rig.built[:len(rig.built)/2])

		rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		rig.requireInstalled(t)
	})

	t.Run("AnInstalledServerThatFailsItsProbeStartsTheKeptPreviousOne", func(t *testing.T) {
		t.Parallel()
		rig := newStartScriptRig(t)
		writeExecutable(t, rig.installed(), rig.built[:len(rig.built)/2])
		writeExecutable(t, filepath.Join(rig.pairing.InstallDir, lymdirs.FarmPreviousServerName), rig.built)
		// With no binary to answer the bootstrap request, only the kept previous server can connect.
		if err := os.Remove(rig.kept); err != nil {
			t.Fatal(err)
		}

		_, read := rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		if text := read(); strings.Contains(text, "no candidate answered") {
			t.Errorf("start stderr = %q; want the kept previous server started with no fetch", text)
		}
	})

	t.Run("AnInstalledServerWhoseProbePrintsAnotherHandshakeVersionIsFetchedAgain", func(t *testing.T) {
		t.Parallel()
		rig := newStartScriptRig(t)
		// The probe passes, but names a version the pairing does not.
		writeExecutable(t, rig.installed(), []byte("#!/bin/sh\necho "+strconv.Itoa(farmwire.HandshakeVersion+1)+"\n"))

		rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		rig.requireInstalled(t)
	})

	t.Run("AFetchedAnswerThatFailsItsCheckGivesWayToTheNextCandidate", func(t *testing.T) {
		t.Parallel()
		rig := newStartScriptRig(t)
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

		rig.start(t)

		farmkit.WaitState(t, rig.paths, connected)
		rig.requireInstalled(t)
	})

	t.Run("AnInstalledServerThatFailsItsProbeOnTheMachineStopsTheScriptWithNoFetch", func(t *testing.T) {
		t.Parallel()
		rig := newStartScriptRig(t)
		writeExecutable(t, rig.installed(), rig.built)
		// A fetch would now end in a refusal of its own, which the stderr would name.
		if err := os.Remove(rig.kept); err != nil {
			t.Fatal(err)
		}

		script, read := rig.start(t, "-test-swaps", farmkit.Probes(t).NeveSwaps)

		code := waitExit(t, script)
		text := read()
		if code != farmwire.ProbeMachineExit || !strings.Contains(text, "lists the swap /swapfile") ||
			!strings.Contains(text, "failed a start probe of "+rig.installed()) || strings.Contains(text, "no candidate answered") {
			t.Errorf("start script = exit %d, stderr %q; want exit %d naming the swap and the installed server, and no fetch",
				code, text, farmwire.ProbeMachineExit)
		}
	})

	t.Run("ABootstrapAnswerOfAnotherDigestIsDeletedAndNeverExecuted", func(t *testing.T) {
		t.Parallel()
		rig := newStartScriptRig(t)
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
		if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(rig.script) {
			t.Errorf("install directory = %v, %v; want the start script alone", entries, err)
		}
	})

	t.Run("TheInstallProgramCreatesAMissingInstallDirectoryForRootAlone", func(t *testing.T) {
		t.Parallel()
		pairing := farmwire.Pairing{
			Hub: "hub", Token: strings.Repeat("07", 32), SHA256: strings.Repeat("a", 64),
			HandshakeVersion: farmwire.HandshakeVersion, InstallDir: filepath.Join(t.TempDir(), "missing"),
			Candidates: []string{"127.0.0.1:1"},
		}

		runInstallProgram(t, pairing)

		requireMode(t, pairing.InstallDir, 0o700)
	})
}

func TestFarmPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	holdHeavyTree(t, gateTreeUnits)
	installLym := func(dir string) string {
		path := filepath.Join(dir, "lym")
		lymbin.CopyExecutable(t, lymbin.Build(t), path)
		return path
	}
	farm := lymbin.InstallFarm(t, lymbin.BuildFarm(t))
	lym := installLym(filepath.Dir(farm))
	lymAlone := installLym(t.TempDir())

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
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
	requireRefusal(t, lymAlone, prime, "pair", "go run ./tools/deploy")
	if _, err := os.Stat(tokenPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the token after a refusal = %v; want no token file", err)
	}

	// pair runs the verb and waits for a live listener on the address it leaves written.
	// It returns that address, the listener's record and the verb's output.
	pair := func() (string, farmlisten.State, string) {
		out, code, err := lymbin.Run(lym, prime, time.Minute, "gate", "farm", "pair")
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
	shortname, found := fabricengine.ReadShortname(fabricengine.ConfigDirs(h.Location).Board)
	if !found {
		t.Fatal("the hub has no short name")
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	// The command alone is searched, since the verb's envelope also holds the digest and the port.
	_, rest, opened := strings.Cut(printed, runningFarmNote+"\n\n")
	command, _, closed := strings.Cut(rest, "\n\n")
	if !opened || !closed {
		t.Fatalf("gate farm pair printed %q; want the note and then the command", printed)
	}
	for _, want := range []string{
		string(token), digest, ":" + port + `"`,
		"bash " + path.Join(lymdirs.FarmInstallDir, lymdirs.FarmStartScriptPrefix+shortname),
	} {
		if !strings.Contains(command, want) {
			t.Errorf("printed command = %q; want it to hold %q", command, want)
		}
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
}
