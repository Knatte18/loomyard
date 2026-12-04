// area.go reads and writes the credential, presence and relay records for the verbs.
// Inside a closed area, which withholds those records, each goes through the area's supervisor instead.

package slackcli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/slackengine"
)

// inside reports whether the verb runs inside a closed area.
func (c *slackCLI) inside() (bool, error) {
	if c.insideArea == nil {
		return false, nil
	}
	return c.insideArea()
}

// refuseLoginInsideArea refuses `login` in a process inside a closed area, which reaches no credential directory.
func (c *slackCLI) refuseLoginInsideArea() error {
	inside, err := c.inside()
	if err != nil || !inside {
		return err
	}
	return errors.New("slack: `lym slack login` does not run inside an area, which reaches no credential directory; way forward: run `lym slack login` from a host shell outside every area hub")
}

// requireConfigured fails when the machine lacks a token or the hub names no operator, naming the way forward.
func (c *slackCLI) requireConfigured() error {
	inside, err := c.inside()
	if err != nil {
		return err
	}
	if !inside {
		_, _, err := slackengine.RequireConfigured(c.geom)
		return err
	}
	status, err := c.areaStatus()
	if err != nil {
		return err
	}
	if !status.Configured {
		return errors.New(status.Refusal)
	}
	return nil
}

// readPresence returns the machine's presence; path answers where it is stored, and is asked only outside an area.
func (c *slackCLI) readPresence(path func() (string, error)) (slackengine.Presence, error) {
	inside, err := c.inside()
	if err != nil {
		return "", err
	}
	if inside {
		status, err := c.areaStatus()
		return status.Presence, err
	}
	stored, err := path()
	if err != nil {
		return "", err
	}
	return slackengine.ReadPresence(stored)
}

// hubPresence returns the machine's presence as the verbs of a hub read it.
func (c *slackCLI) hubPresence() (slackengine.Presence, error) {
	return c.readPresence(func() (string, error) { return c.geom.PresencePath, nil })
}

// writePresence stores presence as the machine's and reports whether the stored value changed.
func (c *slackCLI) writePresence(presence slackengine.Presence) (bool, error) {
	inside, err := c.inside()
	if err != nil {
		return false, err
	}
	if inside {
		return c.areaPresence(presence)
	}
	return slackengine.WritePresence(c.geom.PresencePath, presence, c.clock.Now())
}

// awaitRelayFirstRead waits until the started relay has made its first creel read.
func (c *slackCLI) awaitRelayFirstRead() error {
	inside, err := c.inside()
	if err != nil {
		return err
	}
	if inside {
		return slackengine.AwaitFirstReadOf(c.areaStatus, c.geom.LogPath, c.clock, slackengine.FirstReadBound)
	}
	return c.awaitFirstRead(c.geom, c.clock, slackengine.FirstReadBound)
}

// relayReading returns the machine's presence and what is known of the hub's relay:
// whether it is live, whether the machine is connected and its last-healthy time.
// Inside an area it also names the machines the hub bridges to.
func (c *slackCLI) relayReading() (slackengine.AreaStatus, error) {
	inside, err := c.inside()
	if err != nil {
		return slackengine.AreaStatus{}, err
	}
	if inside {
		return c.areaStatus()
	}
	var reading slackengine.AreaStatus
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
