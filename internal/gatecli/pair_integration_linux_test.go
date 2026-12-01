// pair_integration_linux_test.go runs the rendered install program, the start script and `lym gate farm pair`.

package gatecli

import (
	"bytes"
	"context"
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

// listenOnFreePort runs a farm listener on a loopback port until the test ends, and returns its address and files.
// A port picked as free can be taken before the listener binds it, so a failed bind picks another.
func listenOnFreePort(t *testing.T, token []byte) (string, farmlisten.Paths) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	for range 5 {
		address := "127.0.0.1:" + strconv.Itoa(freePort(t))
		paths := farmlisten.NewPaths(t.TempDir())
		listened := make(chan error, 1)
		go func() {
			listened <- farmlisten.Run(ctx, farmlisten.Options{
				Addr: address, Token: token, Paths: paths,
				Candidates: func() []string { return []string{address} },
				Register:   func() error { return nil },
				Timing:     farmwire.DefaultTiming(),
			})
		}()
		var record farmlisten.State
		eventually(t, "the listener binds or fails to", func() bool {
			read, found, err := farmlisten.ReadState(paths)
			if err != nil {
				t.Fatal(err)
			}
			record = read
			return found
		})
		if record.BindCause != "" {
			t.Logf("Run() error = %v; picking another port", <-listened)
			continue
		}
		t.Cleanup(func() {
			cancel()
			if err := <-listened; err != nil {
				t.Errorf("Run() error = %v", err)
			}
		})
		return address, paths
	}
	t.Fatal("no port picked as free stayed free until the listener bound it")
	return "", farmlisten.Paths{}
}

func TestStartScriptInstallsAndStartsTheServer(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	binary := lymbin.InstallFarm(t, lymbin.BuildFarm(t))
	installDir := filepath.Dir(binary)
	token := bytes.Repeat([]byte{7}, 32)
	address, paths := listenOnFreePort(t, token)
	held := func(farms int) func() bool {
		return func() bool {
			record, found, err := farmlisten.ReadState(paths)
			if err != nil {
				t.Fatal(err)
			}
			return found && len(record.Farms) == farms
		}
	}
	pairing := farmwire.Pairing{
		Hub: "hub", Token: hex.EncodeToString(token), SHA256: strings.Repeat("a", 64),
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: installDir, Candidates: []string{address},
	}

	runInstallProgram(t, pairing)

	script := filepath.Join(installDir, lymdirs.FarmStartScriptPrefix+pairing.Hub)
	requireMode(t, script, 0o700)
	data, err := os.ReadFile(script)
	if err != nil || bytes.ContainsRune(data, '\r') {
		t.Errorf("start script = %q, %v; want no carriage return", data, err)
	}
	if _, err := os.Stat(filepath.Join(installDir, lymdirs.FarmServerPidName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the pid file = %v; want no server started by the install program", err)
	}

	stderr, read := captureStderr(t)
	server := lymbin.StartFarm(t, []string{"bash", script}, nil, stderr)
	eventually(t, "the started server reaches the listener", held(1))
	cmdline, err := os.ReadFile("/proc/" + strconv.Itoa(server.Process.Pid) + "/cmdline")
	if err != nil {
		t.Fatalf("read the command line: %v; stderr %s", err, read())
	}
	if !strings.Contains(string(cmdline), "serve") || strings.Contains(string(cmdline), pairing.Token) {
		t.Errorf("server command line = %q; want the serve mode and no token", cmdline)
	}

	pairing.InstallDir = filepath.Join(t.TempDir(), "missing")
	runInstallProgram(t, pairing)
	requireMode(t, pairing.InstallDir, 0o700)
}

func TestFarmPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	built, err := os.ReadFile(lymbin.Build(t))
	if err != nil {
		t.Fatal(err)
	}
	installLym := func(dir string) string {
		path := filepath.Join(dir, "lym")
		if err := os.WriteFile(path, built, 0o755); err != nil {
			t.Fatal(err)
		}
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
