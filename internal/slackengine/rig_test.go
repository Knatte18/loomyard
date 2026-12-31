// rig_test.go is the shared rig of the relay's loop tests.
// It holds the in-memory stand-ins, the geometry of a temp hub and the harness.

package slackengine_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

const (
	testChannel  = "C1"
	testOperator = "U1"
	// paymentsChannel and paymentsOrch are the second channel of the harness's map and the orch it belongs to.
	paymentsChannel = "C2"
	paymentsOrch    = "ly:payments:orch"
	// primeOrch is the orch of testChannel.
	primeOrch = "ly:orch"
	// testMachine is the machine name of the harness's geometry, which prefixes every sender name Slack shows.
	testMachine = "neve"
	// testHubMachine is the current name the fake hub gives this machine, which no peer command of a test pairs with.
	testHubMachine = "home"
	// primeChannelName and paymentsChannelName are the names the keeper gives the channels of primeOrch and paymentsOrch.
	// The fake hub names the root project P0 and the payments beam's project P1.
	primeChannelName    = "neve-ly-p0-root"
	paymentsChannelName = "neve-ly-p1-payments"
)

// awaitTimeout bounds every wait of a row on a running loop;
// a correct loop never reaches it.
const awaitTimeout = 10 * time.Second

// errPingBlocks is the scripted ping answer that makes a ping wait until its context ends.
var errPingBlocks = errors.New("the ping blocks")

// fakeClock is a Clock whose time moves only when a test advances it or a wait is taken, and whose waits return at once.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	waits []time.Duration
	// onWait runs after each wait is recorded, outside the clock's lock.
	onWait func(d time.Duration)
}

// newFakeClock returns a fakeClock set to 12:00 UTC on 5 November 2026.
func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the time forward by d.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// After records d, moves the clock forward by it and returns a channel that has already delivered.
func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
	now := c.now
	onWait := c.onWait
	c.mu.Unlock()
	if onWait != nil {
		onWait(d)
	}
	delivered := make(chan time.Time, 1)
	delivered <- now
	return delivered
}

// recordedWaits returns a copy of the waits taken so far.
func (c *fakeClock) recordedWaits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waits...)
}

// mail is one message a test posted to the fake mailbox.
type mail struct {
	Receiver string
	Body     string
}

// readStep scripts one answer of the fake mailbox's ReadAll or ReadWait.
type readStep struct {
	// messages is what the handler is handed;
	// a step with none and no runHandler runs no handler.
	messages []creelengine.Message
	// runHandler runs the handler even with no messages.
	runHandler bool
	// err is returned without running the handler.
	err error
	// timeoutAfterHandler returns creelengine.ErrWaitTimeout once the handler returned nil, as a lost confirmation does.
	timeoutAfterHandler bool
	// ackErr is returned once the handler returned nil, as a refused acknowledgement is.
	ackErr error
}

// fakeMailbox is a Mailbox that records posts and acknowledgements and answers reads from a script.
type fakeMailbox struct {
	mu sync.Mutex
	// posts are the accepted posts, in order.
	posts []mail
	// postErr fails every post when set;
	// postErrFor fails the posts to one receiver.
	postErr    error
	postErrFor map[string]error
	// onPost runs at the start of every Post, before it is accepted or refused.
	onPost func(receiver string)
	nextID int64
	// readAllSteps and readWaitSteps are consumed one per call;
	// an empty script reads as no mail.
	readAllSteps  []readStep
	readWaitSteps []readStep
	// blockReadWait, when set, makes ReadWait block until it is closed.
	// ReadWait then answers its step, as a long poll does once mail arrives.
	blockReadWait chan struct{}
	// onReadWait, when set, runs at the start of every ReadWait call, as the time a poll takes passes.
	onReadWait func()
	// readWaitEntered, when set, is closed by the first ReadWait call before it blocks.
	readWaitEntered chan struct{}
	// acks holds the ids each acknowledged ReadWait covered, and readAllAcks the ids each acknowledged ReadAll covered.
	acks        [][]int64
	readAllAcks [][]int64
	// readAllCalls and readWaitCalls count the calls of each read.
	readAllCalls  int
	readWaitCalls int
	// releases counts handlers that returned an error and so released their read.
	releases int
	// pending are the machine messages creel holds: TakeMachine answers every one,
	// and a settle creel answers drops it.
	pending []creelengine.MachineOutbound
	// takeErr fails TakeMachine when set.
	takeErr error
	// machineFailures queues, per verb, the errors consumed one per call of that verb, a nil entry succeeding.
	machineFailures map[string][]error
	// machineCalls records every report, settle and deliver call, in order.
	machineCalls []machineCall
	// delivered are the machine mails DeliverMachine accepted.
	delivered []creelengine.MachineMail
}

// machineCall is one report, settle or deliver call the fake mailbox received.
// Verb is Report, SettleDelivered, SettleReturned or Deliver;
// Arg is the reason, the Slack timestamp or the sender.
type machineCall struct {
	Verb string
	ID   int64
	Arg  string
}

// machineVerb records the call and returns the next error queued for its verb;
// the caller holds the lock.
func (m *fakeMailbox) machineVerb(call machineCall) error {
	m.machineCalls = append(m.machineCalls, call)
	queue := m.machineFailures[call.Verb]
	if len(queue) == 0 {
		return nil
	}
	m.machineFailures[call.Verb] = queue[1:]
	return queue[0]
}

// dropPending removes message id from the held ones;
// the caller holds the lock.
func (m *fakeMailbox) dropPending(id int64) {
	kept := m.pending[:0:0]
	for _, message := range m.pending {
		if message.ID != id {
			kept = append(kept, message)
		}
	}
	m.pending = kept
}

func (m *fakeMailbox) TakeMachine() ([]creelengine.MachineOutbound, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.takeErr != nil {
		return nil, m.takeErr
	}
	return append([]creelengine.MachineOutbound(nil), m.pending...), nil
}

