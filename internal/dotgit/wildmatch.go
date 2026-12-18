// wildmatch.go matches a path against a glob as git's wildmatch does with WM_PATHNAME.
// The gitdir and onbranch conditions of a config include match through it.

package dotgit

import (
	"errors"
	"strings"
)

// errGlobClass marks a glob holding a named character class, such as [:alpha:], which this matcher leaves to git.
var errGlobClass = errors.New("a glob holds a named character class")

// The outcomes of one match attempt, as git's wildmatch names them.
// An abort tells the callers above it how far up a failed match stops trying.
const (
	globMatch = iota
	globNoMatch
	globAbortAll
	globAbortToStarStar
	globClass
)

// matchGlob reports whether text matches pattern as git's wildmatch does with WM_PATHNAME.
// With fold set it matches as WM_CASEFOLD adds.
// A `*` and a `?` match no slash, and a `**` between slashes matches any number of directories.
// A bracket matches one byte of a set, and a backslash makes the next byte literal.
// It fails with errGlobClass for a named character class it meets.
func matchGlob(pattern, text string, fold bool) (bool, error) {
	switch matchGlobFrom(pattern, 0, text, 0, fold) {
	case globMatch:
		return true, nil
	case globClass:
		return false, errGlobClass
	}
	return false, nil
}

// matchGlobFrom matches pattern from pi against text from ti, as one call of git's dowild does.
// Its `**/` rule reads the pattern's start as pi.
func matchGlobFrom(pattern string, pi int, text string, ti int, fold bool) int {
	start := pi
	for ; pi < len(pattern); pi, ti = pi+1, ti+1 {
		pc := pattern[pi]
		if ti >= len(text) && pc != '*' {
			return globAbortAll
		}
		var tc byte
		if ti < len(text) {
			tc = text[ti]
		}
		if fold {
			tc, pc = lowerASCII(tc), lowerASCII(pc)
		}
		switch pc {
		case '\\':
			pi++
			if pi >= len(pattern) || tc != pattern[pi] {
				return globNoMatch
			}
		default:
			if tc != pc {
				return globNoMatch
			}
		case '?':
			if tc == '/' {
				return globNoMatch
			}
		case '*':
			outcome, nextPattern, nextText, done := matchGlobStar(pattern, start, pi, text, ti, tc, fold)
			if done {
				return outcome
			}
			pi, ti = nextPattern, nextText
		case '[':
			outcome, next := matchGlobBracket(pattern, pi, tc, fold)
			if outcome != globMatch {
				return outcome
			}
			pi = next
		}
	}
	if ti < len(text) {
		return globNoMatch
	}
	return globMatch
}

// matchGlobStar matches the star at pi, with tc the text byte at ti, for a call whose pattern starts at start.
// done reports an outcome for the whole call.
// Otherwise a lone star matched up to the next slash:
// the call goes on with the pattern's slash at nextPattern against the text's slash at nextText.
func matchGlobStar(pattern string, start, pi int, text string, ti int, tc byte, fold bool) (outcome, nextPattern, nextText int, done bool) {
	matchSlash := false
	pi++
	if pi < len(pattern) && pattern[pi] == '*' {
		before := pi - 2
		for pi++; pi < len(pattern) && pattern[pi] == '*'; pi++ {
		}
		slashAfter := pi >= len(pattern) || pattern[pi] == '/' || (pattern[pi] == '\\' && pi+1 < len(pattern) && pattern[pi+1] == '/')
		if (before < start || pattern[before] == '/') && slashAfter {
			if pi < len(pattern) && pattern[pi] == '/' {
				if rest := matchGlobFrom(pattern, pi+1, text, ti, fold); rest == globMatch || rest == globClass {
					return rest, 0, 0, true
				}
			}
			matchSlash = true
		}
	}
	if pi >= len(pattern) {
		if !matchSlash && strings.IndexByte(text[ti:], '/') >= 0 {
			return globNoMatch, 0, 0, true
		}
		return globMatch, 0, 0, true
	}
	if !matchSlash && pattern[pi] == '/' {
		slash := strings.IndexByte(text[ti:], '/')
		if slash < 0 {
			return globNoMatch, 0, 0, true
		}
		return 0, pi, ti + slash, false
	}
	for ti < len(text) {
		if !isGlobSpecial(pattern[pi]) {
			literal := pattern[pi]
			if fold {
				literal = lowerASCII(literal)
			}
			for tc = 0; ti < len(text); ti++ {
				tc = text[ti]
				if !matchSlash && tc == '/' {
					break
				}
				if fold {
					tc = lowerASCII(tc)
				}
				if tc == literal {
					break
				}
			}
			if ti >= len(text) {
				tc = 0
			}
			if tc != literal {
				if matchSlash {
					return globAbortAll, 0, 0, true
				}
				return globAbortToStarStar, 0, 0, true
			}
		}
		matched := matchGlobFrom(pattern, pi, text, ti, fold)
		if matched != globNoMatch {
			if !matchSlash || matched != globAbortToStarStar {
				return matched, 0, 0, true
			}
		} else if !matchSlash && tc == '/' {
			return globAbortToStarStar, 0, 0, true
		}
		ti++
		tc = 0
		if ti < len(text) {
			tc = text[ti]
		}
	}
	return globAbortAll, 0, 0, true
}

// matchGlobBracket matches the bracket opening at pi against the text byte tc.
// It returns globMatch with next at the bracket's closing `]` when tc is in the set, or the outcome that ends the call.
func matchGlobBracket(pattern string, pi int, tc byte, fold bool) (outcome, next int) {
	at := func(i int) byte {
		if i < len(pattern) {
			return pattern[i]
		}
		return 0
	}
	pi++
	pc := at(pi)
	if pc == '^' {
		pc = '!'
	}
	negated := pc == '!'
	if negated {
		pi++
		pc = at(pi)
	}
	var previous byte
	matched := false
	for {
		switch {
		case pc == 0:
			return globAbortAll, 0
		case pc == '\\':
			pi++
			if pc = at(pi); pc == 0 {
				return globAbortAll, 0
			}
			if tc == pc {
				matched = true
			}
		case pc == '-' && previous != 0 && at(pi+1) != 0 && at(pi+1) != ']':
			pi++
			pc = at(pi)
			if pc == '\\' {
				pi++
				if pc = at(pi); pc == 0 {
					return globAbortAll, 0
				}
			}
			if previous <= tc && tc <= pc {
				matched = true
			} else if upper := tc - 'a' + 'A'; fold && 'a' <= tc && tc <= 'z' && previous <= upper && upper <= pc {
				matched = true
			}
			pc = 0
		case pc == '[' && at(pi+1) == ':':
			return globClass, 0
		case tc == pc:
			matched = true
		}
		previous = pc
		pi++
		if pc = at(pi); pc == ']' {
			break
		}
	}
	if matched == negated || tc == '/' {
		return globNoMatch, 0
	}
	return globMatch, pi
}

// isGlobSpecial reports whether c has a meaning of its own in a glob.
func isGlobSpecial(c byte) bool {
	return c == '*' || c == '?' || c == '[' || c == '\\'
}
