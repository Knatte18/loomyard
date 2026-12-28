// scan.go splits valid JSON text into the members of an object and the elements of an array, without decoding a value.

package jsonkeep

import (
	"encoding/json"
	"strings"
)

// jsonMember is one member of a JSON object: its decoded key, its source key text, and its raw value bytes.
type jsonMember struct {
	key    string
	rawKey []byte
	value  []byte
}

// objectMembers returns the members of the JSON object data in source order, and false when data is not an object.
// data must already be valid JSON, and each member's bytes alias data.
func objectMembers(data []byte) ([]jsonMember, bool) {
	var members []jsonMember
	isObject := eachMember(data, func(member jsonMember) { members = append(members, member) })
	return members, isObject
}

// arrayElements returns the raw elements of the JSON array data, and false when data is not an array.
// data must already be valid JSON, and each element aliases data.
func arrayElements(data []byte) ([][]byte, bool) {
	var elements [][]byte
	isArray := eachElement(data, func(element []byte) { elements = append(elements, element) })
	return elements, isArray
}

// eachMember calls visit with each member of the JSON object data, in order.
// It visits nothing and reports false when data is not an object.
// data must already be valid JSON, and each member's bytes alias data.
func eachMember(data []byte, visit func(member jsonMember)) bool {
	position := skipSpace(data, 0)
	if position >= len(data) || data[position] != '{' {
		return false
	}
	position++
	for {
		position = skipSpace(data, position)
		if data[position] == '}' {
			return true
		}
		if data[position] == ',' {
			position = skipSpace(data, position+1)
		}
		keyEnd := skipValue(data, position)
		rawKey := data[position:keyEnd]
		key := string(rawKey[1 : len(rawKey)-1])
		if strings.Contains(key, `\`) {
			if err := json.Unmarshal(rawKey, &key); err != nil {
				panic("jsonkeep: a key of valid JSON did not decode: " + err.Error())
			}
		}
		position = skipSpace(data, keyEnd)
		position = skipSpace(data, position+1)
		valueEnd := skipValue(data, position)
		visit(jsonMember{key: key, rawKey: rawKey, value: data[position:valueEnd]})
		position = valueEnd
	}
}

// eachElement calls visit with the raw value of each element of the JSON array data, in order.
// It visits nothing and reports false when data is not an array.
// data must already be valid JSON, and each value aliases data.
func eachElement(data []byte, visit func(value []byte)) bool {
	position := skipSpace(data, 0)
	if position >= len(data) || data[position] != '[' {
		return false
	}
	position++
	for {
		position = skipSpace(data, position)
		if data[position] == ']' {
			return true
		}
		if data[position] == ',' {
			position = skipSpace(data, position+1)
		}
		valueEnd := skipValue(data, position)
		visit(data[position:valueEnd])
		position = valueEnd
	}
}

// skipSpace returns the index of the first byte at or after position that is not JSON whitespace.
func skipSpace(data []byte, position int) int {
	for position < len(data) && (data[position] == ' ' || data[position] == '\t' || data[position] == '\n' || data[position] == '\r') {
		position++
	}
	return position
}

// skipValue returns the index just past the JSON value that starts at position in valid JSON data.
func skipValue(data []byte, position int) int {
	depth := 0
	for position < len(data) {
		switch data[position] {
		case '"':
			position++
			for data[position] != '"' {
				if data[position] == '\\' {
					position++
				}
				position++
			}
			if depth == 0 {
				return position + 1
			}
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return position
			}
			depth--
			if depth == 0 {
				return position + 1
			}
		case ',', ' ', '\t', '\n', '\r':
			if depth == 0 {
				return position
			}
		}
		position++
	}
	return position
}