func (m *fakeMailbox) ReportMachine(id int64, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.machineVerb(machineCall{Verb: "Report", ID: id, Arg: reason})
}

func (m *fakeMailbox) SettleMachineDelivered(id int64, slackTS string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.machineVerb(machineCall{Verb: "SettleDelivered", ID: id, Arg: slackTS})
	if err == nil {
		m.dropPending(id)
	}
	return err
}

func (m *fakeMailbox) SettleMachineReturned(id int64, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.machineVerb(machineCall{Verb: "SettleReturned", ID: id, Arg: reason})
	if err == nil {
		m.dropPending(id)
	}
	return err
}

func (m *fakeMailbox) DeliverMachine(mail creelengine.MachineMail) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.machineVerb(machineCall{Verb: "Deliver", Arg: mail.Sender}); err != nil {
		return 0, err
	}
	m.delivered = append(m.delivered, mail)
	return int64(len(m.delivered)), nil
}

// setPending replaces the machine messages creel holds.
func (m *fakeMailbox) setPending(messages ...creelengine.MachineOutbound) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pending = append([]creelengine.MachineOutbound(nil), messages...)
}

// failMachine queues errs for the next calls of verb, one per call, a nil entry succeeding.
func (m *fakeMailbox) failMachine(verb string, errs ...error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.machineFailures == nil {
		m.machineFailures = map[string][]error{}
	}
	m.machineFailures[verb] = append(m.machineFailures[verb], errs...)
}

// machineLog returns the calls of verb received, in order.
func (m *fakeMailbox) machineLog(verb string) []machineCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	var calls []machineCall
	for _, call := range m.machineCalls {
		if call.Verb == verb {
			calls = append(calls, call)
		}
	}
	return calls
}

func (m *fakeMailbox) Post(receiver, body string) (int64, error) {
	if m.onPost != nil {
		m.onPost(receiver)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.postErrFor[receiver]; err != nil {
		return 0, err
	}
	if m.postErr != nil {
		return 0, m.postErr
	}
	m.nextID++
	m.posts = append(m.posts, mail{Receiver: receiver, Body: body})
	return m.nextID, nil
}

func (m *fakeMailbox) ReadAll(handle func([]creelengine.Message) error) error {
	m.mu.Lock()
	m.readAllCalls++
	var step readStep
	if len(m.readAllSteps) > 0 {
		step, m.readAllSteps = m.readAllSteps[0], m.readAllSteps[1:]
	}
	m.mu.Unlock()
	if step.err != nil {
		return step.err
	}
	if len(step.messages) == 0 && !step.runHandler {
		return nil
	}
	if err := handle(step.messages); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readAllAcks = append(m.readAllAcks, messageIDs(step.messages))
	return nil
}

func (m *fakeMailbox) ReadWait(_ time.Duration, handle func([]creelengine.Message) error) error {
	if m.onReadWait != nil {
		m.onReadWait()
	}
	m.mu.Lock()
	m.readWaitCalls++
	if m.readWaitCalls == 1 && m.readWaitEntered != nil {
		close(m.readWaitEntered)
	}
	block := m.blockReadWait
	var step readStep
	if len(m.readWaitSteps) > 0 {
		step, m.readWaitSteps = m.readWaitSteps[0], m.readWaitSteps[1:]
	}
	m.mu.Unlock()
	if block != nil {
		<-block
	}
	if step.err != nil {
		return step.err
	}
	if len(step.messages) == 0 && !step.runHandler {
		return creelengine.ErrWaitTimeout
	}
	if err := handle(step.messages); err != nil {
		m.mu.Lock()
		m.releases++
		m.mu.Unlock()
		return err
	}
	if step.timeoutAfterHandler {
		return creelengine.ErrWaitTimeout
	}
	if step.ackErr != nil {
		return step.ackErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.acks = append(m.acks, messageIDs(step.messages))
	return nil
}

// setPostErr makes every later post fail with err;
// a nil err ends the failure.
func (m *fakeMailbox) setPostErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.postErr = err
}

// scriptReadWait queues the answers of the next ReadWait calls, one per call.
func (m *fakeMailbox) scriptReadWait(steps ...readStep) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readWaitSteps = append(m.readWaitSteps, steps...)
}

// scriptReadAll queues the answers of the next ReadAll calls, one per call.
func (m *fakeMailbox) scriptReadAll(steps ...readStep) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readAllSteps = append(m.readAllSteps, steps...)
}

// accepted returns a copy of the accepted posts.
func (m *fakeMailbox) accepted() []mail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]mail(nil), m.posts...)
}

// acknowledged returns a copy of the ids each acknowledged ReadWait covered.
func (m *fakeMailbox) acknowledged() [][]int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([][]int64(nil), m.acks...)
}

// messageIDs returns the ids of messages, in order.
func messageIDs(messages []creelengine.Message) []int64 {
	ids := make([]int64, 0, len(messages))
	for _, message := range messages {
		ids = append(ids, message.ID)
	}
	return ids
}

// postedText is one text a test posted to the fake Slack.
type postedText struct {
	Channel string
	Text    string
	Sender  slackengine.Sender
}

// slackCall is one call the fake Slack received.
// Arg is the call's argument besides the channel and the sender.
// It is the oldest timestamp of a read, the thread of Replies, the text of PostAs, or the user of Invite.
// For CreateChannel, FindChannel and Rename it is the name.
type slackCall struct {
	Method  string
	Channel string
	Arg     string
	Sender  slackengine.Sender
}

