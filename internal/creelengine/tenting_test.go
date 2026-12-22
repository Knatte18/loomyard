// tenting_test.go pins how creel treats mail from a sender inside a tent.
// It covers the refusal of a tented sender's mail to a strand, in one hub, across hubs and across machines,
// and the daily byte budget of the tented senders' posts to Slack.

package creelengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tentingFake answers the daemon's tenting seam from fixed values set before use.
// Its identity records bind no pane.
type tentingFake struct {
	dailyBytes int64
	budgetPath string
}

func (f *tentingFake) PlacedPanes() ([]creelengine.PlacedPane, error) { return nil, nil }

func (f *tentingFake) SlackDailyBytes() (int64, error) { return f.dailyBytes, nil }

func (f *tentingFake) SlackBudgetPath() string { return f.budgetPath }

// tented returns sender as the daemon judges a sender inside a tent.
func tented(sender creelengine.Sender) creelengine.Sender {
	sender.Tented = true
	return sender
}

func TestDaemon_UntentedSenderMail(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// pane is the strand reed's state gives the pane the test process sits in, empty for none.
		pane  string
		claim creelengine.Claim
	}{
		{"AnUntentedStrandWithNoIdentityRecordReachesAnUntentedStrand", alpha, strandClaim(alpha)},
		{"AProgramSenderInNoPaneOutsideEveryTentIsDelivered", "", programClaim("ly:LOOM")},
		{"AnUntentedOrchsProgramClaimWithNoIdentityRecordIsDelivered", orch, programClaim("ly:LOOM")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, false)
			var strands []creelengine.Strand
			for _, name := range []string{alpha, beta, orch, orch2} {
				strand := creelfake.LiveStrand(name)
				if name == tt.pane {
					strand.PanePID = os.Getpid()
				}
				strands = append(strands, strand)
			}
			r.del.SetStrands(strands...)
			r.tenting = &tentingFake{}
			daemon := r.start()
			client := r.client(tt.claim, nil, creelfake.NewClock(epoch))
			got := result(t, callAsync(client, creelengine.Request{Verb: creelengine.VerbPost, Receiver: beta, Text: "push the tree"}, 0))
			must(t, daemon.stop())
			store, err := creelengine.OpenStore(r.geom, r.del, r.clock)
			must(t, err)
			t.Cleanup(func() { _ = store.Close() })
			if got.err != nil {
				t.Errorf("post to %s error = %v; want it delivered", beta, got.err)
			}
			posted := 0
			for _, entry := range store.Log(creelengine.LogFilter{To: beta}) {
				if entry.Event == "posted" {
					posted++
				}
			}
			if posted != 1 {
				t.Errorf("posts journaled to %s = %d; want 1", beta, posted)
			}
		})
	}
}

func TestStore_TentedSenderMail(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	carryBeta := "ask it to carry the text to " + beta
	tests := []struct {
		name     string
		sender   creelengine.Sender
		receiver string
		// verb is how the sender reaches the receiver: post, reply, inject, remote-control or forward.
		// A reply answers mail the receiver posted to the sender, and a forward moves mail the sender holds.
		verb string
		// wantErr is part of the refusal, empty when the mail is stored or queued.
		wantErr string
	}{
		{"GuardsTheGoal_AnExternalSenderInATentIsRefusedMailToAStrand", tented(external()), beta, "post", carryBeta},
		{"ATentedStrandReachesAProgramOfTheHub", tented(strand(alpha)), batten, "post", ""},
		{"ATentedStrandsReplyToAStrandIsRefused", tented(strand(alpha)), beta, "reply", carryBeta},
		{"ATentedOrchsInjectIntoAStrandIsRefused", tented(strand(orch)), beta, "inject", "relaunch " + orch + " outside tenter"},
		{"ATentedProcesssTextInjectIntoItsOwnSessionIsRefused", tented(strand(alpha)), alpha, "inject", "ask it to carry the text to " + alpha},
		{"ATentedStrandQueuesRemoteControlIntoItsOwnSession", tented(strand(alpha)), alpha, "remote-control", ""},
		{"ATentedStrandsForwardToAStrandIsRefused", tented(strand(alpha)), beta, "forward", carryBeta},
		{"ATentedStrandsPostToItsHubsOrchIsDelivered", tented(strand(alpha)), orch, "post", ""},
		{"ATentedStrandsReplyToItsHubsOrchIsDelivered", tented(strand(alpha)), orch, "reply", ""},
		{"ATentedStrandsForwardToItsHubsOrchIsDelivered", tented(strand(alpha)), orch2, "forward", ""},
		{"GuardsTheGoal_ATentedOrchsInjectIntoItsHubsOrchIsRefused", tented(strand(orch2)), orch, "inject", "lym creel post " + orch + " \"<text>\""},
		{"ATentedProgramsCommandIntoItsHubsOrchNamesAPostToIt", tented(program(batten)), orch, "remote-control", "lym creel post " + orch + " \"<text>\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			reading, err := e.store.Read(program(batten), "")
			must(t, err)
			reading.Release()
			switch tt.verb {
			case "post":
				_, err = e.store.PostWith(tt.sender, tt.receiver, "push the tree", creelengine.PostOptions{})
			case "reply":
				asked := e.post(t, strand(tt.receiver), tt.sender.Name, "which branch?")
				_, err = e.store.ReplyWith(tt.sender, asked, "main")
			case "inject":
				_, err = e.store.Inject(tt.sender, tt.receiver, "push the tree", 0, false)
			case "remote-control":
				command := creelengine.Command{Name: creelengine.CommandRemoteControl, Argument: "alpha"}
				_, err = e.store.InjectCommand(tt.sender, tt.receiver, command, 0)
			case "forward":
				held := e.post(t, strand(orch), tt.sender.Name, "push the tree")
				err = e.store.Forward(tt.sender, held, tt.receiver)
			}
			refused := tt.wantErr != ""
			if refused {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("mail from %s to %s error = %v; want a refusal containing %q", tt.sender.Name, tt.receiver, err, tt.wantErr)
				}
			} else if err != nil {
				t.Errorf("mail from %s to %s error = %v; want it delivered", tt.sender.Name, tt.receiver, err)
			}
			stored := 0
			for _, entry := range e.store.Log(creelengine.LogFilter{To: tt.receiver}) {
				if entry.Event == "posted" || entry.Event == "forwarded" {
					stored++
				}
			}
			if want := map[bool]int{true: 0, false: 1}[refused]; stored != want {
				t.Errorf("mail journaled to %s = %d; want %d", tt.receiver, stored, want)
			}
		})
	}
}

