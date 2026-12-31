// inbound.go reads the hub's Slack channels on a hint, a resync or the relay's start.
// It forwards the operator's messages to the orch of the channel they were written in, and answers the relay commands.
// A thread reply under a knock-off or a dobby reminder line reaches the orch with that line quoted first.

package slackengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/operatorcommand"
)

// SlackProgram is the creel program name the relay signs as, formed with the hub's shortname as `<shortname>:SLACK`.
const SlackProgram = creelengine.BridgeProgram

// RelayNoticePrefix opens the body of every mail the relay posts about itself, which carries no operator authority.
// The operator's forwarded text, the one other mail the relay posts, never opens with it.
const RelayNoticePrefix = "[slack relay]"

const (
	// creelBodyLimit is the largest body creel posts, in bytes.
	creelBodyLimit = 4096
	// notInChannelCode is the code Slack answers a read or a post in a channel the bot is no member of with.
	notInChannelCode = "not_in_channel"
	// fileShareSubtype and threadBroadcastSubtype are the subtypes of a message the relay forwards besides a plain one.
	fileShareSubtype       = "file_share"
	threadBroadcastSubtype = "thread_broadcast"
	// hintThreadSeparator joins the channel and the thread timestamp in the name of a thread hint.
	hintThreadSeparator = "_"
)

// Clock is the relay's source of time.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// After returns a channel that delivers once d has passed.
	After(d time.Duration) <-chan time.Time
}

// SystemClock is a Clock that reads the wall clock.
type SystemClock struct{}

// Now returns the wall-clock time.
func (SystemClock) Now() time.Time { return time.Now() }