// fakeSlack is a SlackClient holding each channel's messages in memory, with a directory of the channels that exist.
type fakeSlack struct {
	mu       sync.Mutex
	channels map[string][]slackengine.Message
	// directory holds the channels that exist, created or seeded, in the order they came.
	directory []slackengine.ChannelInfo
	// invited maps a channel to the users Invite added to it.
	invited map[string][]string
	// historyErr and latestErr fail the reads when set.
	historyErr error
	latestErr  error
	// channelErr fails the reads of one channel, History and Replies, when set for it.
	channelErr map[string]error
	// failures holds, per method, the errors consumed one per call of that method, a nil entry succeeding.
	failures map[string][]error
	posted   []postedText
	// log holds every call received, in order.
	log []slackCall
	// onPost runs after each PostAs call, outside the lock.
	onPost func()
	// calls counts every call of any method.
	calls int
	// onCall runs at the start of every call of any method, outside the lock.
	onCall func()
	// onMethod runs at the start of every call with its method name, outside the lock.
	onMethod func(method string)
	// bots is the bot directory BotUsersNamed and UserAppID read.
	bots []fakeBot
	// botApps maps a bot id to the id of the app it belongs to, which BotAppID reads.
	botApps map[string]string
	// memberChannels are the channels MemberChannels answers.
	memberChannels []slackengine.ChannelInfo
	// stamps counts the timestamps PostTimestamped has given.
	stamps int
}

// fakeBot is one bot user of the fake workspace.
type fakeBot struct {
	Name, UserID, AppID string
}

