// farm_integration_linux_test.go runs `lym gate farm listen` against real farm servers and hostile clients.

package gatecli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

// TestFarmListenAuthenticatesTheFarm serves one listener and has it hold the farm that proves the hub's token.
// Before it, the listen verb refuses outside a hub, with the farm off and with no listen address.
// It also refuses with no token, with a truncated token and with a non-hex token.
// It shuts out a farm of another token, a client that reflects its own proof and a frame with a flipped byte.
// No side's output names a token.
// A held port then refuses the listener and shows its cause.
func TestFarmListenAuthenticatesTheFarm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	holdHeavyTree(t, lightTreeUnits)
	lym := lymbin.Build(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	testmain.KillPushersOnCleanup(t, h.Path)
	prime := h.PrimeWorktree()

	requireRefusal(t, lym, t.TempDir(), "listen", "from a directory inside the hub's worktrees")
	requireRefusal(t, lym, prime, "listen", "lym config gate --set farm.enabled=true")
	setGateKey(t, h, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
	requireRefusal(t, lym, prime, "listen", "lym gate farm pair")

	port := freePort(t)
	written := "0.0.0.0:" + strconv.Itoa(port)
	loopback := "127.0.0.1:" + strconv.Itoa(port)
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmListenKey, written)
	requireRefusal(t, lym, prime, "listen", "lym gate farm pair")

	token := strings.Repeat("11", 32)
	wrongToken := strings.Repeat("22", 32)
	tokenPath := farmTokenPath(h.Location)
	if err := os.MkdirAll(filepath.Dir(tokenPath), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, corrupt := range []string{"11", strings.Repeat("zz", 32)} {
		if err := os.WriteFile(tokenPath, []byte(corrupt), 0o600); err != nil {
			t.Fatal(err)
		}
		requireRefusal(t, lym, prime, "listen", "holds no farm token; way forward: remove that file")
	}
	if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	startListen := func() (*exec.Cmd, func() string) {
		stderr, read := captureStderr(t)
		cmd := execkit.Command(lym, "gate", "farm", "listen", "--candidate", loopback)
		cmd.Dir = prime
		cmd.Stderr = stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { endProcess(t, cmd, syscall.SIGKILL) })
		return cmd, read
	}
	startServer := func(value string) (*exec.Cmd, string, func() string) {
		binary := lymbin.InstallFarm(t, lym)
		key, err := hex.DecodeString(value)
		if err != nil {
			t.Fatal(err)
		}
		pairing := farmkit.Pairing(t, key, filepath.Dir(binary), loopback)
		stderr, read := captureStderr(t)
		root := t.TempDir()
		argv := slices.Concat(
			[]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", root, "-test-backoff", farmTestWait},
			sharedFarmFlags(t, false), farmkit.ProbeFlags(t),
		)
		server := lymbin.StartFarm(t, argv, pairing, stderr)
		// The tmpfs of the RAM root is mounted in the server's mount namespace alone, which its root link reaches.
		// Once the root is ready the server logs there, and the file is absent until then.
		logPath := filepath.Join("/proc", strconv.Itoa(server.Process.Pid), "root", root, "ram", lymdirs.FarmLogName)
		readStderrAndLog := func() string {
			logged, _ := os.ReadFile(logPath)
			return read() + string(logged)
		}
		return server, binary, readStderrAndLog
	}
	requireNamesProofWithoutTokens := func(who string, read func() string, want string) {
		t.Helper()
		eventually(t, who+" names the failed proof", func() bool { return strings.Contains(read(), want) })
		for _, secret := range []string{token, wrongToken} {
			if strings.Contains(read(), secret) {
				t.Errorf("%s stderr holds a token: %s", who, read())
			}
		}
	}

	listener, listenerStderr := startListen()
	_, binary, _ := startServer(token)

	paths := farmPaths(h.Location)
	status := waitFarmStatus(t, lym, prime, paths, func(s farmStatusDoc) bool { return len(s.Farms) == 1 })
	machine, err := machinename.Name()
	if err != nil {
		t.Fatal(err)
	}
	buildID, err := gaterun.FileSHA256(binary)
	if err != nil {
		t.Fatal(err)
	}
	if got := status.Farms[0]; got.Machine != machine || got.Slots < 1 || got.BuildID != buildID {
		t.Errorf("farm = %+v; want machine %q, at least one slot and build id %s", got, machine, buildID)
	}
	if !status.Live || status.Address != written {
		t.Errorf("farm status = %+v; want a live listener on %s", status, written)
	}

	wrong, _, wrongStderr := startServer(wrongToken)
	requireNamesProofWithoutTokens("the wrong server", wrongStderr, "proof")
	requireNamesProofWithoutTokens("the listener", listenerStderr, "failed the proof")
	if got := waitFarmStatus(t, lym, prime, paths, func(farmStatusDoc) bool { return true }); len(got.Farms) != 1 {
		t.Errorf("farms after a wrong token = %+v; want the first farm alone", got.Farms)
	}
	endProcess(t, wrong, syscall.SIGKILL)

	if err := reflectingClient(t, loopback); !errors.Is(err, io.EOF) {
		t.Errorf("reflectingClient() = %v; want end of stream", err)
	}

	raw, err := net.Dial("tcp", loopback)
	if err != nil {
		t.Fatal(err)
	}
	flipping := &flipConn{Conn: raw}
	key, err := hex.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := farmwire.Handshake(context.Background(), flipping, farmwire.RoleFarm, key, rand.Reader, farmwire.DefaultTiming())
	if err != nil {
		t.Fatalf("Handshake() error = %v", err)
	}
	defer conn.Close()
	flipping.armed.Store(true)
	hello, err := json.Marshal(farmwire.Hello{Machine: "flipped", Slots: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Send(farmwire.Frame{Type: farmwire.FrameHello, Body: hello}); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if frame, err := farmkit.Receive(t, conn); err == nil {
		t.Errorf("Receive() after a flipped byte = %+v, %v; want a closed connection", frame, err)
	}

	endProcess(t, listener, syscall.SIGTERM)
	holder, err := net.Listen("tcp", written)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	requireRefusal(t, lym, prime, "listen", written)
	got := waitFarmStatus(t, lym, prime, paths, func(s farmStatusDoc) bool { return s.BindCause != "" })
	if got.Live || !strings.Contains(got.BindCause, written) || !strings.Contains(got.BindCause, "lym gate farm pair") {
		t.Errorf("farm status = %+v; want no live listener and a cause naming %s and lym gate farm pair", got, written)
	}
}
