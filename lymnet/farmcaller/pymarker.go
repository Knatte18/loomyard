// pymarker.go evaluates the environment markers of a uv.lock's dependency edges for a farm target.
// A marker is a PEP 508 expression of comparisons joined by `and` and `or`, with parentheses.

package farmcaller

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// markerVersionVariables are the marker variables compared as versions.
var markerVersionVariables = []string{"python_version", "python_full_version"}

// markerOperators are the comparison operators of a marker, the longer spellings first so a scan takes them whole.
var markerOperators = []string{"===", "==", "!=", "<=", ">=", "~=", "<", ">"}

// markerValues returns the value of each marker variable a farm target sets, by name.
// A Linux machine runs a CPython, so the platform and implementation variables are fixed.
func markerValues(target farmTarget) map[string]string {
	return map[string]string{
		"sys_platform":                   "linux",
		"platform_system":                "Linux",
		"os_name":                        "posix",
		"platform_machine":               target.machine,
		"implementation_name":            "cpython",
		"platform_python_implementation": "CPython",
		"python_version":                 fmt.Sprintf("%d.%d", target.major, target.minor),
		"python_full_version":            target.python,
	}
}

// evalMarker reports whether the marker holds for target.
// A comparison of a variable target sets no value of, such as extra, holds.
func evalMarker(marker string, target farmTarget) (bool, error) {
	tokens, err := markerTokens(marker)
	if err != nil {
		return false, err
	}
	parser := &markerParser{tokens: tokens, values: markerValues(target)}
	holds, err := parser.or()
	if err != nil {
		return false, err
	}
	if parser.at < len(parser.tokens) {
		return false, fmt.Errorf("%q follows a whole expression", parser.tokens[parser.at].text)
	}
	return holds, nil
}

// markerToken is one token of a marker: a parenthesis, an operator, a quoted string or a name.
type markerToken struct {
	text string
	// quoted says the token is a string literal, whose text is its content.
	quoted bool
}

// markerTokens splits marker into its tokens;
// `not in` is one operator token.
func markerTokens(marker string) ([]markerToken, error) {
	var tokens []markerToken
	for rest := strings.TrimSpace(marker); rest != ""; rest = strings.TrimSpace(rest) {
		switch {
		case rest[0] == '(' || rest[0] == ')':
			tokens = append(tokens, markerToken{text: rest[:1]})
			rest = rest[1:]
		case rest[0] == '\'' || rest[0] == '"':
			end := strings.IndexByte(rest[1:], rest[0])
			if end < 0 {
				return nil, errors.New("a string is not closed")
			}
			tokens = append(tokens, markerToken{text: rest[1 : end+1], quoted: true})
			rest = rest[end+2:]
		default:
			if index := slices.IndexFunc(markerOperators, func(op string) bool { return strings.HasPrefix(rest, op) }); index >= 0 {
				tokens = append(tokens, markerToken{text: markerOperators[index]})
				rest = rest[len(markerOperators[index]):]
				continue
			}
			end := strings.IndexFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' })
			if end == 0 {
				return nil, fmt.Errorf("%q opens no token", rest[:1])
			}
			if end < 0 {
				end = len(rest)
			}
			word := rest[:end]
			rest = rest[end:]
			if word == "not" {
				if next := strings.TrimSpace(rest); strings.HasPrefix(next, "in") && (len(next) == 2 || !isNameRune(rune(next[2]))) {
					tokens = append(tokens, markerToken{text: "not in"})
					rest = next[2:]
					continue
				}
			}
			tokens = append(tokens, markerToken{text: word})
		}
	}
	return tokens, nil
}

// isNameRune reports whether r may continue a marker name.
func isNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.'
}

// markerParser is the evaluation of one marker, whose tokens from at on are still unread.
type markerParser struct {
	tokens []markerToken
	at     int
	values map[string]string
}

// peek returns the next token's unquoted text, and "" at the end or before a string.
func (p *markerParser) peek() string {
	if p.at >= len(p.tokens) || p.tokens[p.at].quoted {
		return ""
	}
	return p.tokens[p.at].text
}

// or reads comparisons joined by `and` and `or`, `and` binding tighter, and reports whether they hold.
func (p *markerParser) or() (bool, error) {
	holds, err := p.and()
	if err != nil {
		return false, err
	}
	for p.peek() == "or" {
		p.at++
		right, err := p.and()
		if err != nil {
			return false, err
		}
		holds = holds || right
	}
	return holds, nil
}

