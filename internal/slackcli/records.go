// records.go reads the credential and relay records and changes the away record.

package slackcli

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/slackengine"
)

// relayReading is what is known of the hub's relay.
type relayReading struct {
	// Live reports whether a relay runs for the hub.
	Live bool
	// Connected reports whether some relay of the machine holds the connection to Slack.
	Connected bool
	// LastHealthy is the relay's last-healthy time, zero when none is recorded.
	LastHealthy time.Time
}

// requireConfigured checks that the machine lacks no token and that the hub names an operator.
func (c *slackCLI) requireConfigured() error {
	_, _, err := slackengine.RequireConfigured(c.geom)
	return err
}

// awayOrch returns the creel name of the orch with an away toggle in the verb's worktree.
func (c *slackCLI) awayOrch() (string, error) {
	orch, err := c.worktreeOrch()
	if err != nil {
		return "", err
	}
	if orch == "" {
		return "", errors.New("slack: this worktree runs no orch with an away toggle; way forward: run it in the prime's or a beam's worktree")
	}
	return orch, nil
}

// setAway records whether the operator is away from orch and mails that orch alone when that changed.
// It returns the fields to report.
func (c *slackCLI) setAway(orch string, on bool) (map[string]any, error) {
	away, changed, err := slackengine.WriteAway(c.geom.AwayPath, orch, on, c.clock.Now())
	if err != nil {
		return nil, err
	}
	if changed {
		if err := c.postNotice(orch, away.Notice()); err != nil {
			verb, undo := "back", "away"
			if on {
				verb, undo = undo, verb
			}
			return nil, fmt.Errorf("slack: the state is set, but %s was not told that the %s: %w; way forward: run `lym slack %s` and then `lym slack %s` once creel answers",
				orch, away.Line(), err, undo, verb)
		}
	}
	return map[string]any{"orch": orch, "away": on, "changed": changed}, nil
}

// readRelay returns what is known of the hub's relay.
func (c *slackCLI) readRelay() (relayReading, error) {
	var reading relayReading
	var err error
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
