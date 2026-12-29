// Package secretform finds known forms of secrets in text:
// private keys, tokens of GitHub, Slack and Anthropic, and tokens in the settings of an npm registry.
// It reports only forms that are certain, so that a placeholder or a mention of a form is no match.
// A match carries a fingerprint in place of the secret, so it can be printed and stored.
// It imports the standard library only.
package secretform

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
)

// Match is one secret found in a text.
// It never holds the secret itself.
type Match struct {
	// Form names the kind of secret, such as "GitHub token".
	Form string
	// Line is the number of lines before the one the secret starts on.
	Line int
	// LastLine is the number of lines before the one the secret ends on.
	LastLine int
	// Fingerprint identifies the secret, and is the same wherever the secret stands.
	Fingerprint string
}

// tokenForm is a kind of secret one pattern finds.
type tokenForm struct {
	name string
	// pattern matches the secret whole, or holds it in its one group.
	pattern *regexp.Regexp
	// minDistinct is how many different bytes the secret holds at least.
	minDistinct int
	// needsDigit rules out a secret with no digit, which reads as words that stand in its place.
	needsDigit bool
}

// tokenForms are the token kinds that are certain by their shape.
var tokenForms = []tokenForm{
	// An installation token may hold a JWT, with its dots; one ends on no dot, so a sentence's period is left out.
	{"GitHub token", regexp.MustCompile(`gh[pour]_[A-Za-z0-9]{36,}|ghs_[A-Za-z0-9._-]{35,}[A-Za-z0-9_-]|github_pat_[A-Za-z0-9]{22}_[A-Za-z0-9]{59}`),
		minDistinctBytes, false},
	{"Slack token", regexp.MustCompile(`xox[abeoprs]-[0-9]{9,}-[A-Za-z0-9-]{20,}|xapp-[0-9]-[A-Z0-9]{9,}-[0-9]{9,}-[a-f0-9]{64}` +
		`|xoxe-[0-9]-[A-Za-z0-9-]{20,}|xoxe\.xox[bp]-[0-9]-[A-Za-z0-9-]{20,}`), minDistinctBytes, false},
	{"Anthropic token", regexp.MustCompile(`sk-ant-[a-z]{3,8}[0-9]{2}-[A-Za-z0-9_-]{80,}`), minDistinctBytes, false},
	// npm's key, after the colon that closes its registry or opening its line with no registry, and Yarn's.
	// The line may be one a diff adds.
	// A reference to a variable opens with a character no token holds, and a value never stands on a line after its key.
	{"npm registry token", regexp.MustCompile(`(?m)(?::_authToken[ \t]*=|^\+?_authToken=|\bnpmAuthToken["']?[ \t]*:)[ \t]*["']?([A-Za-z0-9._~+/=-]{20,})`),
		minDistinctRegistryBytes, true},
}

// PrivateKeyForm is the Form of a private key block.
const PrivateKeyForm = "private key"

const (
	// minDistinctBytes is how many different bytes a secret holds at least; a placeholder such as a run of x holds fewer.
	minDistinctBytes = 16
	// minDistinctRegistryBytes is how many different bytes a registry's token holds at least; one may be a UUID.
	minDistinctRegistryBytes = 9
	// minKeyLength is how many base64 characters the body of a private key holds at least.
	minKeyLength = 40
	// fingerprintLength is how many hex digits a fingerprint has.
	fingerprintLength = 16
)

var (
	keyHeaderPattern = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`)
	// keyLinePattern matches a line of a key's body, also one that is quoted, indented or part of a string literal.
	keyLinePattern = regexp.MustCompile("^[\\s\"'`+>|#*,(]*([A-Za-z0-9+/]{4,}={0,2})[\\s\"'`+,;)\\\\]*$")
	// blankLinePattern matches a line with neither a letter nor a digit, such as one a string literal's quotes leave.
	blankLinePattern = regexp.MustCompile(`^[^A-Za-z0-9]*$`)
	// headerLinePattern matches a line of the headers that may stand ahead of a key's body.
	headerLinePattern = regexp.MustCompile(`^[^A-Za-z0-9]*[A-Za-z-]+: `)
	// escapedBreaks turns the line breaks a string literal spells out into real ones.
	escapedBreaks = strings.NewReplacer(`\r\n`, "\n", `\n`, "\n", `\r`, "\n")
)

// Find returns the secrets in text, in the order they stand.
func Find(text string) []Match {
	type found struct {
		at     int
		form   string
		secret string
		// lines is how many lines past its first the secret ends.
		lines int
	}
	var secrets []found
	for _, form := range tokenForms {
		for _, span := range form.pattern.FindAllStringSubmatchIndex(text, -1) {
			start, end := span[len(span)-2], span[len(span)-1]
			secret := text[start:end]
			// A registry's token may itself be of a form above, which then names it.
			named := slices.ContainsFunc(secrets, func(other found) bool { return other.at == start })
			if !named && distinctBytes(secret) >= form.minDistinct && (!form.needsDigit || strings.ContainsAny(secret, "0123456789")) {
				secrets = append(secrets, found{start, form.name, secret, 0})
			}
		}
	}
	for _, span := range keyHeaderPattern.FindAllStringIndex(text, -1) {
		if body, lines := keyBody(text[span[1]:]); len(body) >= minKeyLength && distinctBytes(body) >= minDistinctBytes {
			secrets = append(secrets, found{span[0], PrivateKeyForm, body, lines})
		}
	}
	slices.SortStableFunc(secrets, func(a, b found) int { return cmp.Compare(a.at, b.at) })

	var matches []Match
	for _, secret := range secrets {
		line := strings.Count(text[:secret.at], "\n")
		matches = append(matches, Match{
			Form:        secret.form,
			Line:        line,
			LastLine:    line + secret.lines,
			Fingerprint: fingerprint(secret.secret),
		})
	}
	return matches
}

// HoldsKeyLines reports whether text holds adjacent lines that could be part of a private key's body.
// The key's header need not be among them.
func HoldsKeyLines(text string) bool {
	var body strings.Builder
	for _, line := range strings.Split(escapedBreaks.Replace(text), "\n") {
		if match := keyLinePattern.FindStringSubmatch(line); match != nil {
			body.WriteString(match[1])
			if body.Len() >= minKeyLength && distinctBytes(body.String()) >= minDistinctBytes {
				return true
			}
		} else if !blankLinePattern.MatchString(line) {
			body.Reset()
		}
	}
	return false
}

// keyBody returns the base64 characters of the private key whose header ends where text starts.
// It also returns how many line breaks of text stand before the last line that holds some.
// The characters are empty when no key follows the header.
func keyBody(text string) (string, int) {
	text, _, _ = strings.Cut(text, "-----")
	var body strings.Builder
	last := 0
	for number, written := range strings.Split(text, "\n") {
		for _, line := range strings.Split(escapedBreaks.Replace(written), "\n") {
			match := keyLinePattern.FindStringSubmatch(line)
			switch {
			case match != nil:
				body.WriteString(match[1])
				last = number
			case blankLinePattern.MatchString(line):
			case body.Len() > 0 || !headerLinePattern.MatchString(line):
				return body.String(), last
			}
		}
	}
	return body.String(), last
}

// distinctBytes returns how many different bytes text holds.
func distinctBytes(text string) int {
	seen := map[byte]bool{}
	for i := range len(text) {
		seen[text[i]] = true
	}
	return len(seen)
}

// fingerprint returns the leading hex digits of the SHA-256 of secret.
func fingerprint(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])[:fingerprintLength]
}
