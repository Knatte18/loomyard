// hubtemplate_integration_test.go declares the one hub template the package's hub tests copy, and the slugs of its pairs.
// A test that copies the template starts with every pair made and pushed.

package hubgeom_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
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
		for _, slug := range []string{templateBeamTaskA, templateBeamTaskB, templateBeamTaskC} {
			hubforge.AddPairWith(tb, h, slug, fabricengine.AddOptions{Parent: templateBeam})
		}
	},
}
