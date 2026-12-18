// farm_integration_linux_test.go runs `lym gate farm listen` against real farm servers and hostile clients.

package gatecli

import (
	"bytes"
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
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

// farmStatusDoc is the farm object of `lym gate status`.
type farmStatusDoc struct {
	Address   string `json:"address"`
	Live      bool   `json:"live"`
	BindCause string `json:"bind_cause"`
	Farms     []struct {
		Machine string `json:"machine"`
		Slots   int    `json:"slots"`
		BuildID string `json:"build_id"`
	} `json:"farms"`
	Up      bool   `json:"up"`
	Reason  string `json:"reason"`
	Slots   int    `json:"slots"`
	Holders []struct {
		Host            string `json:"host"`
		Worktree        string `json:"worktree"`
		Tier            string `json:"tier"`
		Started         string `json:"started"`
		ExpectedSeconds int    `json:"expected_seconds"`
	} `json:"holders"`
	Queue   int `json:"queue"`
	Refused *struct {
		Machine    string `json:"machine"`
		At         string `json:"at"`
		WayForward string `json:"way_forward"`
	} `json:"refused"`
}

// setGateKey writes one gate.yaml key of the hub into layer.
func setGateKey(t *testing.T, h *hubforge.Hub, layer configengine.Layer, key, value string) {
	t.Helper()
	if _, err := configengine.Set(fabricengine.ConfigDirs(h.Location), gateslot.ConfigSpec(), layer, []yamlengine.KV{{Key: key, Value: value}}); err != nil {
		t.Fatal(err)
	}
}

// requireRefusal runs the `lym gate farm <leaf>` of bin in dir and checks that it refuses naming want.
func requireRefusal(t *testing.T, bin, dir, leaf, want string) {
	t.Helper()
	out, code, err := lymbin.Run(bin, dir, time.Minute, "gate", "farm", leaf)
	if err != nil {
		t.Fatal(err)
	}
	if code == 0 || !strings.Contains(out, want) {
		t.Errorf("gate farm %s in %s = exit %d, %s; want a refusal naming %q", leaf, dir, code, out, want)
	}
}

// farmStatusBound is how long a test waits for the listener's record or status to show what it waits for.
const farmStatusBound = 30 * time.Second

// waitFarmStatus runs `lym gate status` in dir until its farm object satisfies holds, and returns it.
// It runs the status again on each change to the state record or socket at paths, and once a second without one.
func waitFarmStatus(t *testing.T, bin, dir string, paths farmlisten.Paths, holds func(farmStatusDoc) bool) farmStatusDoc {
	t.Helper()
	var last string
	var status farmStatusDoc
	satisfied := func() bool {
		out, code, err := lymbin.Run(bin, dir, time.Minute, "gate", "status")
		if err != nil || code != 0 {
			t.Fatalf("gate status = exit %d, %v, %s", code, err, out)
		}
		last = out
		for line := range strings.Lines(out) {
			var envelope struct {
				Farm *farmStatusDoc `json:"farm"`
			}
			if json.Unmarshal([]byte(line), &envelope) == nil && envelope.Farm != nil {
				status = *envelope.Farm
				return holds(status)
			}
		}
		t.Logf("gate status output with no farm object: %s", last)
		return false
	}
	names := []string{filepath.Base(paths.State), filepath.Base(paths.Socket)}
	if !awaitChange(filepath.Dir(paths.State), names, farmStatusBound, satisfied) {
		t.Fatalf("timed out waiting for gate status to show what the test waits for; last output: %s", last)
	}
	return status
}

// freePort returns a port nothing listens on.
func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// captureStderr returns a file a started process's stderr goes to, and a reader of what it holds so far.
func captureStderr(t *testing.T) (*os.File, func() string) {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file, func() string {
		data, err := os.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

// endProcess sends cmd the signal and waits for it to exit.
func endProcess(t *testing.T, cmd *exec.Cmd, signal syscall.Signal) {
	t.Helper()
	if cmd.ProcessState != nil {
		return
	}
	if err := cmd.Process.Signal(signal); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("signal %d: %v", cmd.Process.Pid, err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Errorf("process %d did not exit", cmd.Process.Pid)
		_ = cmd.Process.Kill()
		<-done
	}
}

// reflectingClient sends the listener at address a challenge of its own and answers with the listener's own proof.
// The listener sends its challenge only once a peer's opening bytes have told it from a bootstrap request.
// It returns the error of the read that follows them.
func reflectingClient(t *testing.T, address string) error {
	t.Helper()
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(make([]byte, farmwire.ChallengeBytes)); err != nil {
		t.Fatalf("write to the listener: %v", err)
	}
	if _, err := io.ReadFull(conn, make([]byte, farmwire.ChallengeBytes)); err != nil {
		t.Fatalf("read the listener's challenge: %v", err)
	}
	// The proof is as long as a challenge.
	proof := make([]byte, farmwire.ChallengeBytes)
	if _, err := io.ReadFull(conn, proof); err != nil {
		t.Fatalf("read the listener's proof: %v", err)
	}
	if _, err := conn.Write(proof); err != nil {
		t.Fatalf("write to the listener: %v", err)
	}
	n, err := conn.Read(make([]byte, 1))
	if n != 0 {
		t.Errorf("the listener sent a frame to a client that reflected its proof")
	}
	return err
}

// flipConn is a net.Conn that, once armed, flips one byte of the next thing written to it.
type flipConn struct {
	net.Conn
	armed atomic.Bool
}

// Write implements net.Conn.
func (c *flipConn) Write(p []byte) (int, error) {
	if c.armed.CompareAndSwap(true, false) {
		p = bytes.Clone(p)
		p[len(p)-1] ^= 1
	}
	return c.Conn.Write(p)
}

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
