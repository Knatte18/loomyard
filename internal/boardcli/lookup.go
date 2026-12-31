// lookup.go reads which entry a verb's argument addresses, by its slug, id or handle.

package boardcli

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// resolveLookup decodes a payload that addresses one entry by slug, id or handle.
// It validates the payload against keys and returns the selector and the decoded map.
// keys declares the slug|id|handle group and any further keys;
// each of its required keys must be present, and a null value counts as present.
// A raw payload that is a bare handle, such as B4, reads as {"handle":"B4"}.
// Any other bare slug, such as my-task, reads as {"slug":"my-task"}.
func resolveLookup(raw []byte, keys payloadKeys) (any, map[string]any, error) {
	var m map[string]any
	if _, _, ok := boardengine.ParseHandle(string(raw)); ok {
		m = map[string]any{"handle": string(raw)}
	} else if isBareSlug(string(raw)) {
		m = map[string]any{"slug": string(raw)}
	} else if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, fmt.Errorf("invalid json: %v", err)
	}
	if err := refuseUnknownKey(keys, m); err != nil {
		return nil, nil, err
	}
	selector, err := lookupSelector(m)
	if err != nil {
		return nil, nil, err
	}
	for _, key := range keys.required {
		if _, ok := m[key]; !ok {
			return nil, nil, fmt.Errorf("missing required field: %s", key)
		}
	}
	return selector, m, nil
}

// isBareSlug reports whether raw has the shape of a slug standing alone:
// a letter or digit first, then only letters, digits, hyphens, underscores and dots, with a letter among them.
// No JSON object has that shape, so the reading never shadows a payload, and a number alone is no slug.
func isBareSlug(raw string) bool {
	for i, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		if i == 0 || !(r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return strings.ContainsFunc(raw, unicode.IsLetter)
}

// lookupSelector returns the selector that m addresses.
// The selector is the slug string, the integral float64 id, or the boardengine.Handle.
// m must hold exactly one of slug, id or handle.
func lookupSelector(m map[string]any) (any, error) {
	given := 0
	for _, key := range entrySelector {
		if _, ok := m[key]; ok {
			given++
		}
	}
	if given == 0 {
		return nil, fmt.Errorf("one of slug, id or handle is required")
	}
	if given > 1 {
		return nil, fmt.Errorf("only one of slug, id or handle may be given")
	}

	if handleVal, hasHandle := m["handle"]; hasHandle {
		handle, ok := handleVal.(string)
		if !ok {
			return nil, fmt.Errorf("handle must be a string")
		}
		if _, _, ok := boardengine.ParseHandle(handle); !ok {
			return nil, fmt.Errorf("handle %q is not a letter followed by a number, such as T4: check it with lym board list --text", handle)
		}
		return boardengine.Handle(handle), nil
	}

	if _, hasSlug := m["slug"]; hasSlug {
		slugStr, ok := m["slug"].(string)
		if !ok || slugStr == "" {
			return nil, fmt.Errorf("slug must be a non-empty string")
		}
		return slugStr, nil
	}

	switch v := m["id"].(type) {
	case float64:
		if v != math.Trunc(v) {
			return nil, fmt.Errorf("id must be an integer")
		}
		return v, nil
	default:
		return nil, fmt.Errorf("id must be a number")
	}
}
