// outbound.go is the relay's read of its own mailbox: it posts each message to its sender's channel.
// Each message for `<shortname>:SLACK` is posted at least once.
// Once Slack accepted a message, the relay posts it no more within one relay process.
// At an orch's autonomy off or on, it refuses an orch strand's message that is no knock-off and no hook's reply.

package slackengine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// outboundReadTimeout bounds one read of the mailbox: the wait for mail, the posting and creel's confirmation together.
	outboundReadTimeout = 60 * time.Second
	// postingBudget is how long one read posts before it releases the rest;
	// it stays inside creel's 30-second acknowledgement window.
	postingBudget = 25 * time.Second
	// staleMailAge is the age past which mail is acknowledged without being posted.
	staleMailAge = 24 * time.Hour
	// refusalCap is how many times Slack may refuse one message with an error code before the relay drops it.
	refusalCap = 5
	// orchIcon and programIcon are the icons a post shows for mail from an orch and from a program.
	orchIcon    = ":robot_face:"
	programIcon = ":gear:"
	// isArchivedCode and channelNotFoundCode are the codes Slack answers a post to an archived or a gone channel with.
	isArchivedCode      = "is_archived"
	channelNotFoundCode = "channel_not_found"
)

// errReadBudget is what a read's handler returns when its posting budget ends;
// the rest stays unposted until the next read.
var errReadBudget = errors.New("slack: the posting budget of one read ended; the rest waits for the next read")

// errNoOpenChannel is what a post answers for a beam with no open channel.
// It applies only while the beam listing cannot be read.
// The message waits unhandled and is delivered again in a later read.
var errNoOpenChannel = errors.New("slack: the beam has no open channel while its listing is unread")

// slackWideCodes holds Slack's error codes that concern the token, the workspace or Slack's service, and no one channel.
var slackWideCodes = map[string]bool{
	"not_authed":                true,
	"invalid_auth":              true,
	"account_inactive":          true,
	"token_revoked":             true,
	"token_expired":             true,
	"not_allowed_token_type":    true,
	"two_factor_setup_required": true,
	"app_access_restricted":     true,
	"team_access_not_granted":   true,
	"enterprise_is_restricted":  true,
	"org_login_required":        true,
	"team_added_to_org":         true,
	"accesslimited":             true,
	"message_limit_exceeded":    true,
	"internal_error":            true,
	"fatal_error":               true,
	"service_unavailable":       true,
	"request_timeout":           true,
}

// outboxRecord is the outbox file's content.
// Handled holds the IDs of the messages a read has handled and not yet acknowledged.
// Refusals counts how often Slack refused each message that is not yet handled.
// Stale counts the messages skipped as stale mail whose line is not yet posted.
type outboxRecord struct {
	Handled  []int64       `json:"handled,omitempty"`
	Refusals map[int64]int `json:"refusals,omitempty"`
	Stale    int           `json:"stale,omitempty"`
}

// outbound is one read of the relay's mailbox, posting its mail to the orchs' channels.
type outbound struct {
	geom    Geometry
	mailbox Mailbox
	slack   SlackClient
	clock   Clock
	wait    *loopWait
	keeper  *channelKeeper
	hub     Hub
	// unsaved is the outbox record a failed write left unstored;
	// while set it stands in for the file, so a message Slack accepted is not posted again.
	unsaved *outboxRecord
	// saveFault is the first failed write of the outbox record in the current read.
	saveFault error
	// operator is the Slack user id of the configured operator, read at the start of each read; empty when none is set.
	operator string
	// mentions is when each knock-off last mentioned the operator, kept for the relay process's life.
	mentions operatorMentions
}

// newOutbound returns an outbound that reads mail from mailbox and posts it to channels of the given geometry.
func newOutbound(geom Geometry, mailbox Mailbox, slack SlackClient, clock Clock, floor *sharedFloor, keeper *channelKeeper, hub Hub) *outbound {
	return &outbound{geom: geom, mailbox: mailbox, slack: slack, clock: clock, wait: newLoopWait(floor), keeper: keeper, hub: hub}
}

