// configchange.go words a rewrite of one config layer file as one event per key it changed.

package hubevents

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// ConfigChangeDrafts returns one config-change event per key a program changed in one module's layer file.
// before and after are the file's bytes on either side of the rewrite, and a key has an event when its value differs.
// Each event names the key in full and the layer.
// In a tracked layer it also gives the old and new value, and a key one side lacks reads as absent.
// The machine and local layers are never committed, but the record the events go to is committed and pushed.
// Events of those two layers therefore carry no value.
// A side that does not parse as YAML yields one event naming the module and layer with no key;
// it quotes the parse error only for a tracked layer, since the error may quote a value.
// actor and why are carried on every event.
func ConfigChangeDrafts(actor, module, layer string, before, after []byte, why string) []Draft {
	untracked := layer == string(configengine.LayerMachine) || layer == string(configengine.LayerLocal)
	changes, err := configengine.ChangedKeys(before, after, before)
	if err != nil {
		what := fmt.Sprintf("rewrote the %s config in the %s layer (keys unreadable: %v)", module, layer, err)
		if untracked {
			what = fmt.Sprintf("rewrote the %s config in the %s layer (keys unreadable)", module, layer)
		}
		return []Draft{{Actor: actor, Kind: KindConfigChange, Why: why, What: what}}
	}
	drafts := make([]Draft, 0, len(changes))
	for _, change := range changes {
		key := configengine.KeyName(module, change.Key)
		what := fmt.Sprintf("%s %s → %s in the %s layer", key, change.Base, change.Tip, layer)
		if untracked {
			what = fmt.Sprintf("%s changed in the %s layer; its value is not recorded", key, layer)
		}
		drafts = append(drafts, Draft{Actor: actor, Kind: KindConfigChange, Why: why, What: what})
	}
	return drafts
}
