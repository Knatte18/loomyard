// autonomytable_test.go pins the overview's copy of the settlement table against the output of `lym beam autonomy`,
// and the JSON cells that output carries for a reading with an override and an unread place.

package beamcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/stopclass"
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

func TestAutonomyView_CarriesTheResolvedCells(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const boltFile = "/bolt/beam.yaml"
	reading := stopclass.Reading{
		Level: stopclass.LevelFull,
		Read:  true,
		Overrides: map[stopclass.Cell]stopclass.Override{
			{Action: stopclass.ActionAcceptHeld, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictHeld, Source: boltFile},
		},
		Refused: []stopclass.RefusedOverride{
			{Name: "resume@full", Value: "lym", Source: boltFile, WayForward: "give resume@full operator or orch"},
		},
		Unread: []stopclass.UnreadPlace{
			{Place: "the beam \"alpha\"", WayForward: "make the worktree of \"alpha\" on this machine"},
		},
	}

	encoded, err := json.Marshal(autonomyViewOf("main", reading))
	if err != nil {
		t.Fatal(err)
	}
	var view map[string]any
	if err := json.Unmarshal(encoded, &view); err != nil {
		t.Fatal(err)
	}

	cell := func(row, level string) map[string]any {
		t.Helper()
		for _, entry := range view["cells"].([]any) {
			fields := entry.(map[string]any)
			if fields["row"] == row && fields["level"] == level {
				return fields
			}
		}
		t.Fatalf("the JSON holds no cell %s@%s", row, level)
		return nil
	}

	acceptHeld := cell("accept-held", "full")
	if acceptHeld["verdict"] != "held" || acceptHeld["shipped"] != "orch" || acceptHeld["unread_place"] != "the beam \"alpha\"" {
		t.Errorf("accept-held@full = %v; want verdict held, shipped orch, the unread place", acceptHeld)
	}
	if source, set := acceptHeld["source"]; set && source != "" {
		t.Errorf("accept-held@full source = %v; want none while a place is unread, since the unread place decided the verdict", source)
	}
	queueMove := cell("queue-move", "halts")
	if queueMove["verdict"] != "operator" || queueMove["shipped"] != "orch" || queueMove["unread_place"] != "the beam \"alpha\"" {
		t.Errorf("queue-move@halts = %v; want the narrowest verdict operator, shipped orch, the unread place", queueMove)
	}

	refused := view["refused"].([]any)
	if len(refused) != 1 || refused[0].(map[string]any)["way_forward"] != "give resume@full operator or orch" {
		t.Errorf("refused = %v; want the one refused override with its way forward", refused)
	}
	unread := view["unread_places"].([]any)
	if len(unread) != 1 || unread[0].(map[string]any)["way_forward"] != "make the worktree of \"alpha\" on this machine" {
		t.Errorf("unread_places = %v; want the one unread place with its way forward", unread)
	}

	readOverrides := stopclass.Reading{Level: reading.Level, Read: true, Overrides: reading.Overrides}
	if table := autonomyTable(readOverrides); !strings.Contains(table, "(set in "+boltFile+"; shipped orch)") {
		t.Errorf("table without an unread place does not name the override's source:\n%s", table)
	}
}

func TestOverviewAutonomyTable_MatchesTheRenderer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	data, err := os.ReadFile(filepath.Join(scankit.Root(t), "docs", "overview.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	want := autonomyTable(stopclass.Reading{})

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
