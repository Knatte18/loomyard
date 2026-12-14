// server_linux_test.go runs the built farm server against real listeners.

package farmlisten_test

import (
	"bytes"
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
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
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

// serveArgv returns the command line of the farm server installed as binary in the test mode.
// Its start probes pass.
func serveArgv(t *testing.T, binary string) []string {
	t.Helper()
	return append([]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", t.TempDir()}, farmkit.ProbeFlags(t)...)
}

func TestServerDialsTheNextCandidateAndFollowsAMovedListener(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	binary := lymbin.InstallFarm(t, lymbin.Build(t))
	closed := freeAddress(t)
	pathsA, pathsB := farmlisten.NewPaths(t.TempDir()), farmlisten.NewPaths(t.TempDir())
	// The second listener starts first, since the first one's candidates name its address.
	optsB, stopB := startOnFreePort(t, pathsB, func(opts *farmlisten.Options) {
		own := opts.Addr
		opts.Candidates = func() []string { return []string{own} }
	})
	pathsC := farmlisten.NewPaths(t.TempDir())
	optsC, _ := startOnFreePort(t, pathsC, func(opts *farmlisten.Options) {
		own := opts.Addr
		opts.Candidates = func() []string { return []string{own} }
	})
	optsA, stopA := startOnFreePort(t, pathsA, func(opts *farmlisten.Options) {
		opts.Candidates = func() []string { return []string{optsB.Addr} }
	})
	pairing := farmkit.Pairing(t, farmToken, filepath.Dir(binary), closed, optsA.Addr)
	var firstStderr bytes.Buffer
	first := lymbin.StartFarm(t, serveArgv(t, binary), pairing, &firstStderr)
	held := func(s farmlisten.State) bool { return len(s.Farms) == 1 }

	waitState(t, pathsA, held)
	stopA()
	waitState(t, pathsB, held)

	// The hub's next pairing names another listener of the same token, which the running server dials once it loses B.
	moved := farmkit.Pairing(t, farmToken, filepath.Dir(binary), optsC.Addr)
	var secondStderr bytes.Buffer
	second := lymbin.StartFarm(t, serveArgv(t, binary), moved, &secondStderr)
	pid := strconv.Itoa(first.Process.Pid)
	if status := exitStatus(t, second); status != 0 {
		t.Errorf("second serve exit status = %d; want 0, stderr %s", status, secondStderr.String())
	}
	for _, want := range []string{"pid " + pid, "serves the pairing of hub hub from now on"} {
		if !strings.Contains(secondStderr.String(), want) {
			t.Errorf("second serve stderr = %q; want it to name %q", secondStderr.String(), want)
		}
	}

	stopB()
	waitState(t, pathsC, held)

	var unknownStderr bytes.Buffer
	unknown := lymbin.StartFarm(t, []string{binary, farmwire.FarmCommand, "nonsense"}, nil, &unknownStderr)
	if status := exitStatus(t, unknown); status != 2 || !strings.Contains(unknownStderr.String(), "serve") {
		t.Errorf("lym farm nonsense = exit %d, stderr %q; want exit 2 naming serve", status, unknownStderr.String())
	}

	// An install directory of its own, since the first server holds the lock of its own.
	other := lymbin.InstallFarm(t, lymbin.Build(t))
	var malformedStderr bytes.Buffer
	malformed := lymbin.StartFarm(t, serveArgv(t, other), []byte("{"), &malformedStderr)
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
