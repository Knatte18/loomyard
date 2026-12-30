// gatecalls.go tells a line that only calls `lym gate` from one that runs something of its own.

package verifyrun

import (
	"slices"
	"strings"
)

// gateVerbs are the verbs of `lym gate` that put what they run in a tent themselves.
var gateVerbs = []string{"test", "red-first", "card-verify"}

// HoldsOnlyGateCalls reports whether line holds nothing but `lym gate` calls that may run outside a tent.
// Each is a test, red-first or card-verify call in its own directory, and `&&` alone joins them.
// Such a call decides for itself what it runs in a tent, so such a line may run outside one.
// A line with any other operator, a redirect, a substitution, an expansion, a comment or an unclosed quote is none.
// White space around the line does not count.
func HoldsOnlyGateCalls(line string) bool {
	commands, plain := commandsOf(strings.TrimSpace(line))
	return plain && !slices.ContainsFunc(commands, func(words []string) bool { return !isGateCall(words) })
}

// isGateCall reports whether words are a call of one of gateVerbs that names no other directory to run in.
func isGateCall(words []string) bool {
	if len(words) < 3 || words[0] != "lym" || words[1] != "gate" || !slices.Contains(gateVerbs, words[2]) {
		return false
	}
	for i := 3; i < len(words); i++ {
		word := words[i]
		// A flag takes the next word as its value, "--" included, and flags then go on.
		if word == "--" && !strings.HasPrefix(words[i-1], "-") {
			break
		}
		// Short flags share one word, so -C can follow others in it.
		shortWithDir := strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && strings.Contains(word, "C")
		if shortWithDir || word == "--dir" || strings.HasPrefix(word, "--dir=") {
			return false
		}
	}
	return true
}

// commandsOf splits a shell line at each `&&` outside quotes, and each command into the words a shell passes on.
// plain is false for a line that holds any other way to run or write something beside those commands,
// or that a shell may turn into other words than those.
func commandsOf(line string) (commands [][]string, plain bool) {
	// Outside quotes these separate or redirect commands, or expand into other words.
	const unplain = ";&|<>()\n*?[{"
	var words []string
	var word strings.Builder
	var inWord bool
	var quote byte
	endWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
				continue
			}
		case c == '\\' && i+1 < len(line):
			next := line[i+1]
			// Inside double quotes a backslash before any other byte stays.
			if quote == '"' && strings.IndexByte("$`\"\\\n", next) < 0 {
				break
			}
			i++
			if next == '\n' {
				continue
			}
			c = next
		case c == '`' || c == '$':
			return nil, false
		case quote == '"':
			if c == '"' {
				quote = 0
				continue
			}
		case c == '\'' || c == '"':
			quote, inWord = c, true
			continue
		// A comment ends at its line's end, whatever quotes or backslashes it holds.
		case c == '#' && !inWord:
			return nil, false
		case c == ' ' || c == '\t':
			endWord()
			continue
		case strings.HasPrefix(line[i:], "&&"):
			endWord()
			commands, words = append(commands, words), nil
			i++
			continue
		case strings.IndexByte(unplain, c) >= 0:
			return nil, false
		}
		word.WriteByte(c)
		inWord = true
	}
	endWord()
	return append(commands, words), quote == 0
}
