// overviewlength_test.go keeps docs/architecture/overview.md to one short page.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// overviewMaxLines is the most lines the architecture overview may hold.
const overviewMaxLines = 150

//lym:guard
//lym:watch docs/architecture/overview.md internal/testkit/scankit/*.go
func TestArchitectureOverview_StaysOneShortPage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const overview = "docs/architecture/overview.md"
	data, err := os.ReadFile(filepath.Join(scankit.Root(t), filepath.FromSlash(overview)))
	if err != nil {
		t.Fatal(err)
	}
	if lines := lineCount(data); lines > overviewMaxLines {
		t.Errorf("%s: %d lines, past its limit of %d. It holds only the architecture, with one line per module. "+
			"Move what a module or package does, and why, to its package doc comment, and a rule across packages to a PATTERN entry, which `lym heddle list` names. "+
			"Never raise the limit or split the page.", overview, lines, overviewMaxLines)
	}
}
