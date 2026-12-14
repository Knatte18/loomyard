// route_enforcement_test.go enforces `PATTERN-gate-farm`:
// a gate tier run reaches a farm only through the farm's server and the hub's listener, which speak this protocol,
// and a farm runner masks /run and owns copies of ssh's included config files.

package farmwire_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// farmwirePackage is the protocol package, as a slash path relative to the module root.
const farmwirePackage = "internal/farmwire"

// farmRoutePackages are the packages whose production files may import the protocol:
// the farm's server, lym's main package that runs its modes, and the hub's listener;
// the gate that asks for a farm run and its lease, and their test kit.
var farmRoutePackages = []string{
	"cmd/lym",
	"internal/farmlisten",
	"internal/farmserve",
	"internal/gatecli",
	"internal/gateslot",
	"internal/testkit/farmkit",
}

// TestFarmRunRoute verifies that no package outside farmRoutePackages imports the farm protocol,
// and that a farm runner's default mount steps mask /run, where the host's daemons keep their sockets.
// They also copy /etc/ssh/ssh_config.d, so the run's user owns the config files ssh includes.
//
//lym:guard
func TestFarmRunRoute(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var failures []string
	for pkg, imports := range scankit.ImportGraph(t) {
		if slices.Contains(imports, farmwirePackage) && !slices.Contains(farmRoutePackages, pkg) {
			failures = append(failures, pkg)
		}
	}
	if len(failures) > 0 {
		slices.Sort(failures)
		t.Errorf("`PATTERN-gate-farm` violated: %v import %s; a gate tier run reaches a farm only through %v",
			failures, farmwirePackage, farmRoutePackages)
	}
	if masks := farmserve.DefaultMountSteps().Masks; !slices.Contains(masks, "/run") {
		t.Errorf("`PATTERN-gate-farm` violated: the farm runner's masks %q leave /run, and its host sockets, open", masks)
	}
	if copies := farmserve.DefaultMountSteps().OwnedCopies; !slices.Contains(copies, "/etc/ssh/ssh_config.d") {
		t.Errorf("`PATTERN-gate-farm` violated: the farm runner's owned copies %q leave /etc/ssh/ssh_config.d to its host owner,"+
			" and ssh refuses an included config file it does not find owned by the running user", copies)
	}
}