// begin counts and logs a call, runs the hooks and returns the next error queued for the call's method.
func (s *fakeSlack) begin(call slackCall) error {
	s.mu.Lock()
	s.calls++
	s.log = append(s.log, call)
	onCall, onMethod := s.onCall, s.onMethod
	s.mu.Unlock()
	if onCall != nil {
		onCall()
	}
	if onMethod != nil {
		onMethod(call.Method)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if queue := s.failures[call.Method]; len(queue) > 0 {
		err, s.failures[call.Method] = queue[0], queue[1:]
	}
	return err
}

// newFakeSlack returns a fakeSlack with no channels and no bots.
func newFakeSlack() *fakeSlack {
	return &fakeSlack{
		channels: map[string][]slackengine.Message{}, invited: map[string][]string{},
		failures: map[string][]error{}, channelErr: map[string]error{}, botApps: map[string]string{},
	}
}

// add appends message to channel.
// The caller adds a channel's messages in timestamp order.
func (s *fakeSlack) add(channel string, message slackengine.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels[channel] = append(s.channels[channel], message)
}

// seedChannel adds a channel that exists in Slack, as another user, another bot or an archive left it.
func (s *fakeSlack) seedChannel(info slackengine.ChannelInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.directory = append(s.directory, info)
}

// isTopLevel reports whether History returns the message: it starts no thread, starts one, or is broadcast from one.
func isTopLevel(message slackengine.Message) bool {
	return message.ThreadTS == "" || message.ThreadTS == message.TS || message.Subtype == "thread_broadcast"
}

func (s *fakeSlack) History(_ context.Context, channel, oldest string) ([]slackengine.Message, error) {
	if err := s.begin(slackCall{Method: "History", Channel: channel, Arg: oldest}); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.historyErr != nil {
		return nil, s.historyErr
	}
	if err := s.channelErr[channel]; err != nil {
		return nil, err
	}
	var after []slackengine.Message
	for _, message := range s.channels[channel] {
		if isTopLevel(message) && tsValue(message.TS) > tsValue(oldest) {
			after = append(after, message)
		}
	}
	return after, nil
}

// Replies returns the messages of one thread after oldest, the parent included, as Slack does.
func (s *fakeSlack) Replies(_ context.Context, channel, thread, oldest string) ([]slackengine.Message, error) {
	if err := s.begin(slackCall{Method: "Replies", Channel: channel, Arg: thread}); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.channelErr[channel]; err != nil {
		return nil, err
	}
	var replies []slackengine.Message
	for _, message := range s.channels[channel] {
		isParent := message.TS == thread
		if isParent || (message.ThreadTS == thread && tsValue(message.TS) > tsValue(oldest)) {
			replies = append(replies, message)
		}
	}
	return replies, nil
}

func (s *fakeSlack) Latest(_ context.Context, channel string) (string, bool, error) {
	if err := s.begin(slackCall{Method: "Latest", Channel: channel}); err != nil {
		return "", false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latestErr != nil {
		return "", false, s.latestErr
	}
	newest, found := "", false
	for _, message := range s.channels[channel] {
		if !found || tsValue(message.TS) > tsValue(newest) {
			newest, found = message.TS, true
		}
	}
	return newest, found, nil
}

func (s *fakeSlack) PostAs(_ context.Context, channel, text string, sender slackengine.Sender) error {
	err := s.begin(slackCall{Method: "PostAs", Channel: channel, Arg: text, Sender: sender})
	s.mu.Lock()
	if err == nil {
		s.posted = append(s.posted, postedText{Channel: channel, Text: text, Sender: sender})
	}
	onPost := s.onPost
	s.mu.Unlock()
	if onPost != nil {
		onPost()
	}
	return err
}

// CreateChannel adds a channel with a fresh id under name, created by UBOT with the bot a member.
// It answers name_taken for a name any existing channel holds, an archived one included.
func (s *fakeSlack) CreateChannel(_ context.Context, name string) (slackengine.ChannelInfo, error) {
	if err := s.begin(slackCall{Method: "CreateChannel", Arg: name}); err != nil {
		return slackengine.ChannelInfo{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.indexByName(name) >= 0 {
		return slackengine.ChannelInfo{}, &slackengine.APIError{Method: "conversations.create", Code: "name_taken"}
	}
	info := slackengine.ChannelInfo{ID: s.freshID(), Name: name, Creator: "UBOT", IsMember: true}
	s.directory = append(s.directory, info)
	return info, nil
}

// FindChannel finds a created or seeded public channel by name, archived ones included.
func (s *fakeSlack) FindChannel(_ context.Context, name string) (slackengine.ChannelInfo, bool, error) {
	if err := s.begin(slackCall{Method: "FindChannel", Arg: name}); err != nil {
		return slackengine.ChannelInfo{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.indexByName(name); i >= 0 && !s.directory[i].IsPrivate {
		return s.directory[i], true, nil
	}
	return slackengine.ChannelInfo{}, false, nil
}

// Join marks the bot a member of the channel.
func (s *fakeSlack) Join(_ context.Context, channel string) error {
	if err := s.begin(slackCall{Method: "Join", Channel: channel}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.indexByID(channel); i >= 0 {
		s.directory[i].IsMember = true
	}
	return nil
}

// Invite records the user as invited to the channel.
func (s *fakeSlack) Invite(_ context.Context, channel, user string) error {
	if err := s.begin(slackCall{Method: "Invite", Channel: channel, Arg: user}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invited[channel] = append(s.invited[channel], user)
	return nil
}

// Rename changes the channel's name, and answers name_taken for a name another channel holds.
func (s *fakeSlack) Rename(_ context.Context, channel, name string) error {
	if err := s.begin(slackCall{Method: "Rename", Channel: channel, Arg: name}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexByID(channel)
	if i < 0 {
		return &slackengine.APIError{Method: "conversations.rename", Code: "channel_not_found"}
	}
	if taken := s.indexByName(name); taken >= 0 && taken != i {
		return &slackengine.APIError{Method: "conversations.rename", Code: "name_taken"}
	}
	s.directory[i].Name = name
	return nil
}

// Archive marks the channel archived.
func (s *fakeSlack) Archive(_ context.Context, channel string) error {
	if err := s.begin(slackCall{Method: "Archive", Channel: channel}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexByID(channel)
	if i < 0 {
		return &slackengine.APIError{Method: "conversations.archive", Code: "channel_not_found"}
	}
	s.directory[i].IsArchived = true
	return nil
}

// AuthTest answers the bot UBOT of the bot B1.
func (s *fakeSlack) AuthTest(context.Context) (slackengine.Identity, error) {
	if err := s.begin(slackCall{Method: "AuthTest"}); err != nil {
		return slackengine.Identity{}, err
	}
	return slackengine.Identity{UserID: "UBOT", BotID: "B1"}, nil
}

// BotAppID answers the app of the bot botID, empty for a bot the fake does not know.
func (s *fakeSlack) BotAppID(_ context.Context, botID string) (string, error) {
	if err := s.begin(slackCall{Method: "BotAppID", Arg: botID}); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.botApps[botID], nil
}

// BotUsersNamed answers the bots of the directory called name, or every bot for an empty name, in directory order.
func (s *fakeSlack) BotUsersNamed(_ context.Context, name string) ([]slackengine.BotUser, error) {
	if err := s.begin(slackCall{Method: "BotUsersNamed", Arg: name}); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var bots []slackengine.BotUser
	for _, bot := range s.bots {
		if name == "" || bot.Name == name {
			bots = append(bots, slackengine.BotUser{UserID: bot.UserID, AppID: bot.AppID})
		}
	}
	return bots, nil
}

// UserAppID answers the app of the bot user userID, empty for a user the directory does not hold.
func (s *fakeSlack) UserAppID(_ context.Context, userID string) (string, error) {
	if err := s.begin(slackCall{Method: "UserAppID", Arg: userID}); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, bot := range s.bots {
		if bot.UserID == userID {
			return bot.AppID, nil
		}
	}
	return "", nil
}

// MemberChannels answers the member channels the test set.
func (s *fakeSlack) MemberChannels(context.Context) ([]slackengine.ChannelInfo, error) {
	if err := s.begin(slackCall{Method: "MemberChannels"}); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]slackengine.ChannelInfo(nil), s.memberChannels...), nil
}

// PostTimestamped logs and records the post as PostAs does and answers a timestamp that grows with each post.
func (s *fakeSlack) PostTimestamped(_ context.Context, channel, text string, sender slackengine.Sender) (string, error) {
	err := s.begin(slackCall{Method: "PostTimestamped", Channel: channel, Arg: text, Sender: sender})
	s.mu.Lock()
	timestamp := ""
	if err == nil {
		s.stamps++
		timestamp = fmt.Sprintf("1760000000.%06d", s.stamps)
		s.posted = append(s.posted, postedText{Channel: channel, Text: text, Sender: sender})
	}
	onPost := s.onPost
	s.mu.Unlock()
	if onPost != nil {
		onPost()
	}
	return timestamp, err
}

// PostThreadReply logs and records the reply as a post under the bot's default name.
func (s *fakeSlack) PostThreadReply(_ context.Context, channel, _, text string) error {
	err := s.begin(slackCall{Method: "PostThreadReply", Channel: channel, Arg: text})
	s.mu.Lock()
	if err == nil {
		s.posted = append(s.posted, postedText{Channel: channel, Text: text})
	}
	s.mu.Unlock()
	return err
}

// indexByName returns the directory index of the channel called name, or -1;
// the caller holds the lock.
func (s *fakeSlack) indexByName(name string) int {
	for i, info := range s.directory {
		if info.Name == name {
			return i
		}
	}
	return -1
}

// indexByID returns the directory index of the channel with id, or -1;
// the caller holds the lock.
func (s *fakeSlack) indexByID(id string) int {
	for i, info := range s.directory {
		if info.ID == id {
			return i
		}
	}
	return -1
}

// freshID returns the first id of the form C<n> that no channel of the directory or of the messages holds.
// The caller holds the lock.
func (s *fakeSlack) freshID() string {
	for n := 1; ; n++ {
		id := fmt.Sprintf("C%d", n)
		if _, held := s.channels[id]; !held && s.indexByID(id) < 0 {
			return id
		}
	}
}

// setHistoryErr makes every later History call fail with err;
// a nil err ends the failure.
func (s *fakeSlack) setHistoryErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.historyErr = err
}

// failChannel makes the reads of channel fail with err;
// a nil err ends the failure.
func (s *fakeSlack) failChannel(channel string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channelErr[channel] = err
}

// failNext queues errs for the next calls of method, one per call, a nil entry succeeding.
func (s *fakeSlack) failNext(method string, errs ...error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures[method] = append(s.failures[method], errs...)
}

// failPosts queues errs for the next PostAs calls.
func (s *fakeSlack) failPosts(errs ...error) {
	s.failNext("PostAs", errs...)
}

// logged returns the calls received of method, in order.
func (s *fakeSlack) logged(method string) []slackCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	var calls []slackCall
	for _, call := range s.log {
		if call.Method == method {
			calls = append(calls, call)
		}
	}
	return calls
}

// texts returns the texts the fake accepted, oldest first.
func (s *fakeSlack) texts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var texts []string
	for _, post := range s.posted {
		texts = append(texts, post.Text)
	}
	return texts
}

// callCount returns the number of calls received.
func (s *fakeSlack) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// tsValue reads a Slack timestamp as a number, which orders it.
func tsValue(ts string) float64 {
	value, err := strconv.ParseFloat(ts, 64)
	if err != nil {
		return 0
	}
	return value
}

// fakeHub is the hub's beams and pauses, in memory.
type fakeHub struct {
	mu        sync.Mutex
	beams     []string
	beamsErr  error
	paused    map[string]bool
	pausedErr error
	// projects maps a beam slug to the project the board names for it;
	// a slug it lacks runs project P1 of its own slug.
	projects   map[string]projectName
	projectErr error
	// mentionWindow is the window within which a repeat of one knock-off mentions the operator no more.
	mentionWindow time.Duration
	// mentionWindowErr fails the window's read when set.
	mentionWindowErr error
	// openKnockOffs are the knock-offs the dobbies hold open.
	openKnockOffs []slackengine.OpenKnockOff
}

// projectName is the handle and the slug of a board project.
type projectName struct {
	handle, slug string
}

// hub returns a Hub backed by the fake.
func (h *fakeHub) hub() slackengine.Hub {
	return slackengine.Hub{
		Beams: func() ([]string, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return append([]string(nil), h.beams...), h.beamsErr
		},
		Paused: func(receiver string) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.paused[receiver], h.pausedErr
		},
		Project: func(slug string) (string, string, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.projectErr != nil {
				return "", "", h.projectErr
			}
			if named, ok := h.projects[slug]; ok {
				return named.handle, named.slug, nil
			}
			if slug == "" {
				return "P0", "root", nil
			}
			return "P1", slug, nil
		},
		MachineNames: func() (string, []string, error) { return testHubMachine, []string{"Old_Box"}, nil },
		MentionWindow: func() (time.Duration, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.mentionWindow, h.mentionWindowErr
		},
		OpenKnockOffs: func() ([]slackengine.OpenKnockOff, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return append([]slackengine.OpenKnockOff(nil), h.openKnockOffs...), nil
		},
	}
}

// set applies update to the fake, safe for use while its Hub is being read.
func (h *fakeHub) set(update func(h *fakeHub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	update(h)
}

// newGeometry returns the Geometry of a hub in a fresh temp directory, with no file written.
// The machine's files stand in a credentials directory beside the hub's Slack directory.
func newGeometry(t *testing.T) slackengine.Geometry {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "slack")
	credentials := filepath.Join(root, "credentials")
	return slackengine.Geometry{
		HubPath:        root,
		Shortname:      "ly",
		Machine:        testMachine,
		Dir:            dir,
		TokenPath:      filepath.Join(credentials, slackengine.TokenFileName),
		ChannelMapPath: filepath.Join(dir, slackengine.ChannelMapFileName),
		InboxDir:       filepath.Join(dir, slackengine.InboxDirName),
		SocketLockPath: filepath.Join(credentials, slackengine.SocketLockFileName),
		SetupPath:      filepath.Join(dir, slackengine.SetupFileName),
		Away:           slackengine.AwayRecord{Path: filepath.Join(dir, slackengine.AwayFileName)},
		PeersPath:      filepath.Join(credentials, slackengine.PeersFileName),
		ForwardingPath: filepath.Join(dir, slackengine.ForwardingFileName),
		OutboxPath:     filepath.Join(dir, slackengine.OutboxFileName),
		RelayStatePath: filepath.Join(dir, slackengine.RelayStateFileName),
		LockPath:       filepath.Join(dir, slackengine.RelayLockFileName),
		LogPath:        filepath.Join(dir, slackengine.RelayLogFileName),
		RunProcDir:     filepath.Join(root, "runproc"),
		LymExecutable:  filepath.Join(root, "lym"),

		BridgeMapPath:     filepath.Join(dir, slackengine.BridgeMapFileName),
		BridgeNoticesPath: filepath.Join(dir, slackengine.BridgeNoticesFileName),
		BridgePostsPath:   filepath.Join(dir, slackengine.BridgePostsFileName),
		DeployPath:        filepath.Join(dir, slackengine.DeployFileName),
	}
}

// harness is an inbound read over the in-memory seams of a configured hub.
type harness struct {
	t       *testing.T
	geom    slackengine.Geometry
	clock   *fakeClock
	mailbox *fakeMailbox
	slack   *fakeSlack
	hub     *fakeHub
	keeper  *slackengine.ChannelKeeper
	in      *slackengine.Inbound
}

// newBareHarness returns a harness whose hub has the tokens and the setup for testOperator and an empty channel map.
// The slack buttons of primeOrch and paymentsOrch have been on since before any message of a test.
// So the keeper makes their channels,
// and their mail reaches Slack.
func newBareHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, geom: newGeometry(t), clock: newFakeClock(), mailbox: &fakeMailbox{}, slack: newFakeSlack(), hub: &fakeHub{paused: map[string]bool{}}}
	if err := slackengine.WriteCredentials(h.geom.TokenPath, slackengine.Credentials{BotToken: "xoxb-secret", AppToken: "xapp-secret", AppID: "A1"}); err != nil {
		t.Fatalf("WriteCredentials = %v", err)
	}
	if err := slackengine.WriteSetup(h.geom.SetupPath, slackengine.Setup{OperatorID: testOperator}); err != nil {
		t.Fatalf("WriteSetup = %v", err)
	}
	liveHubs := func() ([]slackengine.Geometry, error) { return []slackengine.Geometry{h.geom}, nil }
	h.keeper = slackengine.NewChannelKeeper(h.geom, h.slack, h.hub.hub(), liveHubs, h.mailbox, h.clock)
	h.in = slackengine.NewInbound(h.geom, h.mailbox, h.slack, h.hub.hub(), h.clock, h.keeper)
	h.setButtonAt(primeOrch, true, time.Unix(0, 0))
	h.setButtonAt(paymentsOrch, true, time.Unix(0, 0))
	return h
}

// setButton records in the hub's forwarding file that the slack button of orch is on, or off, from now.
func (h *harness) setButton(orch string, on bool) {
	h.t.Helper()
	h.setButtonAt(orch, on, h.clock.Now())
}

// setButtonAt records in the hub's forwarding file that the slack button of orch is on, or off, from at.
func (h *harness) setButtonAt(orch string, on bool, at time.Time) {
	h.t.Helper()
	if _, err := slackengine.WriteForwarding(h.geom.ForwardingPath, orch, on, at); err != nil {
		h.t.Fatalf("WriteForwarding(%s, %v) = %v", orch, on, err)
	}
}

// setAway records in the hub's away file whether the operator is away from orch.
func (h *harness) setAway(orch string, on bool) {
	h.t.Helper()
	setting := slackengine.AwayOff
	if on {
		setting = slackengine.AwayOn
	}
	if _, _, err := h.geom.Away.Set(orch, setting, h.clock.Now()); err != nil {
		h.t.Fatalf("Set(%s, %s) = %v", orch, setting, err)
	}
}

// wantAway fails the test unless the operator is away from exactly the orchs of want, given sorted.
func (h *harness) wantAway(want ...string) {
	h.t.Helper()
	got, err := h.geom.Away.AwayOrchs()
	if err != nil {
		h.t.Fatalf("AwayOrchs = %v", err)
	}
	if diff := cmp.Diff(append([]string{}, want...), got); diff != "" {
		h.t.Errorf("orchs the operator is away from mismatch (-want +got):\n%s", diff)
	}
}

// buttonsOn returns the creel names of the orchs whose slack button is on.
func (h *harness) buttonsOn() []string {
	h.t.Helper()
	orchs, err := slackengine.ReadForwarding(h.geom.ForwardingPath)
	if err != nil {
		h.t.Fatalf("ReadForwarding = %v", err)
	}
	return orchs
}

// newHarness returns a bare harness whose channel map holds the prime orch on testChannel.
// The map also holds the payments orch on paymentsChannel.
// Each entry records the operator, so no read or post invites anyone.
func newHarness(t *testing.T) *harness {
	t.Helper()
	h := newBareHarness(t)
	err := slackengine.UpdateChannelMap(h.geom.ChannelMapPath, func(channelMap *slackengine.ChannelMap) error {
		channelMap.Channels[primeOrch] = slackengine.ChannelEntry{ID: testChannel, Name: primeChannelName, Operator: testOperator}
		channelMap.Channels[paymentsOrch] = slackengine.ChannelEntry{ID: paymentsChannel, Name: paymentsChannelName, Operator: testOperator}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateChannelMap = %v", err)
	}
	return h
}

// updateEntry applies change to the orch's entry in the harness's channel map.
func (h *harness) updateEntry(orch string, change func(*slackengine.ChannelEntry)) {
	h.t.Helper()
	err := slackengine.UpdateChannelMap(h.geom.ChannelMapPath, func(channelMap *slackengine.ChannelMap) error {
		entry := channelMap.Channels[orch]
		change(&entry)
		channelMap.Channels[orch] = entry
		return nil
	})
	if err != nil {
		h.t.Fatalf("UpdateChannelMap = %v", err)
	}
}

// startAt writes the prime entry's cursor at ts.
func (h *harness) startAt(ts string) {
	h.t.Helper()
	h.updateEntry(primeOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = ts })
}

// entryOf returns the orch's entry in the harness's channel map.
func (h *harness) entryOf(orch string) slackengine.ChannelEntry {
	h.t.Helper()
	channelMap, err := slackengine.ReadChannelMap(h.geom.ChannelMapPath)
	if err != nil {
		h.t.Fatalf("ReadChannelMap = %v", err)
	}
	return channelMap.Channels[orch]
}

// ago returns the Slack timestamp d before the harness's clock.
func (h *harness) ago(d time.Duration) string {
	return fmt.Sprintf("%d.000001", h.clock.Now().Add(-d).Unix())
}

// say adds a top-level message of the operator to testChannel.
func (h *harness) say(ts, text string) {
	h.sayIn(testChannel, ts, text)
}

// sayIn adds a top-level message of the operator to channel.
func (h *harness) sayIn(channel, ts, text string) {
	h.slack.add(channel, slackengine.Message{TS: ts, User: testOperator, Text: text})
}

// hint writes an empty hint called name into the hub's inbox.
func (h *harness) hint(name string) {
	h.t.Helper()
	if err := slackengine.WriteHint(h.geom, name); err != nil {
		h.t.Fatalf("WriteHint(%s) = %v", name, err)
	}
}

// drain drains the harness's inbound read and returns whether there was activity.
func (h *harness) drain() (bool, error) {
	h.t.Helper()
	return h.in.Drain(context.Background())
}

// mustDrain drains and fails the test on an error.
func (h *harness) mustDrain() bool {
	h.t.Helper()
	activity, err := h.drain()
	if err != nil {
		h.t.Fatalf("Drain = %v", err)
	}
	return activity
}

// readC1 writes the hint of testChannel and drains.
func (h *harness) readC1() (bool, error) {
	h.t.Helper()
	h.hint(testChannel)
	return h.drain()
}

// mustReadC1 writes the hint of testChannel, drains and fails the test on an error.
func (h *harness) mustReadC1() bool {
	h.t.Helper()
	h.hint(testChannel)
	return h.mustDrain()
}

// retry makes the owed reads that are due.
func (h *harness) retry() bool {
	h.t.Helper()
	return h.in.RetryOwed(context.Background())
}

// wantCursorTS fails the test unless the prime entry's cursor is want.
func (h *harness) wantCursorTS(want string) {
	h.t.Helper()
	if got := h.entryOf(primeOrch).Cursor; got != want {
		h.t.Errorf("cursor = %q; want %q", got, want)
	}
}

// wantPosts fails the test unless the mailbox accepted exactly the posts of want, in order.
func (h *harness) wantPosts(want ...mail) {
	h.t.Helper()
	if got := h.mailbox.accepted(); !cmp.Equal(got, append([]mail(nil), want...)) && !(len(got) == 0 && len(want) == 0) {
		h.t.Errorf("mailbox posts mismatch (-want +got):\n%s", cmp.Diff(want, got))
	}
}

// wantAnswers fails the test unless Slack accepted exactly the texts of want, in order.
func (h *harness) wantAnswers(want ...string) {
	h.t.Helper()
	if got := h.slack.texts(); !cmp.Equal(got, append([]string(nil), want...)) && !(len(got) == 0 && len(want) == 0) {
		h.t.Errorf("Slack answers mismatch (-want +got):\n%s", cmp.Diff(want, got))
	}
}

// relayNotices returns the bodies of the `[slack relay]` notices mailed to the hub's orch.
func (h *harness) relayNotices() []string {
	var bodies []string
	for _, posted := range h.mailbox.accepted() {
		if posted.Receiver == primeOrch && strings.HasPrefix(posted.Body, "[slack relay]") {
			bodies = append(bodies, posted.Body)
		}
	}
	return bodies
}

// threadScenario prepares the prime channel for a read with a thread scan.
// The cursor stands 30 minutes back, a thread started two hours back has a reply an hour back past its cursor,
// and a top-level message "one" came 10 minutes back.
func (h *harness) threadScenario() {
	h.t.Helper()
	parent, reply := h.ago(2*time.Hour), h.ago(time.Hour)
	h.updateEntry(primeOrch, func(entry *slackengine.ChannelEntry) {
		entry.Cursor = h.ago(30 * time.Minute)
		entry.Threads = map[string]string{parent: h.ago(90 * time.Minute)}
	})
	h.slack.add(testChannel, slackengine.Message{TS: parent, User: testOperator, Text: "parent", LatestReply: reply})
	h.slack.add(testChannel, slackengine.Message{TS: reply, ThreadTS: parent, User: testOperator, Text: "reply"})
	h.slack.add(testChannel, slackengine.Message{TS: h.ago(10 * time.Minute), User: testOperator, Text: "one"})
}

// manualClock is a Clock whose time moves only when a row advances it.
// After records a pending wait and returns a channel that delivers only once Advance moves the time past its deadline.
type manualClock struct {
	mu      sync.Mutex
	now     time.Time
	waits   []*manualWait
	changed chan struct{}
}

// manualWait is one pending wait of a manualClock.
type manualWait struct {
	duration  time.Duration
	deadline  time.Time
	delivered chan time.Time
}

// newManualClock returns a manualClock set to 12:00 UTC on 5 November 2026.
func newManualClock() *manualClock {
	return &manualClock{now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC), changed: make(chan struct{})}
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	wait := &manualWait{duration: d, deadline: c.now.Add(d), delivered: make(chan time.Time, 1)}
	c.waits = append(c.waits, wait)
	c.signalChange()
	return wait.delivered
}

// Advance moves the time forward and delivers every wait whose deadline has passed.
func (c *manualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	remaining := c.waits[:0]
	for _, wait := range c.waits {
		if wait.deadline.After(c.now) {
			remaining = append(remaining, wait)
			continue
		}
		wait.delivered <- c.now
	}
	c.waits = remaining
	c.signalChange()
}

// pending lists the durations of the waits not yet delivered, in the order they were taken.
func (c *manualClock) pending() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	durations := make([]time.Duration, 0, len(c.waits))
	for _, wait := range c.waits {
		durations = append(durations, wait.duration)
	}
	return durations
}

