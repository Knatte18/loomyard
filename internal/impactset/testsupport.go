// testsupport.go tells the units of code that serve tests alone from production code, whatever the language:
// a unit is what one language builds or imports as a whole, such as a package, a project or a file.

package impactset

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// testWord opens every word that says a path serves tests, such as `testing` or `TestSupport`.
const testWord = "test"

// NamesTests reports whether a word of the path name opens with `test`, in any case.
// A word starts after a character that is no letter, and at an upper-case letter that opens a new word in camel case.
func NamesTests(name string) bool {
	previous := rune(0)
	for i, r := range name {
		if len(name)-i >= len(testWord) && strings.EqualFold(name[i:i+len(testWord)], testWord) && startsWord(previous, r, name[i+1:]) {
			return true
		}
		previous = r
	}
	return false
}

// startsWord reports whether the letter r opens a word between the character before it and the text after it.
func startsWord(before, r rune, after string) bool {
	if !unicode.IsLetter(before) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(after)
	return unicode.IsUpper(r) && (unicode.IsLower(before) || unicode.IsLower(next))
}

// TestSupport returns the units that serve tests alone.
// Such a unit is a candidate that a test uses, directly or through other such units.
// Only tests and other such units use it, and it may be a test itself.
// users maps a unit to the units that use it; a unit's use of itself is ignored.
// A production library whose one user is its test project looks the same by its users.
// So candidate must say whether something else about a unit marks it as test code.
func TestSupport(users map[string][]string, isTest, candidate func(unit string) bool) map[string]bool {
	support := map[string]bool{}
	for unit := range users {
		if candidate(unit) {
			support[unit] = true
		}
	}
	for shrunk := true; shrunk; {
		shrunk = false
		for unit := range support {
			if usedOutsideTests(unit, users[unit], support, isTest) {
				delete(support, unit)
				shrunk = true
			}
		}
	}
	return reachedByTests(users, support, isTest)
}

// usedOutsideTests reports whether one of users, unit left out, is neither a test nor a unit of support.
func usedOutsideTests(unit string, users []string, support map[string]bool, isTest func(unit string) bool) bool {
	return slices.ContainsFunc(users, func(user string) bool { return user != unit && !isTest(user) && !support[user] })
}

// reachedByTests returns the units of support that a test other than the unit uses, directly or through other such units.
func reachedByTests(users map[string][]string, support map[string]bool, isTest func(unit string) bool) map[string]bool {
	reached := map[string]bool{}
	for grown := true; grown; {
		grown = false
		for unit := range support {
			if !reached[unit] && slices.ContainsFunc(users[unit], func(user string) bool { return user != unit && (isTest(user) || reached[user]) }) {
				reached[unit] = true
				grown = true
			}
		}
	}
	return reached
}
