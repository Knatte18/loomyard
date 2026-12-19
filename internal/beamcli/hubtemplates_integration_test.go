// hubtemplates_integration_test.go declares the hub templates that several tests of this package copy.
// Each template is built once per test binary, so a test that copies one starts with its pairs made.

package beamcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
)

// beamHub is the prime-anchored hub with the unpushed beam "b".
var beamHub = hubforge.Registration{
	Key:  "beamcli-beam",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPairWith(tb, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	},
}

// taskHub is the prime-anchored hub with the pushed task pair "task1".
var taskHub = hubforge.Registration{
	Key:  "beamcli-task",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"task1"}},
}
