// seam_enforcement_test.go enforces this package's half of the Shed Recipe Registry Invariant's
// told-geometry rule: production code in internal/shedrecipe takes every absolute path it operates
// on from its caller and has no direct production import of internal/lymcwd.
//
// The allowlist below is deliberately a membership list rather than a bare internal/lymcwd denylist, mirroring internal/loomshed's own reasoning: it catches the excluded import and anything else that would drag geometry resolution in, with no list maintenance beyond a genuine new dependency.
//
// This is the largest allowlist in the repo, and that is expected:
// this package is the wiring layer that has to reach types from four producer-hosting packages at once (internal/shedengine, internal/preflightshed, internal/landingshed, internal/loomshed) plus the seam packages those producers' constructors take.
//
// Several allowlisted packages themselves import internal/lymcwd, and that is legal: the
// Told-Geometry Invariant's membership predicate is about a direct production import, and
// transitive is explicitly fine.

package shedrecipe

import (
	"go/parser"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// shedrecipeAllowedImports are the only non-stdlib import paths production code in this package may
// use.
var shedrecipeAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/shedengine",
	"github.com/Knatte18/loomyard/internal/discussionparser",
	"github.com/Knatte18/loomyard/internal/shedadapters",
	"github.com/Knatte18/loomyard/internal/loomshed",
	// internal/lymdirs is imported for the directory names of the review snapshot cache;
	// it is a stdlib-free leaf and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/lymdirs",
	// internal/loomengine is imported for the RaddleMode type of RaddleWriteEnv.Table; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/loomengine",
	"github.com/Knatte18/loomyard/internal/modelspec",
	"github.com/Knatte18/loomyard/internal/seatengine",
	"github.com/Knatte18/loomyard/internal/segmentcolor",
	"github.com/Knatte18/loomyard/internal/landingshed",
	"github.com/Knatte18/loomyard/internal/planindex",
	"github.com/Knatte18/loomyard/internal/battenshed",
	"github.com/Knatte18/loomyard/internal/preflightshed",
	// internal/weaverengine is imported for the told ActiveDeps type of Env.ImplementerSeam; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/weaverengine",
	"github.com/Knatte18/loomyard/internal/websterengine",
	"github.com/Knatte18/loomyard/internal/burlerengine",
	// internal/configengine is imported for the told Dirs type the batcher-backed rows load through; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/configengine",
	"github.com/Knatte18/loomyard/internal/shuttleengine",
	// internal/agentname is imported to validate a row's role_prefix; it forms no name here.
	"github.com/Knatte18/loomyard/internal/agentname",
	// internal/verifytree is imported for the told PauseHold type of Env.VerifyHold and for the ParentMerge the entries bind.
	// It also reads the unrun-tests record in the told Env.VerifyDir, and it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/verifytree",
	// internal/darnengine is imported for the setting naming the darn writer's model; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/darnengine",
	// internal/driftengine is imported for the Drift producers and the told Deps type of Env.Drift; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/driftengine",
	// internal/pawlengine is imported for the pawl producers and the told Deps type of Env.Pawl; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/pawlengine",
	// internal/hardenshed is imported for the told Campaign type of Env.Harden and the HardenFix row.
	// It takes absolute paths and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/hardenshed",
	// internal/agentconfig is imported for the Role a seat table names; it is a leaf and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/agentconfig",
	// internal/logger is imported to warn that a row runs no guard pass; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/logger",
}

// shedrecipeDeniedLymcwdImport is the exact import path the Shed Recipe Registry Invariant excludes
// from this package's production files, named here so a violation of that specific rule is reported
// by name rather than only implied by its absence from the allowlist above.
const shedrecipeDeniedLymcwdImport = "github.com/Knatte18/loomyard/internal/lymcwd"

// TestToldGeometryInvariant_AllowlistOnly verifies that every non-test .go file in this package
// imports only stdlib or an entry in shedrecipeAllowedImports, and separately asserts that no
// production import path is shedrecipeDeniedLymcwdImport.
func TestToldGeometryInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/shedrecipe", shedrecipeAllowedImports...)

	var deniedFound []string
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/shedrecipe"}, Shallow: true}, func(f *scankit.File) {
		for _, imp := range f.AST(t, parser.ImportsOnly).Imports {
			if strings.Trim(imp.Path.Value, `"`) == shedrecipeDeniedLymcwdImport {
				deniedFound = append(deniedFound, f.Rel)
			}
		}
	})
	scankit.RequireFloor(t, scanned, 1, "shedrecipe denied-import scan")
	if len(deniedFound) > 0 {
		t.Errorf("Shed Recipe Registry Invariant violated; %s imported directly in: %v", shedrecipeDeniedLymcwdImport, deniedFound)
	}
}