// read waits for mail in the mailbox and posts it to the channels of its senders.
// It returns how long to wait before the next read, and an error.
// The wait is the floor after mail arrived, and a rate limit's retry wait after a limit.
// It is none after a poll that found no mail once it had waited out the floor.
// It doubles after a read that failed before any mail arrived, or that found no mail sooner.
// Mail is acknowledged only once the mailbox confirms it.
// Until then the outbox record keeps each handled message, so a redelivered read posts nothing twice.
// A post Slack accepted counts as done whatever fails after it.
// An outbox record the file does not hold is kept in memory in its place until the file takes it.
// When ctx ends during the wait for mail, it returns at once, and mail that arrives later stays unread.
func (out *outbound) read(ctx context.Context) (time.Duration, error) {
	setup, found, err := ReadSetup(out.geom.SetupPath)
	if err != nil {
		return out.wait.afterIdle(), err
	}
	if !found {
		return out.wait.afterIdle(), fmt.Errorf("slack: the setup file %s is gone; way forward: run `lym slack setup --operator <user-id>` from the operator's terminal", out.geom.SetupPath)
	}
	out.operator = setup.OperatorID
	out.saveFault = nil
	handlerRan := false
	pollStarted := out.clock.Now()
	err = out.readWait(ctx, func(messages []creelengine.Message) error {
		handlerRan = true
		return out.post(ctx, messages)
	})
	switch {
	case err == nil:
		out.save(outboxRecord{})
		return out.wait.afterActivity(), out.saveFault
	case errors.Is(err, errReadBudget):
		return out.wait.afterActivity(), out.saveFault
	case errors.Is(err, creelengine.ErrWaitTimeout) && !handlerRan:
		return out.wait.afterEmptyPoll(out.clock.Now().Sub(pollStarted)), nil
	}
	err = errors.Join(err, out.saveFault)
	if limit, ok := isRateLimit(err); ok {
		return out.wait.afterRateLimit(limit), err
	}
	if handlerRan {
		return out.wait.afterActivity(), err
	}
	return out.wait.afterIdle(), err
}

// readWait waits for unread mail, hands it to handle and acknowledges it when handle returns nil.
// It returns ctx's error when ctx ends first, after any handle call in progress has returned.
// Once it has returned, handle is not called, and mail that arrives stays unread.
func (out *outbound) readWait(ctx context.Context, handle func([]creelengine.Message) error) error {
	var mu sync.Mutex
	abandoned := false
	answered := make(chan error, 1)
	// The mailbox's wait takes no context, so waiting for it would hold the caller for up to the read's whole timeout.
	go func() {
		answered <- out.mailbox.ReadWait(outboundReadTimeout, func(messages []creelengine.Message) error {
			mu.Lock()
			defer mu.Unlock()
			if abandoned {
				return ctx.Err()
			}
			return handle(messages)
		})
	}()
	select {
	case err := <-answered:
		return err
	case <-ctx.Done():
		mu.Lock()
		defer mu.Unlock()
		abandoned = true
		return ctx.Err()
	}
}

// post is the read's handler.
// It posts each message not yet in the outbox record, oldest first, and records each one once it is done.
// It then posts the line naming the stale mail the record counts, whether or not the read ended early,
// so the line survives a failed read.
// A line that fails to post stays counted in the record for the next read;
// its failure is returned only when the messages themselves posted.
// The line waits for the next read when the read ended on a rate limit, a further call only prolonging it.
func (out *outbound) post(ctx context.Context, messages []creelengine.Message) error {
	record, err := out.loadOutbox()
	if err != nil {
		return err
	}
	postErr := out.postMessages(ctx, &record, messages)
	if _, limited := isRateLimit(postErr); limited {
		return postErr
	}
	reportErr := out.reportStale(ctx, &record)
	if postErr != nil {
		if reportErr != nil {
			logger.Warn("slackengine: the line about stale mail was not posted", "error", reportErr)
		}
		return postErr
	}
	return reportErr
}

// reportStale posts the line naming the stale mail the record counts to the prime's channel.
// It posts nothing when the record counts none.
// The count is cleared only once the line is posted, or dropped because forwarding is off.
func (out *outbound) reportStale(ctx context.Context, record *outboxRecord) error {
	if record.Stale == 0 {
		return nil
	}
	prime, err := orchName(out.geom.Shortname, "")
	if err != nil {
		return err
	}
	line := fmt.Sprintf("%d messages older than 24 hours were not posted; read them with `lym creel log --to %s`", record.Stale, out.relayName())
	err = out.postRecovered(ctx, prime, line, out.relaySender())
	if errors.Is(err, errForwardingOff) {
		logger.Info("slackengine: the line about stale mail is dropped, since the slack button of the hub's orch is off", "stale", record.Stale)
	} else if err != nil {
		return fmt.Errorf("slack: post the line about stale mail: %w", err)
	}
	record.Stale = 0
	out.save(*record)
	return nil
}

