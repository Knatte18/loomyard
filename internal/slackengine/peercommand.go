// peercommand.go answers the operator's relay commands in an orch's channel.
// It runs `%lym approve` and `%lym revoke` itself, which pin and unpin a peer machine's Slack app.

package slackengine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/operatorcommand"
)

// peerBotNamePrefix precedes the machine name in the name of a machine's bot, `lym-<machine>`.
const peerBotNamePrefix = "lym-"

// answerCommand answers text, a message in the channel of orch that opens with the operator's sign.
// A text that is no command changes nothing and is answered with the commands there are.
// It reports whether the message is done with.
func (in *inbound) answerCommand(ctx context.Context, orch, channel string, message Message, text string) (bool, error) {
	command, known := operatorcommand.Parse(text)
	if !known {
		in.answer(ctx, channel, operatorcommand.UnknownAnswer)
		return true, nil
	}
	switch command.Verb {
	case operatorcommand.Away:
		return in.setAway(ctx, orch, channel, message, true)
	case operatorcommand.Back:
		return in.setAway(ctx, orch, channel, message, false)
	case operatorcommand.Status:
		return in.status(ctx, orch, channel, message)
	case operatorcommand.Deploy:
		return in.deploy(ctx, channel, message, command)
	}
	return in.handlePeerCommand(ctx, channel, message, command)
}

// approveText returns the command that approves machine, for the app with id appID when it is not empty.
func approveText(machine, appID string) string {
	return operatorcommand.Command{Verb: operatorcommand.Approve, Machine: machine, AppID: appID}.String()
}

// statusText returns the command that shows the machine's app id.
func statusText() string {
	return operatorcommand.Command{Verb: operatorcommand.Status}.String()
}

// handlePeerCommand answers a peer command written in an orch's channel.
// A command that names this machine, by its current or a former name, is refused in the channel.
// A command that fails for now is retried, as any message is.
func (in *inbound) handlePeerCommand(ctx context.Context, channel string, message Message, command operatorcommand.Command) (bool, error) {
	current, former, err := in.hub.MachineNames()
	if err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "this machine's names could not be read", err)
	}
	named := slices.ContainsFunc(append([]string{current}, former...), func(name string) bool {
		return strings.EqualFold(name, command.Machine)
	})
	if named {
		in.answer(ctx, channel, fmt.Sprintf("%[1]s approve and %[1]s revoke name another machine; type %[2]s in a channel of that other machine", operatorcommand.Sign, approveText(current, "")))
		return true, nil
	}
	line, err := in.runPeerCommand(ctx, command)
	if err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "the "+string(command.Verb)+" command could not be carried out", err)
	}
	in.answer(ctx, channel, line)
	return true, nil
}

// runPeerCommand carries out command, an approve or a revoke.
// It returns the line to post in the channel the command was written in.
// A refusal of the command is that line; a Slack refusal or a record that fails to write is the error.
// It reads only the fields of inbound set when it is built, its Slack client, geometry and clock, and writes none.
func (in *inbound) runPeerCommand(ctx context.Context, command operatorcommand.Command) (string, error) {
	if err := machinename.CheckName(command.Machine); err != nil {
		return err.Error(), nil
	}
	switch {
	case command.Verb == operatorcommand.Revoke:
		return in.revokePeer(command.Machine)
	case command.AppID != "":
		return in.approvePeerByAppID(ctx, command.Machine, command.AppID)
	default:
		return in.approvePeerByName(ctx, command.Machine)
	}
}

// approvePeerByName pins the one bot named `lym-<machine>`.
// It refuses with the candidates' app ids when there is not exactly one.
func (in *inbound) approvePeerByName(ctx context.Context, machine string) (string, error) {
	bots, err := in.slack.BotUsersNamed(ctx, peerBotNamePrefix+machine)
	if err != nil {
		return "", err
	}
	switch len(bots) {
	case 1:
		return in.pinPeer(machine, bots[0])
	case 0:
		return fmt.Sprintf("found no bot named %s%s; type %s <app id> with the app id from `%s` typed in a channel of that machine", peerBotNamePrefix, machine, approveText(machine, ""), statusText()), nil
	}
	appIDs := make([]string, 0, len(bots))
	for _, bot := range bots {
		appIDs = append(appIDs, bot.AppID)
	}
	return fmt.Sprintf("found %d bots named %s%s, with app ids %s; type %s <app id> to pick one", len(bots), peerBotNamePrefix, machine, strings.Join(appIDs, ", "), approveText(machine, "")), nil
}

// approvePeerByAppID pins the bot of the workspace whose app id equals appID exactly, whatever its name.
func (in *inbound) approvePeerByAppID(ctx context.Context, machine, appID string) (string, error) {
	bots, err := in.slack.BotUsersNamed(ctx, "")
	if err != nil {
		return "", err
	}
	for _, bot := range bots {
		if bot.AppID == appID {
			return in.pinPeer(machine, bot)
		}
	}
	return fmt.Sprintf("found no bot of the app id %s; read the app id from `%s` typed in a channel of the other machine", appID, statusText()), nil
}

// pinPeer records bot as the approved app of machine and returns the line that names its app id.
func (in *inbound) pinPeer(machine string, bot BotUser) (string, error) {
	approvedAt := in.clock.Now()
	err := UpdatePeers(in.geom.PeersPath, func(peers *Peers) error {
		peers.Machines[machine] = Peer{AppID: bot.AppID, BotUserID: bot.UserID, ApprovedAt: approvedAt}
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("approved %s: app id %s", machine, bot.AppID), nil
}

// revokePeer removes the approval of machine, and writes nothing when the machine has none.
func (in *inbound) revokePeer(machine string) (string, error) {
	peers, err := ReadPeers(in.geom.PeersPath)
	if err != nil {
		return "", err
	}
	if _, pinned := peers.Machines[machine]; !pinned {
		return fmt.Sprintf("%s has no approval to revoke", machine), nil
	}
	err = UpdatePeers(in.geom.PeersPath, func(peers *Peers) error {
		delete(peers.Machines, machine)
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("revoked %s", machine), nil
}
