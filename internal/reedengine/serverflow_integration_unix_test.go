//go:build !windows

// serverflow_integration_unix_test.go holds the serial real-server scenarios.
// Each rests on a POSIX shell, HOME or socket directory.

package reedengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestServerSerial_RealTmux holds the server scenarios that read or set process-wide state, so nothing here is parallel:
// a boot under a HOME of its own, a capability probe that scans the socket directory every server of the binary shares,
// and a toggle outcome that replaces the tmux version probe and its floor cache.
func TestServerSerial_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)

	t.Run("BootReadsNoOperatorConfig", bootReadsNoOperatorConfig)
	t.Run("ProbeCapability", capabilityProbeLeavesNoSocket)
	t.Run("ShowToggleOutcome", toggleOutcomeShowsOnTheClickingClient)
}
