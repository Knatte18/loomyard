// swap.go replaces one word by another in a text of any language and keeps the case of each occurrence.

package rewriteengine

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// standing says how a match of the word stands in the text around it.
type standing int

const (
	// standsAlone is a token of its own, or a part of an identifier that case, a digit or punctuation sets off.
	standsAlone standing = iota
	// standsInside is a part of a longer word, such as "host" in "ghost".
	standsInside
	// standsDoubtful may be the word or a part of another, such as "host" in "hostname".
	standsDoubtful
)

// swap is one replacement of a word by another.
type swap struct {
	from string
	// forms holds the lowercase, uppercase and capitalised form of the word and of its replacement, in that order.
	forms [3]struct{ from, to string }
	skips []*regexp.Regexp
}

// The indexes of a swap's forms.
const (
	lowerForm = iota
	upperForm
	titleForm
)

// NewSwap returns the edit that replaces the word from by the word to, each made of letters and digits.
// An occurrence written in lowercase, in uppercase or with a capital first letter keeps that case.
// The new word takes the case of each occurrence, so capitals inside to are lost.
// An occurrence on a line that one of skips matches is left as written and listed as skipped.
// One that may be a part of another word, or has another mix of cases, is left as written and listed as doubtful.
// An uppercase from of one letter is doubtful too, since it may as well be capitalised.
// The edit refuses a text it cannot read as UTF-8, and one it cannot restore byte for byte from the result.
func NewSwap(from, to string, skips []*regexp.Regexp) (func(content string) TextEdit, error) {
	for _, word := range []string{from, to} {
		if !isWord(word) {
			return nil, fmt.Errorf("%q is no word: give one word of letters and digits that starts with a letter", word)
		}
	}
	s := swap{from: from, skips: skips}
	for form, inCase := range map[int]func(string) string{lowerForm: strings.ToLower, upperForm: strings.ToUpper, titleForm: capitalised} {
		s.forms[form].from, s.forms[form].to = inCase(from), inCase(to)
	}
	return s.apply, nil
}

// isWord reports whether text is made of letters and digits and starts with a letter.
func isWord(text string) bool {
	first, _ := utf8.DecodeRuneInString(text)
	return unicode.IsLetter(first) && !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// capitalised returns word with its first letter in uppercase and the others in lowercase.
func capitalised(word string) string {
	_, size := utf8.DecodeRuneInString(word)
	return strings.ToUpper(word[:size]) + strings.ToLower(word[size:])
}

// replacement is one swapped occurrence: the offsets of the new word in the result, and the word it took the place of.
type replacement struct {
	start, end int
	old        string
}

// apply swaps the word in content.
func (s swap) apply(content string) TextEdit {
	if !utf8.ValidString(content) {
		return TextEdit{Refusal: notUTF8}
	}
	var edit TextEdit
	var out strings.Builder
	var replaced []replacement
	runes := utf8.RuneCountInString(s.from)
	copied := 0
	for at := 0; at < len(content); {
		// Case may change the length of a letter in bytes, so the candidate is measured in letters.
		candidate := firstRunes(content[at:], runes)
		standing, to := standsInside, ""
		if strings.EqualFold(candidate, s.from) {
			standing, to = s.judge(content, at, at+len(candidate))
		}
		if standing == standsInside {
			_, size := utf8.DecodeRuneInString(content[at:])
			at += size
			continue
		}
		place := placeAt(content, at)
		switch {
		case s.skipsLine(place.Text):
			edit.Skipped = append(edit.Skipped, place)
		case standing == standsDoubtful:
			edit.Doubtful = append(edit.Doubtful, place)
		default:
			out.WriteString(content[copied:at])
			replaced = append(replaced, replacement{start: out.Len(), end: out.Len() + len(to), old: candidate})
			out.WriteString(to)
			copied = at + len(candidate)
		}
		at += len(candidate)
	}
	out.WriteString(content[copied:])
	edit.Text = out.String()
	if undone(edit.Text, replaced) != content {
		return TextEdit{Refusal: "the swap cannot be undone byte for byte"}
	}
	return edit
}

// firstRunes returns the first count characters of text, or all of it when it has fewer.
func firstRunes(text string, count int) string {
	end := 0
	for ; count > 0 && end < len(text); count-- {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	return text[:end]
}

// judge returns how the match content[start:end] stands in content, and the new word in its case when it stands alone.
func (s swap) judge(content string, start, end int) (standing, string) {
	before, _ := utf8.DecodeLastRuneInString(content[:start])
	last, _ := utf8.DecodeLastRuneInString(content[start:end])
	after, _ := utf8.DecodeRuneInString(content[end:])
	form := 0
	for form < len(s.forms) && s.forms[form].from != content[start:end] {
		form++
	}
	// A mark belongs to a letter, and a letter without case does not show where a word ends.
	doubtful := unicode.IsMark(before) || unicode.IsMark(after) || isCaseless(before) || isCaseless(after) ||
		unicode.IsDigit(last) && unicode.IsDigit(after)
	// Only a letter with a case shows that the match continues a word.
	afterCasedLetter := unicode.IsLetter(before) && !isCaseless(before)
	switch form {
	case lowerForm:
		if afterCasedLetter {
			return standingAfterLetter(content, start), ""
		}
		doubtful = doubtful || unicode.IsDigit(before) || unicode.IsLower(after)
	case upperForm:
		if unicode.IsUpper(before) {
			return standsInside, ""
		}
		// A word of one letter is written alike in uppercase and capitalised, so its replacement may be either.
		ambiguous := s.forms[upperForm].from == s.forms[titleForm].from && s.forms[upperForm].to != s.forms[titleForm].to
		doubtful = doubtful || ambiguous || unicode.IsLetter(after)
	case titleForm:
		doubtful = doubtful || unicode.IsLower(after)
	default:
		if afterCasedLetter {
			return standingAfterLetter(content, start), ""
		}
		doubtful = true
	}
	if doubtful {
		return standsDoubtful, ""
	}
	return standsAlone, s.forms[form].to
}

// isCaseless reports whether r is a letter that is neither uppercase, lowercase nor title case.
func isCaseless(r rune) bool {
	return unicode.IsLetter(r) && !unicode.IsUpper(r) && !unicode.IsLower(r) && !unicode.IsTitle(r)
}

// standingAfterLetter returns how a match at the offset start of content stands when a letter comes right before it.
func standingAfterLetter(content string, start int) standing {
	// The letter of an escape in a string literal, such as \n, is no part of a word.
	if start >= 2 && content[start-2] == '\\' && strings.IndexByte("abfnrtv", content[start-1]) >= 0 {
		return standsDoubtful
	}
	return standsInside
}

// skipsLine reports whether one of the patterns to skip matches line.
func (s swap) skipsLine(line string) bool {
	for _, skip := range s.skips {
		if skip.MatchString(line) {
			return true
		}
	}
	return false
}

// placeAt returns the line of content that holds the offset at.
func placeAt(content string, at int) Place {
	start := strings.LastIndexByte(content[:at], '\n') + 1
	line, _, _ := strings.Cut(content[start:], "\n")
	return Place{Line: 1 + strings.Count(content[:at], "\n"), Text: strings.TrimSuffix(line, "\r")}
}

// undone returns text with the old word back in the place of each replacement; replaced is in the order of the text.
func undone(text string, replaced []replacement) string {
	var out strings.Builder
	copied := 0
	for _, r := range replaced {
		out.WriteString(text[copied:r.start])
		out.WriteString(r.old)
		copied = r.end
	}
	out.WriteString(text[copied:])
	return out.String()
}