// and reads comparisons joined by `and` and reports whether they hold.
func (p *markerParser) and() (bool, error) {
	holds, err := p.atom()
	if err != nil {
		return false, err
	}
	for p.peek() == "and" {
		p.at++
		right, err := p.atom()
		if err != nil {
			return false, err
		}
		holds = holds && right
	}
	return holds, nil
}

// atom reads a parenthesized expression or one comparison and reports whether it holds.
func (p *markerParser) atom() (bool, error) {
	if p.peek() == "(" {
		p.at++
		holds, err := p.or()
		if err != nil {
			return false, err
		}
		if p.peek() != ")" {
			return false, errors.New("a parenthesis is not closed")
		}
		p.at++
		return holds, nil
	}
	if p.at+3 > len(p.tokens) {
		return false, errors.New("a comparison is cut short")
	}
	left, op, right := p.tokens[p.at], p.tokens[p.at+1], p.tokens[p.at+2]
	p.at += 3
	if op.quoted || !(slices.Contains(markerOperators, op.text) || op.text == "in" || op.text == "not in") {
		return false, fmt.Errorf("%q is no comparison operator", op.text)
	}
	switch {
	case !left.quoted && right.quoted:
		return p.compare(left.text, op.text, right.text, false)
	case left.quoted && !right.quoted:
		return p.compare(right.text, op.text, left.text, true)
	}
	return false, fmt.Errorf("the comparison of %q and %q names no variable and string", left.text, right.text)
}

// compare reports whether the variable named variable compares to literal as op says.
// flipped says the literal stands on the left, as in `'linux' in sys_platform`.
// A variable with no value holds.
func (p *markerParser) compare(variable, op, literal string, flipped bool) (bool, error) {
	value, known := p.values[variable]
	if !known {
		return true, nil
	}
	left, right := value, literal
	if flipped {
		left, right = literal, value
	}
	switch op {
	case "in":
		return strings.Contains(right, left), nil
	case "not in":
		return !strings.Contains(right, left), nil
	case "===":
		return left == right, nil
	}
	if !slices.Contains(markerVersionVariables, variable) {
		switch op {
		case "==":
			return left == right, nil
		case "!=":
			return left != right, nil
		}
		return false, fmt.Errorf("%s compares %s, which is no version", op, variable)
	}
	return compareVersions(left, op, right), nil
}

// compareVersions reports whether the version left compares to right as op says.
// A pre-release orders below the release of the same parts.
// A right side ending in `.*` matches by its prefix under == and !=.
// ~= takes a version at or above right with every part of right but its last.
func compareVersions(left, op, right string) bool {
	if prefix, wildcard := strings.CutSuffix(right, ".*"); wildcard && (op == "==" || op == "!=") {
		matches := hasVersionPrefix(versionParts(left), versionParts(prefix))
		return matches == (op == "==")
	}
	order := compareParts(versionParts(left), versionParts(right))
	if leftPre, rightPre := isPreRelease(left), isPreRelease(right); order == 0 && leftPre != rightPre {
		order = 1
		if leftPre {
			order = -1
		}
	}
	switch op {
	case "==":
		return order == 0
	case "!=":
		return order != 0
	case "<":
		return order < 0
	case "<=":
		return order <= 0
	case ">":
		return order > 0
	case ">=":
		return order >= 0
	case "~=":
		parts := versionParts(right)
		return order >= 0 && len(parts) > 1 && hasVersionPrefix(versionParts(left), parts[:len(parts)-1])
	}
	return false
}

// versionParts returns the numeric release parts of version, such as 3, 12 and 7 of 3.12.7rc1.
// A part reads its leading digits, and the parts end at the first with none.
func versionParts(version string) []int {
	var parts []int
	for _, part := range strings.Split(version, ".") {
		end := strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' })
		if end < 0 {
			end = len(part)
		}
		number, err := strconv.Atoi(part[:end])
		if err != nil {
			break
		}
		parts = append(parts, number)
		if end < len(part) {
			break
		}
	}
	return parts
}

// isPreRelease reports whether version carries an a, b or rc suffix after its release parts, such as 3.13.0rc1.
func isPreRelease(version string) bool {
	suffix := strings.TrimLeft(version, "0123456789.")
	return strings.HasPrefix(suffix, "a") || strings.HasPrefix(suffix, "b") || strings.HasPrefix(suffix, "rc")
}

// compareParts compares two versions' release parts, a missing part reading as 0.
func compareParts(a, b []int) int {
	for i := range max(len(a), len(b)) {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// hasVersionPrefix reports whether the release parts of a version open with prefix's.
func hasVersionPrefix(parts, prefix []int) bool {
	for i, part := range prefix {
		value := 0
		if i < len(parts) {
			value = parts[i]
		}
		if value != part {
			return false
		}
	}
	return true
}
