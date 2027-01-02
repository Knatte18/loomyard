// sendtext.go holds the check every send applies to its text before it reaches a pane,
// and the form pane text is compared in.

package shuttleengine

import (
	"fmt"
	"strings"
	"unicode"
)

// validateSendText rejects multiline, empty, or whitespace-only text, which cannot be delivered as a single agent turn.
func validateSendText(text string) error {
	if strings.ContainsAny(text, "\n\r") {
		return fmt.Errorf("shuttle: Send: text must be a single line; multiline updates ride the file contract (write a file, Send a one-line pointer to it)")
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("shuttle: Send: text must not be empty or whitespace-only; there is nothing to deliver as the agent's next turn")
	}
	return nil
}

// normalizePaneText lowercases s and strips whitespace for canonical matching.
func normalizePaneText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}
