// seam_enforcement_test.go enforces PATTERN-shed-driver's import seam and this package's Told-Geometry Invariant membership:
// production code takes every path from its caller and reaches recipe behaviour only through its arming module's seams.

package sheddriver

import (
	"go/parser"
	"path"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sheddriverAllowedImports are the only non-stdlib import paths production code in this package may use.
var sheddriverAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/agentconfig",
	// agentdirs names the folder of an attempt that its judge writes in.
	"github.com/Knatte18/loomyard/internal/agentdirs",
	"github.com/Knatte18/loomyard/internal/agentprompt",
	"github.com/Knatte18/loomyard/internal/buildvcs",
	"github.com/Knatte18/loomyard/internal/configengine",
	// fsx replaces an attempt's records atomically.
	"github.com/Knatte18/loomyard/internal/fsx",
	"github.com/Knatte18/loomyard/internal/lock",
	"github.com/Knatte18/loomyard/internal/logger",
	"github.com/Knatte18/loomyard/internal/modelspec",
	"github.com/Knatte18/loomyard/internal/output",
	"github.com/Knatte18/loomyard/internal/pacedwait",
	"github.com/Knatte18/loomyard/internal/parentdirective",
	"github.com/Knatte18/loomyard/internal/pauserecord",
	"github.com/Knatte18/loomyard/internal/segmentcolor",
	"github.com/Knatte18/loomyard/internal/shedengine",
	// shedrun is admitted for the driver-kind vocabulary and its validator only:
	// every shedrun path constructor takes a *lymcwd.Location this package can never hold.
	"github.com/Knatte18/loomyard/internal/shedrun",
	"github.com/Knatte18/loomyard/internal/shedverbs",
	"github.com/Knatte18/loomyard/internal/shuttleengine",
	// state writes the driver's wait record at the path the caller tells.
	"github.com/Knatte18/loomyard/internal/state",
	"github.com/Knatte18/loomyard/internal/stencilstore",
	// stopclass holds the settlement table a hand-back's verdict reads.
	"github.com/Knatte18/loomyard/internal/stopclass",
	// yaml.v3 decodes the verdict and the config documents.
	"gopkg.in/yaml.v3",
}

// sheddriverDeniedImport reports whether importPath is one of the imports the package never makes:
// the cwd resolver, the loom engine, the loom shed and any internal CLI package.
func sheddriverDeniedImport(importPath string) bool {
	switch importPath {
	case "github.com/Knatte18/loomyard/internal/lymcwd",
		"github.com/Knatte18/loomyard/internal/loomengine",
		"github.com/Knatte18/loomyard/internal/loomshed":
		return true
	}
	return strings.HasPrefix(importPath, "github.com/Knatte18/loomyard/internal/") && strings.HasSuffix(path.Base(importPath), "cli")
}

func TestToldGeometryInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/sheddriver", sheddriverAllowedImports...)

	var deniedFound []string
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/sheddriver"}, Shallow: true}, func(f *scankit.File) {
		for _, imp := range f.AST(t, parser.ImportsOnly).Imports {
			if importPath := strings.Trim(imp.Path.Value, `"`); sheddriverDeniedImport(importPath) {
				deniedFound = append(deniedFound, f.Rel+" imports "+importPath)
			}
		}
	})
	scankit.RequireFloor(t, scanned, 1, "sheddriver denied-import scan")
	if len(deniedFound) > 0 {
		t.Errorf("Told-Geometry Invariant violated; sheddriver must not import lymcwd, loomengine, loomshed or an internal CLI package: %v", deniedFound)
	}
}
