// bridgeout.go posts the machine mail addressed to an orch on another machine to the bridge channel of its pair.
// It holds the mail that cannot be posted yet.

package slackengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// peerHandover is the age from which a message to a machine that a peer link carries mail to is posted here.
const peerHandover = 2 * time.Minute

const (
	// peerUnapprovedReason is the hold reason for mail to a machine the operator has not approved.
	peerUnapprovedReason = "peer-unapproved"
	// buttonOffReason is the reason reported for mail of an orch whose button is off.
	buttonOffReason = "button-off"
	// bridgeNameTakenReason is the hold reason for a bridge channel name that someone else's channel holds.
	bridgeNameTakenReason = "bridge-name-taken"
	// bridgeArchivedReason is the hold reason for a bridge channel found archived.
	bridgeArchivedReason = "bridge-archived"
	// peerNotInvitedKind is the kind of the notice about a refused invite of the peer's bot into a bridge channel.
	// The hold itself carries Slack's code as its reason.
	peerNotInvitedKind = "peer-not-invited"
)

// sendHoldKinds are the kinds of the send-side notices whose episode ends with the hold.
var sendHoldKinds = []string{peerUnapprovedReason, bridgeNameTakenReason, bridgeArchivedReason, peerNotInvitedKind}

// bridgeSender posts the machine mail to the bridge channels.
// It is not safe for concurrent use.
type bridgeSender struct {
	geom    Geometry
	mailbox Mailbox
	slack   SlackClient
	clock   Clock
	keeper  *channelKeeper
	// peerDirs returns the directories of this machine's peer link.
	peerDirs func() (peerengine.Dirs, error)
	// held holds the notice keys of the holds the current send met.
	held map[string]bool
}

// newBridgeSender returns a sender of machine mail that reads the peer link at the directories peerDirs returns.
func newBridgeSender(
	geom Geometry, mailbox Mailbox, slack SlackClient, clock Clock, keeper *channelKeeper, peerDirs func() (peerengine.Dirs, error),
) *bridgeSender {
	return &bridgeSender{
		geom: geom, mailbox: mailbox, slack: slack, clock: clock, keeper: keeper, peerDirs: peerDirs, held: map[string]bool{},
	}
}

// linkCarriedMachines returns the machines an open peer link carries mail to.
func (s *bridgeSender) linkCarriedMachines() map[string]bool {
	dirs, err := s.peerDirs()
	var meetings []peerservice.Meeting
	if err == nil {
		meetings, err = peerservice.ReadMeetings(dirs)
	}
	if err != nil {
		logger.Debug("slackengine: the peer links are not read, so the relay posts all machine mail", "error", err)
		return nil
	}
	return peerservice.MailMachines(meetings)
}

// relayProgramSender returns the sender of this program's own lines:
// its name on this machine, and the program icon.
func relayProgramSender(geom Geometry) Sender {
	name := agentname.FormatMachineAddress(geom.Machine, geom.Shortname+":"+SlackProgram)
	return Sender{Username: name, IconEmoji: programIcon}
}

