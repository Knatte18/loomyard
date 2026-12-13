// records.go reads and writes the credential, presence and relay records for the verbs.

package slackcli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/slackengine"
)

// relayReading is the machine's presence and what is known of the hub's relay.
type relayReading struct {
	// Presence is the machine's presence.
	Presence slackengine.Presence
	// Live reports whether a relay runs for the hub.
	Live bool
	// Connected reports whether some relay of the machine holds the connection to Slack.
	Connected bool
	// LastHealthy is the relay's last-healthy time, zero when none is recorded.
	LastHealthy time.Time
}

// requireConfigured fails when the machine lacks a token or the hub names no operator, naming the way forward.
func (c *slackCLI) requireConfigured() error {
	_, _, err := slackengine.RequireConfigured(c.geom)
	return err
}

// hubPresence returns the machine's presence as the verbs of a hub read it.
func (c *slackCLI) hubPresence() (slackengine.Presence, error) {
	return slackengine.ReadPresence(c.geom.PresencePath)
}

// writePresence stores presence as the machine's and reports whether the stored value changed.
func (c *slackCLI) writePresence(presence slackengine.Presence) (bool, error) {
	return slackengine.WritePresence(c.geom.PresencePath, presence, c.clock.Now())
}

// readRelay returns the machine's presence and what is known of the hub's relay:
// whether it is live, whether the machine is connected and its last-healthy time.
func (c *slackCLI) readRelay() (relayReading, error) {
	var reading relayReading
	var err error
	if reading.Presence, err = slackengine.ReadPresence(c.geom.PresencePath); err != nil {
		return reading, err
	}
	if reading.Live, err = slackengine.RelayLive(c.geom); err != nil {
		return reading, err
	}
	if reading.Connected, err = slackengine.Connected(c.geom.MachinePaths()); err != nil {
		return reading, err
	}
	relayState, found, err := slackengine.ReadRelayState(c.geom)
	if err != nil {
		return reading, fmt.Errorf("slack: read the relay's health: %w", err)
	}
	if found {
		reading.LastHealthy = relayState.LastSlackOK
	}
	return reading, nil
}
