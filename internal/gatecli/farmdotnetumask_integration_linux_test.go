// farmdotnetumask_integration_linux_test.go runs a vstest tier of a C# fixture on a farm started under umask 077.

package gatecli

import (
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFarmRunOfADotnetFixtureUnderUmask077PassesItsTests runs the fixture's tier on a farm started under umask 077.
// The farm process keeps the umask of the test process that starts it, so the umask belongs to the process:
// this test does not run in parallel, and a parallel test of the package waits until it ends.
// A test farm runs commands as the test's own uid, so the test pins that the run passes under the umask,
// and the closed-mode fault itself shows only on a farm with a separate run user.
// No tier can start such a farm.
// The root mode creates its run user with useradd and hands the run's files to it.
// It also writes the farm's system directories.
// All of that needs real root, and tiers run as the invoking user without root.
// The user namespace a test farm starts in maps that one uid alone, so no second uid exists for commands to drop to.
// The fault stays covered below the farm, by the tests of the toolchain store's and the install directory's modes.
//
//lym:only upkeep
func TestFarmRunOfADotnetFixtureUnderUmask077PassesItsTests(t *testing.T) {
	tiergate.Require(t, 2)
	rig := newDotnetFarmRig(t)
	rig.restore(t)
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })
	rig.startFarm(t)

	out, record := rig.gate(t, 0, "--host", beamsetting.GateHostFarm)

	// A farm attempt the gate reruns on this machine keeps its own record, and the gate's output names the cause.
	if record.Host != rig.machine || record.Passed != 2 || record.Failed != 0 {
		t.Errorf("records = %+v; want the last to show both tests passed on the farm %s; the gate call printed:\n%s",
			rig.records(t), rig.machine, out)
	}
}