// postMessages posts each message not yet in record, oldest first, and saves the record after each one it handles.
// Mail older than 24 hours is counted in the record instead of posted.
// Mail of an orch whose slack button is off is handled unposted.
// A message whose first line is a knock-off header mentions the configured operator, whoever sent it.
// It mentions no one when a post with the same slug and key mentioned the operator less than the mention window ago;
// a keyless post meets only an earlier keyless post of its slug.
// A refused message stays unhandled.
// So does one whose beam has no open channel.
// So does one whose channel a failed local read or write keeps from being made, judged or recorded.
// So do the later messages of its orch, while the mail of the other orchs is posted.
// The joined errors of such messages are returned at the end.
// Any other failure ends the posting at once.
func (out *outbound) postMessages(ctx context.Context, record *outboxRecord, messages []creelengine.Message) error {
	forwarding, err := readForwardingIn(out.geom)
	if err != nil {
		return err
	}
	window := out.mentions.window(out.hub.MentionWindow)
	messages = slices.Clone(messages)
	slices.SortFunc(messages, func(a, b creelengine.Message) int { return cmp.Compare(a.ID, b.ID) })
	started := out.clock.Now()
	blocked := map[string]bool{}
	var failures []error
	for _, message := range messages {
		if slices.Contains(record.Handled, message.ID) {
			continue
		}
		if out.clock.Now().Sub(started) >= postingBudget {
			if len(failures) > 0 {
				return errors.Join(failures...)
			}
			return errReadBudget
		}
		if out.clock.Now().Sub(message.Posted) > staleMailAge {
			record.Stale++
		} else if orch, sender, ok := outboundRoute(out.geom.Machine, out.geom.Shortname, message); !ok {
			logger.Warn("slackengine: dropped mail from a sender the relay does not post", "id", message.ID, "from", message.From)
		} else if !sortedContains(forwarding, orch) {
			logger.Info("slackengine: dropped mail of an orch whose slack button is off", "id", message.ID, "from", message.From, "orch", orch)
		} else if blocked[orch] {
			continue
		} else {
			text := slackEscape.Replace(message.Body)
			slug, key, knockOff := knockOffHeader(message.Body)
			mention := knockOff && out.mentions.due(out.operator, slug, key, out.clock.Now(), window)
			if mention {
				text = mentionText(out.operator, text)
			}
			if err := out.postTo(ctx, record, message, orch, text, sender); err != nil {
				failures = append(failures, err)
				if !errors.Is(err, errNoOpenChannel) && !errors.Is(err, errChannelUnjudged) && !isRefusal(err) {
					return errors.Join(failures...)
				}
				blocked[orch] = true
				continue
			}
			if mention {
				out.mentions.record(slug, key, out.clock.Now(), window)
			}
		}
		record.Handled = append(record.Handled, message.ID)
		delete(record.Refusals, message.ID)
		out.save(*record)
	}
	return errors.Join(failures...)
}

// isRefusal reports whether err is a refusal of one message or its channel.
// Such an error holds an error code of Slack's or a refused channel, and no rate limit.
// A code that concerns the token, the workspace or Slack's service is no refusal of a message.
// An error that also holds a failed local read or write for the channel is none either.
func isRefusal(err error) bool {
	if _, limited := isRateLimit(err); limited || errors.Is(err, errChannelUnjudged) {
		return false
	}
	refusal, refused := isAPIError(err)
	// A missing scope stops all posting only when a post answers it; another call's says nothing about posting.
	if refused && (slackWideCodes[refusal.Code] || refusal.Method == postMessageMethod && refusal.Code == MissingScopeCode) {
		return false
	}
	return refused || errors.Is(err, errChannelRefused)
}

// outboundRoute names the orch whose channel the message is posted to and the sender it is posted under.
// An orch strand routes to its own orch, a program of the beam `<shortname>:<slug>:<NAME>` to that beam's orch,
// and a program `<shortname>:<NAME>` to the hub's orch.
// The sender carries the creel name on machine as its name, and an icon for an orch or for a program.
// It reports ok false for a strand that is no orch, another hub's program and `EXTERNAL`.
func outboundRoute(machine, shortname string, message creelengine.Message) (string, Sender, bool) {
	if creelengine.IsOrchStrand(message.From) {
		orch, err := orchName(shortname, agentname.TaskSlug(message.From))
		return orch, Sender{Username: agentname.FormatMachineAddress(machine, message.From), IconEmoji: orchIcon}, err == nil
	}
	programShortname, name, err := agentname.ParseProgram(message.From)
	if err != nil || programShortname != shortname || name == agentname.External {
		return "", Sender{}, false
	}
	orch, err := orchName(shortname, programSlug(message.From, programShortname, name))
	return orch, Sender{Username: agentname.FormatMachineAddress(machine, message.From), IconEmoji: programIcon}, err == nil
}