// After returns a channel that delivers once d of wall-clock time has passed.
func (SystemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Mailbox is the creel mailbox the relay posts to and reads, signing as `<shortname>:SLACK`.
type Mailbox interface {
	// Post leaves body as a message for receiver and returns its id.
	Post(receiver, body string) (int64, error)
	// ReadAll reads every unread message without waiting and hands them to handle, which acknowledges them by returning nil.
	ReadAll(handle func([]creelengine.Message) error) error
	// ReadWait blocks until there is unread mail, hands it to handle and acknowledges it when handle returns nil;
	// timeout bounds the wait, the handler and the confirmation together.
	ReadWait(timeout time.Duration, handle func([]creelengine.Message) error) error
	// TakeMachine answers the pending messages to orchs of other machines, oldest first.
	TakeMachine() ([]creelengine.MachineOutbound, error)
	// ReportMachine tells creel the relay holds message id for reason.
	ReportMachine(id int64, reason string) error
	// SettleMachineDelivered settles message id as posted to Slack at slackTS.
	SettleMachineDelivered(id int64, slackTS string) error
	// SettleMachineReturned settles message id as returned to its sender for reason.
	SettleMachineReturned(id int64, reason string) error
	// DeliverMachine offers creel one message from an orch of another machine and answers the id it has here.
	DeliverMachine(mail creelengine.MachineMail) (int64, error)
}

// SlackClient is the set of Slack API calls the relay makes.
type SlackClient interface {
	// History reads the channel's top-level messages after oldest, oldest first.
	History(ctx context.Context, channel, oldest string) ([]Message, error)
	// Replies reads the messages of the thread started at thread after oldest, oldest first.
	// The thread's first message is included.
	Replies(ctx context.Context, channel, thread, oldest string) ([]Message, error)
	// Latest returns the timestamp of the channel's newest message, found false for an empty channel.
	Latest(ctx context.Context, channel string) (string, bool, error)
	// PostAs posts text to the channel under the sender's name and icon;
	// a Sender field left empty leaves Slack's default.
	PostAs(ctx context.Context, channel, text string, sender Sender) error
	// CreateChannel creates a public channel called name;
	// a name that is taken is an *APIError with the code `name_taken`.
	CreateChannel(ctx context.Context, name string) (ChannelInfo, error)
	// FindChannel finds the public channel called name, archived ones included, and reports found false when there is none.
	FindChannel(ctx context.Context, name string) (ChannelInfo, bool, error)
	// Join makes the bot a member of the public channel.
	Join(ctx context.Context, channel string) error
	// Invite adds the Slack user to the channel;
	// a user who is already a member counts as invited.
	Invite(ctx context.Context, channel, user string) error
	// Rename renames the channel to name;
	// a name that is taken is an *APIError with the code `name_taken`.
	Rename(ctx context.Context, channel, name string) error
	// Archive archives the channel;
	// a channel that is already archived counts as archived.
	Archive(ctx context.Context, channel string) error
	// AuthTest checks the token and tells who it belongs to.
	AuthTest(ctx context.Context) (Identity, error)
	// BotAppID reads the id of the Slack app the bot belongs to.
	BotAppID(ctx context.Context, botID string) (string, error)
	// BotUsersNamed lists the bot users that are not deleted and whose name equals name, with their app ids;
	// an empty name lists every such bot user.
	BotUsersNamed(ctx context.Context, name string) ([]BotUser, error)
	// UserAppID reads the id of the Slack app the user belongs to, empty for a human.
	UserAppID(ctx context.Context, userID string) (string, error)
	// MemberChannels lists the public channels the bot is a member of, archived ones left out, with their creators.
	MemberChannels(ctx context.Context) ([]ChannelInfo, error)
	// PostTimestamped posts as PostAs does and answers the posted message's timestamp.
	PostTimestamped(ctx context.Context, channel, text string, sender Sender) (string, error)
	// PostThreadReply posts text in the thread started at thread, under the bot's default name.
	PostThreadReply(ctx context.Context, channel, thread, text string) error
}

// Hub is the hub state the relay reads that is not in its own files.
type Hub struct {
	// Beams lists the slugs of the hub's beams.
	Beams func() ([]string, error)
	// Paused reports whether a pause covers the orch named receiver.
	Paused func(receiver string) (bool, error)
	// Project names the board project the orch of the beam slug runs: its handle and its slug.
	// An empty slug is the hub's own orch, which runs the root project.
	// An empty handle means the board holds no entry for the beam.
	Project func(slug string) (handle, project string, err error)
	// MachineNames reads this machine's current name and its former names.
	// It is never nil.
	MachineNames func() (current string, former []string, err error)
	// MentionWindow reads `slack.remind_after_min`, within which a repeat of one knock-off mentions the operator no more.
	// A nil MentionWindow reads no window, so every knock-off post mentions the operator.
	MentionWindow func() (time.Duration, error)
	// OpenKnockOffs lists the knock-offs the hub's dobbies hold open until their end events.
	// The relay reads the thread of each, and of its reminder lines, past 24 hours while it stays open.
	// A nil OpenKnockOffs lists none.
	OpenKnockOffs func() ([]OpenKnockOff, error)
	// Deploys reads and releases the hub's deploy; its functions are never nil.
	Deploys Deploys
}

// owedRead is a read of one orch's channel, or of one thread in it, that is still to be made.
// Reads of the same orch and thread are one.
type owedRead struct {
	// orch is the creel name of the orch whose channel is read.
	orch string
	// thread is the timestamp of the thread to read, empty for the channel's top-level read.
	thread string
	// scan adds the 24-hour scan of the channel's threads to a top-level read.
	scan bool
	// notBefore is the earliest time to make the read, zero for none;
	// a rate limit's retry wait sets it.
	notBefore time.Time
}

// inbound reads the hub's Slack channels and holds the state that carries from one read to the next.
// Its reads run one at a time.
type inbound struct {
	geom    Geometry
	mailbox Mailbox
	slack   SlackClient
	hub     Hub
	clock   Clock
	keeper  *channelKeeper

	mu sync.Mutex
	// owed holds the reads a failure or the start left to make.
	owed []owedRead
	// lastAway holds the orchs the operator was away from at the previous read of the away file, valid while awayKnown.
	lastAway  []string
	awayKnown bool
	// refusedOrchs holds the orchs whose current episode of a Slack refusal posted its notice.
	refusedOrchs map[string]bool
	failing      failingMessages
	episodes     logger.EpisodeSet
	// bridgeChannelHinted is set by a hint that names a bridge channel.
	// bridgeResyncHinted is set by a hint that asks for a bridge resync.
	// takeBridgeSignals answers and clears both.
	bridgeChannelHinted bool
	bridgeResyncHinted  bool
}

// newInbound returns an inbound over the seams.
func newInbound(geom Geometry, mailbox Mailbox, slack SlackClient, hub Hub, clock Clock, keeper *channelKeeper) *inbound {
	return &inbound{
		geom: geom, mailbox: mailbox, slack: slack, hub: hub, clock: clock, keeper: keeper,
		refusedOrchs: map[string]bool{},
		failing:      failingMessages{},
	}
}

var (
	// slackLink matches a link Slack wraps in angle brackets, `<url|label>` or `<url>`, whose value is a web or mail address.
	slackLink = regexp.MustCompile(`<((?:https?://|mailto:)[^|>\s]*)(?:\|[^>]*)?>`)
	// slackUnescape reverses the three escapes Slack applies to message text.
	slackUnescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
	// slackEscape applies the three escapes Slack asks of posted text.
	slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

// inboundText turns a message's text, as Slack delivers it, into the text the orch reads.
// A link whose value starts with http://, https:// or mailto: becomes the bare value;
// the escapes `&amp;`, `&lt;` and `&gt;` are unescaped.
// A channel, a `<!here>` and a user mention stay as Slack delivers them.
func inboundText(text string) string {
	return slackUnescape.Replace(slackLink.ReplaceAllString(text, "$1"))
}

// fileLines renders one `(file not relayed: <name>)` line per file, each preceded by a newline.
// The relay never downloads a file, so the line is all the orch learns of it.
func fileLines(files []File) string {
	var lines strings.Builder
	for _, file := range files {
		fmt.Fprintf(&lines, "\n(file not relayed: %s)", file.Name)
	}
	return lines.String()
}

// orchName forms the name of the orch of the beam slug, the hub's own orch for an empty slug.
func orchName(shortname, slug string) (string, error) {
	return agentname.Format(shortname, slug, agentname.RoleOrch)
}

// slackTimestamp renders t as a Slack message timestamp, `<seconds>.<micros>`.
func slackTimestamp(t time.Time) string {
	return fmt.Sprintf("%d.%06d", t.Unix(), t.Nanosecond()/1000)
}

// parseHint reads the name of a hint: `<channel>` for a channel read and `<channel>_<thread ts>` for a thread read.
// ok is false for a name of any other shape.
func parseHint(name string) (channel, thread string, ok bool) {
	channel, thread, hasThread := strings.Cut(name, hintThreadSeparator)
	if channel == "" || (hasThread && (thread == "" || strings.Contains(thread, hintThreadSeparator))) {
		return "", "", false
	}
	return channel, thread, true
}

// addRead adds read to reads, merging it into the entry of the same orch and thread.
// A merged entry scans when either did and takes the later read's earliest time.
func addRead(reads []owedRead, read owedRead) []owedRead {
	for i, held := range reads {
		if held.orch == read.orch && held.thread == read.thread {
			reads[i].scan = held.scan || read.scan
			reads[i].notBefore = read.notBefore
			return reads
		}
	}
	return append(reads, read)
}

// openOrchs lists the orchs whose channel the map holds open, sorted.
func openOrchs(channelMap ChannelMap) []string {
	orchs := make([]string, 0, len(channelMap.Channels))
	for orch, entry := range channelMap.Channels {
		if !entry.Archived {
			orchs = append(orchs, orch)
		}
	}
	sort.Strings(orchs)
	return orchs
}

// start owes every open channel of the hub's map a read with its thread scan.
// It makes none of the reads itself.
func (in *inbound) start() {
	in.mu.Lock()
	defer in.mu.Unlock()
	channelMap, err := ReadChannelMap(in.geom.ChannelMapPath)
	if err != nil {
		logger.Warn("slackengine: the start read of the hub's channels needs the channel map", "error", err)
		return
	}
	for _, orch := range openOrchs(channelMap) {
		in.owed = addRead(in.owed, owedRead{orch: orch, scan: true})
	}
}

// drain makes the reads the inbox's hints ask for, once per wake.
// It reports whether any read handled something or the operator went away from an orch or came back to one.
// A hint is removed before the read it triggers, so a hint written during the read is read at the next drain.
// A hint whose name does not parse, or whose channel the hub's map does not hold open, is removed unread.
// A read that fails on something other than a Slack refusal stays owed for retryOwed.
// The reads of the other hints go on past a failed one, and the returned error joins every failure.
// It returns an error when the hub's setup file is gone.
func (in *inbound) drain(ctx context.Context) (bool, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	setup, found, err := ReadSetup(in.geom.SetupPath)
	if err != nil {
		return false, err
	}
	if !found {
		return false, fmt.Errorf("slack: the setup file %s is gone; way forward: run `lym slack setup --operator <user-id>` from the operator's terminal", in.geom.SetupPath)
	}
	activity := in.awayChanged()
	reads, err := in.takeHints()
	if err != nil {
		return activity, err
	}
	var failures []error
	for i, read := range reads {
		handled, err := in.attempt(ctx, setup, read)
		activity = activity || handled
		if err == nil {
			continue
		}
		failures = append(failures, err)
		if limit, limited := isRateLimit(err); limited {
			for _, rest := range reads[i+1:] {
				rest.notBefore = in.clock.Now().Add(limit.RetryAfter)
				in.owed = addRead(in.owed, rest)
			}
			break
		}
	}
	return activity, errors.Join(failures...)
}

// retryOwed makes each owed read whose time has come and reports whether any handled something.
// A read that fails again stays owed.
// The owed reads live in memory and die with the relay, whose next start reads every open channel.
func (in *inbound) retryOwed(ctx context.Context) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if len(in.owed) == 0 {
		return false
	}
	setup, found, err := ReadSetup(in.geom.SetupPath)
	if err != nil || !found {
		logger.Debug("slackengine: owed reads wait for the setup file", "path", in.geom.SetupPath, "error", err)
		return false
	}
	now := in.clock.Now()
	var due []owedRead
	for _, read := range in.owed {
		if !now.Before(read.notBefore) {
			due = append(due, read)
		}
	}
	activity := false
	for _, read := range due {
		key := "owed:" + read.orch + " " + read.thread
		handled, err := in.attempt(ctx, setup, read)
		activity = activity || handled
		if err == nil {
			in.episodes.Recover(key, "slackengine: an owed Slack read succeeds again", "orch", read.orch, "thread", read.thread)
			continue
		}
		in.episodes.Fail(key, "slackengine: an owed Slack read failed again", "orch", read.orch, "thread", read.thread, "error", err)
		if _, limited := isRateLimit(err); limited {
			break
		}
	}
	return activity
}

// takeHints removes each hint in the inbox and returns the reads they ask for, in the hints' name order.
// A name that starts with a dot is a hint being written and is left alone.
// A hint that names a bridge channel or one of its threads, or asks for a bridge resync, asks for no read:
// it sets the signal takeBridgeSignals answers.
// A bridge map that cannot be read is logged and read as empty, so the orch channels' hints are still read.
func (in *inbound) takeHints() ([]owedRead, error) {
	entries, err := os.ReadDir(in.geom.InboxDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("slack: list the inbox %s: %w", in.geom.InboxDir, err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	channelMap, err := ReadChannelMap(in.geom.ChannelMapPath)
	if err != nil {
		return nil, err
	}
	bridgeMap, err := ReadBridgeMap(in.geom.BridgeMapPath)
	if err != nil {
		logger.Warn("slackengine: hints for bridge channels cannot be told apart while the bridge map is unreadable", "error", err)
		bridgeMap = BridgeMap{}
	}
	var reads []owedRead
	for _, name := range names {
		if err := os.Remove(filepath.Join(in.geom.InboxDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Debug("slackengine: could not remove a hint", "hint", name, "error", err)
		}
		if in.noteBridgeHint(bridgeMap, name) {
			continue
		}
		for _, read := range readsForHint(channelMap, name) {
			reads = addRead(reads, read)
		}
	}
	return reads, nil
}

// noteBridgeHint sets the bridge signal the hint called name stands for and reports whether it stands for one.
// The hint names a channel the bridge map holds, a thread of one, or asks for a bridge resync.
// The caller holds in.mu.
func (in *inbound) noteBridgeHint(bridgeMap BridgeMap, name string) bool {
	if name == bridgeResyncHint {
		in.bridgeResyncHinted = true
		return true
	}
	channel, _, ok := parseHint(name)
	if !ok {
		return false
	}
	if _, held := bridgeMap.Channels[channel]; !held {
		return false
	}
	in.bridgeChannelHinted = true
	return true
}

// takeBridgeSignals reports whether a hint named a bridge channel and whether one asked for a bridge resync.
// It clears both.
func (in *inbound) takeBridgeSignals() (bool, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	channelHinted, resyncHinted := in.bridgeChannelHinted, in.bridgeResyncHinted
	in.bridgeChannelHinted, in.bridgeResyncHinted = false, false
	return channelHinted, resyncHinted
}

// readsForHint returns the reads the hint called name asks for.
// A resync asks for every open channel's read;
// any other hint asks for one channel's or thread's.
// name must not be a hint of a bridge channel.
func readsForHint(channelMap ChannelMap, name string) []owedRead {
	if name == resyncHint {
		var reads []owedRead
		for _, orch := range openOrchs(channelMap) {
			reads = append(reads, owedRead{orch: orch, scan: true})
		}
		return reads
	}
	channel, thread, ok := parseHint(name)
	if !ok {
		logger.Debug("slackengine: removed a hint whose name does not parse", "hint", name)
		return nil
	}
	orch, held := channelMap.OrchOf(channel)
	if !held || channelMap.Channels[orch].Archived {
		logger.Debug("slackengine: removed a hint that names no open channel of the hub", "hint", name)
		return nil
	}
	return []owedRead{{orch: orch, thread: thread}}
}

// attempt makes one read.
// A read that succeeds is no longer owed.
// A read that fails stays owed.
// After a rate limit it is owed from the end of the retry wait.
// A Slack refusal or a refused channel is not owed, since retrying does not clear it.
// It reports whether any message of the operator was done with.
func (in *inbound) attempt(ctx context.Context, setup Setup, read owedRead) (bool, error) {
	var handled bool
	var err error
	if read.thread == "" {
		handled, err = in.readChannel(ctx, setup, read.orch, read.scan)
	} else {
		handled, err = in.readThread(ctx, setup, read.orch, read.thread)
	}
	if err == nil {
		in.clearOwed(read)
		return handled, nil
	}
	owed, notBefore := owedAfterFailure(err, in.clock.Now())
	if !owed {
		in.clearOwed(read)
		return handled, err
	}
	read.notBefore = notBefore
	in.owed = addRead(in.owed, read)
	return handled, err
}

// owedAfterFailure reports whether a read that failed with err at now stays owed, and the earliest time to make it again.
// A Slack refusal or a refused channel is not owed, since retrying does not clear it.
// A rate limit is owed from the end of its retry wait, and any other failure at once, with a zero time.
func owedAfterFailure(err error, now time.Time) (owed bool, notBefore time.Time) {
	if _, refused := isAPIError(err); refused || errors.Is(err, errChannelRefused) {
		return false, time.Time{}
	}
	if limit, limited := isRateLimit(err); limited {
		return true, now.Add(limit.RetryAfter)
	}
	return true, time.Time{}
}

// clearOwed drops the owed entry of the read's orch and thread, unless the entry scans and the read did not.
func (in *inbound) clearOwed(read owedRead) {
	for i, held := range in.owed {
		if held.orch == read.orch && held.thread == read.thread && (read.scan || !held.scan) {
			in.owed = append(in.owed[:i], in.owed[i+1:]...)
			return
		}
	}
}

// awayChanged reports whether the orchs the operator is away from differ from those of the previous call.
// An away file that cannot be read reports no change.
func (in *inbound) awayChanged() bool {
	away, err := in.geom.Away.AwayOrchs()
	if err != nil {
		return false
	}
	changed := in.awayKnown && !slices.Equal(away, in.lastAway)
	in.lastAway, in.awayKnown = away, true
	return changed
}

// pruneEntry drops the orch's thread cursors older than 24 hours and returns the orch's entry.
// open is false when the map holds no open entry for the orch.
func (in *inbound) pruneEntry(orch string) (ChannelEntry, bool, error) {
	var pruned ChannelEntry
	open := false
	err := UpdateChannelMap(in.geom.ChannelMapPath, func(channelMap *ChannelMap) error {
		entry, held := channelMap.Channels[orch]
		if !held || entry.Archived {
			return nil
		}
		entry.PruneThreads(in.clock.Now())
		channelMap.Channels[orch] = entry
		pruned, open = entry, true
		return nil
	})
	return pruned, open, err
}

// readWithJoin runs read.
// A start or resync read (scan set) that Slack refuses with `not_in_channel` first joins the bot to the channel.
// It then runs read once more.
func (in *inbound) readWithJoin(ctx context.Context, orch string, scan bool, read func() ([]Message, error)) ([]Message, error) {
	messages, err := read()
	if !scan {
		return messages, err
	}
	if refusal, refused := isAPIError(err); !refused || refusal.Code != notInChannelCode {
		return messages, err
	}
	if joinErr := in.keeper.join(ctx, orch); joinErr != nil {
		return nil, joinErr
	}
	return read()
}

// readChannel handles the orch's top-level messages after the channel's cursor, oldest first.
// It moves the cursor past each.
// With scan it then reads the replies of the threads the last 24 hours' messages and the open knock-offs started.
// It reports whether any message of the operator was done with.
// An error leaves the cursor before the message it concerns, so the read can be made again.
func (in *inbound) readChannel(ctx context.Context, setup Setup, orch string, scan bool) (bool, error) {
	entry, open, err := in.pruneEntry(orch)
	if err != nil || !open {
		return false, err
	}
	messages, err := in.readWithJoin(ctx, orch, scan, func() ([]Message, error) {
		return in.slack.History(ctx, entry.ID, entry.Cursor)
	})
	if err != nil {
		return false, in.readFailed(orch, err)
	}
	delete(in.refusedOrchs, orch)
	activity := false
	for _, message := range messages {
		parent, err := in.broadcastParentLine(ctx, setup, entry.ID, message)
		if err != nil {
			return activity, err
		}
		handled, err := in.handle(ctx, setup, orch, entry.ID, message, parent)
		activity = activity || handled
		if err != nil {
			return activity, err
		}
		in.settle(entry.ID, message.TS)
		if err := updateChannelEntry(in.geom, orch, entry.ID, func(current *ChannelEntry) { current.Advance(message.TS) }); err != nil {
			return activity, err
		}
	}
	if !scan {
		return activity, nil
	}
	scanned, err := in.scanThreads(ctx, setup, orch, entry.ID)
	return activity || scanned, err
}

// scanThreads reads the replies of each thread that has a reply past its cursor.
// It reads the threads started within the last 24 hours,
// and an older thread whose parent is the header or a reminder line of a knock-off the dobbies hold open.
// It reports whether any message of the operator was done with.
func (in *inbound) scanThreads(ctx context.Context, setup Setup, orch, channelID string) (bool, error) {
	retention := slackTimestamp(in.clock.Now().Add(-threadRetention))
	standing := in.openKnockOffs()
	oldest := retention
	if earliest, found := earliestPosted(standing); found && compareTS(earliest, oldest) < 0 {
		oldest = earliest
	}
	messages, err := in.readWithJoin(ctx, orch, true, func() ([]Message, error) {
		return in.slack.History(ctx, channelID, oldest)
	})
	if err != nil {
		return false, in.readFailed(orch, err)
	}
	entry, open, err := in.pruneEntry(orch)
	if err != nil || !open {
		return false, err
	}
	activity := false
	for _, message := range messages {
		if message.LatestReply == "" || compareTS(message.LatestReply, entry.ThreadStart(message.TS)) <= 0 {
			continue
		}
		if compareTS(message.TS, retention) <= 0 && !namesOpenKnockOff(message.Text, standing) {
			continue
		}
		handled, err := in.readThread(ctx, setup, orch, message.TS)
		activity = activity || handled
		if err != nil {
			return activity, err
		}
	}
	return activity, nil
}

// openKnockOffs lists the knock-offs the dobbies hold open.
// A nil seam lists none, and so does a failed read, logged once per episode.
func (in *inbound) openKnockOffs() []OpenKnockOff {
	if in.hub.OpenKnockOffs == nil {
		return nil
	}
	open, err := in.hub.OpenKnockOffs()
	if err != nil {
		in.episodes.Fail("open-knock-offs", "slackengine: the open knock-offs are unreadable; only the last day's threads are read", "error", err)
		return nil
	}
	in.episodes.Recover("open-knock-offs", "slackengine: the open knock-offs read again")
	return open
}

// readThread handles the replies of the thread after its cursor, oldest first, and moves the thread's cursor past each.
// It forwards neither the thread's own first message nor a `thread_broadcast`, which the channel's read forwards.
// A parent that opens with a knock-off header or is a dobby reminder line is quoted before each reply forwarded.
// It reports whether any message of the operator was done with.
func (in *inbound) readThread(ctx context.Context, setup Setup, orch, thread string) (bool, error) {
	entry, open, err := in.pruneEntry(orch)
	if err != nil || !open {
		return false, err
	}
	replies, err := in.slack.Replies(ctx, entry.ID, thread, entry.ThreadStart(thread))
	if err != nil {
		return false, in.readFailed(orch, err)
	}
	delete(in.refusedOrchs, orch)
	activity := false
	parent := ""
	for _, reply := range replies {
		if reply.TS == thread {
			parent = threadParentLine(reply.Text)
			continue
		}
		if reply.Subtype != threadBroadcastSubtype {
			handled, err := in.handle(ctx, setup, orch, entry.ID, reply, parent)
			activity = activity || handled
			if err != nil {
				return activity, err
			}
			in.settle(entry.ID, reply.TS)
		}
		if err := updateChannelEntry(in.geom, orch, entry.ID, func(current *ChannelEntry) { current.AdvanceThread(thread, reply.TS) }); err != nil {
			return activity, err
		}
	}
	return activity, nil
}

// readFailed returns err.
// It first mails the hub's orch one `[slack relay]` notice for the orch's first Slack refusal of an episode.
// The episode of each orch ends when a read of its channel stands.
// An error that is no refusal, a rate limit or a transport failure, mails nothing.
func (in *inbound) readFailed(orch string, err error) error {
	refusal, ok := isAPIError(err)
	if !ok || in.refusedOrchs[orch] {
		return err
	}
	receiver, nameErr := orchName(in.geom.Shortname, "")
	if nameErr != nil {
		return errors.Join(err, nameErr)
	}
	body := fmt.Sprintf("%s Slack refused the relay's read of the channel of %s with %s; way forward: run `lym slack login` from the operator's terminal for a refused token, and check the app against the manifest in docs/guides/slack-app.md",
		RelayNoticePrefix, orch, refusal.Code)
	if _, postErr := in.mailbox.Post(receiver, body); postErr != nil {
		logger.Warn("slackengine: the relay notice for a Slack refusal was not posted", "receiver", receiver, "error", postErr)
		return err
	}
	in.refusedOrchs[orch] = true
	return err
}

// handle handles one message of the orch's channel and reports whether it was the operator's and is done with.
// It forwards the setup's operator's message of no subtype, `file_share` or `thread_broadcast`;
// any other subtype, a bot's message and anyone else's are skipped.
// A text that opens with the operator's sign is answered and not forwarded, whether or not it is a command;
// any other text is forwarded as written.
// While the orch's slack button is off, such a message is answered in the channel and not forwarded.
// So is one written before the button went on.
// A message it forwards first sets the operator away from the orch, unless it was written before they came back.
// The forwarded text carries parent quoted first when parent is not empty.
// An error means the message is not handled yet and the cursor stays before it.
func (in *inbound) handle(ctx context.Context, setup Setup, orch, channel string, message Message, parent string) (bool, error) {
	forwardedSubtype := message.Subtype == "" || message.Subtype == fileShareSubtype || message.Subtype == threadBroadcastSubtype
	if !forwardedSubtype || message.BotID != "" || message.User != setup.OperatorID {
		logger.Debug("slackengine: skipped a message that is not the operator's text", "ts", message.TS)
		return false, nil
	}
	text := inboundText(message.Text)
	if operatorcommand.IsAddressed(text) {
		return in.answerCommand(ctx, orch, channel, message, text)
	}
	record, err := readForwardingRecord(in.geom.ForwardingPath)
	if err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "the orch's slack button could not be read", err)
	}
	button := record.Orchs[orch]
	if !button.On {
		in.answer(ctx, channel, fmt.Sprintf("the slack button of %s is off, so this message was not forwarded; press it on that orch's status bar", orch))
		return true, nil
	}
	if button.wroteBeforeButton(message.TS) {
		in.answer(ctx, channel, fmt.Sprintf("your message of %s was written before the slack button of %s went on, so it was not forwarded; send it again if it still holds",
			in.writtenAt(message.TS).Format(awayTimeLayout), orch))
		return true, nil
	}
	in.awayOnOperatorMessage(orch, message.TS)
	return in.forward(ctx, orch, channel, message, text, parent)
}

// awayOnOperatorMessage sets the operator away from orch before their message to it, with timestamp ts, is forwarded:
// the operator writing in Slack shows they are away.
// A message written before the operator came back says nothing about where they are now, and changes nothing.
// The away is dated when the message was written, so a later command read with it still counts as the newer one.
// The orch is told nothing, since the message itself shows it, and an orch that follows it is mailed its change.
// A failed read or write is logged once per episode and holds no message.
func (in *inbound) awayOnOperatorMessage(orch, ts string) {
	var changes AwayChanges
	away, err := in.geom.Away.Read(orch)
	if err == nil {
		if !away.On && away.newerThan(ts) {
			return
		}
		_, changes, err = in.geom.Away.Set(orch, AwayShown, in.writtenAt(ts))
	}
	if err != nil {
		in.episodes.Fail("away", "slackengine: an operator's message could not set the operator away", "orch", orch, "error", err)
		return
	}
	in.episodes.Recover("away", "slackengine: the away file is written again")
	in.awayChanged()
	changes.TellOthers(orch, in.mailNotice)
}

// writtenAt returns when the Slack message with timestamp ts was written, in the clock's time zone.
func (in *inbound) writtenAt(ts string) time.Time {
	return slackMessageTime(ts).In(in.clock.Now().Location())
}

// mailNotice leaves body as a message for receiver.
func (in *inbound) mailNotice(receiver, body string) error {
	_, err := in.mailbox.Post(receiver, body)
	return err
}

// setAway sets the operator away from orch, or back, for a `%lym away` or `%lym back` command.
// A change is mailed to each orch it reaches, and the command is answered in the channel with the resulting state.
// A state that was not written is retried.
// A mail that was not posted is not: the answer says so.
// The change is dated when the command was written, so a later message read with it counts as the newer one.
// A command written before the state that stands began changes nothing, and the answer says so.
// It reports whether the message is done with.
func (in *inbound) setAway(ctx context.Context, orch, channel string, message Message, on bool) (bool, error) {
	// A state that does not read is left to the change below, which can stand without it.
	if standing, err := in.geom.Away.Read(orch); err == nil && standing.newerThan(message.TS) {
		in.answer(ctx, channel, "a newer setting holds, so this command changed nothing: "+AwayAnswer(orch, standing.On))
		return true, nil
	}
	away, changes, err := in.geom.Away.Set(orch, AwaySettingOf(on), in.writtenAt(message.TS))
	if err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "whether you are away was not set", err)
	}
	in.awayChanged()
	answer := AwayAnswer(orch, on)
	changes.TellOthers(orch, in.mailNotice)
	if changes.Hold(orch) {
		if err := in.mailNotice(orch, away.Notice()); err != nil {
			answer += fmt.Sprintf(", but the orch was not told: %v", err)
		}
	}
	in.answer(ctx, channel, answer)
	return true, nil
}

