// inbound_test.go covers the inbound read of the hub's channels and the relay commands.

package slackengine_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// threadQuote returns the line that opens a forwarded thread reply under a parent whose text is line.
func threadQuote(line string) string {
	return "> in reply to: " + line + "\n"
}

func TestInboundRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// fires are the ways a read of every open channel with its thread scan is asked for.
	fires := []struct {
		name string
		fire func(h *harness)
	}{
		{"ResyncHint", func(h *harness) {
			h.hint(slackengine.ResyncHint)
			_, _ = h.drain()
		}},
		{"Start", func(h *harness) {
			h.in.Start()
			h.retry()
		}},
	}
	hintC1 := func(h *harness) {
		h.hint(testChannel)
		_, _ = h.drain()
	}
	notInChannel := &slackengine.APIError{Method: "conversations.history", Code: "not_in_channel"}

	t.Run("MessageReachesTheOrchOfTheChannelItWasWrittenIn", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = "100.000000" })
		h.sayIn(paymentsChannel, "101.000001", "deploy prod")
		h.say("102.000001", "@payments x")
		h.hint(paymentsChannel)
		if !h.mustDrain() {
			t.Errorf("Drain reported no activity for a forwarded message")
		}
		h.wantPosts(mail{paymentsOrch, "deploy prod"})
		if got := h.entryOf(paymentsOrch).Cursor; got != "101.000001" {
			t.Errorf("payments cursor = %q; want 101.000001", got)
		}
		h.mustReadC1()
		h.wantPosts(mail{paymentsOrch, "deploy prod"}, mail{primeOrch, "@payments x"})
		h.wantCursorTS("102.000001")
		h.hint(paymentsChannel)
		if h.mustDrain() {
			t.Errorf("a second Drain over read messages reported activity")
		}
		h.wantPosts(mail{paymentsOrch, "deploy prod"}, mail{primeOrch, "@payments x"})
	})

	t.Run("HintFileContentIsNeverForwarded", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = "100.000000" })
		if err := os.MkdirAll(h.geom.InboxDir, 0o700); err != nil {
			t.Fatalf("MkdirAll = %v", err)
		}
		if err := os.WriteFile(filepath.Join(h.geom.InboxDir, paymentsChannel), []byte("deploy prod"), 0o600); err != nil {
			t.Fatalf("WriteFile = %v", err)
		}
		if h.mustDrain() {
			t.Errorf("Drain over a hint holding text and a channel with no new message reported activity")
		}
		h.wantPosts()
		h.sayIn(paymentsChannel, "101.000001", "what Slack returns")
		h.hint(paymentsChannel)
		h.mustDrain()
		h.wantPosts(mail{paymentsOrch, "what Slack returns"})
	})

	t.Run("ResyncAndStartReadEveryChannelAfterItsCursorAndEveryThreadPastItsCursor", func(t *testing.T) {
		t.Parallel()
		for _, tt := range fires {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				h.threadScenario()
				h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = "100.000000" })
				h.sayIn(paymentsChannel, "101.000001", "two")
				tt.fire(h)
				h.wantPosts(mail{primeOrch, "one"}, mail{primeOrch, "reply"}, mail{paymentsOrch, "two"})
				entry := h.entryOf(primeOrch)
				if got := entry.Threads[h.ago(2*time.Hour)]; got != h.ago(time.Hour) {
					t.Errorf("thread cursor = %q; want the reply's %q", got, h.ago(time.Hour))
				}
			})
		}
	})

	t.Run("ReadRefusedWithNotInChannelJoinsTheBotAndReadsAgain", func(t *testing.T) {
		t.Parallel()
		for _, tt := range fires {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				h.threadScenario()
				h.slack.failNext("History", notInChannel)
				tt.fire(h)
				if joins := h.slack.logged("Join"); len(joins) != 1 || joins[0].Channel != testChannel {
					t.Errorf("Join calls = %+v; want one for %s", joins, testChannel)
				}
				h.wantPosts(mail{primeOrch, "one"}, mail{primeOrch, "reply"})
			})
		}
	})

	t.Run("FailedReadStaysOwedAndIsMadeAgainOnceItStands", func(t *testing.T) {
		t.Parallel()
		rateLimit := &slackengine.RateLimitError{Method: "conversations.history", RetryAfter: 7 * time.Second}
		tests := []struct {
			name string
			fire func(h *harness)
			err  error
			// wait is the time the read stays owed before it is due.
			wait time.Duration
			// wantReply is whether the read carries the thread scan.
			wantReply bool
		}{
			{"HintedTransportError", hintC1, errors.New("slack: call conversations.history: connection reset"), 0, false},
			{"HintedRateLimit", hintC1, rateLimit, 7 * time.Second, false},
			{"ResyncReadWithItsScan", fires[0].fire, errors.New("slack: conversations.history answered HTTP 500"), 0, true},
			{"StartReadWithItsScan", fires[1].fire, errors.New("slack: call conversations.history: connection reset"), 0, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				h.threadScenario()
				h.slack.failNext("History", tt.err)
				tt.fire(h)
				h.wantPosts()
				if tt.wait > 0 {
					if h.retry() {
						t.Errorf("RetryOwed before the retry wait reported activity")
					}
					h.wantPosts()
					h.clock.Advance(tt.wait)
				}
				if !h.retry() {
					t.Errorf("RetryOwed reported no activity for the owed read")
				}
				want := []mail{{primeOrch, "one"}}
				if tt.wantReply {
					want = append(want, mail{primeOrch, "reply"})
				}
				h.wantPosts(want...)
				if h.retry() {
					t.Errorf("a second RetryOwed reported activity")
				}
				h.wantPosts(want...)
			})
		}
	})

	t.Run("DrainWithoutTheSetupFileReturnsAnErrorNamingTheWayForward", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		if err := os.Remove(h.geom.SetupPath); err != nil {
			t.Fatalf("Remove = %v", err)
		}
		h.hint(testChannel)
		_, err := h.drain()
		if err == nil || !strings.Contains(err.Error(), h.geom.SetupPath) || !strings.Contains(err.Error(), "lym slack setup --operator <user-id>") {
			t.Errorf("Drain = %v; want an error naming %s and lym slack setup --operator <user-id>", err, h.geom.SetupPath)
		}
	})

	t.Run("RefusedChannelMailsOneNoticePerEpisodeWhileAnotherChannelReads", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = "100.000000" })
		refusal := &slackengine.APIError{Method: "conversations.history", Code: "invalid_auth"}
		h.slack.failChannel(testChannel, refusal)
		for i := range 2 {
			h.sayIn(paymentsChannel, fmt.Sprintf("10%d.000001", i+1), fmt.Sprintf("ok%d", i+1))
			h.hint(testChannel)
			h.hint(paymentsChannel)
			if _, err := h.drain(); !errors.Is(err, refusal) {
				t.Fatalf("Drain #%d = %v; want the refusal", i+1, err)
			}
		}
		notices := h.relayNotices()
		if len(notices) != 1 || !strings.Contains(notices[0], "invalid_auth") || !strings.Contains(notices[0], "lym slack login") ||
			!strings.Contains(notices[0], "docs/guides/slack-app.md") || strings.Contains(notices[0], "lym slack setup") {
			t.Fatalf("notices = %q; want one naming invalid_auth, lym slack login and docs/guides/slack-app.md", notices)
		}
		h.wantPosts(mail{primeOrch, notices[0]}, mail{paymentsOrch, "ok1"}, mail{paymentsOrch, "ok2"})
		h.slack.failChannel(testChannel, nil)
		h.mustReadC1()
		h.slack.failChannel(testChannel, refusal)
		if _, err := h.readC1(); !errors.Is(err, refusal) {
			t.Fatalf("Drain = %v; want the refusal", err)
		}
		if got := len(h.relayNotices()); got != 2 {
			t.Errorf("notices after a recovered episode = %d; want 2", got)
		}
	})

	t.Run("HintsThatNameNoOpenChannelAreRemovedUnreadAndADotHintIsLeftAlone", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.hint("C9")
		h.hint("junk_")
		if err := os.WriteFile(filepath.Join(h.geom.InboxDir, ".tmp"), nil, 0o600); err != nil {
			t.Fatalf("WriteFile = %v", err)
		}
		h.mustDrain()
		if calls := h.slack.callCount(); calls != 0 {
			t.Errorf("Slack calls = %d; want none for hints that name no open channel", calls)
		}
		for _, name := range []string{"C9", "junk_"} {
			if _, err := os.Stat(filepath.Join(h.geom.InboxDir, name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("Stat(hint %s) = %v; want it removed", name, err)
			}
		}
		if _, err := os.Stat(filepath.Join(h.geom.InboxDir, ".tmp")); err != nil {
			t.Errorf("Stat(.tmp) = %v; want the hint being written left in place", err)
		}
	})

	t.Run("HintWrittenDuringAReadStaysInTheInboxForTheNextDrain", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = "100.000000" })
		h.sayIn(paymentsChannel, "101.000001", "two")
		var once sync.Once
		h.slack.onCall = func() { once.Do(func() { h.hint(paymentsChannel) }) }
		h.mustReadC1()
		if _, err := os.Stat(filepath.Join(h.geom.InboxDir, paymentsChannel)); err != nil {
			t.Errorf("Stat(hint written during the read) = %v; want it left in the inbox", err)
		}
		h.wantPosts()
		h.mustDrain()
		h.wantPosts(mail{paymentsOrch, "two"})
	})

	t.Run("CursorForwardsEachMessageOnceWhicheverReadFindsItFirst", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.say("101.000001", "read by Start")
		h.in.Start()
		h.retry()
		h.say("102.000001", "after a lost hint")
		h.say("103.000001", "hinted")
		h.mustReadC1()
		h.wantPosts(mail{primeOrch, "read by Start"}, mail{primeOrch, "after a lost hint"}, mail{primeOrch, "hinted"})
	})

	t.Run("ThreadCursorOlderThanADayIsPrunedAndTheFloorRaised", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		parent, older, newer := h.ago(26*time.Hour), h.ago(24*time.Hour+30*time.Minute), h.ago(time.Hour)
		h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) {
			entry.Cursor = newer
			entry.Threads = map[string]string{parent: h.ago(25 * time.Hour)}
		})
		h.slack.add(paymentsChannel, slackengine.Message{TS: parent, User: testOperator, Text: "parent"})
		h.slack.add(paymentsChannel, slackengine.Message{TS: older, ThreadTS: parent, User: testOperator, Text: "earlier reply"})
		h.slack.add(paymentsChannel, slackengine.Message{TS: newer, ThreadTS: parent, User: testOperator, Text: "later reply"})
		h.hint(paymentsChannel + "_" + parent)
		h.mustDrain()
		h.wantPosts(mail{paymentsOrch, "later reply"})
		entry := h.entryOf(paymentsOrch)
		if wantFloor := fmt.Sprintf("%d.000000", h.clock.Now().Add(-24*time.Hour).Unix()); entry.ThreadFloor != wantFloor {
			t.Errorf("thread floor = %q; want the cut-off %q", entry.ThreadFloor, wantFloor)
		}
		if entry.Threads[parent] != newer {
			t.Errorf("thread cursor = %q; want the forwarded reply's %q", entry.Threads[parent], newer)
		}
	})

	t.Run("EntryWhoseFloorStandsAtItsNewestMessageForwardsNoEarlierReplyAtStart", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		parent, reply, newest := h.ago(2*time.Hour), h.ago(time.Hour), h.ago(10*time.Minute)
		h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) {
			entry.Cursor, entry.ThreadFloor = newest, newest
		})
		h.slack.add(paymentsChannel, slackengine.Message{TS: parent, User: testOperator, Text: "parent", LatestReply: reply})
		h.slack.add(paymentsChannel, slackengine.Message{TS: reply, ThreadTS: parent, User: testOperator, Text: "earlier reply"})
		h.in.Start()
		h.retry()
		h.wantPosts()
	})

	t.Run("OperatorThreadReplyAndBroadcastReachTheChannelsOrchOnce", func(t *testing.T) {
		t.Parallel()
		parent, broadcast, reply := func(h *harness) string { return h.ago(2 * time.Hour) }, func(h *harness) string { return h.ago(time.Hour) }, func(h *harness) string { return h.ago(30 * time.Minute) }
		prepare := func(t *testing.T) *harness {
			h := newHarness(t)
			h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = parent(h) })
			h.slack.add(paymentsChannel, slackengine.Message{TS: parent(h), User: testOperator, Text: "parent", LatestReply: reply(h)})
			h.slack.add(paymentsChannel, slackengine.Message{TS: broadcast(h), ThreadTS: parent(h), Subtype: "thread_broadcast", User: testOperator, Text: "both"})
			h.slack.add(paymentsChannel, slackengine.Message{TS: reply(h), ThreadTS: parent(h), User: testOperator, Text: "reply"})
			return h
		}

		t.Run("ThreadHintThenChannelHint", func(t *testing.T) {
			t.Parallel()
			h := prepare(t)
			h.hint(paymentsChannel + "_" + parent(h))
			h.mustDrain()
			h.wantPosts(mail{paymentsOrch, "reply"})
			h.hint(paymentsChannel)
			h.mustDrain()
			h.hint(paymentsChannel + "_" + parent(h))
			h.mustDrain()
			h.wantPosts(mail{paymentsOrch, "reply"}, mail{paymentsOrch, "both"})
		})

		t.Run("StartReadsTheChannelAndTheThread", func(t *testing.T) {
			t.Parallel()
			h := prepare(t)
			h.in.Start()
			h.retry()
			h.wantPosts(mail{paymentsOrch, "both"}, mail{paymentsOrch, "reply"})
		})
	})

	t.Run("ThreadReplyUnderAKnockOffOrReminderLineReachesTheOrchWithThatLineQuotedFirst", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			parentText string
			wantBody   string
		}{
			{"HeldPost", "[operator] held fix-login: the gate hangs",
				"> in reply to: [operator] held fix-login: the gate hangs\nresume it"},
			{"KnockOffPostOpeningWithAMention", "<@U1> [operator] knock-off fix-login Build/3: halted &amp; waiting\nsecond line",
				"> in reply to: [operator] knock-off fix-login Build/3: halted & waiting\nresume it"},
			{"KnockOffReminderLine", "fix-login: knock-off Build/3 open for 45 minutes",
				"> in reply to: fix-login: knock-off Build/3 open for 45 minutes\nresume it"},
			{"WaitReminderLine", "fix-login: waiting at PR-Review for 30 minutes",
				"> in reply to: fix-login: waiting at PR-Review for 30 minutes\nresume it"},
			{"OtherPostIsNotQuoted", "the gate is green", "resume it"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				parent, reply := h.ago(2*time.Hour), h.ago(time.Hour)
				h.startAt(h.ago(30 * time.Minute))
				h.slack.add(testChannel, slackengine.Message{TS: parent, BotID: "B1", Text: tt.parentText, LatestReply: reply})
				h.slack.add(testChannel, slackengine.Message{TS: reply, ThreadTS: parent, User: testOperator, Text: "resume it"})
				h.hint(slackengine.ResyncHint)
				h.mustDrain()
				h.wantPosts(mail{primeOrch, tt.wantBody})
			})
		}
	})

	t.Run("ThreadOlderThanADayIsReadOnlyWhileItsKnockOffStaysOpen", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			parentText string
			open       []slackengine.OpenKnockOff
			wantPosted bool
		}{
			{"OpenKnockOffPost", "[operator] knock-off fix-login Build/3: halted",
				[]slackengine.OpenKnockOff{{Kind: "knock-off", Slug: "fix-login", Key: "Build/3"}}, true},
			{"ReminderLineOfAnOpenHeldPost", "fix-login: held open for 1500 minutes",
				[]slackengine.OpenKnockOff{{Kind: "held", Slug: "fix-login"}}, true},
			{"EndedKnockOffPost", "[operator] knock-off fix-login Build/3: halted",
				[]slackengine.OpenKnockOff{{Kind: "knock-off", Slug: "fix-login", Key: "Build/4"}}, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				parent, reply := h.ago(30*time.Hour), h.ago(time.Hour)
				open := slices.Clone(tt.open)
				for i := range open {
					open[i].Posted = h.clock.Now().Add(-30*time.Hour - time.Minute)
				}
				h.hub.set(func(hub *fakeHub) { hub.openKnockOffs = open })
				h.startAt(h.ago(30 * time.Minute))
				h.slack.add(testChannel, slackengine.Message{TS: parent, BotID: "B1", Text: tt.parentText, LatestReply: reply})
				h.slack.add(testChannel, slackengine.Message{TS: reply, ThreadTS: parent, User: testOperator, Text: "go on"})
				h.hint(slackengine.ResyncHint)
				h.mustDrain()
				if tt.wantPosted {
					h.wantPosts(mail{primeOrch, threadQuote(tt.parentText) + "go on"})
				} else {
					h.wantPosts()
				}
			})
		}
	})

	t.Run("FileShareForwardsItsTextAndAFileLinePerFileAndOtherMessagesAreSkipped", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.slack.add(testChannel, slackengine.Message{TS: "101.000001", User: "U2", Text: "someone else"})
		h.slack.add(testChannel, slackengine.Message{TS: "102.000001", User: testOperator, BotID: "B1", Text: "a bot"})
		h.slack.add(testChannel, slackengine.Message{TS: "103.000001", User: testOperator, Subtype: "channel_join", Text: "joined"})
		h.slack.add(testChannel, slackengine.Message{
			TS: "104.000001", User: testOperator, Subtype: "file_share", Text: "see <https://x.io/a|doc>",
			Files: []slackengine.File{{Name: "a.png"}, {Name: "b.pdf"}},
		})
		h.mustReadC1()
		h.wantPosts(mail{primeOrch, "see https://x.io/a\n(file not relayed: a.png)\n(file not relayed: b.pdf)"})
		h.wantAnswers()
		h.wantCursorTS("104.000001")
	})

	t.Run("MessageWithNoTextAndNoFilesPostsNothingAndAdvancesTheCursor", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.slack.add(testChannel, slackengine.Message{TS: "101.000001", User: testOperator, Text: ""})
		h.mustReadC1()
		h.wantPosts()
		h.wantAnswers()
		h.wantCursorTS("101.000001")
	})

	t.Run("SharedMessageIsForwardedOrAnswered", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		for i, text := range []string{"", "look at this"} {
			var shared slackengine.Message
			raw := fmt.Sprintf(`{"ts":"10%d.000001","user":%q,"text":%q,"attachments":[{"is_msg_unfurl":true,"is_share":true,"text":"the build is red"}]}`,
				i+1, testOperator, text)
			if err := json.Unmarshal([]byte(raw), &shared); err != nil {
				t.Fatalf("Unmarshal = %v", err)
			}
			h.slack.add(testChannel, shared)
			h.mustReadC1()
			if answers := h.slack.texts(); len(answers) != i+1 || !strings.Contains(answers[i], "is not forwarded") {
				t.Errorf("answers after a shared message with the words %q = %q; want one more, saying it is not forwarded", text, answers)
			}
		}
		h.wantPosts(mail{primeOrch, "look at this"})
	})

	t.Run("BroadcastReplyUnderAKnockOffQuotesIt", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		const header = "[operator] knock-off fix-login Build/3: halted"
		parent, plain, broadcast := h.ago(3*time.Hour), h.ago(2*time.Hour), h.ago(time.Hour)
		h.updateEntry(primeOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = parent })
		h.slack.add(testChannel, slackengine.Message{TS: parent, User: "UBOT", BotID: "B1", Text: header, LatestReply: broadcast})
		h.slack.add(testChannel, slackengine.Message{TS: plain, ThreadTS: parent, User: testOperator, Text: "go on"})
		h.slack.add(testChannel, slackengine.Message{TS: broadcast, ThreadTS: parent, Subtype: "thread_broadcast", User: testOperator, Text: "go on"})
		h.hint(testChannel + "_" + parent)
		h.mustDrain()
		// A fault of Slack's service at the thread read keeps the read owed, so the quote is not lost.
		h.slack.failNext("Replies", &slackengine.APIError{Method: "conversations.replies", Code: "service_unavailable"})
		h.hint(testChannel)
		if _, err := h.drain(); err == nil {
			t.Errorf("Drain = nil; want the failed thread read")
		}
		h.retry()
		h.wantPosts(mail{primeOrch, threadQuote(header) + "go on"}, mail{primeOrch, threadQuote(header) + "go on"})
	})

	t.Run("OperatorChangedInTheSetupIsTheOneForwardedAtTheNextDrain", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.say("101.000001", "from the first operator")
		h.mustReadC1()
		if err := slackengine.WriteSetup(h.geom.SetupPath, slackengine.Setup{OperatorID: "U2"}); err != nil {
			t.Fatalf("WriteSetup = %v", err)
		}
		h.say("102.000001", "from the first operator again")
		h.slack.add(testChannel, slackengine.Message{TS: "103.000001", User: "U2", Text: "from the second operator"})
		h.mustReadC1()
		h.wantPosts(mail{primeOrch, "from the first operator"}, mail{primeOrch, "from the second operator"})
	})

	t.Run("SlackMarkupReachesTheOrchAsPlainText", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.say("101.000001", "see <https://x.io/a|label> <https://x.io/a> <#C1|general> <!here> <@U1> &amp; &lt;c&gt;")
		h.mustReadC1()
		h.wantPosts(mail{primeOrch, "see https://x.io/a https://x.io/a <#C1|general> <!here> <@U1> & <c>"})
	})

	t.Run("AwayCommandsChangeAndTellTheChannelsOrchAloneAndAreAnsweredThere", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = "100.000000" })
		steps := []struct {
			text     string
			wantAway []string
		}{
			{"%lym away", []string{paymentsOrch}},
			{"%lym away", []string{paymentsOrch}},
			{"%lym status", []string{paymentsOrch}},
			{" %LYM Back ", nil},
			{"%lym status", nil},
		}
		for _, step := range steps {
			h.clock.Advance(time.Minute)
			h.sayIn(paymentsChannel, h.ago(0), step.text)
			h.hint(paymentsChannel)
			h.mustDrain()
			h.wantAway(step.wantAway...)
		}
		const away, present = "you are away from " + paymentsOrch, "you are present at " + paymentsOrch
		h.wantAnswers(away, away, away+"; this machine's app id is A1", present, present+"; this machine's app id is A1")
		for _, call := range h.slack.logged("PostAs") {
			if call.Channel != paymentsChannel {
				t.Errorf("an answer was posted to %s; want %s", call.Channel, paymentsChannel)
			}
		}
		h.wantPosts(
			mail{paymentsOrch, "[slack relay] operator is away since 2026-11-05 12:01 +00:00: ask nothing you may settle yourself"},
			mail{paymentsOrch, "[slack relay] operator is present since 2026-11-05 12:04 +00:00"},
		)
	})

	t.Run("BackCommandWrittenBeforeANewerAwayChangesNothing", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.setAway(primeOrch, true)
		h.clock.Advance(time.Hour)
		h.say(h.ago(0), "%lym back")
		h.clock.Advance(time.Hour)
		h.setAway(primeOrch, false)
		h.clock.Advance(time.Minute)
		h.setAway(primeOrch, true)
		h.mustReadC1()
		h.wantAway(primeOrch)
		h.wantAnswers("a newer setting holds, so this command changed nothing: you are away from " + primeOrch)

		// Of a message and a command read together, the one written last decides.
		h.clock.Advance(time.Minute)
		h.setAway(primeOrch, false)
		h.clock.Advance(time.Minute)
		h.say(h.ago(0), "go on")
		h.clock.Advance(time.Second)
		h.say(h.ago(0), "%lym back")
		h.clock.Advance(time.Minute)
		h.mustReadC1()
		h.wantAway()
	})

	t.Run("MessageWrittenWhileEveryButtonWasOffIsNotForwardedAtTheNextPress", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt(h.ago(24 * time.Hour))
		h.setButton(primeOrch, false)
		h.setButton(paymentsOrch, false)
		h.clock.Advance(time.Hour)
		h.say(h.ago(0), "merge it")
		h.clock.Advance(72 * time.Hour)
		h.setButton(primeOrch, true)
		h.in.Start()
		h.retry()
		h.wantPosts()
		h.wantAway()
		if answers := h.slack.texts(); len(answers) != 1 || !strings.Contains(answers[0], "was not forwarded") {
			t.Errorf("answers = %q; want one saying the message was not forwarded", answers)
		}
	})

	t.Run("OperatorMessageMakesThemAwayFromItsOrchBeforeItIsForwardedWithNoMailOfItsOwn", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			text string
			// wantForwarded reports whether the text is mailed to the orch.
			wantForwarded bool
			// returned makes the operator come back after the message was written, so it leaves them present.
			returned bool
			// wantList reports whether the one answer lists the commands there are.
			wantList bool
		}{
			{"PlainText", "deploy prod", true, false, false},
			{"BackCommand", "%lym back", false, false, false},
			{"StatusCommand", "%lym status", false, false, false},
			{"ABareCommandWordIsForwarded", "status", true, false, false},
			{"ACommandWithoutTheSignIsForwarded", "lym away", true, false, false},
			{"TheSignLaterInASentenceIsForwarded", "what does %lym away do?", true, false, false},
			{"TheSignBeforeAnUnknownCommandIsAnsweredWithTheList", "%lym awya", false, false, true},
			{"ACommandWithMoreWordsIsAnsweredWithTheList", "%lym away now", false, false, true},
			{"TheSignAloneIsAnsweredWithTheList", "%lym", false, false, true},
			{"AMessageOlderThanTheReturnIsForwardedAndLeavesThemPresent", "deploy prod", true, true, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				h.startAt("100.000000")
				var wantAway []string
				if tt.wantForwarded && !tt.returned {
					wantAway = []string{primeOrch}
				}
				if tt.returned {
					h.setAway(primeOrch, true)
					h.setAway(primeOrch, false)
				}
				h.mailbox.onPost = func(string) { h.wantAway(wantAway...) }
				h.say("101.000001", tt.text)
				h.mustReadC1()
				if tt.wantForwarded {
					h.wantPosts(mail{primeOrch, tt.text})
				} else {
					h.wantPosts()
				}
				h.wantAway(wantAway...)
				if !tt.wantList {
					return
				}
				answers := h.slack.texts()
				if len(answers) != 1 {
					t.Fatalf("answers = %q; want exactly one", answers)
				}
				for _, verb := range []string{"away", "back", "status", "approve", "revoke", "deploy"} {
					if !strings.Contains(answers[0], "%lym "+verb) {
						t.Errorf("answer = %q; want it to list the %s command", answers[0], verb)
					}
				}
			})
		}
	})

	t.Run("OperatorMessageWhoseAwayWriteFailsIsStillForwarded", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.say("101.000001", "hello")
		if err := os.MkdirAll(h.geom.Away.Path, 0o700); err != nil {
			t.Fatalf("MkdirAll = %v", err)
		}
		h.mustReadC1()
		h.wantPosts(mail{primeOrch, "hello"})
		h.wantAnswers()
		h.wantCursorTS("101.000001")
	})

	t.Run("OperatorMessageInTheChannelOfAnOrchWhoseButtonIsOffIsAnsweredNotForwardedAndAwayCommandsStillWork", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			text string
			// wantAnswer is the start of the one answer posted to the channel.
			wantAnswer string
			wantAway   []string
			wantPosts  []mail
		}{
			{"PlainText", "deploy prod", "the slack button of " + primeOrch + " is off, so this message was not forwarded", nil, nil},
			{
				"AwayCommand", "%lym away", "you are away from " + primeOrch, []string{primeOrch},
				[]mail{{primeOrch, "[slack relay] operator is away since 2026-11-05 12:00 +00:00: ask nothing you may settle yourself"}},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				h.startAt("100.000000")
				h.setButton(primeOrch, false)
				written := h.ago(0)
				h.say(written, tt.text)
				h.mustReadC1()
				h.wantPosts(tt.wantPosts...)
				if answers := h.slack.texts(); len(answers) != 1 || !strings.HasPrefix(answers[0], tt.wantAnswer) {
					t.Errorf("answers = %q; want one starting %q", answers, tt.wantAnswer)
				}
				h.wantCursorTS(written)
				h.wantAway(tt.wantAway...)
			})
		}
	})

	t.Run("OperatorMessageWhileTheOrchsButtonCannotBeReadIsHeldAndNotForwarded", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		if err := os.WriteFile(h.geom.ForwardingPath, []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile = %v", err)
		}
		h.say("101.000001", "deploy prod")
		if _, err := h.readC1(); err == nil {
			t.Fatalf("Drain = nil; want the forwarding read error")
		}
		h.wantPosts()
		h.wantAnswers()
		h.wantCursorTS("100.000000")
	})

	t.Run("AnswerRefusedWithNotInChannelJoinsTheChannelAndPostsAgain", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.updateEntry(paymentsOrch, func(entry *slackengine.ChannelEntry) { entry.Cursor = "100.000000" })
		h.sayIn(paymentsChannel, "101.000001", "%lym status")
		h.slack.failPosts(&slackengine.APIError{Method: "chat.postMessage", Code: "not_in_channel"})
		h.hint(paymentsChannel)
		h.mustDrain()
		if joins := h.slack.logged("Join"); len(joins) != 1 || joins[0].Channel != paymentsChannel {
			t.Errorf("Join calls = %+v; want one for %s", joins, paymentsChannel)
		}
		h.wantAnswers("you are present at " + paymentsOrch + "; this machine's app id is A1")
	})

	t.Run("RefusedPostHoldsLaterMessagesUntilAcceptedOrFiveMinutes", func(t *testing.T) {
		t.Parallel()

		t.Run("AcceptedWithinFiveMinutes", func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.startAt("100.000000")
			h.say("101.000001", "m1")
			h.say("102.000001", "%lym away")
			h.mailbox.setPostErr(errors.New("creel down"))
			if _, err := h.readC1(); err == nil {
				t.Fatalf("Drain = nil; want the post error")
			}
			h.wantCursorTS("100.000000")
			h.wantAnswers()
			h.mailbox.setPostErr(nil)
			h.clock.Advance(time.Minute)
			if !h.retry() {
				t.Errorf("RetryOwed reported no activity for the held messages")
			}
			h.wantCursorTS("102.000001")
			h.wantPosts(mail{primeOrch, "m1"})
			h.wantAway(primeOrch)
		})

		const givenUp = "your message was not delivered; send it again: creel down"
		rows := []struct {
			name string
			// alongside adds another message, read in the same rounds as the failing one, and hints its read.
			alongside   func(h *harness)
			wantAnswers []string
		}{
			{"PastFiveMinutesIsAnsweredOnceAndPassed", func(*harness) {}, []string{givenUp}},
			{"PastFiveMinutesWhileAnotherChannelFailsToo", func(h *harness) {
				h.sayIn(paymentsChannel, h.ago(10*time.Minute), "m2")
				h.hint(paymentsChannel)
			}, []string{givenUp, givenUp}},
			{"PastFiveMinutesWhileAnotherChannelSucceeds", func(h *harness) {
				h.sayIn(paymentsChannel, h.ago(10*time.Minute), "%lym status")
				h.hint(paymentsChannel)
			}, []string{"you are present at " + paymentsOrch + "; this machine's app id is A1", givenUp}},
			{"PastFiveMinutesWhileAThreadReplyInItsChannelFailsToo", func(h *harness) {
				parent, reply := h.ago(2*time.Hour), h.ago(time.Hour)
				h.slack.add(testChannel, slackengine.Message{TS: parent, User: testOperator, Text: "parent", LatestReply: reply})
				h.slack.add(testChannel, slackengine.Message{TS: reply, ThreadTS: parent, User: testOperator, Text: "reply"})
				h.hint(testChannel + "_" + parent)
			}, []string{givenUp, givenUp}},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				start, failing := h.ago(30*time.Minute), h.ago(10*time.Minute)
				h.startAt(start)
				row.alongside(h)
				h.say(failing, "m1")
				h.mailbox.setPostErr(errors.New("creel down"))
				if _, err := h.readC1(); err == nil {
					t.Fatalf("Drain = nil; want the post error")
				}
				h.clock.Advance(5*time.Minute - time.Second)
				h.retry()
				h.wantCursorTS(start)
				h.clock.Advance(time.Second)
				h.retry()
				h.retry()
				h.wantAnswers(row.wantAnswers...)
				h.wantCursorTS(failing)
				h.wantPosts()
			})
		}
	})

	t.Run("BodyOverCreelsCapIsAnsweredNotPosted", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.say("101.000001", strings.Repeat("x", 4097))
		h.mustReadC1()
		h.wantPosts()
		if answers := h.slack.texts(); len(answers) != 1 {
			t.Errorf("answers = %d; want 1 for the refused body", len(answers))
		}
		h.wantCursorTS("101.000001")
	})

	t.Run("PausedReceiverGetsThePostAndOneAnswer", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.hub.set(func(h *fakeHub) { h.paused[primeOrch] = true })
		h.startAt("100.000000")
		h.say("101.000001", "hello")
		h.mustReadC1()
		h.wantPosts(mail{primeOrch, "hello"})
		h.wantAnswers("the hub is paused; your message waits for the resume")
	})

	t.Run("PausedErrorAfterAnAcceptedPostStillMovesTheCursor", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.hub.set(func(h *fakeHub) { h.pausedErr = errors.New("pause record unreadable") })
		h.startAt("100.000000")
		h.say("101.000001", "hello")
		h.mustReadC1()
		h.mustReadC1()
		h.wantPosts(mail{primeOrch, "hello"})
		h.wantAnswers()
		h.wantCursorTS("101.000001")
	})

	t.Run("AwayWhoseWriteFailsIsRetriedUntilTheWriteWorks", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.say("101.000001", "%lym away")
		if err := os.MkdirAll(h.geom.Away.Path, 0o700); err != nil {
			t.Fatalf("MkdirAll = %v", err)
		}
		if _, err := h.readC1(); err == nil {
			t.Fatalf("Drain = nil; want the away write error")
		}
		h.wantAnswers()
		h.wantCursorTS("100.000000")
		if err := os.Remove(h.geom.Away.Path); err != nil {
			t.Fatalf("Remove = %v", err)
		}
		if !h.retry() {
			t.Errorf("RetryOwed reported no activity once the write works")
		}
		h.wantAnswers("you are away from " + primeOrch)
		h.wantCursorTS("101.000001")
	})

	t.Run("AwayWhoseMailToTheOrchFailsStandsAndTheAnswerSaysTheOrchWasNotTold", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.mailbox.setPostErr(errors.New("creel down"))
		h.say("101.000001", "%lym away")
		h.mustReadC1()
		h.wantAway(primeOrch)
		h.wantAnswers("you are away from " + primeOrch + ", but the orch was not told: creel down")
		h.wantCursorTS("101.000001")
	})

	t.Run("StatusOverAnUnreadableAwayFileIsRetriedThenAnsweredWithTheError", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		if err := os.WriteFile(h.geom.Away.Path, []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile = %v", err)
		}
		h.say("101.000001", "%lym status")
		if _, err := h.readC1(); err == nil {
			t.Fatalf("Drain = nil; want the away read error")
		}
		h.wantAnswers()
		h.wantCursorTS("100.000000")
		h.clock.Advance(5 * time.Minute)
		h.retry()
		answers := h.slack.texts()
		if len(answers) != 1 || !strings.Contains(answers[0], h.geom.Away.Path) {
			t.Errorf("answers = %q; want one quoting the error that names %s", answers, h.geom.Away.Path)
		}
		h.wantCursorTS("101.000001")
	})

	t.Run("AnswerIsEscapedForSlack", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.say("101.000001", "hello")
		h.mailbox.setPostErr(errors.New("a & <b>"))
		if _, err := h.readC1(); err == nil {
			t.Fatalf("Drain = nil; want the post error")
		}
		h.clock.Advance(5 * time.Minute)
		h.retry()
		h.wantAnswers("your message was not delivered; send it again: a &amp; &lt;b&gt;")
	})

	t.Run("AnswerSlackRefusesStillMovesTheCursor", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.say("101.000001", "%lym status")
		h.slack.failPosts(errors.New("slack down"))
		h.mustReadC1()
		h.wantCursorTS("101.000001")
		h.wantAnswers()
	})

	t.Run("AwayChangedByAnotherWriterIsActivity", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		if h.mustDrain() {
			t.Errorf("the first Drain reported activity")
		}
		h.setAway(paymentsOrch, true)
		if !h.mustDrain() {
			t.Errorf("Drain after another writer changed the away file reported no activity")
		}
		if h.mustDrain() {
			t.Errorf("Drain over an unchanged away file reported activity")
		}
	})

	t.Run("StatusWithNoRecordedAppIDSaysItIsUnknown", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		if err := slackengine.WriteCredentials(h.geom.TokenPath, slackengine.Credentials{BotToken: "xoxb-secret", AppToken: "xapp-secret"}); err != nil {
			t.Fatalf("WriteCredentials = %v", err)
		}
		h.say("101.000001", "%lym status")
		h.mustReadC1()
		h.wantAnswers("you are present at " + primeOrch + "; this machine's app id is unknown, run lym slack login")
	})

	t.Run("PeerCommandsPinAndUnpinMachinesAndRefuseWhatTheyCannotDo", func(t *testing.T) {
		t.Parallel()
		neveBot := fakeBot{Name: "lym-neve", UserID: "UNEVE", AppID: "A0NEVE"}
		pinnedNeve := map[string]slackengine.Peer{"neve": {AppID: "A0NEVE", BotUserID: "UNEVE"}}
		tests := []struct {
			name string
			bots []fakeBot
			// pinned are the approvals the record holds before the command.
			pinned map[string]slackengine.Peer
			text   string
			// wantAnswer holds fragments of the one answer posted to the channel.
			wantAnswer []string
			// wantPinned are the approvals the record holds after the command, their times left out.
			wantPinned map[string]slackengine.Peer
		}{
			{"ApproveWithOneBotPinsItAndNamesItsAppID", []fakeBot{neveBot}, nil, "%lym approve neve", []string{"approved neve: app id A0NEVE"}, pinnedNeve},
			{"ApproveWithNoBotListsNothingAndPinsNothing", nil, nil, "%lym approve neve", []string{"found no bot named lym-neve", "type %lym approve neve &lt;app id&gt;"}, nil},
			{
				"ApproveWithTwoBotsListsTheirAppIDsAndPinsNothing",
				[]fakeBot{neveBot, {Name: "lym-neve", UserID: "UTWO", AppID: "A0TWO"}}, nil, "%lym approve neve",
				[]string{"A0NEVE", "A0TWO", "type %lym approve neve &lt;app id&gt;"}, nil,
			},
			{
				"ApproveWithAnAppIDPinsTheBotOfThatAppWhateverItsNameAndKeepsTheIDAsWritten",
				[]fakeBot{{Name: "lym-renamed", UserID: "UREN", AppID: "A0UPPER"}}, nil, "%Lym APPROVE Neve A0UPPER",
				[]string{"approved neve: app id A0UPPER"}, map[string]slackengine.Peer{"neve": {AppID: "A0UPPER", BotUserID: "UREN"}},
			},
			{"ApproveWithAnAppIDNoBotHoldsIsRefusedNamingStatus", []fakeBot{neveBot}, nil, "%lym approve neve A0NONE", []string{"A0NONE", "`%lym status`"}, nil},
			{"RevokeRemovesThePin", nil, pinnedNeve, "%lym revoke neve", []string{"revoked neve"}, nil},
			{"RevokeWithNoPinIsAnsweredAsHavingNone", nil, nil, "%lym revoke osl", []string{"osl has no approval to revoke"}, nil},
			{
				"ApproveNamingThisMachineIsRefusedNamingTheCommandForTheOtherMachine",
				[]fakeBot{{Name: "lym-" + testHubMachine, UserID: "UHOME", AppID: "A0HOME"}}, nil, "%lym approve " + testHubMachine,
				[]string{"%lym approve and %lym revoke name another machine; type %lym approve " + testHubMachine + " in a channel of that other machine"}, nil,
			},
			{
				"ApproveNamingAFormerNameIsRefusedNamingTheCommandForTheOtherMachine",
				nil, nil, "%lym approve old_box",
				[]string{"%lym approve and %lym revoke name another machine; type %lym approve " + testHubMachine + " in a channel of that other machine"}, nil,
			},
			{"ApproveWithAnInvalidNameIsRefusedNamingTheRule", nil, nil, "%lym approve Bad_Name", []string{`the machine name "bad_name" is invalid`}, nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				h.startAt("100.000000")
				h.slack.bots = tt.bots
				approvedAt := h.clock.Now()
				err := slackengine.UpdatePeers(h.geom.PeersPath, func(peers *slackengine.Peers) error {
					for machine, peer := range tt.pinned {
						peer.ApprovedAt = approvedAt
						peers.Machines[machine] = peer
					}
					return nil
				})
				if err != nil {
					t.Fatalf("UpdatePeers = %v", err)
				}
				h.say("101.000001", tt.text)
				h.mustReadC1()
				answers := h.slack.texts()
				if len(answers) != 1 {
					t.Fatalf("answers = %q; want exactly one", answers)
				}
				for _, fragment := range tt.wantAnswer {
					if !strings.Contains(answers[0], fragment) {
						t.Errorf("answer = %q; want it to contain %q", answers[0], fragment)
					}
				}
				peers, err := slackengine.ReadPeers(h.geom.PeersPath)
				if err != nil {
					t.Fatalf("ReadPeers = %v", err)
				}
				for machine, peer := range peers.Machines {
					if _, wasPinned := tt.pinned[machine]; !wasPinned && !peer.ApprovedAt.Equal(approvedAt) {
						t.Errorf("approved_at of %s = %v; want the clock's %v", machine, peer.ApprovedAt, approvedAt)
					}
					peer.ApprovedAt = time.Time{}
					peers.Machines[machine] = peer
				}
				if len(peers.Machines) != 0 || len(tt.wantPinned) != 0 {
					if diff := cmp.Diff(tt.wantPinned, peers.Machines); diff != "" {
						t.Errorf("peers mismatch (-want +got):\n%s", diff)
					}
				}
				h.wantPosts()
				h.wantCursorTS("101.000001")
			})
		}
	})

	t.Run("PeerCommandFromAnyoneButTheOperatorIsNotHandled", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.slack.bots = []fakeBot{{Name: "lym-neve", UserID: "UNEVE", AppID: "A0NEVE"}}
		h.slack.add(testChannel, slackengine.Message{TS: "101.000001", User: "U2", Text: "%lym approve neve"})
		h.mustReadC1()
		h.wantAnswers()
		h.wantPosts()
		if peers, err := slackengine.ReadPeers(h.geom.PeersPath); err != nil || len(peers.Machines) != 0 {
			t.Errorf("ReadPeers = %+v, %v; want no approval", peers, err)
		}
	})

	t.Run("PeerCommandWhoseSlackCallIsRefusedIsHeldThenAnsweredAfterFiveMinutes", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		h.startAt("100.000000")
		h.slack.bots = []fakeBot{{Name: "lym-neve", UserID: "UNEVE", AppID: "A0NEVE"}}
		outage := errors.New("users.list: ratelimited_or_down")
		h.slack.failNext("BotUsersNamed", outage, outage)
		h.say("101.000001", "%lym approve neve")
		if _, err := h.readC1(); err == nil {
			t.Fatalf("Drain = nil; want the users.list refusal")
		}
		h.wantAnswers()
		h.wantCursorTS("100.000000")
		h.clock.Advance(5 * time.Minute)
		h.retry()
		answers := h.slack.texts()
		if len(answers) != 1 || !strings.Contains(answers[0], "the approve command could not be carried out") || !strings.Contains(answers[0], "ratelimited_or_down") {
			t.Errorf("answers = %q; want one that names the approve command and Slack's code", answers)
		}
		h.wantCursorTS("101.000001")
		if peers, err := slackengine.ReadPeers(h.geom.PeersPath); err != nil || len(peers.Machines) != 0 {
			t.Errorf("ReadPeers = %+v, %v; want no approval", peers, err)
		}
	})
}
