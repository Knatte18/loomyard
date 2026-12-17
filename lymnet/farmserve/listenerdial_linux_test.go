// listenerdial_linux_test.go runs an installed farm server against real listeners.

package farmserve_test

import (
	"bytes"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// serveArgv returns the command line of the farm server installed as binary in the test mode.
// Its start probes pass.
func serveArgv(t *testing.T, binary string) []string {
	t.Helper()
	return append([]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", t.TempDir()}, farmkit.ProbeFlags(t)...)
}

func TestServerDialsTheNextCandidateAndFollowsAMovedListener(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	binary := farmstart.Install(t)
	closed := farmkit.FreeAddress(t)
	pathsA, pathsB := farmlisten.NewPaths(t.TempDir()), farmlisten.NewPaths(t.TempDir())
	// The second listener starts first, since the first one's candidates name its address.
	optsB, stopB := farmkit.StartOnFreePort(t, pathsB, func(opts *farmlisten.Options) {
		own := opts.Addr
		opts.Candidates = func() []string { return []string{own} }
	})
	pathsC := farmlisten.NewPaths(t.TempDir())
	optsC, _ := farmkit.StartOnFreePort(t, pathsC, func(opts *farmlisten.Options) {
		own := opts.Addr
		opts.Candidates = func() []string { return []string{own} }
	})
	optsA, stopA := farmkit.StartOnFreePort(t, pathsA, func(opts *farmlisten.Options) {
		opts.Candidates = func() []string { return []string{optsB.Addr} }
	})
	pairing := farmkit.Pairing(t, farmkit.Token, filepath.Dir(binary), closed, optsA.Addr)
	var firstStderr bytes.Buffer
	first := farmstart.StartFarm(t, serveArgv(t, binary), pairing, &firstStderr)
	held := func(s farmlisten.State) bool { return len(s.Farms) == 1 }

	waitState(t, pathsA, held)
	stopA()
	waitState(t, pathsB, held)

	// The hub's next pairing names another listener of the same token, which the running server dials once it loses B.
	moved := farmkit.Pairing(t, farmkit.Token, filepath.Dir(binary), optsC.Addr)
	var secondStderr bytes.Buffer
	second := farmstart.StartFarm(t, serveArgv(t, binary), moved, &secondStderr)
	pid := strconv.Itoa(first.Process.Pid)
	if status := farmExit(t, second); status != 0 {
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
	unknown := farmstart.StartFarm(t, []string{binary, farmwire.FarmCommand, "nonsense"}, nil, &unknownStderr)
	if status := farmExit(t, unknown); status != 2 || !strings.Contains(unknownStderr.String(), "serve") {
		t.Errorf("lym farm nonsense = exit %d, stderr %q; want exit 2 naming serve", status, unknownStderr.String())
	}

	// An install directory of its own, since the first server holds the lock of its own.
	other := farmstart.Install(t)
	var malformedStderr bytes.Buffer
	malformed := farmstart.StartFarm(t, serveArgv(t, other), []byte("{"), &malformedStderr)
	if status := farmExit(t, malformed); status != 1 {
		t.Errorf("serve of a malformed pairing exit status = %d; want 1, stderr %s", status, malformedStderr.String())
	}

	// The first server holds a connection, so its signal handling is in place.
	if err := first.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if status := farmExit(t, first); status != 0 {
		t.Errorf("serve after SIGTERM exit status = %d; want 0, stderr %s", status, firstStderr.String())
	}
}