// signalChange wakes the rows waiting on a change of the pending waits;
// the caller holds the lock.
func (c *manualClock) signalChange() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// awaitWait blocks until a wait of d is pending.
func (c *manualClock) awaitWait(t *testing.T, d time.Duration) {
	t.Helper()
	deadline := time.After(awaitTimeout)
	for {
		c.mu.Lock()
		changed := c.changed
		found := false
		for _, wait := range c.waits {
			found = found || wait.duration == d
		}
		c.mu.Unlock()
		if found {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("no wait of %s became pending; pending waits are %v", d, c.pending())
		}
	}
}

// socketEvent is one thing a fakeSocket's Read answers: an envelope or an error.
type socketEvent struct {
	envelope slackengine.Envelope
	err      error
}

// fakeSocket is a Socket that delivers each envelope or error a row sends, and records acknowledgements and pings.
type fakeSocket struct {
	t        *testing.T
	incoming chan socketEvent
	pinged   chan struct{}
	closed   chan struct{}
	closing  sync.Once

	mu         sync.Mutex
	acked      map[string]chan struct{}
	pingScript []error
}

// newFakeSocket returns an open fakeSocket that reports its failures to t.
func newFakeSocket(t *testing.T) *fakeSocket {
	return &fakeSocket{
		t:        t,
		incoming: make(chan socketEvent),
		pinged:   make(chan struct{}, 64),
		closed:   make(chan struct{}),
		acked:    map[string]chan struct{}{},
	}
}

