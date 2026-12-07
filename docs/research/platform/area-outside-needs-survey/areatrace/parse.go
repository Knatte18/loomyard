// parse.go turns one line of per-thread strace output into a call, or into a counted skip.
// It also holds the file reader that streams those lines and the C-string unescaping strace uses.

package areatrace

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// maxLineBytes bounds one trace line, which strace's -s limit keeps well below it.
const maxLineBytes = 16 << 20

// lineKind classifies one line of a per-thread strace file.
type lineKind int

const (
	// lineCall is a complete system call with a known outcome.
	lineCall lineKind = iota
	// lineIgnored is a signal line, an exit line or a call that never returned.
	lineIgnored
	// lineUnfinished is one half of a call that strace split into an unfinished and a resumed line.
	lineUnfinished
	// lineUnparsable is a line that matches no known shape.
	lineUnparsable
)

// result is the outcome printed after the equals sign of a system call line.
// For a failed call errno holds the error name and value is -1.
type result struct {
	failed bool
	value  int64
	errno  string
}

// outcome returns "ok" for a successful call and the error name for a failed one.
func (r result) outcome() string {
	if r.failed {
		return r.errno
	}
	return "ok"
}

// call is one complete system call of one thread.
// argText is the text between the parentheses and args is that text split at its top-level commas.
type call struct {
	time    float64
	name    string
	argText string
	args    []string
	result  result
}

// readTraceLines streams the file at filePath line by line and passes every line's classification to visit.
// The call is meaningful only when the kind is lineCall.
func readTraceLines(filePath string, visit func(c call, kind lineKind)) error {
	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open trace file: %w", err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	for scanner.Scan() {
		c, kind := parseLine(scanner.Text())
		visit(c, kind)
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read trace file %s: %w", filePath, err)
	}
	return nil
}

// parseLine classifies one strace line and, for a complete call with a known outcome, returns the call.
func parseLine(line string) (call, lineKind) {
	space := strings.IndexByte(line, ' ')
	if space <= 0 || line[0] < '0' || line[0] > '9' {
		return call{}, lineUnparsable
	}
	seconds, err := strconv.ParseFloat(line[:space], 64)
	if err != nil {
		return call{}, lineUnparsable
	}
	rest := line[space+1:]
	if strings.HasPrefix(rest, "--- ") || strings.HasPrefix(rest, "+++ ") {
		return call{}, lineIgnored
	}
	if strings.Contains(rest, "<unfinished ...>") || strings.Contains(rest, "resumed>") {
		return call{}, lineUnfinished
	}
	open := strings.IndexByte(rest, '(')
	if open <= 0 || !isSyscallName(rest[:open]) {
		return call{}, lineUnparsable
	}
	args, end, ok := splitCall(rest, open+1)
	if !ok {
		return call{}, lineUnparsable
	}
	// strace pads a short call with spaces, so that its result starts at a fixed column.
	padded := rest[end+1:]
	outcome := strings.TrimLeft(padded, " ")
	if outcome == padded || !strings.HasPrefix(outcome, "= ") {
		return call{}, lineUnparsable
	}
	res, known, ok := parseResult(outcome[2:])
	if !ok {
		return call{}, lineUnparsable
	}
	if !known {
		return call{}, lineIgnored
	}
	return call{
		time:    seconds,
		name:    rest[:open],
		argText: rest[open+1 : end],
		args:    args,
		result:  res,
	}, lineCall
}

// isSyscallName reports whether name consists only of the characters of a system call name.
func isSyscallName(name string) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return name != ""
}

// parseResult parses the text after " = ".
// known is false for a call whose outcome strace could not see, which prints "?" as its result.
// ok is false when the text has no recognisable result at all.
func parseResult(text string) (res result, known bool, ok bool) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return result{}, false, false
	}
	head := fields[0]
	if strings.HasPrefix(head, "?") {
		return result{}, false, true
	}
	if bracket := strings.IndexByte(head, '<'); bracket >= 0 {
		head = head[:bracket]
	}
	value, err := strconv.ParseInt(head, 0, 64)
	if err != nil {
		return result{}, false, false
	}
	if value == -1 && len(fields) > 1 {
		return result{failed: true, value: value, errno: fields[1]}, true, true
	}
	return result{value: value}, true, true
}