// AwayAnswer returns the words that tell the operator whether they are away from orch.
func AwayAnswer(orch string, away bool) string {
	if away {
		return "you are away from " + orch
	}
	return "you are present at " + orch
}

// status answers a `%lym status` command in the channel of orch.
// It reports whether the message is done with.
func (in *inbound) status(ctx context.Context, orch, channel string, message Message) (bool, error) {
	answer, err := StatusAnswer(in.geom, orch)
	if err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "the status could not be read", err)
	}
	in.answer(ctx, channel, answer)
	return true, nil
}

// StatusAnswer returns the answer to the operator's status command for orch, in the hub geom describes.
// It says whether the operator is away from that orch, and gives this machine's app id.
// The operator compares the app id with the other machine's before approving it.
func StatusAnswer(geom Geometry, orch string) (string, error) {
	away, err := geom.Away.Read(orch)
	if err != nil {
		return "", err
	}
	credentials, err := ReadCredentials(geom.TokenPath)
	if err != nil {
		return "", err
	}
	appID := "unknown, run lym slack login"
	if credentials.AppID != "" {
		appID = credentials.AppID
	}
	return fmt.Sprintf("%s; this machine's app id is %s", AwayAnswer(orch, away.On), appID), nil
}

// forward posts a message of the operator to orch, the orch of the channel it was written in.
// The text goes as it stands, an `@<slug>` prefix included, followed by a line per attached file.
// A thread reply under a knock-off or reminder line opens with that line, parent, after `> in reply to: `.
// The body carries no marker of its own: the sender `<shortname>:SLACK` already names Slack as its source.
// It reports whether the message is done with.
// A message with no text and no files is done with and not posted.
// A message shared with it is never forwarded, since its author may be anyone, and the channel is told so.
// So is a message over the body limit.
// So is a message given up on after the retry window.
func (in *inbound) forward(ctx context.Context, orch, channel string, message Message, text, parent string) (bool, error) {
	body := strings.TrimPrefix(text+fileLines(message.Files), "\n")
	if strings.TrimSpace(body) == "" {
		if len(message.Attachments) > 0 {
			in.answer(ctx, channel, "a shared message is not forwarded, so nothing reached "+orch+"; write what it should know in your own message")
			return true, nil
		}
		logger.Debug("slackengine: skipped a message with no text and no files", "ts", message.TS)
		return true, nil
	}
	if parent != "" {
		body = threadParentPrefix + parent + "\n" + body
	}
	if len(body) > creelBodyLimit {
		in.answer(ctx, channel, fmt.Sprintf("that message is %d bytes, over the %d the hub's mail takes; send a shorter one", len(body), creelBodyLimit))
		return true, nil
	}
	if _, err := in.mailbox.Post(orch, body); err != nil {
		return in.retryOrGiveUp(ctx, channel, message, "your message was not delivered; send it again", err)
	}
	if message.sharesMessage() {
		in.answer(ctx, channel, "your words reached "+orch+", but the message you shared with them is not forwarded; write what it should know in your own message")
	}
	paused, err := in.hub.Paused(orch)
	switch {
	case err != nil:
		in.episodes.Fail("paused", "slackengine: could not read whether the hub is paused", "receiver", orch, "error", err)
	case paused:
		in.episodes.Recover("paused", "slackengine: the pause read succeeds again")
		in.answer(ctx, channel, "the hub is paused; your message waits for the resume")
	default:
		in.episodes.Recover("paused", "slackengine: the pause read succeeds again")
	}
	return true, nil
}

