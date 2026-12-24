// payload.go declares payloadKeys, the keys one payload object accepts, and the payload keys of each store verb.
// It also declares payloadLegend, the one statement of the grammar for a payload command's `{…}` Use token.

package boardcli

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// payloadLegend states the grammar of a board payload command's `{…}` Use token.
const payloadLegend = "A payload is one JSON object as a single quoted argument; ? marks an optional key, a|b exactly one of the keys, <task> stands for upsert's payload, and an unknown key is refused. A payload naming one entry by slug|id|handle may instead be the bare handle, such as B4, or the bare slug, such as my-task. A writing verb's \"why\" is one line saying why, which the hub's event record keeps with the write."

// whyKey is the optional key holding one line that says why the write is made.
const whyKey = "why"

// withWhy returns keys with the optional why key added.
func withWhy(keys payloadKeys) payloadKeys {
	keys.optional = append(slices.Clone(keys.optional), whyKey)
	return keys
}

// takeWhy removes the why key from fields and returns its text, empty when the payload carries none.
func takeWhy(fields map[string]any) (string, error) {
	value, given := fields[whyKey]
	if !given {
		return "", nil
	}
	delete(fields, whyKey)
	why, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", whyKey)
	}
	return why, nil
}

// payloadKeys declares the keys one payload object accepts, spelled as the `{…}` Use token spells them.
type payloadKeys struct {
	required []string
	optional []string
	// exclusive holds groups of keys of which exactly one must be present.
	exclusive [][]string
	// nested declares, for a key whose value is an object or an array of objects, that object's own keys.
	nested map[string]payloadKeys
}

// accepts reports whether k declares key.
func (k payloadKeys) accepts(key string) bool {
	if slices.Contains(k.required, key) || slices.Contains(k.optional, key) {
		return true
	}
	for _, group := range k.exclusive {
		if slices.Contains(group, key) {
			return true
		}
	}
	return false
}

// refuseUnknownKey returns the unknown-field refusal for a key of fields that k does not declare.
// It returns nil when k declares them all.
func refuseUnknownKey[V any](k payloadKeys, fields map[string]V) error {
	for key := range fields {
		if !k.accepts(key) {
			return fmt.Errorf("unknown field: %q", key)
		}
	}
	return nil
}

// entrySelector lists the keys, exactly one of which names the entry a payload addresses.
var entrySelector = []string{"slug", "id", "handle"}

// lookupPayload accepts exactly one of the keys slug, id or handle.
var lookupPayload = payloadKeys{exclusive: [][]string{entrySelector}}

// removePayload accepts the optional why and exactly one of the keys slug, id or handle.
var removePayload = withWhy(lookupPayload)

// renamePayload requires the key to, accepts the optional why, and accepts exactly one of the keys slug, id or handle.
var renamePayload = payloadKeys{required: []string{"to"}, optional: []string{whyKey}, exclusive: [][]string{entrySelector}}

// setStatusPayload requires the key status and accepts exactly one of the keys slug, id or handle.
var setStatusPayload = payloadKeys{required: []string{"status"}, exclusive: [][]string{entrySelector}}

// setStatusCommandPayload requires the key status, accepts the optional why,
// and accepts exactly one of the keys slug, id or handle.
var setStatusCommandPayload = withWhy(setStatusPayload)

// setDepsPayload requires the key depends_on, accepts the optional why,
// and accepts exactly one of the keys slug, id or handle.
var setDepsPayload = payloadKeys{required: []string{"depends_on"}, optional: []string{whyKey}, exclusive: [][]string{entrySelector}}

// promotePayload accepts the optional keys depends_on and why, and exactly one of the keys slug, id or handle.
var promotePayload = payloadKeys{optional: []string{"depends_on", whyKey}, exclusive: [][]string{entrySelector}}

// queuePlaceKeys lists the keys, exactly one of which says where a queue payload puts its task.
var queuePlaceKeys = []string{"before", "after", "to"}

// queuePayload accepts the optional why, exactly one of the keys slug, id or handle,
// and exactly one of the keys before, after or to.
var queuePayload = payloadKeys{optional: []string{whyKey}, exclusive: [][]string{entrySelector, queuePlaceKeys}}

// upsertPayload accepts one task object with the keys the upsert takes.
var upsertPayload = func() payloadKeys {
	required, optional := boardengine.UpsertPayloadKeys()
	return payloadKeys{required: required, optional: optional}
}()

// upsertCommandPayload accepts one task object and the optional why.
var upsertCommandPayload = withWhy(upsertPayload)

// upsertBatchPayload requires the key tasks, a list of task objects, and accepts the optional why.
var upsertBatchPayload = payloadKeys{required: []string{"tasks"}, optional: []string{whyKey}, nested: map[string]payloadKeys{"tasks": upsertPayload}}

// mergePayload requires the key upsert, a task object, and accepts the optional keys remove_slugs, set_status and why.
var mergePayload = payloadKeys{
	required: []string{"upsert"},
	optional: []string{"remove_slugs", "set_status", whyKey},
	nested:   map[string]payloadKeys{"upsert": upsertPayload, "set_status": setStatusPayload},
}
