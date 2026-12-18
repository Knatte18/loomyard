// hubtemplates_integration_test.go declares the hub templates that several tests of this package copy.
// Each template is built once per test binary, so a test that copies one starts with its pair already made.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
)

// beamPairSlug is the slug of the one pair that beamHub holds.
const beamPairSlug = "beam"

// beamHub is the prime-anchored hub with the local beam "beam", whose pair is not pushed.
var beamHub = hubforge.Registration{
	Key:  "fabriccli-beam",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPairWith(tb, h, beamPairSlug, fabricengine.AddOptions{SkipPush: true, Beam: true})
	},
}
