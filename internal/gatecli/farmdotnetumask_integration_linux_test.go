// farmdotnetumask_integration_linux_test.go runs a vstest tier of a C# fixture on a farm started under umask 077.

package gatecli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFarmRunOfADotnetFixtureUnderUmask077PassesItsTests runs the fixture's tier on a farm started under umask 077.
// A farm server started over SSH inherits that umask from its start program,
// and the .NET toolchain it keeps must still run.
// Only the farm server starts under the umask, so the test process keeps its own and the test runs in parallel.
// A test farm runs commands as the test's own uid, so the test pins that the run passes under the umask.
//
//lym:only upkeep
func TestFarmRunOfADotnetFixtureUnderUmask077PassesItsTests(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	rig := newDotnetFarmRig(t)
	rig.serverUmask = "077"
	rig.restore(t)
	rig.startFarm(t)
	rig.awaitProvisioned(t)

	out, call := rig.gate(t, 0, "--host", beamsetting.GateHostFarm)
	_, verdict := rig.farmRunOf(t, call, out)

	if verdict.Passed != 2 || verdict.Failed != 0 {
		t.Errorf("verdict record = %+v; want both tests passed; the gate call printed:\n%s", verdict, out)
	}
}
