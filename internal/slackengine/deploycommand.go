// deploycommand.go carries out the operator's `%lym deploy`:
// the answer that says what would be deployed, the confirmation that releases it, and the result in the same channel.

package slackengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/operatorcommand"
)

const (
	// deployConfirmWindow is how long after the answer its commit may be confirmed.
	deployConfirmWindow = 15 * time.Minute
	// offeredCommitLength is how many digits of a commit an answer shows.
	offeredCommitLength = 12
	// shownLandings is the most landings an answer lists, and shownLandingLength the most characters it shows of each.
	shownLandings      = 20
	shownLandingLength = 150
)

// Deploys is the hub's deploy as the relay reads and releases it.
type Deploys struct {
	// Plan reads what a deploy would install now.
	// Its error says why the hub cannot deploy, in words for the operator.
	Plan func(ctx context.Context) (DeployPlan, error)
	// Release releases the hub's deploy for the one commit given, as the operator, and returns the action that runs it.
	Release func(commit string) (DeployAction, error)
	// Result words how the released action ended, and is empty while it has not.
	Result func(action string) (string, error)
}

// DeployPlan is what a deploy would install, beside what is installed.
type DeployPlan struct {
	// Script is the name of the script that deploys.
	Script string
	// Installed names the installed build, and Current reports that it already is Commit.
	Installed string
	Current   bool
	// Commit is the full id of the commit a deploy would install.
	Commit string
	// Listed reports whether the landings between the two could be read, and Landings are their subjects, newest first.
	Listed   bool
	Landings []string
}

// DeployAction names the board action that runs a deploy.
type DeployAction struct {
	Handle, Slug string
	// Waiting are the slugs of the drafts of the deploy script that something holds back, which the release left alone.
	Waiting []string
}

// shortCommit returns the digits of commit an answer shows.
func shortCommit(commit string) string {
	return commit[:min(len(commit), offeredCommitLength)]
}

// deployText returns the command that asks for a deploy, or confirms commit when it is not empty.
func deployText(commit string) string {
	return operatorcommand.Command{Verb: operatorcommand.Deploy, Commit: commit}.String()
}

// deploy answers a deploy command the operator wrote in channel, and reports whether the message is done with.
// A command that names no commit releases nothing: it is answered with what a deploy would install.
// A command that confirms a commit releases the deploy at most once.
func (in *inbound) deploy(ctx context.Context, channel string, message Message, command operatorcommand.Command) (bool, error) {
	if command.Commit == "" {
		return in.offerDeploy(ctx, channel, message)
	}
	return in.confirmDeploy(ctx, channel, message, command.Commit)
}

// offerDeploy posts what a deploy would install and records the commit the answer names as the one to confirm.
// The previous answer can be confirmed no more.
func (in *inbound) offerDeploy(ctx context.Context, channel string, message Message) (bool, error) {
	if err := updateDeployRecord(in.geom.DeployPath, func(record *deployRecord) { record.Offer = nil }); err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "nothing was deployed", err)
	}
	plan, err := in.hub.Deploys.Plan(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		in.answer(ctx, channel, fmt.Sprintf("nothing was deployed: %v", err))
		return true, nil
	}
	if plan.Current {
		in.answer(ctx, channel, fmt.Sprintf("the installed build %s is the newest commit already, so there is nothing to deploy", plan.Installed))
		return true, nil
	}
	postedTS, err := in.slack.PostTimestamped(ctx, channel, slackEscape.Replace(offerText(plan)), Sender{})
	if err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "what would be deployed could not be posted", err)
	}
	offer := deployOffer{Commit: plan.Commit, PostedTS: postedTS, PostedAt: in.clock.Now()}
	if err := updateDeployRecord(in.geom.DeployPath, func(record *deployRecord) { record.Offer = &offer }); err != nil {
		in.answer(ctx, channel, fmt.Sprintf("that answer cannot be confirmed: %v; write `%s` again", err, deployText("")))
	}
	return true, nil
}

// offerText words what plan would install and the command that confirms it.
func offerText(plan DeployPlan) string {
	lines := []string{
		"nothing is deployed yet",
		"installed now: " + plan.Installed,
		fmt.Sprintf("the script `%s` would deploy: %s", plan.Script, shortCommit(plan.Commit)),
	}
	if plan.Listed {
		lines = append(lines, fmt.Sprintf("landings between them, newest first: %d", len(plan.Landings)))
		for _, landing := range plan.Landings[:min(len(plan.Landings), shownLandings)] {
			if characters := []rune(landing); len(characters) > shownLandingLength {
				landing = string(characters[:shownLandingLength]) + " …"
			}
			lines = append(lines, "• "+landing)
		}
		if more := len(plan.Landings) - shownLandings; more > 0 {
			lines = append(lines, fmt.Sprintf("… and %d more", more))
		}
	} else {
		lines = append(lines, "the installed build is not in the history of that commit, so the landings between them cannot be listed")
	}
	return strings.Join(append(lines, fmt.Sprintf("to deploy exactly this commit, write `%s` within %d minutes",
		deployText(shortCommit(plan.Commit)), int(deployConfirmWindow.Minutes()))), "\n")
}