// channelFor returns the channel entry a post for orch goes to, and the orch whose channel that is.
// The hub's orch and a listed beam's orch get their channel, made if needed.
// A channel is made for the first mail routed to it, while its slack button is on.
// A beam the beam listing does not name posts to the prime's channel, reopening nothing.
// While the listing cannot be read, a beam whose channel the map holds open posts there.
func (out *outbound) channelFor(ctx context.Context, orch string) (ChannelEntry, string, error) {
	slug, err := slugOf(orch)
	if err != nil {
		return ChannelEntry{}, "", err
	}
	if slug == "" {
		entry, err := out.keeper.ensure(ctx, orch)
		return entry, orch, err
	}
	beams, err := out.hub.Beams()
	if err != nil {
		channelMap, mapErr := ReadChannelMap(out.geom.ChannelMapPath)
		entry, held := channelMap.Channels[orch]
		if mapErr != nil || !held || entry.Archived {
			return ChannelEntry{}, "", errors.Join(errNoOpenChannel, mapErr)
		}
		return entry, orch, nil
	}
	if slices.Contains(beams, slug) {
		entry, err := out.keeper.ensure(ctx, orch)
		return entry, orch, err
	}
	prime, err := orchName(out.geom.Shortname, "")
	if err != nil {
		return ChannelEntry{}, "", err
	}
	entry, err := out.keeper.ensure(ctx, prime)
	return entry, prime, err
}

// postTo posts a message for orch under the sender's name and icon.
// It returns nil once the message is posted or dropped,
// and when its channel's orch has no open channel and has its slack button off.
func (out *outbound) postTo(ctx context.Context, record *outboxRecord, message creelengine.Message, orch, text string, sender Sender) error {
	entry, channelOrch, err := out.channelFor(ctx, orch)
	if err == nil {
		err = out.postRecovered(ctx, channelOrch, text, sender)
	}
	if err == nil {
		return nil
	}
	if errors.Is(err, errForwardingOff) {
		logger.Info("slackengine: dropped mail whose channel's orch has its slack button off", "id", message.ID, "from", message.From, "error", err)
		return nil
	}
	if errors.Is(err, errNoOpenChannel) {
		return err
	}
	dropped, refuseErr := out.refused(ctx, entry.ID, record, message, err)
	if dropped {
		return nil
	}
	return refuseErr
}

// postRecovered posts text to the orch's channel under the sender's name and icon.
// If the channel is archived, unjoined or missing, it recovers the channel and posts once more.
func (out *outbound) postRecovered(ctx context.Context, orch, text string, sender Sender) error {
	entry, err := out.keeper.ensure(ctx, orch)
	if err != nil {
		return err
	}
	postErr := out.slack.PostAs(ctx, entry.ID, text, sender)
	refusal, refused := isAPIError(postErr)
	if !refused {
		return postErr
	}
	var recoverErr error
	switch refusal.Code {
	case isArchivedCode:
		if err := updateChannelEntry(out.geom, orch, entry.ID, func(current *ChannelEntry) { current.Archived = true }); err != nil {
			recoverErr = fmt.Errorf("%w: %w", errChannelUnjudged, err)
		} else {
			entry, recoverErr = out.keeper.ensure(ctx, orch)
		}
	case notInChannelCode:
		recoverErr = out.keeper.join(ctx, orch)
	case channelNotFoundCode:
		if err := out.dropEntry(orch, entry.ID); err != nil {
			recoverErr = fmt.Errorf("%w: %w", errChannelUnjudged, err)
		} else {
			entry, recoverErr = out.keeper.ensure(ctx, orch)
		}
	default:
		return postErr
	}
	if recoverErr != nil {
		// The post's refusal stays text, so that the failure of the recovery alone decides what the error counts as.
		return fmt.Errorf("slack: recover the channel of %s after %s: %w", orch, refusal.Code, recoverErr)
	}
	return out.slack.PostAs(ctx, entry.ID, text, sender)
}

// dropEntry removes the orch's entry from the channel map when it still holds the channel id.
func (out *outbound) dropEntry(orch, channelID string) error {
	return UpdateChannelMap(out.geom.ChannelMapPath, func(channelMap *ChannelMap) error {
		if entry, held := channelMap.Channels[orch]; held && entry.ID == channelID {
			delete(channelMap.Channels, orch)
		}
		return nil
	})
}

