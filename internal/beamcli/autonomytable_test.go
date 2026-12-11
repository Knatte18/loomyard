// autonomytable_test.go pins the overview's copy of the settlement table against the output of `lym beam autonomy`.

package beamcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	overviewTableStart = "<!-- lym:autonomy-table -->"
	overviewTableEnd   = "<!-- /lym:autonomy-table -->"
)

// overviewTableMismatch cuts the block between the table markers out of doc.
// It returns a description of any difference from want, or "" when the block equals it.
func overviewTableMismatch(doc, want string) string {
	_, afterStart, ok := strings.Cut(doc, overviewTableStart+"\n")
	if !ok {
		return "the document lacks the line " + overviewTableStart
	}
	block, _, ok := strings.Cut(afterStart, "\n"+overviewTableEnd)
	if !ok {
		return "the document lacks the line " + overviewTableEnd
	}
	if block != want {
		return "the block between the markers is\n" + block + "\nwant\n" + want
	}
	return ""
}

func TestOverviewAutonomyTable_MatchesTheRenderer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	data, err := os.ReadFile(filepath.Join(scankit.Root(t), "docs", "overview.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	want := autonomyTable()

	if mismatch := overviewTableMismatch(doc, want); mismatch != "" {
		t.Errorf("docs/overview.md: %s", mismatch)
	}

	// A changed verdict cell inside the markers must fail through the same cut and comparison.
	start := strings.Index(doc, overviewTableStart)
	if start < 0 {
		t.Fatalf("docs/overview.md lacks the line %s", overviewTableStart)
	}
	mutated := doc[:start] + strings.Replace(doc[start:], "| orch |", "| held |", 1)
	if overviewTableMismatch(mutated, want) == "" {
		t.Error("a changed verdict cell inside the markers reports no mismatch")
	}
}
