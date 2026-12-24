// seam_enforcement_test.go pins the Told-Geometry Invariant for internal/cliwire.
// Production code takes every absolute path it operates on from its caller, with no direct import of internal/lymcwd.
// The allowlist also catches any other import that would drag geometry resolution in;
// a genuine new dependency means extending it.

package cliwire

import (
	"go/parser"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cliwireAllowedImports lists the only non-stdlib import paths production code in this package may use.
var cliwireAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/standalonestate",
	"github.com/Knatte18/loomyard/internal/standalonegeom",
	"github.com/Knatte18/loomyard/internal/logger",
	"github.com/Knatte18/loomyard/internal/stencilstore",
	"github.com/Knatte18/loomyard/internal/buildinfo",
	"github.com/Knatte18/loomyard/internal/buildvcs",
	"github.com/Knatte18/loomyard/contracts/stencils",
	"github.com/Knatte18/loomyard/contracts/specs",
}

// cliwireDeniedLymcwdImport is the import path the Told-Geometry Invariant bars from this package's production files.
// Naming it reports a violation by name, not only by its absence from the allowlist.
const cliwireDeniedLymcwdImport = "github.com/Knatte18/loomyard/internal/lymcwd"

func TestToldGeometryInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/cliwire", cliwireAllowedImports...)

	var deniedFound []string
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/cliwire"}, Shallow: true}, func(f *scankit.File) {
		for _, imp := range f.AST(t, parser.ImportsOnly).Imports {
			if strings.Trim(imp.Path.Value, `"`) == cliwireDeniedLymcwdImport {
				deniedFound = append(deniedFound, f.Rel)
			}
		}
	})
	scankit.RequireFloor(t, scanned, 1, "cliwire denied-import scan")
	if len(deniedFound) > 0 {
		t.Errorf("Told-Geometry Invariant violated; %s imported directly in: %v", cliwireDeniedLymcwdImport, deniedFound)
	}
}
