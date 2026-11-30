// server_linux_test.go runs the built farm server against real listeners.

package farmlisten_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// exitStatus waits for cmd, bounded at a minute, and returns its exit status.
func exitStatus(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			t.Fatalf("Wait() error = %v", err)
		}
		return cmd.ProcessState.ExitCode()
	case <-time.After(time.Minute):
		t.Fatalf("the farm server did not exit")
		return -1
	}
}

func TestServerDialsTheNextCandidateAndFollowsAMovedListener(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	binary := lymbin.InstallFarm(t, lymbin.BuildFarm(t))
	closed, addressA, addressB := freeAddress(t), freeAddress(t), freeAddress(t)
	pathsA, pathsB := farmlisten.NewPaths(t.TempDir()), farmlisten.NewPaths(t.TempDir())
	stopA := startListener(t, listenerOptions(addressA, pathsA, addressB))
	pairing, err := json.Marshal(farmwire.Pairing{
		Hub: "hub", Token: hex.EncodeToString(farmToken), SHA256: strings.Repeat("a", 64),
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: filepath.Dir(binary), Candidates: []string{closed, addressA},
	})
	if err != nil {
		t.Fatal(err)
	}
	var firstStderr bytes.Buffer
	first := lymbin.StartFarm(t, []string{binary, "serve"}, pairing, &firstStderr)
	held := func(s farmlisten.State) bool { return len(s.Farms) == 1 }

	waitState(t, pathsA, held)
	startListener(t, listenerOptions(addressB, pathsB, addressB))
	stopA()
	waitState(t, pathsB, held)

	var secondStderr bytes.Buffer
	second := lymbin.StartFarm(t, []string{binary, "serve"}, pairing, &secondStderr)
	pid := strconv.Itoa(first.Process.Pid)
	if status := exitStatus(t, second); status != 3 {
		t.Errorf("second serve exit status = %d; want 3, stderr %s", status, secondStderr.String())
	}
	for _, want := range []string{"pid " + pid, "kill " + pid} {
		if !strings.Contains(secondStderr.String(), want) {
			t.Errorf("second serve stderr = %q; want it to name %q", secondStderr.String(), want)
		}
	}

	var unknownStderr bytes.Buffer
	unknown := lymbin.StartFarm(t, []string{binary, "nonsense"}, nil, &unknownStderr)
	if status := exitStatus(t, unknown); status != 2 || !strings.Contains(unknownStderr.String(), "serve") {
		t.Errorf("lymfarm nonsense = exit %d, stderr %q; want exit 2 naming serve", status, unknownStderr.String())
	}

	// An install directory of its own, since the first server holds the lock of its own.
	other := lymbin.InstallFarm(t, lymbin.BuildFarm(t))
	var malformedStderr bytes.Buffer
	malformed := lymbin.StartFarm(t, []string{other, "serve"}, []byte("{"), &malformedStderr)
	if status := exitStatus(t, malformed); status != 1 {
		t.Errorf("serve of a malformed pairing exit status = %d; want 1, stderr %s", status, malformedStderr.String())
	}

	// The first server holds a connection, so its signal handling is in place.
	if err := first.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if status := exitStatus(t, first); status != 0 {
		t.Errorf("serve after SIGTERM exit status = %d; want 0, stderr %s", status, firstStderr.String())
	}
}