func TestDaemon_CrossHubTentedMail(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		receiver string
		// wantNotice is part of the notice the sending hub posts back.
		wantNotice string
	}{
		{"MailToAStrandIsRefusedAtTheConfirmAndTheRefusalIsPostedBack", rcvAlpha, "ask it to carry the text to " + rcvAlpha},
		{"GuardsTheGoal_TheRefusalOfMailToAnOrchNamesTheOrchOfTheSendersHub", rcvOrch, "lym creel post " + orch + " \"<text>\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := newHubPair(t)
			p.unpark()
			// The post is journaled before the sending daemon starts, since the test process is in no tent.
			store, err := creelengine.OpenStore(p.sending.geom, p.sending.del, p.sending.clock)
			must(t, err)
			store.SetHubs(p.sending.hubs, "linux")
			_, err = store.PostWith(tented(strand(alpha)), tt.receiver, "push the tree", creelengine.PostOptions{})
			must(t, err)
			must(t, store.Close())
			p.startReceiving()
			p.startSending()
			returned := p.awaitEvents(p.sending, "outbound-returned", 1)
			if returned[0].Reason != "tented-receiver" {
				t.Errorf("the returned message's reason = %q; want tented-receiver", returned[0].Reason)
			}
			var notices []string
			for _, entry := range p.logOf(p.sending, "ly:CREEL") {
				if entry.Event == "posted" && entry.To == alpha {
					notices = append(notices, entry.Subject)
				}
			}
			if len(notices) != 1 || !strings.Contains(notices[0], tt.wantNotice) {
				t.Errorf("notices to %s = %q; want one containing %q", alpha, notices, tt.wantNotice)
			}
			if inbound, dropped := p.count(p.receiving, "inbound"), p.count(p.receiving, "dropped"); inbound != 0 || dropped != 1 {
				t.Errorf("the receiving hub stored %d and dropped %d; want none stored and one drop", inbound, dropped)
			}
		})
	}
}

func TestStore_TentedMachineMail(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	e := newEnv(t).withBridge(creelfake.NewBridge("neve"))
	mail := creelengine.MachineMail{Sender: "osl::zz:orch", Receiver: orch, SendingID: 1, Body: "push the tree", Posted: epoch, Tented: true}
	_, err := e.store.DeliverMachine(program(slack), mail)
	// The sender is its hub's orch, so no other orch of its hub can carry the text.
	if want := "relaunch zz:orch outside tenter"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("DeliverMachine() error = %v; want a refusal containing %q", err, want)
	}
	dropped := 0
	for _, entry := range e.store.Log(creelengine.LogFilter{From: mail.Sender}) {
		if entry.Event == "dropped" {
			dropped++
		}
	}
	if unread := len(e.unreadOf(t, orch)); dropped != 1 || unread != 0 {
		t.Errorf("drops = %d and unread mail of %s = %d; want 1 drop and 0 unread", dropped, orch, unread)
	}
}

