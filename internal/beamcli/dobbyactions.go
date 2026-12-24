// dobbyactions.go wires the action step of the prime's dobby.

package beamcli

import (
	"github.com/Knatte18/loomyard/internal/actioncli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// hubActions returns the seams the dobby of prime starts and settles the hub's actions through.
func hubActions(prime *lymcwd.Location) dobbyengine.ActionDeps {
	return actioncli.DobbyActions(prime)
}
