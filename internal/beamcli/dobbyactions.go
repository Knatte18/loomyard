// dobbyactions.go wires the action step of the prime's dobby.

package beamcli

import (
	"context"

	"github.com/Knatte18/loomyard/internal/actioncli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/relayengine"
)

// hubActions returns the seams the dobby of prime starts, settles and reports the hub's actions through.
// relay takes the line of each failed action, and writes the user notes of the releases only the operator makes.
func hubActions(prime *lymcwd.Location, relay *relayengine.Relay) dobbyengine.ActionDeps {
	deps := actioncli.DobbyActions(prime)
	// The item names no slug, since a slug stands for a run there and an action has none.
	deps.PostFailed = func(ctx context.Context, line string, operatorRelease bool) error {
		return relay.Hand(ctx, relayengine.Item{Kind: relayengine.KindActionFailed, Line: line, OperatorRelease: operatorRelease})
	}
	deps.FileNote, deps.CloseNote = relay.FileUserNote, relay.CloseUserNote
	return deps
}
