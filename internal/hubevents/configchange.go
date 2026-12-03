// configchange.go words a rewrite of one config layer file as one event per key it changed.

package hubevents

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// ConfigChangeDrafts returns one config-change event per key a program changed in one module's layer file.
// before and after are the file's bytes on either side of the rewrite, and a key has an event when its value differs.
// Each event names the key in full, its old and new value, and the layer; a key one side lacks reads as absent.
// A side that does not parse as YAML yields one event naming the module and layer with no key.
// actor and why are carried on every event.
func ConfigChangeDrafts(actor, module, layer string, before, after []byte, why string) []Draft {
	changes, err := configengine.ChangedKeys(before, after, before)
	if err != nil {
		return []Draft{{
			Actor: actor, Kind: KindConfigChange, Why: why,
			What: fmt.Sprintf("rewrote the %s config in the %s layer (keys unreadable: %v)", module, layer, err),
		}}
	}
	drafts := make([]Draft, 0, len(changes))
	for _, change := range changes {
		drafts = append(drafts, Draft{
			Actor: actor, Kind: KindConfigChange, Why: why,
			What: fmt.Sprintf("%s %s → %s in the %s layer", configengine.KeyName(module, change.Key), change.Base, change.Tip, layer),
		})
	}
	return drafts
}
