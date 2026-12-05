// farmdotnetrootmode_integration_linux_test.go runs a vstest tier of a C# fixture on a root-mode farm under umask 077.
// The farm runs as root of a user namespace that maps the user's subordinate ranges, so its run user is a second uid.

package gatecli

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// startRootFarm pairs, starts the farm server in its root mode and waits until the listener holds it.
// The server's RAM root is the farm's own path, in the server's mount namespace.
// The server installs packages with the stand-in for apt-get, which answers the recorded update and install:
// its root holds no capability over the host's dpkg lock, so the host's apt-get could not install a package it lacks.
// Once the test failed it logs the server's log.
func (r *farmRig) startRootFarm(t *testing.T) {
	t.Helper()
	r.port = r.pair(t)
	pairing, stderr := r.serverInput(t, r.farm, r.port)
	aptGet, _ := farmkit.AptStandIn(t, []string{"update"}, []string{"install"})
	argv := append([]string{r.farm, "serve", "-test-backoff", farmTestWait, "-test-apt-get", aptGet}, farmkit.ProbeFlags(t)...)
	r.server = lymbin.StartRootFarm(t, argv, pairing, stderr)
	r.ramRoot = lymdirs.FarmRAMRootDir
	logPath := filepath.Join("/proc", strconv.Itoa(r.server.Process.Pid), "root", r.ramRoot, lymdirs.FarmLogName)
	t.Cleanup(func() {
		if t.Failed() {
			logged, err := os.ReadFile(logPath)
			t.Logf("farm server log, read error %v:\n%s", err, logged)
		}
	})
	r.awaitState(t, "the farm is connected", func(s farmlisten.State) bool { return len(s.Farms) == 1 })
}

// skipUnderHardCoreLimitBelowOne skips t when this process's hard core file size limit is below 1.
// A root-mode server sets both the soft and the hard limit to 1.
// Root of a user namespace may not raise a hard limit, so such a server refuses to start.
func skipUnderHardCoreLimitBelowOne(t *testing.T) {
	t.Helper()
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
		t.Fatal(err)
	}
	if limit.Max < 1 {
		t.Skipf("the hard core file size limit is %d, which a root-mode farm in a user namespace cannot raise to 1; "+
			"it is 0 in a shell that ran `ulimit -c 0`", limit.Max)
	}
}

// TestFarmRunOfADotnetFixtureOnARootModeFarmUnderUmask077PassesItsTests runs the fixture's tier.
// The farm is a root-mode farm started under umask 077.
// The farm provisions with a stand-in for apt-get, so the run finds only the libraries the machine holds.
// The farm runs the tier's commands as its run user, which has a uid other than its own.
// A toolchain it keeps with modes the umask closed fails the run.
// The farm process keeps the umask of the test process that starts it, so the umask belongs to the process.
// This test does not run in parallel, and a parallel test of the package waits until it ends.
// It skips on a host that grants the user no subordinate range, and under a hard core file size limit below 1.
// It also skips under no_new_privs, as inside a farm run.
//
//lym:only upkeep
func TestFarmRunOfADotnetFixtureOnARootModeFarmUnderUmask077PassesItsTests(t *testing.T) {
	tiergate.Require(t, 2)
	skipUnderHardCoreLimitBelowOne(t)
	rig := newDotnetFarmRig(t)
	rig.restore(t)
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })
	rig.startRootFarm(t)
	rig.awaitProvisioned(t)

	out, record := rig.gate(t, 0, "--host", beamsetting.GateHostFarm)

	// A farm attempt the gate reruns on this machine keeps its own record, and the gate's output names the cause.
	if record.Host != rig.machine || record.Passed != 2 || record.Failed != 0 {
		t.Errorf("records = %+v; want the last to show both tests passed on the root-mode farm %s; the gate call printed:\n%s",
			rig.records(t), rig.machine, out)
	}
}
