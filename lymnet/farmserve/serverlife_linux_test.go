// serverlife_linux_test.go follows an installed farm server from its start, over a listener's restart, to its end.

package farmserve_test

import (
	"bytes"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestAServerOutlastsItsListenerAndRefusesAStartBesideIt(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	binary := farmstart.Install(t)
	testRoot := farmkit.ShortDir(t)
	serve := append([]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", testRoot}, farmkit.ProbeFlags(t)...)
	held := func(s farmlisten.State) bool { return len(s.Farms) == 1 }
	opts, stopListener := farmkit.Listen(t, farmkit.ShortPaths(t))
	var firstStderr bytes.Buffer
	first := farmstart.StartFarm(t, serve, &firstStderr)
	server := farmserve.FarmServer{StatusDirs: []string{farmkit.StatusDir(testRoot)}}
	farmkit.Carry(t, opts.Paths.Farms, server, farmkit.Pairing(farmkit.Token))
	farmkit.WaitState(t, opts.Paths, held)

	stopListener()
	farmkit.StartListener(t, opts)
	farmkit.WaitState(t, opts.Paths, held)

	var secondStderr bytes.Buffer
	second := farmstart.StartFarm(t, serve, &secondStderr)
	if status := farmExit(t, second); status != 3 {
		t.Errorf("second serve exit status = %d; want 3, stderr %s", status, secondStderr.String())
	}
	for _, want := range []string{"pid " + strconv.Itoa(first.Process.Pid), "it serves every peer"} {
		if !strings.Contains(secondStderr.String(), want) {
			t.Errorf("second serve stderr = %q; want it to name %q", secondStderr.String(), want)
		}
	}

	var unknownStderr bytes.Buffer
	unknown := farmstart.StartFarm(t, []string{binary, farmwire.FarmCommand, "nonsense"}, &unknownStderr)
	if status := farmExit(t, unknown); status != 2 || !strings.Contains(unknownStderr.String(), "serve") {
		t.Errorf("lym farm nonsense = exit %d, stderr %q; want exit 2 naming serve", status, unknownStderr.String())
	}

	// The first server has held a connection, so its signal handling is in place.
	if err := first.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if status := farmExit(t, first); status != 0 {
		t.Errorf("serve after SIGTERM exit status = %d; want 0, stderr %s", status, firstStderr.String())
	}
}
