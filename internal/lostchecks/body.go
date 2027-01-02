// body.go finds how far a test or a group of tests reaches in masked source.
// It also finds where the attributes or decorators above one start.

package lostchecks

import "strings"

// bodyForm is how a language delimits what a declaration holds.
type bodyForm int

const (
	// bracedBody ends at the brace or semicolon that closes the declaration.
	bracedBody bodyForm = iota
	// callBody is that of a test that is a call: it also ends at the parenthesis that closes the call.
	callBody
	// indentedBody ends at the first line indented no deeper than the declaration.
	indentedBody
)

// end returns where the declaration that starts at byte start of masked ends.
func (b bodyForm) end(masked string, start int) int {
	if b == indentedBody {
		return indentedEnd(masked, start)
	}
	depth := 0
	for i := start; i < len(masked); i++ {
		switch masked[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth < 0 {
				return i
			}
			if depth == 0 && (masked[i] == '}' || b == callBody && masked[i] == ')' && !callGoesOn(masked[i+1:])) {
				return i + 1
			}
		case ';':
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(masked)
}

// callGoesOn reports whether rest, the text after a call, calls its result, as `it.each(table)(name, body)` does.
func callGoesOn(rest string) bool {
	rest = strings.TrimLeft(rest, " \t\r\n")
	return strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, "`")
}

// lead returns where the attributes or decorators of the declaration at byte start of masked start.
func (b bodyForm) lead(masked string, start int) int {
	if b == indentedBody {
		return firstDecorator(masked, start)
	}
	return strings.LastIndexAny(masked[:start], ";{}") + 1
}

// groupExtent returns the span of the declarations that a group skip at byte at of masked covers:
// the declaration it decorates, or else the class, function or module it stands in.
func (b bodyForm) groupExtent(masked string, at int) (from, to int) {
	if b != indentedBody {
		return at, b.end(masked, at)
	}
	at = lineStart(masked, at)
	if strings.HasPrefix(strings.TrimLeft(masked[at:], " \t"), "@") {
		return at, indentedEnd(masked, at)
	}
	depth := indentation(masked[at:])
	for line := at; line > 0 && depth > 0; {
		line = lineStart(masked, line-1)
		if isBlankLine(masked[line:]) || indentation(masked[line:]) >= depth {
			continue
		}
		depth = indentation(masked[line:])
		switch word, _, _ := strings.Cut(strings.TrimLeft(masked[line:], " \t"), " "); word {
		case "class", "def", "async":
			return line, indentedEnd(masked, line)
		}
	}
	return 0, len(masked)
}

// indentedEnd returns where the indented declaration at byte start of masked ends.
// The declaration may open with its decorators.
func indentedEnd(masked string, start int) int {
	start = lineStart(masked, start)
	own := indentation(masked[start:])
	decorators := true
	depth := 0
	for line := start; line < len(masked); {
		if depth <= 0 && line > start && !isBlankLine(masked[line:]) && indentation(masked[line:]) <= own && !decorators {
			return line
		}
		if depth <= 0 && !isBlankLine(masked[line:]) {
			decorators = decorators && strings.HasPrefix(strings.TrimLeft(masked[line:], " \t"), "@")
		}
		next := nextLine(masked, line)
		for _, char := range masked[line:next] {
			switch char {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			}
		}
		line = next
	}
	return len(masked)
}

// firstDecorator returns the start of the topmost decorator line above the declaration at byte start of masked,
// or the declaration's own line when it has none.
func firstDecorator(masked string, start int) int {
	first := lineStart(masked, start)
	own := indentation(masked[first:])
	for line := first; line > 0; {
		line = lineStart(masked, line-1)
		text := strings.TrimLeft(masked[line:], " \t")
		switch {
		case isBlankLine(text) || indentation(masked[line:]) > own || strings.ContainsRune(")]}", rune(text[0])):
		case indentation(masked[line:]) == own && text[0] == '@':
			first = line
		default:
			return first
		}
	}
	return first
}

// lineStart returns the start of the line that holds byte at of text.
func lineStart(text string, at int) int {
	return strings.LastIndexByte(text[:at], '\n') + 1
}

// nextLine returns the start of the line after the one that holds byte at of text, or the end of text.
func nextLine(text string, at int) int {
	if cut := strings.IndexByte(text[at:], '\n'); cut >= 0 {
		return at + cut + 1
	}
	return len(text)
}

// indentation returns how many spaces and tabs text opens with.
func indentation(text string) int {
	return len(text) - len(strings.TrimLeft(text, " \t"))
}

// isBlankLine reports whether the first line of text holds nothing but white space.
func isBlankLine(text string) bool {
	return strings.TrimSpace(text[:nextLine(text, 0)]) == ""
}
