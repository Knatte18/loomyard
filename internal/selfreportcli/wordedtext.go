// wordedtext.go splits a text into words and finds a name in it, however the name's words are joined:
// by case changes, dashes, underscores, white space or a line break.

package selfreportcli

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// joint says what stands before a character of a text.
type joint int

// The joints between two characters.
const (
	insideWord joint = iota
	// wordStart is a case change, a neighbor that is no letter or digit, or an end of the text.
	wordStart
	// separated is a run of dashes, underscores and white space.
	separated
)

// wordedText is a text with the places where its words start.
type wordedText struct {
	text string
	// joined is the text in lower case without its separators.
	joined string
	// joints holds what stands before each byte of joined, and before its end.
	joints []joint
	// offsets holds the offset in text of the character each byte of joined comes from, and the length of text last.
	offsets []int
}

// place is the span of text from the byte offset start up to end.
type place struct{ start, end int }

// splitWords returns text with its words told apart.
func splitWords(text string) wordedText {
	worded := wordedText{text: text}
	var joined strings.Builder
	before, previous := wordStart, rune(0)
	for offset := 0; offset < len(text); {
		r, width := utf8.DecodeRuneInString(text[offset:])
		next, _ := utf8.DecodeRuneInString(text[offset+width:])
		if isSeparator(r) {
			before = separated
		} else {
			if before != separated && startsWord(previous, r, next) {
				before = wordStart
			}
			lowered := string(unicode.ToLower(r))
			joined.WriteString(lowered)
			for range len(lowered) {
				worded.joints = append(worded.joints, before)
				worded.offsets = append(worded.offsets, offset)
				before = insideWord
			}
		}
		previous = r
		offset += width
	}
	worded.joined = joined.String()
	worded.joints = append(worded.joints, wordStart)
	worded.offsets = append(worded.offsets, len(text))
	return worded
}

// addWordStarts adds to the text the word starts of other, which is the same text in another case.
func (t wordedText) addWordStarts(other wordedText) {
	for i, before := range other.joints {
		if t.joints[i] == insideWord {
			t.joints[i] = before
		}
	}
}

// isOneWord reports whether the text has no word start after its first character.
func (t wordedText) isOneWord() bool {
	inner := t.joints[1 : len(t.joints)-1]
	return !slices.ContainsFunc(inner, func(before joint) bool { return before != insideWord })
}

// placesOf returns each place where the words of name stand in a row as whole words, in ascending order.
// The name holds at least one letter or digit.
func (t wordedText) placesOf(name wordedText) []place {
	var places []place
	for from := 0; ; {
		index := strings.Index(t.joined[from:], name.joined)
		if index < 0 {
			return places
		}
		start := from + index
		end := start + len(name.joined)
		if t.joints[start] != insideWord && t.joints[end] != insideWord && t.isSeparatedLike(name, start) {
			_, width := utf8.DecodeRuneInString(t.text[t.offsets[end-1]:])
			places = append(places, place{t.offsets[start], t.offsets[end-1] + width})
		}
		from = start + 1
	}
}

// isSeparatedLike reports whether the match of name at start of joined has separators only where a word of name starts.
func (t wordedText) isSeparatedLike(name wordedText, start int) bool {
	for i := 1; i < len(name.joined); i++ {
		if t.joints[start+i] == separated && name.joints[i] == insideWord {
			return false
		}
	}
	return true
}

// widened returns at with the letters, digits, dashes and underscores that touch it on either side.
func (t wordedText) widened(at place) place {
	return place{
		start: len(strings.TrimRightFunc(t.text[:at.start], isSlugRune)),
		end:   len(t.text) - len(strings.TrimLeftFunc(t.text[at.end:], isSlugRune)),
	}
}

// isSeparator reports whether r can stand between two words of a name.
func isSeparator(r rune) bool { return r == '_' || unicode.IsSpace(r) || unicode.Is(unicode.Pd, r) }

// startsWord reports whether a word starts at r, which stands directly between previous and next.
func startsWord(previous, r, next rune) bool {
	if !isLetterOrDigit(previous) || !isLetterOrDigit(r) {
		return true
	}
	return unicode.IsUpper(r) && (!unicode.IsUpper(previous) || unicode.IsLower(next))
}