// splitCall scans the argument text of a call that starts at index from of line, just after the opening parenthesis.
// It returns the top-level arguments and the index of the closing parenthesis.
// Strings, nested brackets, strace comments and the angle-bracketed descriptor paths of -y output are skipped over.
func splitCall(line string, from int) (args []string, end int, ok bool) {
	depth := 0
	inString := false
	start := from
	for i := from; i < len(line); i++ {
		c := line[i]
		if inString {
			switch c {
			case '\\':
				i++
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '/':
			if i+1 < len(line) && line[i+1] == '*' {
				closing := strings.Index(line[i+2:], "*/")
				if closing < 0 {
					return nil, 0, false
				}
				i += closing + 3
			}
		case '<':
			if i > 0 && isAlphanumeric(line[i-1]) {
				if closing := closingAngle(line, i); closing > 0 {
					i = closing
				}
			}
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
				continue
			}
			if c != ')' {
				return nil, 0, false
			}
			last := strings.TrimSpace(line[start:i])
			if last != "" || len(args) > 0 {
				args = append(args, last)
			}
			return args, i, true
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(line[start:i]))
				start = i + 1
			}
		}
	}
	return nil, 0, false
}

// isAlphanumeric reports whether c is an ASCII letter, digit or underscore.
func isAlphanumeric(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// closingAngle returns the index of the '>' that ends the descriptor path opened at line[open], or -1.
// The path is not escaped by strace, so the end is the first '>' that is followed by a comma, a parenthesis or the end.
func closingAngle(line string, open int) int {
	for i := open + 1; i < len(line); i++ {
		if line[i] != '>' {
			continue
		}
		if i+1 == len(line) || line[i+1] == ',' || line[i+1] == ')' {
			return i
		}
	}
	return -1
}

// unquote decodes a C-escaped string argument.
// A string that strace cut at its -s limit ends with `"...`; the trailing dots are ignored.
// ok is false when arg is not a terminated quoted string.
func unquote(arg string) (decoded string, ok bool) {
	arg = strings.TrimSpace(arg)
	if arg == "" || arg[0] != '"' {
		return "", false
	}
	var builder strings.Builder
	for i := 1; i < len(arg); i++ {
		c := arg[i]
		switch {
		case c == '"':
			return builder.String(), true
		case c == '\\' && i+1 < len(arg):
			var decodedByte byte
			decodedByte, i = decodeEscape(arg, i+1)
			builder.WriteByte(decodedByte)
			i--
		default:
			builder.WriteByte(c)
		}
	}
	return "", false
}

// decodeEscape decodes the escape sequence whose first character after the backslash is s[i].
// It returns the byte and the index of the first character after the sequence.
func decodeEscape(s string, i int) (decoded byte, next int) {
	switch c := s[i]; c {
	case 'n':
		return '\n', i + 1
	case 't':
		return '\t', i + 1
	case 'r':
		return '\r', i + 1
	case 'a':
		return '\a', i + 1
	case 'b':
		return '\b', i + 1
	case 'f':
		return '\f', i + 1
	case 'v':
		return '\v', i + 1
	case 'x':
		end := i + 1
		for end < len(s) && end < i+3 && isHexDigit(s[end]) {
			end++
		}
		value, err := strconv.ParseUint(s[i+1:end], 16, 8)
		if err != nil {
			return c, i + 1
		}
		return byte(value), end
	case '0', '1', '2', '3', '4', '5', '6', '7':
		end := i
		value := 0
		for end < len(s) && end < i+3 && s[end] >= '0' && s[end] <= '7' {
			value = value*8 + int(s[end]-'0')
			end++
		}
		return byte(value), end
	default:
		return c, i + 1
	}
}

// isHexDigit reports whether c is an ASCII hexadecimal digit.
func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
