// clientmessage.go shows a message on the status line of one tmux client, or of every client of the hub's server.

package reedengine

import (
	"errors"
	"fmt"
	"strings"
)

// How long, in milliseconds, a message stays on a client's status line.
// tmux's default display-time is under a second, too short to read a refusal off the bar.
const (
	clientMessageMillis = "10000"
	// everyClientMessageMillis is shorter: a client's panes stand still while a message shows,
	// and a message to every client comes again and again.
	everyClientMessageMillis = "3000"
)

// showOnClient shows message, taken literally, on the status line of client for millis milliseconds.
func showOnClient(cmd TmuxCmd, client, message, millis string) error {
	// display-message expands formats and strftime fields, so every # and % of the text is doubled to show literally.
	shown := strings.NewReplacer("#", "##", "%", "%%").Replace(message)
	return cmd.run("display-message", "-d", millis, "-c", client, shown)
}

// ShowOnEveryClient shows message, taken literally, on the status line of every client of the hub's server.
// The message stays for a few seconds.
// One client's failure does not keep the message from the others.
func (e *Engine) ShowOnEveryClient(message string) error {
	listing, err := e.tmux.output("list-clients", "-F", "#{client_name}")
	if err != nil {
		return fmt.Errorf("list clients: %w", err)
	}
	var failures []error
	for _, line := range strings.Split(listing, "\n") {
		client := strings.TrimSpace(line)
		if client == "" {
			continue
		}
		if err := showOnClient(e.tmux, client, message, everyClientMessageMillis); err != nil {
			failures = append(failures, fmt.Errorf("show the message on client %s: %w", client, err))
		}
	}
	return errors.Join(failures...)
}
