// imports_test.go pins the autonomy module's import set.
// The module acts through lym verbs and its own creel mail,
// so it imports no board, dobby, shuttle, creel-engine or tender package.

package autonomyengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports admits the agent names, hub events, logger, directory names, records, stencils and settlement table.
var allowedImports = []string{
	"github.com/Knatte18/loomyard/internal/agentname",
	"github.com/Knatte18/loomyard/internal/hubevents",
	"github.com/Knatte18/loomyard/internal/logger",
	"github.com/Knatte18/loomyard/internal/lymdirs",
	"github.com/Knatte18/loomyard/internal/state",
	"github.com/Knatte18/loomyard/internal/stencil",
	"github.com/Knatte18/loomyard/internal/stencilstore",
	"github.com/Knatte18/loomyard/internal/stopclass",
}

func TestModule_ImportsOnlyItsAllowlist(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scankit.AssertImportAllowlistNoStale(t, "internal/autonomyengine", allowedImports...)
}
