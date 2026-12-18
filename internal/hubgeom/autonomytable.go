// autonomytable.go names the config keys the settlement table's rows cite, as the table shows them.

package hubgeom

import (
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// AutonomyTableKeys maps each setting key an action row of the settlement table names to its full config key name.
func AutonomyTableKeys() map[stopclass.SettingKey]string {
	beamKey := func(key string) string { return configengine.KeyName(beamsetting.Module, key) }
	return map[stopclass.SettingKey]string{
		stopclass.KeyAutonomy:              beamKey(beamsetting.AutonomyKey),
		stopclass.KeyAutonomyCells:         beamKey(beamsetting.AutonomyCellsKey),
		stopclass.KeyTriageCadence:         beamKey(beamsetting.TriageCadenceKey),
		stopclass.KeyTriageTypes:           beamKey(beamsetting.TriageTypesKey),
		stopclass.KeyTriageQuietMin:        beamKey(beamsetting.TriageQuietMinKey),
		stopclass.KeyTriageBatchMin:        beamKey(beamsetting.TriageBatchMinKey),
		stopclass.KeyTriageBatchCount:      beamKey(beamsetting.TriageBatchCountKey),
		stopclass.KeyDiscussionInteractive: loomengine.FullKeyName(loomengine.DiscussionInteractiveKey),
		stopclass.KeyRaddleAutoApprove:     loomengine.FullKeyName(loomengine.RaddleAutoApproveKey),
		stopclass.KeyDriftJudgeAskParent:   configengine.KeyName(driftengine.ConfigModule, driftengine.KeyJudgeAskParent),
		stopclass.KeyOrchWakeBatched:       beamKey(beamsetting.OrchWakeBatchedKey),
		stopclass.KeyReportBatchMin:        beamKey(beamsetting.ReportBatchMinKey),
		stopclass.KeyMaxRuns:               configengine.KeyName(beamsetting.Module, dobbyengine.MaxRunsKey),
		stopclass.KeyGateHost:              beamKey(beamsetting.GateHostKey),
		stopclass.KeyIntakeTrustedLogins:   configengine.KeyName("board", boardengine.IntakeTrustedLoginsKey),
	}
}
