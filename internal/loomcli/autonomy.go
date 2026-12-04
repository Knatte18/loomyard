// autonomy.go wraps the setting lookup so a key the run's autonomy level forces answers its forced value.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomySettingLookup wraps lookup so a loom, motif or drift key the run's autonomy forces answers its forced value.
// A key is forced where the settlement table's row for its feature reads lym at the run's level:
// the raddle proposal row for loom's key, the Discussion row for motif's and the Drift judge row for drift's.
// level is read on each forced key's call, never captured.
// Every other call goes to lookup.
func autonomySettingLookup(lookup func(module, key string) (any, error), level func() stopclass.Level) func(module, key string) (any, error) {
	return func(module, key string) (any, error) {
		var value, forced bool
		var action stopclass.Action
		switch module {
		case "loom":
			value, forced = loomengine.AutonomyForcedSetting(module, key)
			action = stopclass.ActionRaddleProposal
		case loomengine.MotifModule:
			value, forced = loomengine.AutonomyForcedSetting(module, key)
			action = stopclass.ActionDiscussion
		case "drift":
			value, forced = driftengine.AutonomyForcedSetting(key)
			action = stopclass.ActionDriftJudge
		}
		if forced && stopclass.Decide(action, level(), true) == stopclass.VerdictLym {
			return value, nil
		}
		return lookup(module, key)
	}
}
