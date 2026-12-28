// panecommand.go runs a command the operator gives lym in an orch's session, typed in its pane or sent by remote control.
// It words the line that tells the orch which command it was and how it ended.

package slackcli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/operatorcommand"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// A command given in a session waits at most hookFirstReadBound for the relay's first creel read.
// The mails to the other orchs get what that leaves of hookWaitBound.
// The provider ends a prompt hook after 30 seconds and drops its output, so hookWaitBound is well below that.
const (
	hookFirstReadBound = 10 * time.Second
	hookWaitBound      = 18 * time.Second
)

// runPaneCommand runs the command in text, which opens with the operator's sign, and returns the line for the session.
// A text that is no command, or one taken in Slack alone, runs nothing, and the line says so.
func (c *slackCLI) runPaneCommand(text string) string {
	command, known := operatorcommand.Parse(text)
	if !known {
		return paneCommandLine("a line that opens with `"+operatorcommand.Sign+"` and is no command", "lym ran nothing", operatorcommand.UnknownAnswer)
	}
	given := "the command `" + command.String() + "`"
	if command.SlackOnly() {
		return paneCommandLine(given, "lym ran nothing", operatorcommand.SlackOnlyAnswer)
	}
	answer, err := c.paneCommandAnswer(command.Verb)
	if err != nil {
		return paneCommandLine(given, "it failed", err.Error())
	}
	return paneCommandLine(given, "lym ran it", answer)
}

// paneCommandLine words what the operator gave lym, how it ended and lym's answer to them, as one line for the session.
func paneCommandLine(given, outcome, answer string) string {
	return fmt.Sprintf("the operator gave lym %s: %s. Never run it yourself. Pass this answer on to the operator: %s", given, outcome, answer)
}

// paneCommandAnswer carries out verb, an away, a back or a status, for the worktree's orch and returns the answer.
func (c *slackCLI) paneCommandAnswer(verb operatorcommand.Verb) (string, error) {
	orch, err := c.awayOrch()
	if err != nil {
		return "", err
	}
	switch verb {
	case operatorcommand.Away:
		return c.setAwayFromPane(orch, slackengine.AwayOn)
	case operatorcommand.Back:
		return c.setAwayFromPane(orch, slackengine.AwayOff)
	}
	return slackengine.StatusAnswer(c.geom, orch)
}

// setAwayFromPane applies setting to orch and returns the answer, which closes with the state for the orch itself.
// Every other orch the setting changes gets a mail.
// When the operator is then away and the orch's slack button is on, the relay is started.
// A relay that is not started or does not read its mail leaves the setting made, and the answer says so.
// It also says so when an orch was not told, or may not have been.
func (c *slackCLI) setAwayFromPane(orch string, setting slackengine.AwaySetting) (string, error) {
	away, changes, err := c.geom.Away.Set(orch, setting, c.clock.Now())
	if err != nil {
		return "", err
	}
	answer := slackengine.AwayAnswer(orch, away.On)
	// The relay is started first, so that a creel that does not answer the mails cannot keep it down.
	started := c.clock.Now()
	if away.On {
		outcome, err := c.startRelayForOrch(orch, hookFirstReadBound)
		switch {
		case err != nil:
			answer += fmt.Sprintf(", but the relay is not reading its mail: %v; way forward: run `lym slack start`", err)
		case outcome != "" && outcome != slackengine.OutcomeStarted && outcome != slackengine.OutcomeLive:
			answer += fmt.Sprintf(", but the relay was not started: %s", outcome)
		}
	}
	answer += c.tellOthersWithin(orch, changes, hookWaitBound-c.clock.Now().Sub(started))
	return answer + ". The " + away.Line(), nil
}

// tellOthersWithin mails each changed orch except orch, waiting at most bound for the mails as a whole.
// It returns the clause that adds to an answer who was not told or may not have been, empty when every mail went out.
func (c *slackCLI) tellOthersWithin(orch string, changes slackengine.AwayChanges, bound time.Duration) string {
	if !slices.ContainsFunc(changes, func(change slackengine.AwayChange) bool { return change.Orch != orch }) {
		return ""
	}
	told := make(chan []string, 1)
	go func() { told <- changes.TellOthers(orch, c.postNotice) }()
	select {
	case notTold := <-told:
		if len(notTold) == 0 {
			return ""
		}
		return ", but these orchs were not told: " + strings.Join(notTold, ", ")
	case <-c.clock.After(bound):
		return ", but the orchs that follow this one may not have been told"
	}
}