// retryOrGiveUp handles a message that could not be handled:
// it returns err, leaving the cursor before the message, until the message's first failure is as old as the retry window;
// then it answers in the channel with reason and err and reports the message handled,
// so it holds the channel's later messages no longer than that.
func (in *inbound) retryOrGiveUp(ctx context.Context, channel string, message Message, reason string, err error) (bool, error) {
	key := messageKey(channel, message.TS)
	if in.failing.fail(key, in.clock.Now()) {
		in.answer(ctx, channel, fmt.Sprintf("%s: %v", reason, err))
		return true, nil
	}
	in.episodes.Fail("message:"+key, "slackengine: a message could not be handled and is retried", "channel", channel, "ts", message.TS, "error", err)
	return false, err
}

// settle ends the retry windows and the log episode of the message with timestamp ts in channel, which is done with.
func (in *inbound) settle(channel, ts string) {
	key := messageKey(channel, ts)
	in.failing.settle(key)
	in.failing.settle(quoteKey(channel, ts))
	in.episodes.Recover("message:"+key, "slackengine: the message was handled", "channel", channel, "ts", ts)
}

// answer posts text to the channel, escaped.
// An answer Slack refuses with `not_in_channel` joins the bot to the channel's orch and posts once more.
// An answer Slack refuses otherwise is logged once per episode and never holds the message it answers.
func (in *inbound) answer(ctx context.Context, channel, text string) {
	if err := in.postAnswer(ctx, channel, text); err != nil {
		in.episodes.Fail("answer", "slackengine: Slack refused an answer", "error", err)
		return
	}
	in.episodes.Recover("answer", "slackengine: answers post again")
}

// postAnswer posts text to the channel, escaped.
// A post Slack refuses with `not_in_channel` joins the bot to the channel's orch and posts once more.
func (in *inbound) postAnswer(ctx context.Context, channel, text string) error {
	escaped := slackEscape.Replace(text)
	err := in.slack.PostAs(ctx, channel, escaped, Sender{})
	if refusal, refused := isAPIError(err); refused && refusal.Code == notInChannelCode {
		err = in.postAfterJoin(ctx, channel, escaped, err)
	}
	return err
}

// postAfterJoin joins the bot to the orch the map gives for the channel and posts text once more.
// It returns refused, the refusal that asked for the join, when the map names no orch for the channel.
func (in *inbound) postAfterJoin(ctx context.Context, channel, text string, refused error) error {
	channelMap, err := ReadChannelMap(in.geom.ChannelMapPath)
	if err != nil {
		return err
	}
	orch, held := channelMap.OrchOf(channel)
	if !held {
		return refused
	}
	if err := in.keeper.join(ctx, orch); err != nil {
		return err
	}
	return in.slack.PostAs(ctx, channel, text, Sender{})
}
