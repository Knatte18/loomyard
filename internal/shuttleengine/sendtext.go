// sendtext.go holds the check every send applies to its text before it reaches a pane.

package shuttleengine

import (
	"fmt"
	"strings"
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
