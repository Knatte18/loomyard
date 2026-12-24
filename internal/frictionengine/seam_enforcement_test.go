// seam_enforcement_test.go enforces the Told-Geometry Invariant for internal/frictionengine:
// its production code takes every absolute path it operates on from its caller, with no direct import of internal/lymcwd.
// A transitive reach through an allowed import is fine.

package frictionengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// frictionengineAllowedImports lists the only non-stdlib import paths production code in this package may use.
// It catches the excluded import and any other new dependency that would drag geometry resolution in;
// extend it only for a genuine new dependency.
// Among its entries, shuttleengine is for the reflection session's spec,
// friction for a note's file extension,
// stencilstore for reading the reflection prompt off disk,
// stencil for rendering it,
// segmentcolor for the reflection session's segment,
// and agentconfig for the session's config role.
var frictionengineAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/agentconfig",
	"github.com/Knatte18/loomyard/internal/editdirective",
	"github.com/Knatte18/loomyard/internal/friction",
	"github.com/Knatte18/loomyard/internal/parentdirective",
	"github.com/Knatte18/loomyard/internal/segmentcolor",
	"github.com/Knatte18/loomyard/internal/shuttleengine",
	"github.com/Knatte18/loomyard/internal/stencil",
	"github.com/Knatte18/loomyard/internal/stencilstore",
}

func TestToldGeometryInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/frictionengine", frictionengineAllowedImports...)
}
