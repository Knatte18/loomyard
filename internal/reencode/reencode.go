// Package reencode converts text in a named legacy encoding to UTF-8 without loss.
// A conversion that would lose or change a byte is refused, so its result always converts back to the original bytes.
//
// The package does no I/O: it takes a text's bytes and returns the new ones.
package reencode

import (
	"bytes"
	"errors"
	"fmt"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/unicode"
)

// ToUTF8 returns content, a text in the encoding of the IANA-registered name encodingName, as UTF-8.
// Every character is kept, line endings and a byte order mark included.
// Content of ASCII bytes alone comes back unchanged from an encoding that extends ASCII.
func ToUTF8(content []byte, encodingName string) ([]byte, error) {
	source, err := sourceEncoding(encodingName)
	if err != nil {
		return nil, err
	}
	if holdsUTF8(content) || (isPlainASCII(content) && !extendsASCII(source)) {
		return nil, errors.New("the content is UTF-8 already, and converting it again would garble it")
	}

	text, err := source.NewDecoder().Bytes(content)
	if err != nil {
		return nil, fmt.Errorf("decode from %s: %w", encodingName, err)
	}
	restored, err := source.NewEncoder().Bytes(text)
	if err != nil || !bytes.Equal(restored, content) {
		return nil, fmt.Errorf("the content does not decode from %s and encode back to the same bytes, first at byte offset %d",
			encodingName, firstLostByte(source, content, text))
	}
	return text, nil
}

// sourceEncoding returns the encoding registered under name, in any letter case.
func sourceEncoding(name string) (encoding.Encoding, error) {
	source, err := ianaindex.IANA.Encoding(name)
	if err != nil {
		return nil, fmt.Errorf("%q is no encoding name IANA registers; give one such as iso-8859-1, windows-1252, shift_jis or utf-16le", name)
	}
	if source == nil {
		return nil, fmt.Errorf("converting from the encoding %q is not supported", name)
	}
	// This decoder consumes a byte order mark, and the encoder writes a big-endian one whatever the input held.
	if source == unicode.UTF16(unicode.BigEndian, unicode.UseBOM) {
		return nil, fmt.Errorf("%q does not name the byte order; give utf-16le or utf-16be", name)
	}
	return source, nil
}

// holdsUTF8 reports whether content is valid UTF-8 with a character outside ASCII.
// Content of ASCII bytes alone does not count, since text in an encoding that is not UTF-8 can be such bytes too.
func holdsUTF8(content []byte) bool {
	isMultibyte := func(b rune) bool { return b >= utf8.RuneSelf }
	return utf8.Valid(content) && bytes.ContainsFunc(content, isMultibyte)
}

// isPlainASCII reports whether content is not empty and every byte of it is an ASCII character other than NUL.
func isPlainASCII(content []byte) bool {
	isOther := func(b rune) bool { return b == 0 || b >= utf8.RuneSelf }
	return len(content) > 0 && !bytes.ContainsFunc(content, isOther)
}

// extendsASCII reports whether source reads ASCII bytes as the same ASCII characters.
func extendsASCII(source encoding.Encoding) bool {
	// Two bytes make one whole UTF-16 code unit.
	probe := []byte("aa")
	decoded, err := source.NewDecoder().Bytes(probe)
	return err == nil && bytes.Equal(decoded, probe)
}

// firstLostByte returns the offset of the first byte of content that text, its decoded form, does not encode back to.
func firstLostByte(source encoding.Encoding, content, text []byte) int {
	// An encoder that replaces what it cannot encode runs to the end, so the first difference is the first lost byte.
	restored, _ := encoding.ReplaceUnsupported(source.NewEncoder()).Bytes(text)
	offset := 0
	for offset < min(len(content), len(restored)) && content[offset] == restored[offset] {
		offset++
	}
	return offset
}