func TestStore_TentedSlackBudget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// budgetEnv returns a store whose tented senders may post limit bytes to Slack a day.
	budgetEnv := func(t *testing.T, limit int64) *env {
		t.Helper()
		e := newEnv(t)
		reading, err := e.store.Read(program(slack), "")
		must(t, err)
		reading.Release()
		e.store.SetTenting(&tentingFake{dailyBytes: limit, budgetPath: filepath.Join(t.TempDir(), "budget.json")})
		return e
	}
	postToSlack := func(e *env, sender creelengine.Sender, body string) error {
		_, err := e.store.PostWith(sender, slack, body, creelengine.PostOptions{})
		return err
	}

	t.Run("ATentedSendersPostsAreRefusedOnceTheDaysBytesWouldPassTheBudget", func(t *testing.T) {
		t.Parallel()
		e := budgetEnv(t, 10)
		tentedAlpha := tented(strand(alpha))
		must(t, postToSlack(e, tentedAlpha, "123456"))
		err := postToSlack(e, tentedAlpha, "12345")
		if !errors.Is(err, creelengine.ErrTentedSlackBudget) || errors.Is(err, creelengine.ErrTentedSlackBudgetRepeat) {
			t.Errorf("the post past the budget error = %v; want the day's first budget refusal", err)
		}
		if err == nil || !strings.Contains(err.Error(), "creel.tented_slack_daily_bytes") {
			t.Errorf("the budget refusal %v names no key; want creel.tented_slack_daily_bytes", err)
		}
		// The refused post spent nothing, so a post within what is left goes through.
		must(t, postToSlack(e, tentedAlpha, "1234"))
		if err := postToSlack(e, tentedAlpha, "1"); !errors.Is(err, creelengine.ErrTentedSlackBudgetRepeat) {
			t.Errorf("a later refusal of the day error = %v; want the repeat refusal", err)
		}
		e.clock.Advance(24 * time.Hour)
		must(t, postToSlack(e, tentedAlpha, "1234567890"))
	})

	t.Run("ARefusedSendSpendsNothing", func(t *testing.T) {
		t.Parallel()
		// overTheLineCap is a reply too long for one message line.
		overTheLineCap := strings.Repeat("x", 9000)
		tests := []struct {
			name  string
			limit int64
			// send is refused after, or instead of, being counted.
			send func(t *testing.T, e *env) error
		}{
			{"AReplyToMailTheSenderDoesNotHold", 10, func(t *testing.T, e *env) error {
				asked := e.post(t, program(slack), alpha, "which branch?")
				_, err := e.store.ReplyWith(tented(strand(beta)), asked, "12345678")
				return err
			}},
			{"AnInterruptingPostTheRelayCannotTake", 10, func(_ *testing.T, e *env) error {
				_, err := e.store.PostWith(tented(strand(alpha)), slack, "12345678", creelengine.PostOptions{Interrupt: true})
				return err
			}},
			{"AHoldersReplyOverTheLineCap", int64(len(overTheLineCap)), func(t *testing.T, e *env) error {
				asked := e.post(t, program(slack), alpha, "which branch?")
				_, err := e.store.ReplyWith(tented(strand(alpha)), asked, overTheLineCap)
				return err
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				e := budgetEnv(t, tt.limit)
				if err := tt.send(t, e); err == nil || errors.Is(err, creelengine.ErrTentedSlackBudget) {
					t.Fatalf("the send error = %v; want a refusal other than the budget's", err)
				}
				// These 5 bytes fit each row's limit only while the refused send counts nothing.
				if err := postToSlack(e, tented(strand(alpha)), "12345"); err != nil {
					t.Errorf("a post of 5 bytes after the refused send error = %v; want it posted", err)
				}
			})
		}
	})

	t.Run("OnlyTentedSendersAreCounted", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			sender      creelengine.Sender
			wantCounted bool
		}{
			{"AnUntentedStrandIsNotCounted", strand(alpha), false},
			{"AProgramOutsideEveryTentIsNotCounted", program(batten), false},
			{"GuardsTheGoal_AProgramSignedPostFromATentedPeerIsCounted", tented(program(batten)), true},
			{"GuardsTheGoal_AnExternalPostFromATentedPeerIsCounted", tented(external()), true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				e := budgetEnv(t, 10)
				must(t, postToSlack(e, tt.sender, "12345678"))
				err := postToSlack(e, tented(strand(beta)), "12345")
				if counted := errors.Is(err, creelengine.ErrTentedSlackBudget); counted != tt.wantCounted {
					t.Errorf("a tented post of 5 bytes after %s's 8 error = %v; want a budget refusal: %v", tt.sender.Name, err, tt.wantCounted)
				}
			})
		}
	})
}
