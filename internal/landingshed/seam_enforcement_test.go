// seam_enforcement_test.go enforces this package's Told-Geometry Invariant membership:
// production code takes every absolute path it operates on from its caller, with no direct import of internal/lymcwd.
// Add to the allowlist only a genuine new dependency; an allowlisted one may import internal/lymcwd itself.

package landingshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// landingshedAllowedImports lists the only non-stdlib import paths that production code in this package may use.
var landingshedAllowedImports = []string{
	// joins a folder's name onto a directory the caller tells
	"github.com/Knatte18/loomyard/internal/agentdirs",
	"github.com/Knatte18/loomyard/internal/autorunfiles",
	"github.com/Knatte18/loomyard/internal/state",
	"github.com/Knatte18/loomyard/internal/beamsetting",
	"github.com/Knatte18/loomyard/internal/editdirective",
	"github.com/Knatte18/loomyard/internal/parentdirective",
	"github.com/Knatte18/loomyard/internal/stencil",
	"github.com/Knatte18/loomyard/internal/fabricengine",
	"github.com/Knatte18/loomyard/internal/fabriclayout",
	"github.com/Knatte18/loomyard/internal/fsx",
	"github.com/Knatte18/loomyard/internal/gateslot",
	"github.com/Knatte18/loomyard/internal/githubclient",
	"github.com/Knatte18/loomyard/internal/landingqueue",
	"github.com/Knatte18/loomyard/internal/langtable",
	"github.com/Knatte18/loomyard/internal/landingwait",
	"github.com/Knatte18/loomyard/internal/mergeresolve",
	"github.com/Knatte18/loomyard/internal/modelspec",
	"github.com/Knatte18/loomyard/internal/pacedwait",
	"github.com/Knatte18/loomyard/internal/parentlock",
	"github.com/Knatte18/loomyard/internal/pullrequest",
	"github.com/Knatte18/loomyard/internal/rowsession",
	"github.com/Knatte18/loomyard/internal/configengine",
	"github.com/Knatte18/loomyard/internal/agentconfig",
	"github.com/Knatte18/loomyard/internal/logger",
	"github.com/Knatte18/loomyard/internal/lymdirs",
	"github.com/Knatte18/loomyard/internal/seatengine",
	"github.com/Knatte18/loomyard/internal/shedengine",
	"github.com/Knatte18/loomyard/internal/shedrun",
	// classifies a failed push as a transient hard error
	"github.com/Knatte18/loomyard/internal/shedtransient",
	"github.com/Knatte18/loomyard/internal/summaryparser",
	"github.com/Knatte18/loomyard/internal/segmentcolor",
	"github.com/Knatte18/loomyard/internal/shuttleengine",
	"github.com/Knatte18/loomyard/internal/stencilstore",
	"github.com/Knatte18/loomyard/internal/verifytree",
	"gopkg.in/yaml.v3",
}

func TestToldGeometryInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/landingshed", landingshedAllowedImports...)
}