// settleAccepted settles as delivered each message the post record holds as accepted.
// An entry is dropped once its settle gets a reply, a refusal included.
func (s *bridgeSender) settleAccepted() error {
	posts, err := readBridgePosts(s.geom.BridgePostsPath)
	if err != nil {
		return err
	}
	ids := make([]int64, 0, len(posts.Accepted))
	for id := range posts.Accepted {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var failures []error
	for _, id := range ids {
		if err := s.settleDelivered(&posts, id, posts.Accepted[id]); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// settleDelivered settles message id as delivered at Slack's timestamp ts,
// and drops it from the accepted posts once the settle gets a reply, a refusal included.
func (s *bridgeSender) settleDelivered(posts *bridgePosts, id int64, ts string) error {
	err := s.mailbox.SettleMachineDelivered(id, ts)
	if err != nil && !creelengine.IsDaemonRefusal(err) {
		return fmt.Errorf("slack: settle message %d delivered: %w", id, err)
	}
	delete(posts.Accepted, id)
	return writeBridgePosts(s.geom.BridgePostsPath, *posts)
}

// send posts the machine mail it takes to the bridge channels, oldest first.
// It also settles the accepted posts the record still holds.
// It reports whether it posted any.
// A message the record holds as accepted, whose settle has not yet succeeded, is not posted again.
// A held message the mail store returns at its hour is no longer taken, so it is never posted.
// A message to a machine that an open link carries mail to is skipped until it is two minutes old.
// After a message whose post failed, the later messages of its two orchs wait for the next send.
// The refusal and part counts of messages no longer held are dropped.
// A send with no failure also clears the notice marks of holds that no taken message meets any more.
// Once ctx has ended, it takes up no further message and clears no notice mark, and the end of ctx alone is no failure.
func (s *bridgeSender) send(ctx context.Context) (bool, error) {
	settleErr := s.settleAccepted()
	if ctx.Err() != nil {
		return false, settleErr
	}
	messages, err := s.mailbox.TakeMachine()
	if err != nil {
		return false, errors.Join(settleErr, fmt.Errorf("slack: take the machine mail: %w", err))
	}
	posts, err := readBridgePosts(s.geom.BridgePostsPath)
	if err != nil {
		return false, errors.Join(settleErr, err)
	}
	clear(s.held)
	var failures []error
	if settleErr != nil {
		failures = append(failures, settleErr)
	}
	failures = append(failures, s.dropStaleCounts(&posts, messages)...)
	carried := s.linkCarriedMachines()
	posted := false
	// blocked maps each pair whose message failed to the reason to report for its later messages, empty for none.
	blocked := map[[2]string]string{}
	for _, message := range messages {
		if ctx.Err() != nil {
			break
		}
		if _, accepted := posts.Accepted[message.ID]; accepted {
			continue
		}
		if carried[message.ReceivingMachine] && s.clock.Now().Sub(message.Posted) < peerHandover {
			continue
		}
		pair := [2]string{message.From, message.To}
		if reason, waits := blocked[pair]; waits {
			if reason != "" {
				failures = append(failures, s.report(message.ID, reason))
			}
			continue
		}
		sent, err := s.sendOne(ctx, message, &posts)
		posted = posted || sent
		if err == nil {
			continue
		}
		failures = append(failures, err)
		if _, limited := isRateLimit(err); limited {
			break
		}
		if !sent {
			blocked[pair] = pairHoldReason(err)
		}
	}
	// An ended context can leave messages unvisited, whose holds must keep their marks.
	if len(failures) == 0 && ctx.Err() == nil {
		failures = append(failures, s.clearEndedNotices())
	}
	return posted, errors.Join(failures...)
}

// pairHoldReason returns Slack's code when err holds the later messages of its pair for the same reason:
// any code Slack answered with, except the refusal of one post.
// Otherwise it returns "".
func pairHoldReason(err error) string {
	if refusal, refused := isAPIError(err); refused && (!isRefusal(err) || refusal.Method != postMessageMethod) {
		return refusal.Code
	}
	return ""
}

// dropStaleCounts drops from the post record the refusal and part counts of the ids the messages do not hold.
func (s *bridgeSender) dropStaleCounts(posts *bridgePosts, messages []creelengine.MachineOutbound) []error {
	taken := map[int64]bool{}
	for _, message := range messages {
		taken[message.ID] = true
	}
	changed := false
	for _, counts := range []map[int64]int{posts.Refusals, posts.PartsPosted} {
		for id := range counts {
			if !taken[id] {
				delete(counts, id)
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	if err := writeBridgePosts(s.geom.BridgePostsPath, *posts); err != nil {
		return []error{err}
	}
	return nil
}

// clearEndedNotices clears the mark of each send-side hold notice that no taken message met in this send.
func (s *bridgeSender) clearEndedNotices() error {
	notices, err := readBridgeNotices(s.geom.BridgeNoticesPath)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(notices.Marks))
	for key := range notices.Marks {
		kind, _, _ := strings.Cut(key, ":")
		if slices.Contains(sendHoldKinds, kind) && !s.held[key] {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var failures []error
	for _, key := range keys {
		if err := clearBridgeNotice(s.geom.BridgeNoticesPath, key); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// sendOne posts one message from the local orch to its peer and reports whether it posted.
// The message is held, not posted, when the orch's button is off, when the peer's machine is not approved,
// or when the pair cannot yet have a bridge channel; the first of these that applies gives the hold its reason.
// The peer's bot is invited into the channel first, unless the bridge map already marks it invited.
// A refused invite holds the message with Slack's code as its reason.
// A message too long for one post is posted in parts.
// A post Slack accepts is written to the post record before creel is told, so a restart never posts it again.
func (s *bridgeSender) sendOne(ctx context.Context, message creelengine.MachineOutbound, posts *bridgePosts) (bool, error) {
	peer, err := agentname.ParseMachineAddress(message.To, nil, machinename.CheckName)
	if err != nil {
		return false, fmt.Errorf("slack: the machine mail %d is addressed to no orch of another machine: %w", message.ID, err)
	}
	local, err := localBridgeAddress(s.geom.Machine, message.From)
	if err != nil {
		return false, err
	}
	peerAddress := formatBridgeAddress(peer)

	on, err := forwardingOnIn(s.geom, message.From)
	if err != nil {
		return false, err
	}
	if !on {
		return false, s.report(message.ID, buttonOffReason)
	}
	peers, err := ReadPeers(s.geom.PeersPath)
	if err != nil {
		return false, err
	}
	pin, approved := peers.Machines[peer.Machine]
	if !approved {
		line := fmt.Sprintf("mail to %s waits because the machine %s is not approved; way forward: type %s in a channel of an orch of this machine",
			peerAddress, peer.Machine, approveText(peer.Machine, ""))
		return false, s.hold(ctx, message, peerUnapprovedReason, bridgeNoticeKey(peerUnapprovedReason, message.From, peerAddress), line)
	}

	channelID, held, err := s.channelOf(ctx, message, local, peer, pin)
	if err != nil || held {
		return false, err
	}
	bridgeMap, err := ReadBridgeMap(s.geom.BridgeMapPath)
	if err != nil {
		return false, err
	}
	if !bridgeMap.Channels[channelID].PeerInvited {
		invited, err := s.invitePeerBot(ctx, message, channelID, peer, pin)
		if err != nil || !invited {
			return false, err
		}
	}

	envelope := BridgeEnvelope{From: local, To: peer, ID: message.ID, ReplyTo: message.ReplyTo, DeliveredTo: message.DeliveredTo}
	texts := bridgePostTexts(envelope, slackEscape.Replace(message.Body))
	timestamp, err := s.postTexts(ctx, message.ID, channelID, texts, Sender{Username: formatBridgeAddress(local), IconEmoji: orchIcon}, posts)
	if err != nil {
		return false, s.postRefused(message, channelID, posts, err)
	}
	if posts.Accepted == nil {
		posts.Accepted = map[int64]string{}
	}
	posts.Accepted[message.ID] = timestamp
	delete(posts.Refusals, message.ID)
	delete(posts.PartsPosted, message.ID)
	saveErr := writeBridgePosts(s.geom.BridgePostsPath, *posts)
	return true, errors.Join(saveErr, s.settleDelivered(posts, message.ID, timestamp))
}

// postTexts posts the texts of message id that the post record does not count as posted, in order.
// It returns the timestamp of the last one.
// Each post before the last is counted in the record, so a later call goes on after it.
func (s *bridgeSender) postTexts(ctx context.Context, id int64, channelID string, texts []string, sender Sender, posts *bridgePosts) (string, error) {
	last := len(texts) - 1
	for n := posts.PartsPosted[id]; n < last; n++ {
		if _, err := s.slack.PostTimestamped(ctx, channelID, texts[n], sender); err != nil {
			return "", err
		}
		if posts.PartsPosted == nil {
			posts.PartsPosted = map[int64]int{}
		}
		posts.PartsPosted[id] = n + 1
		if err := writeBridgePosts(s.geom.BridgePostsPath, *posts); err != nil {
			return "", err
		}
	}
	return s.slack.PostTimestamped(ctx, channelID, texts[last], sender)
}

// channelOf returns the id of the open bridge channel of the message's pair.
// It sets up the pair's channel when the map holds none.
// It reports held true, with the hold made, when the pair cannot have a channel yet.
// When Slack answers the setup with an error code, that code is reported as the reason the message is held.
func (s *bridgeSender) channelOf(ctx context.Context, message creelengine.MachineOutbound, local, peer agentname.MachineAddress, pin Peer) (string, bool, error) {
	peerAddress := formatBridgeAddress(peer)
	bridgeMap, err := ReadBridgeMap(s.geom.BridgeMapPath)
	if err != nil {
		return "", false, err
	}
	if channelID, found := bridgeMap.ChannelOf(message.From, peerAddress); found {
		return channelID, false, nil
	}
	channelID, reason, err := s.keeper.ensureBridge(ctx, message.From, peer, pin)
	if err != nil {
		if refusal, refused := isAPIError(err); refused {
			return "", false, errors.Join(err, s.report(message.ID, refusal.Code))
		}
		return "", false, err
	}
	if reason == "" {
		return channelID, false, nil
	}
	name := BridgeChannelName(local, peer)
	return "", true, s.hold(ctx, message, reason, bridgeNoticeKey(reason, message.From, peerAddress), bridgeHoldLine(reason, name))
}

// bridgeHoldLine returns the notice of a hold on a pair's channel name: what holds it and the way forward.
func bridgeHoldLine(reason, name string) string {
	if reason == bridgeArchivedReason {
		return fmt.Sprintf("the bridge channel %s is archived and the relay never unarchives it; "+
			"way forward: unarchive it in Slack, and the next try adopts it when this machine's bot or the approved peer's bot made it; "+
			"for a channel anyone else made, also rename it to free the name, then archive it again if wanted", name)
	}
	return fmt.Sprintf("the channel %s was made by someone other than this machine's bot or the approved peer's bot; "+
		"way forward: rename that channel in Slack, which frees the name, and the next try creates the bridge channel", name)
}

// invitePeerBot invites the peer's bot into the channel and marks the channel's entry in the bridge map as invited.
// It reports whether the bot is invited.
// A refused invite holds the message with Slack's code as its reason.
// An invite that fails on the token, the workspace or Slack's service is an error, and its code is reported too.
func (s *bridgeSender) invitePeerBot(ctx context.Context, message creelengine.MachineOutbound, channelID string, peer agentname.MachineAddress, pin Peer) (bool, error) {
	if err := s.slack.Invite(ctx, channelID, pin.BotUserID); err != nil {
		refusal, refused := isAPIError(err)
		if !refused {
			return false, err
		}
		if !isRefusal(err) {
			return false, errors.Join(err, s.report(message.ID, refusal.Code))
		}
		line := fmt.Sprintf("Slack refused inviting the bot of %s into %s with %s; way forward: invite @%s%s into that channel by hand in Slack",
			peer.Machine, channelID, refusal.Code, peerBotNamePrefix, peer.Machine)
		return false, s.hold(ctx, message, refusal.Code, bridgeNoticeKey(peerNotInvitedKind, message.From, formatBridgeAddress(peer)), line)
	}
	err := updateBridgeEntry(s.geom, channelID, func(current *BridgeEntry) { current.PeerInvited = true })
	return err == nil, err
}

// postRefused returns the error to report for a failed post of a message to a bridge channel.
// A refusal of the message or its channel counts in the post record;
// once refusals reach the limit, the message is settled returned with Slack's code.
// Any other failure counts toward no limit, a code about the token, the workspace or Slack's service included.
// Such a code is reported as the reason the message is held.
// For `is_archived` and `channel_not_found`, it also drops the channel from the bridge map,
// and the message starts again from its first part.
func (s *bridgeSender) postRefused(message creelengine.MachineOutbound, channelID string, posts *bridgePosts, postErr error) error {
	refusal, refused := isAPIError(postErr)
	if !refused {
		return postErr
	}
	if !isRefusal(postErr) {
		return errors.Join(postErr, s.report(message.ID, refusal.Code))
	}
	var failures []error
	if refusal.Code == isArchivedCode || refusal.Code == channelNotFoundCode {
		delete(posts.PartsPosted, message.ID)
		err := UpdateBridgeMap(s.geom.BridgeMapPath, func(bridgeMap *BridgeMap) error {
			delete(bridgeMap.Channels, channelID)
			return nil
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	if posts.Refusals == nil {
		posts.Refusals = map[int64]int{}
	}
	posts.Refusals[message.ID]++
	if err := writeBridgePosts(s.geom.BridgePostsPath, *posts); err != nil {
		failures = append(failures, err)
	}
	if !refusalDrops(posts.Refusals[message.ID]) {
		return errors.Join(append(failures, postErr)...)
	}
	err := s.mailbox.SettleMachineReturned(message.ID, refusal.Code)
	if err != nil && !creelengine.IsDaemonRefusal(err) {
		failures = append(failures, fmt.Errorf("slack: settle message %d returned: %w", message.ID, err))
	}
	return errors.Join(failures...)
}

// report records message id as held for reason.
// For a message no longer held, it returns no error.
func (s *bridgeSender) report(id int64, reason string) error {
	err := s.mailbox.ReportMachine(id, reason)
	if creelengine.IsDaemonRefusal(err) {
		logger.Debug("slackengine: creel refused the report of a held machine message", "id", id, "reason", reason, "error", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("slack: report message %d held for %s: %w", id, reason, err)
	}
	return nil
}

// hold reports the message held for reason and, once per episode of noticeKey, tells the local orch why.
// The notice is posted in the orch's channel and mailed to the orch.
// A hold counts toward no refusal cap and lasts until it clears or creel returns the message at its hour.
func (s *bridgeSender) hold(ctx context.Context, message creelengine.MachineOutbound, reason, noticeKey, line string) error {
	s.held[noticeKey] = true
	if err := s.report(message.ID, reason); err != nil {
		return err
	}
	marked, err := markBridgeNotice(s.geom.BridgeNoticesPath, noticeKey)
	if err != nil || !marked {
		return err
	}
	text := RelayNoticePrefix + " " + line
	entry, postErr := s.keeper.ensure(ctx, message.From)
	if postErr == nil {
		postErr = s.slack.PostAs(ctx, entry.ID, slackEscape.Replace(text), relayProgramSender(s.geom))
	}
	_, mailErr := s.mailbox.Post(message.From, text)
	if postErr != nil {
		logger.Warn("slackengine: a bridge notice was not posted in the orch's channel", "orch", message.From, "error", postErr)
	}
	if mailErr != nil {
		logger.Warn("slackengine: a bridge notice was not mailed to the orch", "orch", message.From, "error", mailErr)
	}
	if postErr != nil && mailErr != nil {
		return clearBridgeNotice(s.geom.BridgeNoticesPath, noticeKey)
	}
	return nil
}
