// autonomytable.go renders the settlement table's action rows with each config key named in full.
// The orch's autonomy role files and the overview carry the result.

package orchengine

import (
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomyTableMarker is the one marker of each autonomy role file.
// RenderRoleFile fills it with a rendering of the settlement table.
const autonomyTableMarker = "autonomy_table"

// autonomyTableKeys maps each setting key an action row names to its display name.
func autonomyTableKeys() map[stopclass.SettingKey]string {
	beamKey := func(key string) string { return configengine.KeyName(beamsetting.Module, key) }
	return map[stopclass.SettingKey]string{
		stopclass.KeyAutonomy:              beamKey(beamsetting.AutonomyKey),
		stopclass.KeyTriageCadence:         beamKey(beamsetting.TriageCadenceKey),
		stopclass.KeyTriageTypes:           beamKey(beamsetting.TriageTypesKey),
		stopclass.KeyTriageBatchMin:        beamKey(beamsetting.TriageBatchMinKey),
		stopclass.KeyTriageBatchCount:      beamKey(beamsetting.TriageBatchCountKey),
		stopclass.KeyDiscussionInteractive: loomengine.DiscussionInteractiveKeyName(),
		stopclass.KeyRaddleAutoApprove:     loomengine.RaddleAutoApproveKeyName(),
		stopclass.KeyDriftJudgeAskParent:   driftengine.JudgeAskParentKeyName(),
		stopclass.KeyOrchWakeBatched:       beamKey(beamsetting.OrchWakeBatchedKey),
		stopclass.KeyReportBatchMin:        beamKey(beamsetting.ReportBatchMinKey),
	}
}

// AutonomyTable returns the settlement table's action rows as one markdown table, every config key named in full.
// The orch's levels role file carries it, and the overview's copy of it is compared with this output.
func AutonomyTable() string {
	return stopclass.RenderActions(autonomyTableKeys())
}

// AutonomyTableAt returns the column of level as one markdown table, every config key named in full.
// It holds only the rows on which the orch or the operator takes a step at level.
// The orch's autonomy role file carries it for the orch's own level.
func AutonomyTableAt(level stopclass.Level) string {
	return stopclass.RenderActionsAt(autonomyTableKeys(), level)
}