func (s *fakeSocket) Read(ctx context.Context) (slackengine.Envelope, error) {
	select {
	case event := <-s.incoming:
		return event.envelope, event.err
	case <-ctx.Done():
		return slackengine.Envelope{}, ctx.Err()
	case <-s.closed:
		return slackengine.Envelope{}, errors.New("the socket is closed")
	}
}

// ackChannel returns the channel that is closed once the envelope with id is acknowledged.
func (s *fakeSocket) ackChannel(id string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	ack, ok := s.acked[id]
	if !ok {
		ack = make(chan struct{})
		s.acked[id] = ack
	}
	return ack
}

func (s *fakeSocket) Ack(_ context.Context, envelopeID string) error {
	ack := s.ackChannel(envelopeID)
	select {
	case <-ack:
	default:
		close(ack)
	}
	return nil
}

func (s *fakeSocket) Ping(ctx context.Context) error {
	s.mu.Lock()
	var answer error
	if len(s.pingScript) > 0 {
		answer, s.pingScript = s.pingScript[0], s.pingScript[1:]
	}
	s.mu.Unlock()
	select {
	case s.pinged <- struct{}{}:
	default:
	}
	if errors.Is(answer, errPingBlocks) {
		<-ctx.Done()
		return ctx.Err()
	}
	return answer
}

