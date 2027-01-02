// reencode_test.go holds the property every conversion to UTF-8 has, over stored and fuzzed contents.

package reencode_test

import (
	"bytes"
	"testing"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/reencode"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// encodingNames are encodings of each kind: one byte a character, several, with escape sequences, and with NUL bytes.
var encodingNames = []string{
	"iso-8859-1", "windows-1252", "koi8-r", "ibm037",
	"shift_jis", "euc-jp", "euc-kr", "big5", "gb18030",
	"iso-2022-jp", "hz-gb-2312",
	"utf-16le", "utf-16be",
}

func FuzzToUTF8_ASecondRunChangesNothing(f *testing.F) {
	tiergate.Require(f, 0)
	for _, content := range []string{
		"", "plain\r\ntext\n", "abc\x00", "caf\xe9\r\n", "caf\xc3\xa9",
		"\x82\xa0\x82\xa2", "\x1b$B$\"\x1b(B", "a~~~~b", "~{VPND~}",
		"a\x00\xe9\x00", "?\x04@\x048\x04", "\x00a\x00\n",
	} {
		f.Add([]byte(content))
	}
	f.Fuzz(func(t *testing.T, content []byte) {
		for _, name := range encodingNames {
			text, err := reencode.ToUTF8(content, name)
			if err != nil {
				continue
			}
			if !utf8.Valid(text) {
				t.Errorf("ToUTF8(%q, %s) = %q; want valid UTF-8", content, name, text)
			}
			// ASCII text with that many control characters is also plausible UTF-16, so no rule tells the two apart.
			if 4*controlCharacters(text) > len(text) {
				continue
			}
			if again, err := reencode.ToUTF8(text, name); err == nil && !bytes.Equal(again, text) {
				t.Errorf("ToUTF8(%q, %s) = %q, and a second run = %q; want it refused or unchanged", content, name, text, again)
			}
		}
	})
}

// controlCharacters returns how many control characters text holds besides tab, LF and CR.
func controlCharacters(text []byte) int {
	count := 0
	for _, b := range text {
		if b < ' ' && b != '\t' && b != '\n' && b != '\r' {
			count++
		}
	}
	return count
}
