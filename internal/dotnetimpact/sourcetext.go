// sourcetext.go gives the text of a source file in UTF-8, whichever Unicode encoding its byte order mark names.

package dotnetimpact

import (
	"bytes"
	"encoding/binary"
	"unicode/utf16"
)

// The byte order marks that open a file in UTF-16.
var (
	littleEndianMark = []byte{0xFF, 0xFE}
	bigEndianMark    = []byte{0xFE, 0xFF}
)

// utf8Text returns the text of data in UTF-8, without the byte order mark of UTF-16.
// Data that opens with no such mark is returned as it is.
func utf8Text(data []byte) []byte {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, littleEndianMark):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, bigEndianMark):
		order = binary.BigEndian
	default:
		return data
	}
	units := make([]uint16, 0, len(data)/2)
	for rest := data[2:]; len(rest) >= 2; rest = rest[2:] {
		units = append(units, order.Uint16(rest))
	}
	return []byte(string(utf16.Decode(units)))
}
