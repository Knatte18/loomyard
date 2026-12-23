// confignotice.go chooses which changed config keys the landing's notice names.

package landingshed

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
)

// namedConfigKeys returns the keys of one module's changed keys that may be meant for the parent, in their order.
// A beam key the worktree sets for itself is left out, such as its autonomy or its triage settings.
// A beam's landing also leaves out the beam's accounts and pull request setting,
// and every key neither the fork point nor the parent holds.
func namedConfigKeys(module string, keys []configengine.KeyChange, beamLanding bool) []configengine.KeyChange {
	ownKeys := []string{
		beamsetting.AutonomyKey, beamsetting.AutonomyCellsKey,
		beamsetting.TriageCadenceKey, beamsetting.TriageTypesKey, beamsetting.TriageQuietMinKey,
		beamsetting.TriageBatchMinKey, beamsetting.TriageBatchCountKey,
		beamsetting.TriageAgentKey, beamsetting.TriageAgentTimeoutMinKey,
		beamsetting.OrchWakeBatchedKey, beamsetting.ReportBatchMinKey,
		beamsetting.PiecerKey, beamsetting.PiecerTimeoutMinKey,
		beamsetting.AnswererKey, beamsetting.AnswererTimeoutMinKey,
	}
	if beamLanding {
		ownKeys = append(ownKeys, beamsetting.AccountKey, beamsetting.TaskAccountKey, beamsetting.PullRequestKey)
	}
	var named []configengine.KeyChange
	for _, key := range keys {
		ownKey := module == beamsetting.Module &&
			(slices.Contains(ownKeys, key.Key) || strings.HasPrefix(key.Key, beamsetting.AutonomyCellsKey+"."))
		if ownKey || beamLanding && key.Base == configengine.AbsentValue && key.Parent == configengine.AbsentValue {
			continue
		}
		named = append(named, key)
	}
	return named
}
