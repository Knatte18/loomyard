// farm_integration_linux_test.go holds Linux integration tests of the farm listener, run against real farm servers and hostile clients.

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
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

func TestFarmListenAuthenticatesTheFarm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	holdHeavyTree(t, lightTreeUnits)
	lym := lymbin.Build(t)
	// The listener binds unix sockets below the hub, so the hub's path stays short.
	h := newShortHub(t)
	prime := h.PrimeWorktree()

	requireRefusal(t, lym, t.TempDir(), "listen", "from a directory inside the hub's worktrees")
	requireRefusal(t, lym, prime, "listen", "lym config gate --set farm.enabled=true")
	setGateKey(t, h, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")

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
	stateHome := t.TempDir()
	peersDir := filepath.Join(stateHome, "lym", netdirs.PeersDirName)
	if err := os.MkdirAll(peersDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// startListen starts the farm listener in the hub's prime worktree, with its user state under stateHome.
	// It returns the process and a reader of its stderr.
	// The process is ended when the test ends.
	startListen := func() (*exec.Cmd, func() string) {
		stderr, read := captureStderr(t)
		cmd := execkit.Command(lym, "gate", "farm", "listen")
		cmd.Dir = prime
		cmd.Env = append(os.Environ(), standalonestate.StateHomeEnv+"="+stateHome)
		cmd.Stderr = stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { endProcess(t, cmd, syscall.SIGKILL) })
		return cmd, read
	}
	// startServer starts a farm server that holds the token, given as hex in value.
	// It returns the server process, the path of its binary and a reader of its stderr and log.
	startServer := func(value string) (*exec.Cmd, string, func() string) {
		binary := lymbin.InstallFarm(t, lym)
		key, err := hex.DecodeString(value)
		if err != nil {
			t.Fatal(err)
		}
		stderr, read := captureStderr(t)
		root := newFarmTestRoot(t)
		argv := slices.Concat(
			[]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", root},
			sharedFarmFlags(t, false, false), farmkit.ProbeFlags(t),
		)
		server := lymbin.StartFarm(t, argv, stderr)
		farmkit.Carry(t, farmPaths(h.Location).Farms, lymbin.FarmServerAt(farmkit.StatusDir(root)), farmkit.Pairing(key))
		// The tmpfs of the RAM root is mounted in the server's mount namespace alone, which its root link reaches.
		// Once the root is ready the server logs there;
		// a read of the log before then comes back empty.
		logPath := filepath.Join("/proc", strconv.Itoa(server.Process.Pid), "root", root, "ram", lymdirs.FarmLogName)
		// readStderrAndLog returns the server's stderr followed by its log, as they stand so far.
		readStderrAndLog := func() string {
			logged, _ := os.ReadFile(logPath)
			return read() + string(logged)
		}
		return server, binary, readStderrAndLog
	}
	// requireNamesProofWithoutTokens checks that the output from read comes to contain want and holds neither token.
	// who names the process the output comes from.
	requireNamesProofWithoutTokens := func(who string, read func() string, want string) {
		t.Helper()
		pollkit.WaitFor(t, eventualBound, eventualInterval, who+" names the failed proof", func() bool { return strings.Contains(read(), want) })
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
	if !status.Live {
		t.Errorf("farm status = %+v; want a live listener", status)
	}
	pollkit.WaitFor(t, eventualBound, eventualInterval, "the listener signals the peer service", func() bool {
		_, err := os.Stat(filepath.Join(peersDir, netdirs.PeerFarmSignalName))
		return err == nil
	})

	wrong, _, wrongStderr := startServer(wrongToken)
	requireNamesProofWithoutTokens("the wrong server", wrongStderr, "proof")
	requireNamesProofWithoutTokens("the listener", listenerStderr, "failed the proof")
	if got := waitFarmStatus(t, lym, prime, paths, func(farmStatusDoc) bool { return true }); len(got.Farms) != 1 {
		t.Errorf("farms after a wrong token = %+v; want the first farm alone", got.Farms)
	}
	endProcess(t, wrong, syscall.SIGKILL)

	if err := reflectingClient(t, paths.Farms); !errors.Is(err, io.EOF) {
		t.Errorf("reflectingClient() = %v; want end of stream", err)
	}

	raw, err := net.Dial("unix", string(paths.Farms))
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
	// A directory that is not empty stands where the farm socket goes, so no listener can listen there.
	if err := os.RemoveAll(string(paths.Farms)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(string(paths.Farms), "held"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(tokenPath); err != nil {
		t.Fatal(err)
	}
	refused := "cannot listen on the socket " + string(paths.Farms)
	requireRefusal(t, lym, prime, "listen", refused)
	if _, err := readFarmToken(tokenPath); err != nil {
		t.Errorf("readFarmToken() after a listen with no token = %v; want the token it made", err)
	}
	got := waitFarmStatus(t, lym, prime, paths, func(s farmStatusDoc) bool { return s.BindCause != "" })
	if got.Live || !strings.Contains(got.BindCause, refused) || !strings.Contains(got.BindCause, "way forward") {
		t.Errorf("farm status = %+v; want no live listener and a cause naming %s with its way forward", got, paths.Farms)
	}
}
