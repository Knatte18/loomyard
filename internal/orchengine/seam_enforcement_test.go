// seam_enforcement_test.go enforces this package's Told-Geometry Invariant membership and its Shuttle Provider-Seam Invariant: production code in internal/orchengine takes every absolute path it operates on from its caller, resolves no geometry, and never reaches provider specifics.
//
// The allowlist is a membership list rather than a bare denylist, mirroring internal/battenshed:
// it catches the excluded imports and anything else that would drag them in.

package orchengine

import (
	"go/parser"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// orchengineAllowedImports are the only non-stdlib import paths production code in this package may use.
var orchengineAllowedImports = []string{
	"github.com/Knatte18/loomyard/contracts/orchrole",
	"github.com/Knatte18/loomyard/internal/agentname",
	// beamsetting names the beam keys the autonomy table cites.
	"github.com/Knatte18/loomyard/internal/beamsetting",
	"github.com/Knatte18/loomyard/internal/configengine",
	// driftengine names the judge's ask-parent key the autonomy table cites.
	"github.com/Knatte18/loomyard/internal/driftengine",
	"github.com/Knatte18/loomyard/internal/fsx",
	// loomengine names the Discussion and raddle keys the autonomy table cites.
	"github.com/Knatte18/loomyard/internal/loomengine",
	"github.com/Knatte18/loomyard/internal/pauserecord",
	"github.com/Knatte18/loomyard/internal/shuttleengine",
	"github.com/Knatte18/loomyard/internal/slackengine",
	"github.com/Knatte18/loomyard/internal/state",
	"github.com/Knatte18/loomyard/internal/lock",
	"github.com/Knatte18/loomyard/internal/logger",
	"github.com/Knatte18/loomyard/internal/stencil",
	"github.com/Knatte18/loomyard/internal/stencilstore",
	"github.com/Knatte18/loomyard/internal/stopclass",
	"gopkg.in/yaml.v3",
}

const (
	// orchengineDeniedLymcwdImport is excluded by the Told-Geometry Invariant.
	orchengineDeniedLymcwdImport = "github.com/Knatte18/loomyard/internal/lymcwd"
	// orchengineDeniedClaudeImport is excluded by the Shuttle Provider-Seam Invariant.
	orchengineDeniedClaudeImport = "github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
)

// TestSeamInvariants_AllowlistOnly verifies that every non-test .go file in this package imports only stdlib or an entry in orchengineAllowedImports,
// and it separately names the two denied imports so a violation reports the rule it breaks.
func TestSeamInvariants_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/orchengine", orchengineAllowedImports...)

	var lymcwdFound, claudeFound []string
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/orchengine"}, Shallow: true}, func(f *scankit.File) {
		for _, imp := range f.AST(t, parser.ImportsOnly).Imports {
			switch strings.Trim(imp.Path.Value, `"`) {
			case orchengineDeniedLymcwdImport:
				lymcwdFound = append(lymcwdFound, f.Rel)
			case orchengineDeniedClaudeImport:
				claudeFound = append(claudeFound, f.Rel)
			}
		}
	})
	scankit.RequireFloor(t, scanned, 1, "orchengine denied-import scan")
	if len(lymcwdFound) > 0 {
		t.Errorf("Told-Geometry Invariant violated; %s imported directly in: %v", orchengineDeniedLymcwdImport, lymcwdFound)
	}
	if len(claudeFound) > 0 {
		t.Errorf("Shuttle Provider-Seam Invariant violated; %s imported directly in: %v", orchengineDeniedClaudeImport, claudeFound)
	}
}
