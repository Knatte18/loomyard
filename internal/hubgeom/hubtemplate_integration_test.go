// hubtemplate_integration_test.go declares the one hub template the package's hub tests copy, and the slugs of its pairs.
// The template is built once per test binary, so a test that copies it starts with every pair made and pushed.

package hubgeom_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// The slugs of the pairs geometryHub holds.
const (
	// templatePrimeTaskA and templatePrimeTaskB are task pairs forked from the prime.
	templatePrimeTaskA = "task-a"
	templatePrimeTaskB = "task-b"
	// templateBeam is a pair forked from the prime whose origin record marks it a beam.
	templateBeam = "beam"
	// templateBeamTaskA, templateBeamTaskB and templateBeamTaskC are task pairs forked from templateBeam.
	templateBeamTaskA = "beam-task-a"
	templateBeamTaskB = "beam-task-b"
	templateBeamTaskC = "beam-task-c"
)

// geometryHub is the prime-anchored hub holding two task pairs forked from the prime,
// and a beam with three task pairs forked from it, every pair pushed.
// A test gives each pair its role through the board and origin records it writes in its own copy.
var geometryHub = &hubforge.Registration{
	Key:  "hubgeom-geometry",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{templatePrimeTaskA, templatePrimeTaskB}},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		tb.Helper()
		hubforge.AddPairWith(tb, h, templateBeam, fabricengine.AddOptions{Beam: true})
		beamLocation, err := lymcwd.Resolve(fabricengine.WorktreePath(h.Location, templateBeam))
		if err != nil {
			tb.Fatalf("lymcwd.Resolve(beam pair): %v", err)
		}
		for _, slug := range []string{templateBeamTaskA, templateBeamTaskB, templateBeamTaskC} {
			added, err := h.Topology.Add(beamLocation, slug, fabricengine.AddOptions{})
			if err != nil {
				tb.Fatalf("Add(%q) from the beam pair: %v", slug, err)
			}
			if _, err := fabricengine.CoalescePushBothAt(added.Path, fabricengine.RecordsWorktreePath(h.Location, slug), fabricengine.SyncOptions{}); err != nil {
				tb.Fatalf("push the pair %q: %v", slug, err)
			}
		}
	},
}