func (s *fakeSocket) Close() error {
	s.closing.Do(func() { close(s.closed) })
	return nil
}

// scriptPings queues the answers of the next pings, one per ping.
func (s *fakeSocket) scriptPings(answers ...error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pingScript = append(s.pingScript, answers...)
}

// deliver delivers event to the holder's reader.
func (s *fakeSocket) deliver(event socketEvent) {
	s.t.Helper()
	select {
	case s.incoming <- event:
	case <-time.After(awaitTimeout):
		s.t.Fatalf("the holder did not read from the socket")
	}
}

// send delivers an envelope to the holder's reader.
func (s *fakeSocket) send(envelope slackengine.Envelope) {
	s.t.Helper()
	s.deliver(socketEvent{envelope: envelope})
}

// fail makes the socket's Read return err.
func (s *fakeSocket) fail(err error) {
	s.t.Helper()
	s.deliver(socketEvent{err: err})
}

// sendEventAndAwaitAck delivers the envelope and waits for the holder to acknowledge it.
func (s *fakeSocket) sendEventAndAwaitAck(envelope slackengine.Envelope) {
	s.t.Helper()
	s.send(envelope)
	s.awaitAck(envelope.EnvelopeID)
}

// awaitAck blocks until the envelope with id is acknowledged.
func (s *fakeSocket) awaitAck(id string) {
	s.t.Helper()
	select {
	case <-s.ackChannel(id):
	case <-time.After(awaitTimeout):
		s.t.Fatalf("the envelope %s was not acknowledged", id)
	}
}

