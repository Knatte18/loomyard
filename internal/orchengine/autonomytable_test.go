// autonomytable_test.go pins the overview's copy of the settlement table against the renderer's output.

package orchengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// autonomyTableKeys maps each setting key an action row names to its display name.
func autonomyTableKeys() map[stopclass.SettingKey]string {
	beamKey := func(key string) string { return configengine.KeyName(beamsetting.Module, key) }
	return map[stopclass.SettingKey]string{
		stopclass.KeyAutonomy:              beamKey(beamsetting.AutonomyKey),
		stopclass.KeyTriageCadence:         beamKey(beamsetting.TriageCadenceKey),
		stopclass.KeyTriageTypes:           beamKey(beamsetting.TriageTypesKey),
		stopclass.KeyTriageBatchMin:        beamKey(beamsetting.TriageBatchMinKey),
		stopclass.KeyTriageBatchCount:      beamKey(beamsetting.TriageBatchCountKey),
		stopclass.KeyDiscussionInteractive: loomengine.FullKeyName(loomengine.DiscussionInteractiveKey),
		stopclass.KeyRaddleAutoApprove:     loomengine.FullKeyName(loomengine.RaddleAutoApproveKey),
		stopclass.KeyDriftJudgeAskParent:   configengine.KeyName(driftengine.ConfigModule, driftengine.KeyJudgeAskParent),
		stopclass.KeyOrchWakeBatched:       beamKey(beamsetting.OrchWakeBatchedKey),
		stopclass.KeyReportBatchMin:        beamKey(beamsetting.ReportBatchMinKey),
	}
}

// AutonomyTable returns the settlement table's action rows as one markdown table, every config key named in full.
// The overview's copy of it is compared with this output.
func AutonomyTable() string {
	return stopclass.RenderActions(autonomyTableKeys())
}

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
	want := AutonomyTable()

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
