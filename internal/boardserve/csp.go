// csp.go builds the viewer page's Content-Security-Policy, which allows each inline script and style of the page by hash.

package boardserve

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
)

// inlineElement matches one script or style element, with its attributes in group 2 and its content in group 3.
var inlineElement = regexp.MustCompile(`(?is)<(script|style)(\s[^>]*)?>(.*?)</(?:script|style)>`)

// contentSecurityPolicy returns the policy the page is served under.
// Each inline script's and style's content is allowed by its SHA-256 hash, and nothing else loads from another origin.
// An element with a src attribute is left out, since its source is not inline.
func contentSecurityPolicy(page string) string {
	var scripts, styles []string
	for _, match := range inlineElement.FindAllStringSubmatch(page, -1) {
		if strings.Contains(strings.ToLower(match[2]), "src=") {
			continue
		}
		digest := sha256.Sum256([]byte(match[3]))
		source := "'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'"
		if strings.ToLower(match[1]) == "script" {
			scripts = append(scripts, source)
		} else {
			styles = append(styles, source)
		}
	}
	return fmt.Sprintf(
		"default-src 'none'; script-src %s; style-src %s; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
		sourceList(scripts), sourceList(styles))
}

// sourceList joins a directive's sources, or names 'none' for an empty list.
func sourceList(sources []string) string {
	if len(sources) == 0 {
		return "'none'"
	}
	return strings.Join(sources, " ")
}
