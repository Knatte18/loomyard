// hubtemplates_integration_test.go declares the hub templates that several tests or steps of this package copy.
// Each template is built once per test binary, so a test that copies one starts with its pair already made.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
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

// landedPairSlug is the slug of the one pair that landedPairHub holds.
const landedPairSlug = "landed"

// landedPairHub is the prime-anchored hub with the pushed pair "landed" after its landing.
// The pair's records sibling holds a commit origin lacks, and the prime holds the pair's landing commit unpushed.
var landedPairHub = hubforge.Registration{
	Key:  "fabriccli-landed-pair",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{landedPairSlug}},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		gitkit.CommitFile(tb, h.PairRecordsSibling(landedPairSlug), "held.txt", "held\n", "held records of "+landedPairSlug)
		landing := "land " + landedPairSlug + "\n\n" + fabriclayout.LandingTrailerKey + ": " + landedPairSlug
		gitkit.CommitFile(tb, h.PrimeWorktree(), landedPairSlug+".txt", "landed\n", landing)
	},
}
