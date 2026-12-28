// unknown.go reads the keys a type does not declare out of a JSON object, and adds them back to its encoding.

package jsonkeep

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// UnknownMembers returns the members of the JSON object data whose key is not in known, each with its raw value.
// It returns nil when none is left or data is not an object.
// known holds lower-cased keys, and a key matches one in any case, as encoding/json matches a key to a field.
// data must already be valid JSON.
func UnknownMembers(data []byte, known map[string]bool) map[string]json.RawMessage {
	var unknown map[string]json.RawMessage
	eachMember(data, func(member jsonMember) {
		if known[strings.ToLower(member.key)] {
			return
		}
		if unknown == nil {
			unknown = map[string]json.RawMessage{}
		}
		unknown[member.key] = slices.Clone(member.value)
	})
	return unknown
}

// UnknownMembersOfList returns the unknown members of each element of the array data holds under listKey, in order.
// The elements' unknown members are those whose key is not in known, nil for an element with none.
// listKey matches in any case, and data must already be valid JSON.
func UnknownMembersOfList(data []byte, listKey string, known map[string]bool) []map[string]json.RawMessage {
	var list []byte
	eachMember(data, func(member jsonMember) {
		if strings.EqualFold(member.key, listKey) {
			list = member.value
		}
	})
	var unknown []map[string]json.RawMessage
	eachElement(list, func(element []byte) {
		unknown = append(unknown, UnknownMembers(element, known))
	})
	return unknown
}

// AppendUnknown returns the compact JSON object with the unknown members after its own, in sorted key order.
// An empty unknown returns object unchanged.
func AppendUnknown(object []byte, unknown map[string]json.RawMessage) ([]byte, error) {
	if len(unknown) == 0 {
		return object, nil
	}
	out := slices.Clone(object[:len(object)-1])
	needComma := string(object) != "{}"
	for _, key := range slices.Sorted(maps.Keys(unknown)) {
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		if needComma {
			out = append(out, ',')
		}
		needComma = true
		out = append(out, name...)
		out = append(out, ':')
		out = append(out, unknown[key]...)
	}
	return append(out, '}'), nil
}