// refused counts Slack's refusal of message in the record and saves it.
// A refusal is a post Slack refused with an error code or a channel the keeper refused.
// A failure that is neither counts toward no cap: a transport failure, a server error, a rate limit,
// or a code that concerns the token, the workspace or Slack's service.
// Once the count reaches refusalCap, it posts one line naming the message and reports that it drops the message.
// The line goes to channel, the message's channel, or to the prime's channel when channel is empty.
// Otherwise it returns err, and the message stays queued.
func (out *outbound) refused(ctx context.Context, channel string, record *outboxRecord, message creelengine.Message, err error) (bool, error) {
	if !isRefusal(err) {
		return false, err
	}
	if record.Refusals == nil {
		record.Refusals = map[int64]int{}
	}
	record.Refusals[message.ID]++
	if !refusalDrops(record.Refusals[message.ID]) {
		out.save(*record)
		return false, err
	}
	line := fmt.Sprintf("message %d from %s was refused by Slack %d times and is dropped; read it with `lym creel log --to %s`", message.ID, message.From, refusalCap, out.relayName())
	out.postDroppedLine(ctx, channel, line)
	return true, nil
}

// refusalDrops reports whether a message Slack has refused refusals times is dropped.
func refusalDrops(refusals int) bool {
	return refusals >= refusalCap
}

// postDroppedLine posts the line about a dropped message to the channel, or to the prime's when channel is empty.
// When the prime's channel is refused too, the line reaches the hub's orch as a `[slack relay]` notice.
func (out *outbound) postDroppedLine(ctx context.Context, channel, line string) {
	prime, err := orchName(out.geom.Shortname, "")
	if err != nil {
		logger.Warn("slackengine: the line about a dropped message was not posted", "error", err)
		return
	}
	orch := prime
	if channelMap, mapErr := ReadChannelMap(out.geom.ChannelMapPath); mapErr == nil && channel != "" {
		if held, ok := channelMap.OrchOf(channel); ok {
			orch = held
		}
	}
	postErr := out.postRecovered(ctx, orch, line, out.relaySender())
	if postErr == nil {
		return
	}
	logger.Warn("slackengine: the line about a dropped message was not posted", "orch", orch, "error", postErr)
	if errors.Is(postErr, errChannelRefused) && orch == prime {
		if _, mailErr := out.mailbox.Post(prime, RelayNoticePrefix+" "+line); mailErr != nil {
			logger.Warn("slackengine: the relay notice for a dropped message was not posted", "receiver", prime, "error", mailErr)
		}
	}
}

// relayName returns the relay's program name, `<shortname>:SLACK`.
func (out *outbound) relayName() string {
	return out.geom.Shortname + ":" + SlackProgram
}

// relaySender returns the sender of the relay's own lines: its program name on the machine, and the program icon.
func (out *outbound) relaySender() Sender {
	return Sender{Username: agentname.FormatMachineAddress(out.geom.Machine, out.relayName()), IconEmoji: programIcon}
}

// programSlug returns the beam slug of a program sender of the form `<shortname>:<slug>:<NAME>`, empty for the two-segment form.
func programSlug(from, shortname, name string) string {
	middle, found := strings.CutPrefix(from, shortname+":")
	if !found {
		return ""
	}
	slug, found := strings.CutSuffix(middle, ":"+name)
	if !found || agentname.ValidateSlug(slug) != nil {
		return ""
	}
	return slug
}

// loadOutbox returns the outbox record: the one a failed write left in memory, otherwise the file's.
func (out *outbound) loadOutbox() (outboxRecord, error) {
	if out.unsaved != nil {
		return cloneOutbox(*out.unsaved), nil
	}
	record, _, err := state.ReadJSON[outboxRecord](out.geom.OutboxPath, recordLockPath(out.geom.OutboxPath))
	if err != nil {
		return outboxRecord{}, fmt.Errorf("slack: read the outbox file %s: %w", out.geom.OutboxPath, err)
	}
	return record, nil
}

// save stores record in the outbox file.
// A failed write keeps a copy of record in memory in the file's place and keeps the error for the read to return,
// so the write never turns a message Slack accepted into one to post again.
func (out *outbound) save(record outboxRecord) {
	if err := state.WriteJSON(out.geom.OutboxPath, recordLockPath(out.geom.OutboxPath), record); err != nil {
		unsaved := cloneOutbox(record)
		out.unsaved = &unsaved
		if out.saveFault == nil {
			out.saveFault = fmt.Errorf("slack: write the outbox file %s; the relay keeps the record in memory: %w", out.geom.OutboxPath, err)
		}
		return
	}
	out.unsaved = nil
}

// cloneOutbox returns a copy of record that shares no slice or map with it.
func cloneOutbox(record outboxRecord) outboxRecord {
	return outboxRecord{Handled: slices.Clone(record.Handled), Refusals: maps.Clone(record.Refusals), Stale: record.Stale}
}
