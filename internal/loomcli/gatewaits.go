// gatewaits.go tells loom's runner when a session waited on its own gate calls,
// so that wait counts against no session's time limit.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// excludeGateWaits makes runner's runs leave their sessions' own detached gate calls in location out of their deadlines.
func excludeGateWaits(runner *shuttleengine.Runner, location *lymcwd.Location) {
	runner.SetGateWaits(gatecli.CallWaitsIn(location.AnchorPath()))
}
