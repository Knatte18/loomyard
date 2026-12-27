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

// verbOfAwaySetting names the `lym slack` verb that makes each setting an operator can ask for again.
var verbOfAwaySetting = map[slackengine.AwaySetting]string{
	slackengine.AwayOn:      "away",
	slackengine.AwayOff:     "back",
	slackengine.AwayInherit: "inherit",
}

// setAway applies setting to orch and mails each orch the operator thereby went away from or came back to.
// It returns the fields to report.
func (c *slackCLI) setAway(orch string, setting slackengine.AwaySetting) (map[string]any, error) {
	away, changes, err := c.geom.Away.Set(orch, setting, c.clock.Now())
	if err != nil {
		return nil, err
	}
	notTold := changes.TellOthers(orch, c.postNotice)
	changed := changes.Hold(orch)
	if changed {
		if err := c.postNotice(orch, away.Notice()); err != nil {
			wayForward := "the operator tells the orch in its pane that they are back"
			if setting != slackengine.AwayEnded {
				undo := "away"
				if away.On {
					undo = "back"
				}
				wayForward = fmt.Sprintf("from the operator's terminal, run `lym slack %s` and then `lym slack %s` once creel answers", undo, verbOfAwaySetting[setting])
			}
			return nil, fmt.Errorf("slack: the state is set, but %s was not told that the %s: %w; way forward: %s", orch, away.Line(), err, wayForward)
		}
	}
	fields := map[string]any{"orch": orch, "away": away.On, "changed": changed}
	if len(notTold) > 0 {
		fields["not_told"] = notTold
	}
	if away.Inherited {
		fields["inherited"] = true
	}
	return fields, nil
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