// isAcked reports whether the envelope with id has been acknowledged.
func (s *fakeSocket) isAcked(id string) bool {
	select {
	case <-s.ackChannel(id):
		return true
	default:
		return false
	}
}

// awaitPing blocks until there is a ping that no earlier call has taken.
func (s *fakeSocket) awaitPing() {
	s.t.Helper()
	select {
	case <-s.pinged:
	case <-time.After(awaitTimeout):
		s.t.Fatalf("the holder sent no ping")
	}
}

// dialStep is one scripted answer of a fakeDialer.
type dialStep struct {
	socket *fakeSocket
	err    error
	dialed chan struct{}
}

// fakeDialer is a Dialer that answers a script and blocks until its context ends once the script is used up.
type fakeDialer struct {
	mu    sync.Mutex
	steps []dialStep
	dials int
}

// hand scripts a dial that hands out socket, and returns a channel closed when that dial happens.
func (d *fakeDialer) hand(socket *fakeSocket) <-chan struct{} {
	return d.script(dialStep{socket: socket})
}

// fail scripts a dial that fails with err, and returns a channel closed when that dial happens.
func (d *fakeDialer) fail(err error) <-chan struct{} {
	return d.script(dialStep{err: err})
}

// script scripts a dial that answers with step, and returns a channel closed when that dial happens.
func (d *fakeDialer) script(step dialStep) <-chan struct{} {
	step.dialed = make(chan struct{})
	d.mu.Lock()
	defer d.mu.Unlock()
	d.steps = append(d.steps, step)
	return step.dialed
}

// dial answers with the next scripted step, giving the app id A1 with a socket.
// Once the script is used up, it blocks until ctx ends.
func (d *fakeDialer) dial(ctx context.Context) (slackengine.Socket, string, error) {
	d.mu.Lock()
	if len(d.steps) == 0 {
		d.mu.Unlock()
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	step := d.steps[0]
	d.steps = d.steps[1:]
	d.dials++
	d.mu.Unlock()
	close(step.dialed)
	if step.err != nil {
		return nil, "", step.err
	}
	return step.socket, "A1", nil
}

// count returns the number of scripted dials made.
func (d *fakeDialer) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dials
}

// fakeLive is the live-hub seam: a list of hubs, an error, and an optional block that holds a call until released.
type fakeLive struct {
	mu    sync.Mutex
	hubs  []slackengine.Geometry
	err   error
	block chan struct{}
}

// list returns a copy of the hubs and the error, after any block on the call is released.
func (l *fakeLive) list() ([]slackengine.Geometry, error) {
	l.mu.Lock()
	hubs, err, block := append([]slackengine.Geometry(nil), l.hubs...), l.err, l.block
	l.mu.Unlock()
	if block != nil {
		<-block
	}
	return hubs, err
}

// setErr makes every later call return err;
// a nil err ends the failure.
func (l *fakeLive) setErr(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.err = err
}

// setHubs makes every later call return hubs.
func (l *fakeLive) setHubs(hubs ...slackengine.Geometry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hubs = hubs
}

// blockCalls makes every later call wait until the returned release runs, which the test's cleanup also runs.
func (l *fakeLive) blockCalls(t *testing.T) (release func()) {
	t.Helper()
	block := make(chan struct{})
	l.mu.Lock()
	l.block = block
	l.mu.Unlock()
	var once sync.Once
	release = func() {
		once.Do(func() {
			l.mu.Lock()
			l.block = nil
			l.mu.Unlock()
			close(block)
		})
	}
	t.Cleanup(release)
	return release
}
