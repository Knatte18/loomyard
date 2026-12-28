// Package jsonc reads JSON with comments, as VS Code settings and tsconfig files are written.
// It turns such a document into plain JSON that a standard decoder takes.
package jsonc

import "bytes"

// utf8BOM is the byte order mark a document may open with.
var utf8BOM = []byte("\xef\xbb\xbf")

// Strip returns data without its leading byte order mark, comments and trailing commas.
// A block comment leaves a space, so the values on its two sides stay apart.
// String contents are left untouched.
func Strip(data []byte) []byte {
	return dropTrailingCommas(dropComments(bytes.TrimPrefix(data, utf8BOM)))
}

// dropComments returns data with its `//` and `/* */` comments outside strings removed.
func dropComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		switch {
		case data[i] == '"':
			end := stringEnd(data, i)
			out = append(out, data[i:end]...)
			i = end
		case bytes.HasPrefix(data[i:], []byte("//")):
			end := bytes.IndexByte(data[i:], '\n')
			if end < 0 {
				return out
			}
			i += end
		case bytes.HasPrefix(data[i:], []byte("/*")):
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			out = append(out, ' ')
			i += 2 + end + 2
		default:
			out = append(out, data[i])
			i++
		}
	}
	return out
}

// dropTrailingCommas returns data with each comma outside strings that only whitespace parts from a bracket removed.
func dropTrailingCommas(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		switch data[i] {
		case '"':
			end := stringEnd(data, i)
			out = append(out, data[i:end]...)
			i = end
		case ',':
			next := bytes.TrimLeft(data[i+1:], " \t\r\n")
			if len(next) == 0 || next[0] != '}' && next[0] != ']' {
				out = append(out, ',')
			}
			i++
		default:
			out = append(out, data[i])
			i++
		}
	}
	return out
}

// stringEnd returns the index just past the JSON string that opens at data[start], or len(data) for one left open.
func stringEnd(data []byte, start int) int {
	for i := start + 1; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(data)
}