// confirmDeploy releases the deploy of commit when the last answer named it and still stands, and answers either way.
// The answer is used up before the release, so no repeat of the confirmation releases a second deploy.
func (in *inbound) confirmDeploy(ctx context.Context, channel string, message Message, commit string) (bool, error) {
	record, err := readDeployRecord(in.geom.DeployPath)
	if err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "nothing was deployed", err)
	}
	confirmation := usedConfirmation{Channel: channel, TS: message.TS}
	if record.Used != nil && *record.Used == confirmation {
		in.answer(ctx, channel, "this confirmation was already handled; the board shows whether its deploy was released")
		return true, nil
	}
	refuse := func(reason string) (bool, error) {
		in.answer(ctx, channel, fmt.Sprintf("nothing was deployed: %s; write `%s` to see what would be deployed now", reason, deployText("")))
		return true, nil
	}
	if reason := offerRefusal(record.Offer, commit, message.TS, in.clock.Now()); reason != "" {
		return refuse(reason)
	}
	offered := record.Offer.Commit
	plan, err := in.hub.Deploys.Plan(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return refuse(err.Error())
	}
	if plan.Commit != offered {
		return refuse(fmt.Sprintf("the newest commit is now %s, not %s", shortCommit(plan.Commit), shortCommit(offered)))
	}
	if err := updateDeployRecord(in.geom.DeployPath, func(record *deployRecord) { record.Offer, record.Used = nil, &confirmation }); err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "nothing was deployed", err)
	}
	action, err := in.hub.Deploys.Release(offered)
	if err != nil {
		return refuse(err.Error())
	}
	in.announceRelease(ctx, channel, offered, action)
	return true, nil
}

// offerRefusal returns why a message with timestamp ts, handled at now, does not confirm commit against offer.
// It is empty when the message does.
func offerRefusal(offer *deployOffer, commit, ts string, now time.Time) string {
	switch {
	case offer == nil:
		return "no answer waits for a confirmation"
	case !strings.HasPrefix(offer.Commit, commit):
		return fmt.Sprintf("the last answer named %s, not %s", shortCommit(offer.Commit), commit)
	case compareTS(ts, offer.PostedTS) <= 0:
		return "the confirmation was written before the answer it confirms"
	case slackMessageTime(ts).Sub(slackMessageTime(offer.PostedTS)) > deployConfirmWindow, now.Sub(offer.PostedAt) > deployConfirmWindow:
		return fmt.Sprintf("the confirmation came more than %d minutes after the answer", int(deployConfirmWindow.Minutes()))
	}
	return ""
}

// announceRelease records the released deploy as one whose result is owed to channel.
// It answers in the channel and tells the hub's own orch, which is asked for nothing.
func (in *inbound) announceRelease(ctx context.Context, channel, commit string, action DeployAction) {
	name := strings.TrimSpace(action.Handle + " `" + action.Slug + "`")
	answer := fmt.Sprintf("released the deploy of %s as the action %s", shortCommit(commit), name)
	err := updateDeployRecord(in.geom.DeployPath, func(record *deployRecord) {
		if owed := (releasedDeploy{Action: action.Slug, Channel: channel}); !slices.Contains(record.Released, owed) {
			record.Released = append(record.Released, owed)
		}
	})
	if err != nil {
		answer += fmt.Sprintf(", but its result will not be posted here: %v", err)
	} else {
		answer += "; its result is posted here"
	}
	for _, slug := range action.Waiting {
		answer += fmt.Sprintf("; the draft `%s` still waits and was left alone", slug)
	}
	receiver, err := orchName(in.geom.Shortname, "")
	if err == nil {
		err = in.mailNotice(receiver, fmt.Sprintf("%s the operator released the deploy of %s in Slack, as the action %s; nothing is asked of you",
			RelayNoticePrefix, shortCommit(commit), name))
	}
	if err != nil {
		logger.Warn("slackengine: the hub's orch was not told of a released deploy", "action", action.Slug, "error", err)
		answer += "; the hub's orch was not told"
	}
	in.answer(ctx, channel, answer)
}

// reportDeploys posts the result of each released deploy that has ended to the channel it was released in.
// A result that could not be read or posted stays owed, except one that is refused for its channel.
func (in *inbound) reportDeploys(ctx context.Context) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	record, err := readDeployRecord(in.geom.DeployPath)
	if err != nil {
		return err
	}
	var failures []error
	for _, released := range record.Released {
		result, err := in.hub.Deploys.Result(released.Action)
		if err == nil && result == "" {
			continue
		}
		if err == nil {
			err = in.postAnswer(ctx, released.Channel, fmt.Sprintf("the deploy `%s` %s", released.Action, result))
		}
		if err != nil {
			if !refusesChannel(err) {
				failures = append(failures, err)
				continue
			}
			logger.Warn("slackengine: the channel of a deploy's result was refused", "action", released.Action, "channel", released.Channel, "error", err)
		}
		if err := updateDeployRecord(in.geom.DeployPath, func(record *deployRecord) {
			record.Released = slices.DeleteFunc(record.Released, func(held releasedDeploy) bool { return held == released })
		}); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// refusesChannel reports whether err says that no later post to the same channel would be taken either.
func refusesChannel(err error) bool {
	if errors.Is(err, errChannelRefused) {
		return true
	}
	refusal, refused := isAPIError(err)
	return refused && slices.Contains([]string{notInChannelCode, isArchivedCode, channelNotFoundCode}, refusal.Code)
}
