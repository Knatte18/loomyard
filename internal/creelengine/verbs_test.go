// verbs_test.go pins the pool's verbs over the fake delivery seam:
// mail, replies, reads, forwards, the log, injects, interrupts and holds.

package creelengine_test

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	alpha  = "ly:alpha:driver"
	beta   = "ly:beta:driver"
	orch   = "ly:orch"
	orch2  = "ly:orch-2"
	batten = "ly:BATTEN"
	// webster is a second program, one that owns no hold.
	webster = "ly:WEBSTER"
)

var epoch = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// env is a store over a fake delivery with its strands and a fake clock.
type env struct {
	store *creelengine.Store
	del   *creelfake.Delivery
	clock *creelfake.Clock
	geom  creelengine.Geometry
	// scheduler is the scheduler start last launched, nil before one.
	scheduler *creelengine.Scheduler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	geom := creelengine.Geometry{
		HubPath: filepath.Join(root, "hub"), Shortname: "ly", StateDir: filepath.Join(root, "state"),
		JournalDir: filepath.Join(root, "state", "journal"),
	}
	del := creelfake.NewDelivery()
	del.SetStrands(creelfake.LiveStrand(alpha), creelfake.LiveStrand(beta), creelfake.LiveStrand(orch), creelfake.LiveStrand(orch2))
	clock := creelfake.NewClock(epoch)
	store, err := creelengine.OpenStore(geom, del, clock)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &env{store: store, del: del, clock: clock, geom: geom}
}

// zzHub is the path of the other hub the fake Hubs of withHubs knows under the shortname zz.
const zzHub = "/hubs/zz"

// withHubs tells the env's store a fake directory that knows the hub zz, and returns it; the platform is linux.
func (e *env) withHubs() *creelfake.Hubs {
	hubs := creelfake.NewHubs()
	hubs.Add("zz", creelengine.Geometry{HubPath: zzHub, Shortname: "zz"})
	e.store.SetHubs(hubs, "linux")
	return hubs
}

// withBridge tells the env's store the fake bridge to the Slack relay's machine, and returns the env.
func (e *env) withBridge(bridge *creelfake.Bridge) *env {
	e.store.SetMachineBridge(bridge)
	return e
}

func strand(name string) creelengine.Sender { return creelengine.StrandSender(name) }

func program(name string) creelengine.Sender { return creelengine.ProgramSender(name) }

func external() creelengine.Sender {
	sender, err := creelengine.ExternalSender("ly", "pts/4", "claude", "/home/me/Code/x")
	if err != nil {
		panic(err)
	}
	return sender
}

func (e *env) post(t *testing.T, from creelengine.Sender, to, body string) int64 {
	t.Helper()
	id, err := e.store.Post(from, to, body)
	if err != nil {
		t.Fatalf("Post(%s -> %s): %v", from.Name, to, err)
	}
	return id
}

// readBodies reads as the sender, acks, and returns the bodies handed out.
func (e *env) readBodies(t *testing.T, as creelengine.Sender, from string) []string {
	t.Helper()
	reading, err := e.store.Read(as, from)
	if err != nil {
		t.Fatalf("Read(%s): %v", as.Name, err)
	}
	if err := reading.Ack(); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	var bodies []string
	for _, msg := range reading.Messages {
		bodies = append(bodies, msg.Body)
	}
	return bodies
}

func wantErr(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got no error; want one containing %q", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q lacks %q", err, part)
		}
	}
}

func wantBodies(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("bodies = %q; want %q", got, want)
	}
}

func eventsOf(entries []creelengine.LogEntry) []string {
	var events []string
	for _, entry := range entries {
		events = append(events, entry.Event)
	}
	return events
}

func TestStore_Mail(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		run  func(t *testing.T, e *env)
	}{
		{"Post_StoredWithIdAndWakesReceiver", func(t *testing.T, e *env) {
			var woken []string
			e.store.SetWakeHook(func(receiver string) { woken = append(woken, receiver) })
			first := e.post(t, strand(alpha), beta, "hello")
			second := e.post(t, strand(alpha), beta, "again")
			if first <= 0 || second <= first {
				t.Errorf("ids = %d, %d; want increasing positive ids", first, second)
			}
			if !reflect.DeepEqual(woken, []string{beta, beta}) {
				t.Errorf("wake hook saw %v; want beta twice", woken)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""), "hello", "again")
		}},
		{"AJournalFailureAtAReadsAckKeepsTheIdsItLeftUnjournaledReserved", func(t *testing.T, e *env) {
			for _, body := range []string{"one", "two", "three"} {
				e.post(t, strand(alpha), beta, body)
			}
			reading, err := e.store.Read(strand(beta), "")
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if len(reading.Messages) != 3 {
				t.Fatalf("Read handed out %d messages; want 3", len(reading.Messages))
			}
			e.store.FailJournalWrites(1)
			if err := reading.Ack(); err == nil {
				t.Fatal("Ack with the second journal write failing returned nil; want an error")
			}
			e.store.FailJournalWrites(-1)
			if got := eventsOf(e.store.Log(creelengine.LogFilter{To: beta})); !slices.Equal(got, []string{"posted", "posted", "posted", "read"}) {
				t.Errorf("Log(to beta) events = %v; want three posts and the one read of #1", got)
			}
			if again := e.readBodies(t, strand(beta), ""); len(again) != 0 {
				t.Errorf("a read after the failed ack handed out %q; want nothing", again)
			}
		}},
		{"Post_RefusesEmptyAndOversizedBody", func(t *testing.T, e *env) {
			_, err := e.store.Post(strand(alpha), beta, "  ")
			wantErr(t, err, "empty")
			const budget = 8 << 10
			overhead := len(creelengine.MessageLine(creelengine.Message{ID: math.MaxInt64, From: alpha, ExpectReply: true}))
			_, err = e.store.Post(strand(alpha), beta, strings.Repeat("x", budget-overhead+1))
			wantErr(t, err, "write it to a file", "mail the file")
			// A body that fits the plain line but not the marked one is refused, so the size check never depends on the mark.
			plainOverhead := len(creelengine.MessageLine(creelengine.Message{ID: math.MaxInt64, From: alpha}))
			_, err = e.store.Post(strand(alpha), beta, strings.Repeat("x", budget-plainOverhead))
			wantErr(t, err, "write it to a file", "mail the file")
			if got := e.readBodies(t, strand(beta), ""); len(got) != 0 {
				t.Errorf("a refused post stored %q; want nothing", got)
			}
			exact := strings.Repeat("x", budget-overhead)
			if _, err := e.store.Post(strand(alpha), beta, exact); err != nil {
				t.Errorf("a body whose line fits the budget exactly: %v", err)
			}
		}},
		{"Reply_OverTheBudgetIsRefusedAndStoresNothing", func(t *testing.T, e *env) {
			id := e.post(t, strand(alpha), beta, "question")
			e.readBodies(t, strand(beta), "")
			_, err := e.store.Reply(strand(beta), id, strings.Repeat("x", 9<<10))
			wantErr(t, err, "write it to a file", "mail the file")
			if got := e.readBodies(t, strand(alpha), ""); len(got) != 0 {
				t.Errorf("a refused reply stored %q; want nothing", got)
			}
		}},
		{"Post_RefusesUnknownReceiverListingNames", func(t *testing.T, e *env) {
			_, err := e.store.Post(strand(alpha), "ly:nobody:driver", "hi")
			wantErr(t, err, "unknown receiver", alpha, beta, orch)
		}},
		{"Post_ToAnOrchOfTheHubWithNoStrandWaitsForItsStrand", func(t *testing.T, e *env) {
			const (
				absentOrch  = "ly:gone:orch"
				forwardOrch = "ly:fwd:orch"
				line        = "[dobby notice] task: landed as 0123456789ab"
			)
			e.del.SetStrands(creelfake.LiveStrand(alpha), creelfake.LiveStrand(beta))
			e.post(t, program(batten), absentOrch, line)
			e.post(t, program(batten), orch, "prime line")
			forwarded := e.post(t, strand(alpha), beta, "to forward")
			if err := e.store.Forward(strand(beta), forwarded, forwardOrch); err != nil {
				t.Fatalf("Forward(%s -> %s): %v", beta, forwardOrch, err)
			}
			_, err := e.store.Post(strand(alpha), "zz:orch", "another hub's orch")
			wantErr(t, err, "unknown receiver")
			_, err = e.store.Post(strand(alpha), "ly:gone:orch-2", "an orch thread")
			wantErr(t, err, "unknown receiver")
			_, err = e.store.Post(strand(alpha), "ly:gone:orc", "a mistyped slug")
			wantErr(t, err, "unknown receiver")
			e.del.SetStrands(creelfake.LiveStrand(alpha), creelfake.LiveStrand(beta), creelfake.LiveStrand(absentOrch), creelfake.LiveStrand(orch), creelfake.LiveStrand(forwardOrch))
			wantBodies(t, e.readBodies(t, strand(absentOrch), ""), line)
			wantBodies(t, e.readBodies(t, strand(orch), ""), "prime line")
			wantBodies(t, e.readBodies(t, strand(forwardOrch), ""), "to forward")
		}},
		{"PostWith_AnswersWhetherTheReceiverIsLiveAndHowToStartOneThatIsNot", func(t *testing.T, e *env) {
			const (
				dormantBeamOrch = "ly:payments:orch"
				absentBeamOrch  = "ly:gone:orch"
			)
			e.del.SetStrands(creelfake.LiveStrand(alpha), creelfake.DormantStrand(beta), creelfake.DormantStrand(orch), creelfake.DormantStrand(dormantBeamOrch))
			e.withHubs()
			e.post(t, program(batten), alpha, "makes the program known")
			notLive := func(receiver, start string) string {
				return receiver + " is not live, so the message waits in its mail until it runs again; way forward: start it with " + start
			}
			shown := func(live *bool) any {
				if live == nil {
					return nil
				}
				return *live
			}
			tests := []struct {
				receiver    string
				wantLive    *bool
				wantWarning string
			}{
				{alpha, new(true), ""},
				{beta, new(false), notLive(beta, "lym reed resume in /hub/worktree")},
				{orch, new(false), notLive(orch, "lym beam start root")},
				{dormantBeamOrch, new(false), notLive(dormantBeamOrch, "lym beam start payments")},
				{absentBeamOrch, new(false), notLive(absentBeamOrch, "lym beam start gone")},
				{batten, nil, ""},
				{"zz:orch", nil, ""},
			}
			for _, tt := range tests {
				posted, err := e.store.PostWith(strand(alpha), tt.receiver, "hi", creelengine.PostOptions{})
				if err != nil {
					t.Fatalf("PostWith(%s): %v", tt.receiver, err)
				}
				if !reflect.DeepEqual(posted.ReceiverLive, tt.wantLive) || posted.Warning != tt.wantWarning {
					t.Errorf("PostWith(%s) = live %v, warning %q; want live %v, warning %q", tt.receiver, shown(posted.ReceiverLive), posted.Warning, shown(tt.wantLive), tt.wantWarning)
				}
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""), "hi")
		}},
		{"Post_ToAStrandOfAnotherHubIsJournaledOutboundAndWaitsOpen", func(t *testing.T, e *env) {
			e.withHubs()
			id, waiter, err := e.store.PostWait(strand(alpha), "zz:orch", "hello across")
			if err != nil || id <= 0 || waiter == nil {
				t.Fatalf("PostWait to zz:orch = (%d, %v, %v); want an id and a waiter", id, waiter, err)
			}
			entries := e.store.Log(creelengine.LogFilter{ID: id})
			if len(entries) != 1 || entries[0].Event != "outbound" || entries[0].ReceivingHub != zzHub || entries[0].To != "zz:orch" || !entries[0].ExpectReply {
				t.Errorf("log of the post = %+v; want one marked outbound entry for zz:orch with the receiving hub's path", entries)
			}
			if inbox, err := e.store.Inbox(strand(alpha)); err != nil || len(inbox.Senders) != 0 {
				t.Errorf("the sender's inbox = %+v, %v; want nothing, since an outbound message is held by no local strand", inbox, err)
			}
			select {
			case outcome := <-waiter.C:
				t.Errorf("the wait on a pending outbound message ended with %+v; want it open", outcome)
			default:
			}
		}},
		{"Post_ToAnotherHubIsRefusedWithItsWayForwardAndJournalsNothing", func(t *testing.T, e *env) {
			hubs := e.withHubs()
			hubs.Add("shared", creelengine.Geometry{HubPath: "/hubs/s1", Shortname: "shared"})
			hubs.Add("shared", creelengine.Geometry{HubPath: "/hubs/s2", Shortname: "shared"})
			hubs.Add("broken", creelengine.Geometry{HubPath: "/hubs/b", Shortname: "broken"})
			hubs.SetLookupError("broken", errors.New("the machine record is unreadable"))
			longestRepository := strings.Repeat("o", 39) + "/" + strings.Repeat("r", 100)
			stampedOverhead := len(creelengine.MessageLine(creelengine.Message{ID: math.MaxInt64, From: alpha, ExpectReply: true, SendingHub: "hub", SendingRepository: longestRepository}))
			tests := []struct {
				name     string
				sender   creelengine.Sender
				receiver string
				body     string
				want     []string
			}{
				{"AProgramSender", program(batten), "zz:orch", "hi", []string{"only a strand posts to another hub", batten, "way forward"}},
				{"AnExternalSender", external(), "zz:orch", "hi", []string{"only a strand posts to another hub", "way forward"}},
				{"AProgramReceiver", strand(alpha), "zz:BATTEN", "hi", []string{"zz:BATTEN", "zz:orch", "way forward"}},
				{"AnExternalReceiver", strand(alpha), "zz:EXTERNAL", "hi", []string{"zz:EXTERNAL", "zz:orch", "way forward"}},
				{"AnUnknownShortname", strand(alpha), "qq:orch", "hi", []string{"no hub with the shortname", "lym creel inbox"}},
				{"ASharedShortname", strand(alpha), "shared:orch", "hi", []string{"distinct shortnames", "/hubs/s1", "/hubs/s2"}},
				{"AnUnreadableRecord", strand(alpha), "broken:orch", "hi", []string{"the machine record is unreadable"}},
				{"ALineThatFitsLocallyButNotWithTheStamp", strand(alpha), "zz:orch", strings.Repeat("x", (8<<10)-stampedOverhead+1), []string{"write it to a file", "mail the file"}},
				{"AnEmptyBody", strand(alpha), "zz:orch", "  ", []string{"empty"}},
			}
			for _, tt := range tests {
				_, err := e.store.Post(tt.sender, tt.receiver, tt.body)
				if err == nil {
					t.Errorf("%s: Post to %s returned nil; want a refusal", tt.name, tt.receiver)
					continue
				}
				for _, want := range tt.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%s: refusal %q lacks %q", tt.name, err, want)
					}
				}
			}
			if entries := e.store.Log(creelengine.LogFilter{}); len(entries) != 0 {
				t.Errorf("the refused posts journaled %v; want nothing", eventsOf(entries))
			}
			atTheLimit := strings.Repeat("x", (8<<10)-stampedOverhead)
			if _, err := e.store.Post(strand(alpha), "zz:orch", atTheLimit); err != nil {
				t.Errorf("Post of a line at the budget once the longest repository leads the stamp: %v; want it accepted", err)
			}
		}},
		{"Post_AShortJournalWriteLeavesNoPartialLineSoARestartKeepsEveryAcknowledgedPost", func(t *testing.T, e *env) {
			e.post(t, strand(beta), alpha, "before")
			e.store.FailJournalWrites(0)
			if _, err := e.store.Post(strand(beta), alpha, "failed"); err == nil {
				t.Fatal("Post with a short journal write returned nil; want the write error")
			}
			e.store.FailJournalWrites(-1)
			e.post(t, strand(beta), alpha, "after")
			e.post(t, strand(beta), alpha, "last")
			e.reopen(t)
			wantBodies(t, e.readBodies(t, strand(alpha), ""), "before", "after", "last")
		}},
		{"WaitReply_OnAnOutboundMessageResumesForItsSenderAndAnswersReturnedAndStoredReplies", func(t *testing.T, e *env) {
			const sender = `"from":"` + alpha + `","to":"zz:orch","receiving_hub":"/hubs/zz","kind":"mail","body":"hi","expect_reply":true`
			e.writeJournal(t, "2026-10-01",
				`{"event":"outbound","at":"2026-10-01T11:00:00Z","id":5,`+sender+`}`,
				`{"event":"outbound","at":"2026-10-01T11:00:00Z","id":7,`+sender+`}`,
				`{"event":"outbound-returned","at":"2026-10-01T11:01:00Z","id":7,"reason":"the hub is gone"}`,
				`{"event":"outbound","at":"2026-10-01T11:00:00Z","id":8,`+sender+`}`,
				`{"event":"inbound","at":"2026-10-01T11:02:00Z","id":9,"from":"zz:orch","to":"`+alpha+`","kind":"reply","reply_to":8,"body":"the answer","sending_hub":"/hubs/zz","sending_id":4,"delivered_to":"`+alpha+`"}`)
			e.reopen(t)
			outcomeOf := func(id int64) (creelengine.Outcome, bool) {
				t.Helper()
				waiter, err := e.store.WaitReply(strand(alpha), id)
				if err != nil {
					t.Fatalf("WaitReply(#%d) by its sender = %v; want a waiter", id, err)
				}
				defer waiter.Cancel()
				select {
				case outcome := <-waiter.C:
					return outcome, true
				default:
					return creelengine.Outcome{}, false
				}
			}
			if outcome, answered := outcomeOf(5); answered {
				t.Errorf("a wait on the pending #5 answered %+v; want it open", outcome)
			}
			if outcome, answered := outcomeOf(7); !answered || outcome.Kind != creelengine.OutcomeReturned || outcome.Message.ID != 7 {
				t.Errorf("a wait on the returned #7 = (%+v, %v); want OutcomeReturned carrying #7 at once", outcome, answered)
			}
			if outcome, answered := outcomeOf(8); !answered || outcome.Kind != creelengine.OutcomeReply || outcome.Message.Body != "the answer" {
				t.Errorf("a wait on #8 with a stored reply = (%+v, %v); want OutcomeReply carrying the reply at once", outcome, answered)
			}
			_, err := e.store.WaitReply(strand(beta), 5)
			wantErr(t, err, "not one you posted")
		}},
		{"Post_ToAnOrchOfAnotherMachineIsJournaledMachineOutboundAndWaitsOpen", func(t *testing.T, e *env) {
			e.withBridge(creelfake.NewBridge("neve"))
			id, waiter, err := e.store.PostWait(strand(orch), "osl::zz:orch", "hello across")
			if err != nil || id <= 0 || waiter == nil {
				t.Fatalf("PostWait to osl::zz:orch = (%d, %v, %v); want an id and a waiter", id, waiter, err)
			}
			entries := e.store.Log(creelengine.LogFilter{ID: id})
			if len(entries) != 1 || entries[0].Event != "machine-outbound" || entries[0].ReceivingMachine != "osl" || entries[0].To != "osl::zz:orch" || !entries[0].ExpectReply {
				t.Errorf("log of the post = %+v; want one marked machine-outbound entry for osl::zz:orch with the receiving machine", entries)
			}
			if inbox, err := e.store.Inbox(strand(orch)); err != nil || len(inbox.Senders) != 0 {
				t.Errorf("the sender's inbox = %+v, %v; want nothing, since a machine-outbound message is held by no local strand", inbox, err)
			}
			again, err := e.store.WaitReply(strand(orch), id)
			if err != nil {
				t.Fatalf("WaitReply on the machine-outbound message by its poster: %v", err)
			}
			for _, w := range []*creelengine.Waiter{waiter, again} {
				select {
				case outcome := <-w.C:
					t.Errorf("a wait on a pending machine-outbound message ended with %+v; want it open", outcome)
				default:
				}
			}
			_, err = e.store.WaitReply(strand(beta), id)
			wantErr(t, err, "not one you posted")
		}},
		{"Post_ToAnotherMachineIsRefusedWithItsWayForwardAndJournalsNothing", func(t *testing.T, e *env) {
			const (
				address = "osl::zz:orch"
				budget  = 8 << 10
			)
			_, err := e.store.Post(strand(orch), address, "hi")
			wantErr(t, err, "started without the machine bridge", address, "way forward")
			widest := len(creelengine.MessageLine(creelengine.Message{
				ID: math.MaxInt64, From: agentname.FormatMachineAddress(strings.Repeat("m", 63), orch), ExpectReply: true,
			})) + len(" "+creelengine.StampMachineUntrusted) + creelengine.MachineEnvelopeWidth(orch, "zz:orch", "")
			tests := []struct {
				name     string
				sender   creelengine.Sender
				receiver string
				body     string
				refuse   map[string]error
				namesErr error
				want     []string
			}{
				{name: "ANamesError", sender: strand(orch), receiver: address, body: "hi", namesErr: errors.New("the machine file is unreadable"), want: []string{"the machine file is unreadable"}},
				{name: "ThisMachinesCurrentName", sender: strand(orch), receiver: "neve::zz:orch", body: "hi", want: []string{"names this machine (neve)", "way forward"}},
				{name: "AFormerNameThatFailsTheNameRule", sender: strand(orch), receiver: "Old_Box::zz:orch", body: "hi", want: []string{"names this machine (Old_Box)", "way forward"}},
				{name: "ABadMachinePart", sender: strand(orch), receiver: "Bad_Name::zz:orch", body: "hi", want: []string{"is invalid", "way forward"}},
				{name: "ANamePartThatDoesNotParse", sender: strand(orch), receiver: "osl::zz", body: "hi", want: []string{"is invalid", "way forward: name a strand of that machine"}},
				{name: "AProgramSender", sender: program(batten), receiver: address, body: "hi", want: []string{"only an orch strand posts to another machine", batten, "way forward"}},
				{name: "AnExternalSender", sender: external(), receiver: address, body: "hi", want: []string{"only an orch strand posts to another machine", "way forward"}},
				{name: "ANonOrchStrandSender", sender: strand(alpha), receiver: address, body: "hi", want: []string{"only an orch strand posts to another machine", alpha, "way forward"}},
				{name: "ANonOrchReceiver", sender: strand(orch), receiver: "osl::zz:driver", body: "hi", want: []string{"only an orch of another machine", "osl::<shortname>:orch"}},
				{name: "ASendReadyRefusal", sender: strand(orch), receiver: address, body: "hi", refuse: map[string]error{orch: errors.New("the slack button is off; way forward: turn it on")}, want: []string{"the slack button is off; way forward: turn it on"}},
				{name: "ALineThatFitsLocallyButNotWithTheEnvelopeAndStamp", sender: strand(orch), receiver: address, body: strings.Repeat("x", budget-widest+1), want: []string{"with the bridge envelope and stamp", "shorten the message or split it"}},
				{name: "AnEmptyBody", sender: strand(orch), receiver: address, body: "  ", want: []string{"empty"}},
			}
			for _, tt := range tests {
				bridge := creelfake.NewBridge("neve", "Old_Box")
				bridge.FailNames(tt.namesErr)
				for who, refusal := range tt.refuse {
					bridge.Refuse(who, refusal)
				}
				e.withBridge(bridge)
				_, err := e.store.Post(tt.sender, tt.receiver, tt.body)
				if err == nil {
					t.Errorf("%s: Post to %s returned nil; want a refusal", tt.name, tt.receiver)
					continue
				}
				for _, want := range tt.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%s: refusal %q lacks %q", tt.name, err, want)
					}
				}
			}
			if entries := e.store.Log(creelengine.LogFilter{}); len(entries) != 0 {
				t.Errorf("the refused posts journaled %v; want nothing", eventsOf(entries))
			}
			e.withBridge(creelfake.NewBridge("neve"))
			if _, err := e.store.Post(strand(orch), address, strings.Repeat("x", budget-widest)); err != nil {
				t.Errorf("Post of a line at the budget once the envelope and stamp are counted: %v; want it accepted", err)
			}
		}},
		{"AMachineOutboundMessageIsNeverDeliveredToAHubAndStaysPendingWithinItsHour", func(t *testing.T, e *env) {
			hubs := e.withHubs()
			e.withBridge(creelfake.NewBridge("neve"))
			before := e.post(t, strand(orch), "osl::zz:orch", "posted before the start")
			e.start(t)
			after := e.post(t, strand(orch), "osl::zz:orch", "posted after the start")
			e.clock.Advance(30 * time.Minute)
			if spawns := hubs.Spawns(zzHub); spawns != 0 {
				t.Errorf("the hub %s was started %d times; want none for machine mail", zzHub, spawns)
			}
			for _, id := range []int64{before, after} {
				if got := eventsOf(e.store.Log(creelengine.LogFilter{ID: id})); !slices.Equal(got, []string{"machine-outbound"}) {
					t.Errorf("events of #%d = %v; want only machine-outbound, with no remote-delivered or outbound-returned", id, got)
				}
			}
		}},
		{"Forward_ToAnotherMachineIsRefusedNamingPost", func(t *testing.T, e *env) {
			id := e.post(t, strand(alpha), beta, "to forward")
			err := e.store.Forward(strand(beta), id, "osl::zz:orch")
			wantErr(t, err, "another machine", "lym creel post osl::zz:orch")
		}},
		{"Post_RefusesExternalReceiver", func(t *testing.T, e *env) {
			_, err := e.store.Post(strand(alpha), "ly:EXTERNAL", "hi")
			wantErr(t, err, "--wait-reply", "--reply")
		}},
		{"Post_FailsNamingUnreadableStrands", func(t *testing.T, e *env) {
			e.del.SetStrandsError(errors.New("reed state of /hub/x is unreadable"))
			_, err := e.store.Post(strand(alpha), beta, "hi")
			wantErr(t, err, "reed state of /hub/x is unreadable")
			if strings.Contains(err.Error(), "unknown receiver") {
				t.Errorf("error %q reports an unknown receiver instead of the unreadable state", err)
			}
		}},
		{"Post_ProgramMailboxKnownAfterFirstPost", func(t *testing.T, e *env) {
			_, err := e.store.Post(strand(alpha), batten, "early")
			wantErr(t, err, "unknown receiver")
			e.post(t, program(batten), alpha, "from the program")
			e.post(t, strand(alpha), batten, "reply by mail")
			wantBodies(t, e.readBodies(t, program(batten), ""), "reply by mail")
		}},
		{"Read_ProgramMailboxKnownAfterFirstRead", func(t *testing.T, e *env) {
			wantBodies(t, e.readBodies(t, program(batten), ""))
			e.post(t, strand(alpha), batten, "now known")
			wantBodies(t, e.readBodies(t, program(batten), ""), "now known")
		}},
		{"Read_SetsAndInbox", func(t *testing.T, e *env) {
			e.post(t, program(batten), beta, "b1")
			e.post(t, strand(alpha), beta, "a1")
			e.post(t, program(batten), beta, "b2")
			e.post(t, strand(alpha), beta, "a2")
			e.post(t, strand(alpha), beta, "a3")
			inbox, err := e.store.Inbox(strand(beta))
			if err != nil {
				t.Fatalf("Inbox: %v", err)
			}
			wantInbox := []creelengine.InboxEntry{{From: batten, Unread: 2}, {From: alpha, Unread: 3}}
			if !reflect.DeepEqual(inbox.Senders, wantInbox) {
				t.Errorf("Inbox = %+v; want senders %v", inbox, wantInbox)
			}
			wantBodies(t, e.readBodies(t, strand(beta), batten), "b1", "b2")
			inbox, err = e.store.Inbox(strand(beta))
			wantInbox = []creelengine.InboxEntry{{From: alpha, Unread: 3}}
			if err != nil || !reflect.DeepEqual(inbox.Senders, wantInbox) {
				t.Errorf("Inbox after the first read = %+v, %v; want senders %v", inbox, err, wantInbox)
			}
			e.post(t, program(batten), beta, "b3")
			wantBodies(t, e.readBodies(t, strand(beta), ""), "a1", "a2", "a3", "b3")
			wantBodies(t, e.readBodies(t, strand(beta), ""))
			inbox, err = e.store.Inbox(strand(beta))
			if err != nil || len(inbox.Senders) != 0 {
				t.Errorf("Inbox after reading everything = %+v, %v; want an empty set", inbox, err)
			}
		}},
		{"Inbox_OrchCallerSeesPlainCounts", func(t *testing.T, e *env) {
			for _, name := range []string{orch, orch2} {
				e.post(t, strand(alpha), name, "one")
				inbox, err := e.store.Inbox(strand(name))
				if want := []creelengine.InboxEntry{{From: alpha, Unread: 1}}; err != nil || !reflect.DeepEqual(inbox, creelengine.InboxResult{Senders: want}) {
					t.Errorf("Inbox(%s) = %+v, %v; want only the senders %v", name, inbox, err, want)
				}
			}
		}},
		{"Read_ReservesUntilAckedOrReleased", func(t *testing.T, e *env) {
			e.post(t, strand(alpha), beta, "one")
			first, err := e.store.Read(strand(beta), "")
			if err != nil || len(first.Messages) != 1 {
				t.Fatalf("first Read = %+v, %v; want one message", first, err)
			}
			second, err := e.store.Read(strand(beta), "")
			if err != nil || len(second.Messages) != 0 {
				t.Errorf("a read while the first is un-acked = %+v, %v; want none", second, err)
			}
			first.Release()
			again, err := e.store.Read(strand(beta), "")
			if err != nil || len(again.Messages) != 1 {
				t.Fatalf("Read after Release = %+v, %v; want the message back", again, err)
			}
			if err := again.Ack(); err != nil {
				t.Fatalf("Ack: %v", err)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""))
		}},
		{"Read_RefusesExternalCaller", func(t *testing.T, e *env) {
			_, err := e.store.Read(external(), "")
			wantErr(t, err, "--wait-reply")
			_, err = e.store.Inbox(external())
			wantErr(t, err, "--wait-reply")
		}},
		{"Forward_ChangesHolderAndPath", func(t *testing.T, e *env) {
			id := e.post(t, strand(alpha), beta, "route me")
			if err := e.store.Forward(strand(beta), id, orch); err != nil {
				t.Fatalf("Forward: %v", err)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""))
			reading, err := e.store.Read(strand(orch), "")
			if err != nil || len(reading.Messages) != 1 {
				t.Fatalf("Read as the new holder = %+v, %v; want the message", reading, err)
			}
			msg := reading.Messages[0]
			if msg.From != alpha || msg.Holder != orch || !reflect.DeepEqual(msg.Path, []string{beta}) {
				t.Errorf("forwarded message = from %q holder %q path %v; want from %q holder %q path [%s]", msg.From, msg.Holder, msg.Path, alpha, orch, beta)
			}
		}},
		{"Forward_RefusesWhatItShould", func(t *testing.T, e *env) {
			id := e.post(t, strand(alpha), beta, "mine")
			wantErr(t, e.store.Forward(strand(alpha), id, orch), "do not hold")
			wantErr(t, e.store.Forward(strand(beta), id, beta), "yourself")
			wantErr(t, e.store.Forward(strand(beta), id, "ly:EXTERNAL"), "--wait-reply")
			wantErr(t, e.store.Forward(strand(beta), id, "ly:nobody:driver"), "unknown receiver")
			wantErr(t, e.store.Forward(strand(beta), 999, orch), "no longer")
			e.readBodies(t, strand(beta), "")
			wantErr(t, e.store.Forward(strand(beta), id, orch), "already read")
		}},
		{"Reply_ToAStrandIsMail", func(t *testing.T, e *env) {
			id := e.post(t, strand(alpha), beta, "question")
			e.readBodies(t, strand(beta), "")
			replyID, err := e.store.Reply(strand(beta), id, "answer")
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			reading, err := e.store.Read(strand(alpha), "")
			if err != nil || len(reading.Messages) != 1 {
				t.Fatalf("Read as the original sender = %+v, %v; want the reply", reading, err)
			}
			msg := reading.Messages[0]
			if msg.ID != replyID || msg.Body != "answer" || msg.From != beta || msg.ReplyTo != id {
				t.Errorf("reply = %+v; want #%d \"answer\" from %s answering #%d", msg, replyID, beta, id)
			}
		}},
		{"Reply_RefusesUnknownIdAndNonHolder", func(t *testing.T, e *env) {
			id := e.post(t, strand(alpha), beta, "question")
			_, err := e.store.Reply(strand(beta), 999, "answer")
			wantErr(t, err, "no longer")
			_, err = e.store.Reply(strand(orch), id, "answer")
			wantErr(t, err, "neither hold nor have read")
		}},
		{"Reply_ToExternalGoesToTheRegisteredWaiter", func(t *testing.T, e *env) {
			id, waiter, err := e.store.PostWait(external(), alpha, "question")
			if err != nil {
				t.Fatalf("PostWait: %v", err)
			}
			// A reply to EXTERNAL is never claimed, so it keeps the 64 KiB cap and passes the 8 KiB line budget.
			answer := strings.Repeat("a", 9<<10)
			replyID, err := e.store.Reply(strand(alpha), id, answer)
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			select {
			case outcome := <-waiter.C:
				if outcome.Kind != creelengine.OutcomeReply || outcome.Message.Body != answer || outcome.Message.ID != replyID {
					t.Errorf("outcome = %+v; want the reply #%d handed over", outcome, replyID)
				}
			default:
				t.Fatal("the waiting post was not answered")
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{ID: replyID})); !slices.Equal(got, []string{"posted", "delivered"}) {
				t.Errorf("events of the reply = %v; want posted, delivered", got)
			}
		}},
		{"Reply_ToExternalWithNoWaiterIsUndelivered", func(t *testing.T, e *env) {
			id := e.post(t, external(), alpha, "question")
			replyID, err := e.store.Reply(strand(alpha), id, "answer")
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{ID: replyID})); !slices.Equal(got, []string{"posted", "undelivered"}) {
				t.Errorf("events of the reply = %v; want posted, undelivered", got)
			}
		}},
		{"Reply_ToOrchJournalsPostedOnly", func(t *testing.T, e *env) {
			id := e.post(t, strand(orch), beta, "question")
			replyID, err := e.store.Reply(strand(beta), id, "answer")
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{ID: replyID})); !slices.Equal(got, []string{"posted"}) {
				t.Errorf("events of the reply = %v; want posted only", got)
			}
		}},
		{"Post_ToOrchJournalsPostedOnly", func(t *testing.T, e *env) {
			for _, name := range []string{orch, orch2} {
				id := e.post(t, strand(alpha), name, "for the orch")
				if got := eventsOf(e.store.Log(creelengine.LogFilter{ID: id})); !slices.Equal(got, []string{"posted"}) {
					t.Errorf("events of the post to %s = %v; want posted only", name, got)
				}
			}
		}},
		{"PostInterrupt_StopsARunningTurnThenStoresTheMessage", func(t *testing.T, e *env) {
			e.del.SetStrands(creelfake.HookStrand(alpha), creelfake.HookStrand(beta))
			id, interrupted, _, err := e.store.PostInterrupt(program(batten), beta, "stop, scope changed", false)
			if err != nil || !interrupted || id == 0 {
				t.Fatalf("PostInterrupt = %d, %v, %v; want the turn stopped and the message stored", id, interrupted, err)
			}
			if !slices.Equal(e.del.Interrupts(), []string{beta}) {
				t.Errorf("interrupts = %v; want one key into %s", e.del.Interrupts(), beta)
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{To: beta})); !slices.Equal(got, []string{"interrupted", "posted"}) {
				t.Errorf("events = %v; want one interrupted record and the post", got)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""), "stop, scope changed")
		}},
		{"PostInterrupt_WithNoRunningTurnStoresTheMessageUninterrupted", func(t *testing.T, e *env) {
			e.del.SetStrands(creelfake.HookStrand(beta))
			e.del.SetInterruptError(creelengine.ErrNoRunningTurn)
			id, interrupted, _, err := e.store.PostInterrupt(program(batten), beta, "idle already", false)
			if err != nil || interrupted || id == 0 {
				t.Fatalf("PostInterrupt = %d, %v, %v; want the message stored and nothing interrupted", id, interrupted, err)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""), "idle already")
		}},
		{"PostInterrupt_RefusalsSendNoKeyAndStoreNothing", func(t *testing.T, e *env) {
			overhead := len(creelengine.MessageLine(creelengine.Message{ID: math.MaxInt64, From: batten}))
			refusals := []struct {
				name     string
				sender   creelengine.Sender
				receiver string
				body     string
				setup    func()
				want     []string
			}{
				{"EmptyBody", program(batten), beta, "  ", nil, []string{"empty"}},
				{"LineOverTheBudget", program(batten), beta, strings.Repeat("x", 8<<10-overhead+1), nil, []string{"write it to a file", "mail the file"}},
				{"UnknownReceiver", program(batten), "ly:nobody:driver", "hi", nil, []string{"unknown strand", beta}},
				{"ReceiverWithoutTheHookMark", program(batten), alpha, "hi", nil, []string{alpha, "runs no creel hook delivery", "inject --interrupt " + alpha, "post without --interrupt"}},
				{"OtherStrandsPane", strand(alpha), beta, "hi", nil, []string{"may not interrupt another strand's pane", "lym creel post"}},
				{"AnotherSendersHold", external(), beta, "hi", func() {
					if _, err := e.store.Hold(program(batten), beta, 30*time.Minute); err != nil {
						t.Fatalf("Hold: %v", err)
					}
				}, []string{batten, "nothing was interrupted or posted", "post without --interrupt", "after the hold ends"}},
				{"PauseLiftedBeforeTheKey", program(batten), beta, "hi", func() {
					e.del.SetPaused(beta, true)
					e.del.SetClaimLive(beta, func() (bool, error) { return false, nil })
				}, []string{"was lifted before the interrupt", "nothing was interrupted or posted", "lym creel post --interrupt " + beta}},
				{"UnreadablePauseRecord", program(batten), beta, "hi", func() {
					e.del.SetClaimLive(beta, nil)
					e.del.SetPaused(beta, false)
					e.del.SetPausedError(errors.New("pause record is torn"))
				}, []string{"could not read the pause record for " + beta, "pause record is torn", "nothing was interrupted or posted", "post without --interrupt", "once the pause record reads"}},
			}
			e.del.SetStrands(creelfake.LiveStrand(alpha), creelfake.HookStrand(beta))
			for _, tt := range refusals {
				if tt.setup != nil {
					tt.setup()
				}
				_, interrupted, _, err := e.store.PostInterrupt(tt.sender, tt.receiver, tt.body, false)
				if interrupted {
					t.Errorf("%s: reported the turn interrupted", tt.name)
				}
				wantErr(t, err, tt.want...)
			}
			e.del.SetPausedError(nil)
			if keys := e.del.Interrupts(); len(keys) != 0 {
				t.Errorf("refusals sent keys into %v; want none", keys)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""))
		}},
		{"PostInterrupt_ADeliveryFailureOfTheKeyStoresNothing", func(t *testing.T, e *env) {
			e.del.SetStrands(creelfake.HookStrand(beta))
			boom := errors.New("pane gone")
			e.del.SetInterruptError(boom)
			_, interrupted, _, err := e.store.PostInterrupt(program(batten), beta, "hi", false)
			if !errors.Is(err, boom) || interrupted || strings.Contains(err.Error(), "was interrupted") {
				t.Errorf("PostInterrupt = %v, %v; want the delivery's error as the interrupt words it", interrupted, err)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""))
		}},
		{"PostInterrupt_AJournalThatFailsAfterTheKeyAnswersTheTurnWasInterrupted", func(t *testing.T, e *env) {
			e.del.SetStrands(creelfake.HookStrand(beta))
			e.del.SetInterruptFunc(func(string) error {
				// The interrupted record rolls to the next day's file, which a directory in its place cannot open for writing.
				e.clock.Advance(13 * time.Hour)
				if err := os.Mkdir(filepath.Join(e.geom.JournalDir, "2026-10-02.jsonl"), 0o755); err != nil {
					t.Errorf("Mkdir: %v", err)
				}
				return nil
			})
			_, interrupted, _, err := e.store.PostInterrupt(program(batten), beta, "hi", false)
			if !interrupted {
				t.Errorf("interrupted = false; want true, since the key was sent")
			}
			wantErr(t, err, "the turn of "+beta+" was interrupted", "the post was not stored", "post again without --interrupt")
		}},
		{"PostInterrupt_AStoreThatFailsAfterTheKeyAnswersTheTurnWasInterrupted", func(t *testing.T, e *env) {
			e.del.SetStrands(creelfake.HookStrand(beta))
			e.del.SetInterruptFunc(func(string) error {
				e.del.SetStrandsError(errors.New("reed state is unreadable"))
				return nil
			})
			_, interrupted, _, err := e.store.PostInterrupt(program(batten), beta, "hi", false)
			if !interrupted {
				t.Errorf("interrupted = false; want true, since the key was sent")
			}
			wantErr(t, err, "the turn of "+beta+" was interrupted", "the post was not stored", "reed state is unreadable", "post again without --interrupt")
			e.del.SetStrandsError(nil)
			wantBodies(t, e.readBodies(t, strand(beta), ""))
		}},
		{"PostWith_MarksTheMessageAndItsLogEntryWhenAReplyIsExpected", func(t *testing.T, e *env) {
			tests := []struct {
				name string
				opts creelengine.PostOptions
				want bool
			}{
				{"ExpectReply", creelengine.PostOptions{ExpectReply: true}, true},
				{"WaitImpliesTheMark", creelengine.PostOptions{Wait: true}, true},
				{"PlainPostCarriesNone", creelengine.PostOptions{}, false},
			}
			for _, tt := range tests {
				posted, err := e.store.PostWith(strand(alpha), beta, tt.name, tt.opts)
				if err != nil {
					t.Fatalf("%s: PostWith: %v", tt.name, err)
				}
				if (posted.Waiter != nil) != tt.opts.Wait {
					t.Errorf("%s: waiter = %v; want one exactly when Wait is set", tt.name, posted.Waiter)
				}
				if entries := e.store.Log(creelengine.LogFilter{ID: posted.ID}); len(entries) != 1 || entries[0].ExpectReply != tt.want {
					t.Errorf("%s: posted log entry = %+v; want ExpectReply %v", tt.name, entries, tt.want)
				}
			}
			reading, err := e.store.Read(strand(beta), "")
			if err != nil || len(reading.Messages) != 3 {
				t.Fatalf("Read = %+v, %v; want the three messages", reading, err)
			}
			for i, tt := range tests {
				if got := reading.Messages[i].ExpectReply; got != tt.want {
					t.Errorf("%s: handed-out message ExpectReply = %v; want %v", tt.name, got, tt.want)
				}
			}
		}},
		{"Reply_LogEntryCarriesTheIdItAnswers", func(t *testing.T, e *env) {
			posted, err := e.store.PostWith(strand(alpha), beta, "question", creelengine.PostOptions{ExpectReply: true})
			if err != nil {
				t.Fatalf("PostWith: %v", err)
			}
			id := posted.ID
			e.readBodies(t, strand(beta), "")
			replyID, err := e.store.Reply(strand(beta), id, "answer")
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			entries := e.store.Log(creelengine.LogFilter{ID: replyID})
			if len(entries) != 1 || entries[0].ReplyTo != id || entries[0].ExpectReply {
				t.Errorf("reply log entry = %+v; want ReplyTo %d and no mark", entries, id)
			}
		}},
		{"PostWait_AStrandsWaitEndsWithTheReplyWhichStillReachesItAsMail", func(t *testing.T, e *env) {
			id, waiter, err := e.store.PostWait(strand(alpha), beta, "question")
			if err != nil {
				t.Fatalf("PostWait: %v", err)
			}
			e.readBodies(t, strand(beta), "")
			replyID, err := e.store.Reply(strand(beta), id, "answer")
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			select {
			case outcome := <-waiter.C:
				if outcome.Kind != creelengine.OutcomeReply || outcome.Message.ID != replyID || outcome.Message.Body != "answer" {
					t.Errorf("outcome = %+v; want the reply #%d", outcome, replyID)
				}
			default:
				t.Fatal("the waiting post was not answered by the reply")
			}
			wantBodies(t, e.readBodies(t, strand(alpha), ""), "answer")
		}},
		{"WaitReply_AReplyThatLandedWhileNoWaitWasRegisteredIsHandedOverWithoutADeliveredRecord", func(t *testing.T, e *env) {
			id, waiter, err := e.store.PostWait(strand(alpha), beta, "question")
			if err != nil {
				t.Fatalf("PostWait: %v", err)
			}
			waiter.Cancel()
			e.readBodies(t, strand(beta), "")
			replyID, err := e.store.Reply(strand(beta), id, "answer")
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			again, err := e.store.WaitReply(strand(alpha), id)
			if err != nil {
				t.Fatalf("WaitReply: %v", err)
			}
			select {
			case outcome := <-again.C:
				if outcome.Kind != creelengine.OutcomeReply || outcome.Message.ID != replyID {
					t.Errorf("outcome = %+v; want the reply #%d", outcome, replyID)
				}
			default:
				t.Fatal("the reconnecting wait was not answered by the standing reply")
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{ID: replyID})); !slices.Equal(got, []string{"posted"}) {
				t.Errorf("events of the reply = %v; want posted only", got)
			}
		}},
		{"Reply_ToAMessageFromAnotherHubIsJournaledOutboundPostsNothingLocallyAndAlsoWorksForTheStrandItWasForwardedTo", func(t *testing.T, e *env) {
			e.withJournal(t, inboundLine(1, "zz:orch", alpha, "question", `,"expect_reply":true`))
			first, err := e.store.Reply(strand(alpha), 1, "answer")
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			if err := e.store.Forward(strand(alpha), 1, beta); err != nil {
				t.Fatalf("Forward: %v", err)
			}
			second, err := e.store.Reply(strand(beta), 1, "answer again")
			if err != nil {
				t.Fatalf("Reply by the strand it was forwarded to: %v", err)
			}
			for _, id := range []int64{first, second} {
				entries := e.store.Log(creelengine.LogFilter{ID: id})
				if len(entries) != 1 || entries[0].Event != "outbound" || entries[0].To != "zz:orch" || entries[0].ReceivingHub != "/hubs/xx" || entries[0].ReplyTo != 101 || entries[0].Answers != 1 {
					t.Errorf("log of reply #%d = %+v; want one outbound entry to zz:orch through /hubs/xx answering sending id 101 and local id 1", id, entries)
				}
			}
			for _, from := range []string{alpha, beta} {
				if got := eventsOf(e.store.Log(creelengine.LogFilter{From: from})); !slices.Equal(got, []string{"outbound"}) {
					t.Errorf("events from %s = %v; want its one outbound reply and no local post", from, got)
				}
			}
			// The asked strand's reply names no delivered-to strand, so a hub that does not know the field confirms it.
			for _, mail := range []creelengine.HubMail{
				{SendingID: first, Sender: alpha, Receiver: "zz:orch", ReplyTo: 101, Posted: epoch, BodyHash: hashOf("answer")},
				{SendingID: second, Sender: beta, Receiver: "zz:orch", ReplyTo: 101, DeliveredTo: alpha, Posted: epoch, BodyHash: hashOf("answer again")},
			} {
				if !e.store.Confirm(mail) {
					t.Errorf("Confirm(%+v) = false; want true", mail)
				}
			}
		}},
		{"Reply_ToAMessageFromAnotherHubIsRefusedWhenItsStampedLineWouldPassTheBudget", func(t *testing.T, e *env) {
			e.withJournal(t, inboundLine(1, "zz:orch", alpha, "question", `,"expect_reply":true`))
			const budget = 8 << 10
			// The body fits the plain marked line a local reply would take, but not the line with the stamp.
			overhead := len(creelengine.MessageLine(creelengine.Message{ID: math.MaxInt64, From: alpha, ExpectReply: true}))
			before := len(e.store.Log(creelengine.LogFilter{}))
			_, err := e.store.Reply(strand(alpha), 1, strings.Repeat("x", budget-overhead))
			wantErr(t, err, "write it to a file", "mail the file")
			if got := len(e.store.Log(creelengine.LogFilter{})); got != before {
				t.Errorf("journal entries after the refused reply = %d; want %d", got, before)
			}
		}},
		{"Forward_OfAMessageFromAnotherHubToAProgramOrAnotherHubIsRefusedNamingANewPostAndToALocalStrandWorks", func(t *testing.T, e *env) {
			e.withJournal(t, inboundLine(1, "zz:orch", alpha, "question", ""))
			before := len(e.store.Log(creelengine.LogFilter{}))
			for _, receiver := range []string{batten, "zz:orch"} {
				wantErr(t, e.store.Forward(strand(alpha), 1, receiver),
					"message #1 came from another hub", "forwarded only to a strand of this hub", `way forward: post it anew with lym creel post `+receiver+` "<text>"`)
			}
			if got := len(e.store.Log(creelengine.LogFilter{})); got != before {
				t.Errorf("journal entries after the refused forwards = %d; want %d", got, before)
			}
			if err := e.store.Forward(strand(alpha), 1, beta); err != nil {
				t.Fatalf("Forward to a strand of this hub: %v", err)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""), "question")
		}},
		{"Log_FiltersAndNeverShowsABody", func(t *testing.T, e *env) {
			first := e.post(t, strand(alpha), beta, "subject line\nsecret body")
			e.clock.Advance(time.Hour)
			cut := e.clock.Now()
			second := e.post(t, strand(beta), alpha, "later")
			third := e.post(t, program(batten), beta, "from the program")
			ids := func(entries []creelengine.LogEntry) []int64 {
				var got []int64
				for _, entry := range entries {
					got = append(got, entry.ID)
				}
				return got
			}
			filters := []struct {
				name   string
				filter creelengine.LogFilter
				want   []int64
			}{
				{"id", creelengine.LogFilter{ID: second}, []int64{second}},
				{"from", creelengine.LogFilter{From: alpha}, []int64{first}},
				{"to", creelengine.LogFilter{To: beta}, []int64{first, third}},
				{"since", creelengine.LogFilter{Since: cut}, []int64{second, third}},
				{"all", creelengine.LogFilter{}, []int64{first, second, third}},
			}
			for _, tt := range filters {
				if got := ids(e.store.Log(tt.filter)); !slices.Equal(got, tt.want) {
					t.Errorf("Log by %s = ids %v; want %v", tt.name, got, tt.want)
				}
			}
			entries := e.store.Log(creelengine.LogFilter{ID: first})
			if entries[0].Subject != "subject line" || strings.Contains(fmt.Sprintf("%+v", entries), "secret") {
				t.Errorf("log line = %+v; want the subject and no body", entries[0])
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, newEnv(t))
		})
	}
}

func TestStore_InjectAndHold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		run  func(t *testing.T, e *env)
	}{
		{"Inject_PrivilegedIntoAnotherStrandIsQueued", func(t *testing.T, e *env) {
			for _, sender := range []creelengine.Sender{program(batten), external(), strand(orch)} {
				result, err := e.store.Inject(sender, alpha, "/clear", 0, false)
				if err != nil || result.ID == 0 || result.Interrupted {
					t.Errorf("Inject by %s = %+v, %v; want a queued inject", sender.Name, result, err)
				}
			}
			if queued := e.store.Queued(alpha); len(queued) != 3 || queued[0].Text != "/clear" {
				t.Errorf("Queued = %+v; want three injects of /clear", queued)
			}
			if sends := e.del.Sends(); len(sends) != 0 {
				t.Errorf("Inject typed %v; the store only queues", sends)
			}
		}},
		{"AnotherHubsNameIsRefusedByEveryVerbThatStaysInsideOneHub", func(t *testing.T, e *env) {
			for _, other := range []struct{ name, kind string }{{"zz:orch", "another hub"}, {"osl::zz:orch", "another machine"}} {
				_, injectErr := e.store.Inject(program(batten), other.name, "/clear", 0, false)
				_, interruptErr := e.store.Interrupt(program(batten), other.name)
				_, holdErr := e.store.Hold(program(batten), other.name, time.Minute)
				_, releaseErr := e.store.Release(program(batten), other.name)
				_, _, _, postInterruptErr := e.store.PostInterrupt(strand(alpha), other.name, "stop", false)
				for name, err := range map[string]error{"inject": injectErr, "interrupt": interruptErr, "hold": holdErr, "release": releaseErr, "post --interrupt": postInterruptErr} {
					wantErr(t, err, other.name, other.kind, name, "lym creel post "+other.name)
				}
				if entries := e.store.Log(creelengine.LogFilter{}); len(entries) != 0 || len(e.store.Queued(other.name)) != 0 || len(e.del.Interrupts()) != 0 {
					t.Errorf("the refusals of %s left the log %v, the queue %v and the interrupts %v; want nothing", other.name, eventsOf(entries), e.store.Queued(other.name), e.del.Interrupts())
				}
			}
		}},
		{"Inject_NonPrivilegedNeedsPost", func(t *testing.T, e *env) {
			_, err := e.store.Inject(strand(beta), alpha, "/clear", 0, false)
			wantErr(t, err, "lym creel post")
			_, err = e.store.Interrupt(strand(beta), alpha)
			wantErr(t, err, "lym creel post")
			_, err = e.store.Hold(strand(beta), alpha, time.Minute)
			wantErr(t, err, "lym creel post")
			if queued := e.store.Queued(alpha); len(queued) != 0 || len(e.del.Interrupts()) != 0 {
				t.Errorf("a refusal left queued %v and interrupts %v", queued, e.del.Interrupts())
			}
		}},
		{"Inject_SelfInjectPasses", func(t *testing.T, e *env) {
			for _, name := range []string{beta, orch, orch2} {
				if _, err := e.store.Inject(strand(name), name, "/compact", 0, false); err != nil {
					t.Errorf("self-inject by %s: %v", name, err)
				}
			}
		}},
		{"Inject_AndInterruptIntoOrchSucceed", func(t *testing.T, e *env) {
			for _, name := range []string{orch, orch2} {
				for _, sender := range []creelengine.Sender{program(batten), external(), strand(orch2)} {
					if sender.Name == name {
						continue
					}
					if _, err := e.store.Inject(sender, name, "/clear", 0, false); err != nil {
						t.Errorf("Inject by %s into %s: %v", sender.Name, name, err)
					}
					if _, err := e.store.Interrupt(sender, name); err != nil {
						t.Errorf("Interrupt by %s into %s: %v", sender.Name, name, err)
					}
				}
			}
			if interrupts := e.del.Interrupts(); len(interrupts) == 0 {
				t.Errorf("no interrupt reached the orch strands")
			}
		}},
		{"Inject_RefusesControlCharactersAndBadTTL", func(t *testing.T, e *env) {
			_, err := e.store.Inject(program(batten), alpha, "two\nlines", 0, false)
			wantErr(t, err, "single line")
			_, err = e.store.Inject(program(batten), alpha, "tab\there", 0, false)
			wantErr(t, err, "single line")
			for _, blank := range []string{"", "   "} {
				_, err = e.store.Inject(program(batten), alpha, blank, 0, false)
				wantErr(t, err, "inject text is empty")
			}
			_, err = e.store.Inject(program(batten), alpha, "/clear", time.Hour+time.Second, false)
			wantErr(t, err, "at most")
			if _, err := e.store.Inject(program(batten), alpha, "/clear", time.Hour, false); err != nil {
				t.Errorf("a TTL of exactly 1 hour: %v", err)
			}
			if _, err := e.store.Inject(program(batten), alpha, "/clear", 0, false); err != nil {
				t.Fatalf("Inject with no TTL: %v", err)
			}
			queued := e.store.Queued(alpha)
			if len(queued) != 2 || queued[0].TTL != time.Hour || queued[1].TTL != 10*time.Minute {
				t.Errorf("queued TTLs = %+v; want 1 hour then the 10-minute default", queued)
			}
		}},
		{"Interrupt_UnderAPauseClaimsThenInterrupts", func(t *testing.T, e *env) {
			e.del.SetPaused(alpha, true)
			sent, err := e.store.Interrupt(program(batten), alpha)
			if err != nil || !sent || !slices.Equal(e.del.Claims(), []string{alpha}) || !slices.Equal(e.del.Interrupts(), []string{alpha}) {
				t.Fatalf("Interrupt under a pause = %v, %v with claims %v and interrupts %v; want one claim and one interrupt", sent, err, e.del.Claims(), e.del.Interrupts())
			}
			result, err := e.store.Inject(program(batten), alpha, "/clear", 0, true)
			if err != nil || !result.Interrupted || len(e.del.Claims()) != 2 || len(e.del.Interrupts()) != 2 {
				t.Fatalf("Inject --interrupt under a pause = %+v, %v with claims %v and interrupts %v; want it claimed, interrupted and queued", result, err, e.del.Claims(), e.del.Interrupts())
			}
			if queued := e.store.Queued(alpha); len(queued) != 1 || queued[0].Text != "/clear" {
				t.Errorf("Queued = %+v; want the inject queued for the worker to hold until the resume", queued)
			}
			e.del.SetClaimLive(alpha, func() (bool, error) { return false, nil })
			_, err = e.store.Interrupt(program(batten), alpha)
			wantErr(t, err, "was lifted before the interrupt", "way forward", `"lym creel interrupt `+alpha+`"`)
			e.del.SetClaimLive(alpha, func() (bool, error) { return false, errors.New("live read broke") })
			_, err = e.store.Interrupt(program(batten), alpha)
			wantErr(t, err, "could not read the pause record for "+alpha, "so nothing was interrupted", "live read broke")
			if len(e.del.Interrupts()) != 2 {
				t.Errorf("interrupts = %v; a claim whose entry is gone or unreadable must send no key", e.del.Interrupts())
			}
			e.del.SetClaimLive(alpha, nil)
			claimed := len(e.del.Claims())
			e.del.SetInterruptError(creelengine.ErrNoRunningTurn)
			sent, err = e.store.Interrupt(program(batten), alpha)
			if err != nil || sent || len(e.del.Claims()) != claimed+1 {
				t.Errorf("Interrupt with no running turn under a pause = %v, %v with claims %v; want nothing sent and the strand claimed", sent, err, e.del.Claims())
			}
		}},
		{"Interrupt_AnUnreadablePauseRecordOrAHoldRefusesWithNothingClaimed", func(t *testing.T, e *env) {
			e.del.SetPausedError(errors.New("pause record is corrupt"))
			_, err := e.store.Interrupt(program(batten), alpha)
			wantErr(t, err, "could not read the pause record for "+alpha, "pause record is corrupt")
			_, err = e.store.Inject(program(batten), alpha, "/clear", 0, true)
			wantErr(t, err, "pause record is corrupt")
			e.del.SetPausedError(nil)
			e.del.SetPaused(alpha, true)
			if _, err := e.store.Hold(program(batten), alpha, 30*time.Minute); err != nil {
				t.Fatalf("Hold: %v", err)
			}
			_, err = e.store.Interrupt(external(), alpha)
			wantErr(t, err, batten)
			_, err = e.store.Interrupt(strand(beta), alpha)
			wantErr(t, err, "lym creel post")
			if queued := e.store.Queued(alpha); len(queued) != 0 || len(e.del.Claims()) != 0 || len(e.del.Interrupts()) != 0 || len(e.del.Sends()) != 0 {
				t.Errorf("refusals left queued %v, claims %v, interrupts %v, sends %v", queued, e.del.Claims(), e.del.Interrupts(), e.del.Sends())
			}
		}},
		{"Interrupt_UnderAHoldOnlyTheOwnerPasses", func(t *testing.T, e *env) {
			held, err := e.store.Hold(program(batten), alpha, 30*time.Minute)
			if err != nil {
				t.Fatalf("Hold: %v", err)
			}
			expiry := held.Expires.UTC().Format(time.RFC3339)
			_, err = e.store.Interrupt(external(), alpha)
			wantErr(t, err, batten, expiry)
			_, err = e.store.Inject(external(), alpha, "/clear", 0, true)
			wantErr(t, err, batten, expiry)
			if queued := e.store.Queued(alpha); len(queued) != 0 || len(e.del.Interrupts()) != 0 {
				t.Errorf("refusals left queued %v and interrupts %v", queued, e.del.Interrupts())
			}
			sent, err := e.store.Interrupt(program(batten), alpha)
			if err != nil || !sent || !slices.Equal(e.del.Interrupts(), []string{alpha}) {
				t.Errorf("owner's Interrupt = %v, %v with interrupts %v; want sent", sent, err, e.del.Interrupts())
			}
		}},
		{"Interrupt_NoRunningTurnSendsNothing", func(t *testing.T, e *env) {
			e.del.SetInterruptError(creelengine.ErrNoRunningTurn)
			sent, err := e.store.Interrupt(program(batten), alpha)
			if err != nil || sent {
				t.Errorf("Interrupt with no running turn = %v, %v; want nothing sent and no error", sent, err)
			}
			result, err := e.store.Inject(program(batten), alpha, "/clear", 0, true)
			if err != nil || result.Interrupted {
				t.Fatalf("Inject --interrupt with no running turn = %+v, %v; want queued and nothing interrupted", result, err)
			}
			if queued := e.store.Queued(alpha); len(queued) != 1 || !queued[0].Head {
				t.Errorf("Queued = %+v; want the text at the head", queued)
			}
		}},
		{"Inject_InterruptQueuesAtTheHeadAndFailsOnOtherErrors", func(t *testing.T, e *env) {
			if _, err := e.store.Inject(program(batten), alpha, "first", 0, false); err != nil {
				t.Fatalf("Inject: %v", err)
			}
			result, err := e.store.Inject(program(batten), alpha, "urgent", 0, true)
			if err != nil || !result.Interrupted {
				t.Fatalf("Inject --interrupt = %+v, %v; want the running turn interrupted", result, err)
			}
			if queued := e.store.Queued(alpha); len(queued) != 2 || queued[0].Text != "urgent" || queued[1].Text != "first" {
				t.Errorf("Queued = %+v; want urgent ahead of first", queued)
			}
			boom := errors.New("pane gone")
			e.del.SetInterruptError(boom)
			if _, err := e.store.Inject(program(batten), alpha, "never queued", 0, true); !errors.Is(err, boom) {
				t.Errorf("Inject --interrupt on a failing interrupt = %v; want %v", err, boom)
			}
			if queued := e.store.Queued(alpha); len(queued) != 2 {
				t.Errorf("Queued = %+v; the failed inject must queue nothing", queued)
			}
			e.del.SetInterruptError(fmt.Errorf("clear: %w", creelengine.ErrClearFailed))
			sent, err := e.store.Interrupt(program(batten), alpha)
			if err != nil || !sent {
				t.Errorf("Interrupt whose clear failed = %v, %v; want sent with no error", sent, err)
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{To: alpha})); !slices.Contains(got, "interrupted") {
				t.Errorf("events = %v; want an interrupted record for the sent key", got)
			}
			result, err = e.store.Inject(program(batten), alpha, "after a failed clear", 0, true)
			if err != nil || !result.Interrupted {
				t.Errorf("Inject --interrupt whose clear failed = %+v, %v; want interrupted", result, err)
			}
			if queued := e.store.Queued(alpha); len(queued) != 3 || queued[0].Text != "after a failed clear" {
				t.Errorf("Queued = %+v; want the inject queued at the head", queued)
			}
		}},
		{"Hold_RefusesWhatItShould", func(t *testing.T, e *env) {
			_, err := e.store.Hold(program(batten), alpha, time.Hour+time.Second)
			wantErr(t, err, "at most")
			held, err := e.store.Hold(program(batten), alpha, time.Hour)
			if err != nil || held.Renewed {
				t.Fatalf("Hold = %+v, %v; want a new hold", held, err)
			}
			_, err = e.store.Hold(external(), alpha, time.Minute)
			wantErr(t, err, batten, held.Expires.UTC().Format(time.RFC3339))
			_, err = e.store.Release(external(), alpha)
			wantErr(t, err, batten, held.Expires.UTC().Format(time.RFC3339))
		}},
		{"Hold_OwnerRenewsReleasesAndRetakesAfterExpiry", func(t *testing.T, e *env) {
			first, err := e.store.Hold(program(batten), alpha, 10*time.Minute)
			if err != nil {
				t.Fatalf("Hold: %v", err)
			}
			e.clock.Advance(time.Minute)
			renewed, err := e.store.Hold(program(batten), alpha, 10*time.Minute)
			if err != nil || !renewed.Renewed || !renewed.Expires.After(first.Expires) {
				t.Errorf("renewing Hold = %+v, %v; want a renewal ending after %v", renewed, err, first.Expires)
			}
			if err := e.store.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			reopened, err := creelengine.OpenStore(e.geom, e.del, e.clock)
			if err != nil {
				t.Fatalf("OpenStore: %v", err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			_, err = reopened.Hold(program(webster), alpha, time.Minute)
			wantErr(t, err, batten, renewed.Expires.UTC().Format(time.RFC3339))
			released, err := reopened.Release(program(batten), alpha)
			if err != nil || !released {
				t.Errorf("owner's Release = %v, %v; want released", released, err)
			}
			if got := eventsOf(reopened.Log(creelengine.LogFilter{To: alpha})); !slices.Equal(got, []string{"held", "released"}) {
				t.Errorf("events = %v; want held, released", got)
			}
			if _, err := reopened.Hold(program(batten), alpha, time.Minute); err != nil {
				t.Fatalf("Hold after release: %v", err)
			}
			e.clock.Advance(2 * time.Minute)
			again, err := reopened.Hold(program(batten), alpha, time.Minute)
			if err != nil || again.Renewed {
				t.Errorf("Hold after the earlier one expired = %+v, %v; want a fresh hold, not a renewal", again, err)
			}
			if got := eventsOf(reopened.Log(creelengine.LogFilter{To: alpha})); !slices.Equal(got, []string{"held", "released", "held", "held"}) {
				t.Errorf("events = %v; want held, released, held, held", got)
			}
		}},
		{"Release_WithNoHoldChangesNothing", func(t *testing.T, e *env) {
			released, err := e.store.Release(program(batten), alpha)
			if err != nil || released {
				t.Errorf("Release with no hold = %v, %v; want nothing held", released, err)
			}
			if entries := e.store.Log(creelengine.LogFilter{}); len(entries) != 0 {
				t.Errorf("Release with no hold journaled %v", entries)
			}
		}},
		{"Release_OfAnUnknownNameIsRefusedNamingTheStrandsThatExist", func(t *testing.T, e *env) {
			_, err := e.store.Release(program(batten), "ly:ghost:driver")
			wantErr(t, err, "unknown strand", alpha, beta)
			if entries := e.store.Log(creelengine.LogFilter{}); len(entries) != 0 {
				t.Errorf("a refused Release journaled %v", entries)
			}
		}},
		{"Release_EndsTheOwnersHoldOnAStrandThatIsGone", func(t *testing.T, e *env) {
			if _, err := e.store.Hold(program(batten), alpha, time.Hour); err != nil {
				t.Fatalf("Hold: %v", err)
			}
			e.del.SetStrands(creelfake.LiveStrand(beta), creelfake.LiveStrand(orch), creelfake.LiveStrand(orch2))
			released, err := e.store.Release(program(batten), alpha)
			if err != nil || !released {
				t.Errorf("Release on a removed strand = %v, %v; want the hold released", released, err)
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{To: alpha})); !slices.Equal(got, []string{"held", "released"}) {
				t.Errorf("events = %v; want held, released", got)
			}
		}},
		{"Release_WithNoHoldAndAnUnreadableStrandListingReturnsTheReadError", func(t *testing.T, e *env) {
			e.del.SetStrandsError(errors.New("reed state is corrupt"))
			released, err := e.store.Release(program(batten), alpha)
			wantErr(t, err, "could not read the hub's strands", "reed state is corrupt")
			if released {
				t.Errorf("Release = true with the strand listing unreadable; want false")
			}
			if entries := e.store.Log(creelengine.LogFilter{}); len(entries) != 0 {
				t.Errorf("a failed Release journaled %v", entries)
			}
		}},
		{"Hold_OnOrchIsAProgramsAlone", func(t *testing.T, e *env) {
			for _, name := range []string{orch, orch2} {
				for _, sender := range []creelengine.Sender{external(), strand(orch), strand(orch2)} {
					_, err := e.store.Hold(sender, name, time.Minute)
					want := fmt.Sprintf("creel: only a program may hold an orch strand, and %s is not one; send %s mail with `lym creel post`, or cycle the orch with `lym orch distill` or `lym orch refresh`", sender.Name, name)
					if err == nil || err.Error() != want {
						t.Errorf("Hold by %s on %s = %v; want the refusal %q", sender.Name, name, err, want)
					}
				}
				if got := eventsOf(e.store.Log(creelengine.LogFilter{To: name})); len(got) != 0 {
					t.Errorf("refused holds on %s journaled %v", name, got)
				}
				if _, err := e.store.Hold(program(batten), name, time.Minute); err != nil {
					t.Errorf("Hold on %s: %v", name, err)
				}
				if released, err := e.store.Release(program(batten), name); err != nil || !released {
					t.Errorf("Release on %s = %v, %v; want released", name, released, err)
				}
				if got := eventsOf(e.store.Log(creelengine.LogFilter{To: name})); !slices.Equal(got, []string{"held", "released"}) {
					t.Errorf("events for %s = %v; want held, released", name, got)
				}
			}
		}},
		{"InjectCommand_AProgramsIsQueuedInOrderBehindATextInject", func(t *testing.T, e *env) {
			if _, err := e.store.Inject(program(batten), orch, "first", 0, false); err != nil {
				t.Fatalf("Inject: %v", err)
			}
			result, err := e.store.InjectCommand(program(batten), orch, creelengine.Command{Name: creelengine.CommandCompact, Argument: "keep the plan"}, 0)
			if err != nil || result.ID == 0 {
				t.Fatalf("InjectCommand = %+v, %v; want a queued inject", result, err)
			}
			queued := e.store.Queued(orch)
			if len(queued) != 2 || queued[0].Text != "first" || !queued[0].Command.IsZero() ||
				queued[1].Command != (creelengine.Command{Name: creelengine.CommandCompact, Argument: "keep the plan"}) {
				t.Errorf("Queued = %+v; want the text inject, then the compact command", queued)
			}
			if commands := e.del.Commands(); len(commands) != 0 {
				t.Errorf("InjectCommand ran %v; the store only queues", commands)
			}
		}},
		{"InjectCommand_RefusesWhatIsNotAProgramToAnOrchStrandNorRemoteControl", func(t *testing.T, e *env) {
			clearCommand := creelengine.Command{Name: creelengine.CommandClear}
			remoteControl := creelengine.Command{Name: creelengine.CommandRemoteControl, Argument: "neve::ly:alpha:driver"}
			for _, tt := range []struct {
				sender   creelengine.Sender
				receiver string
				command  creelengine.Command
				want     string
			}{
				{program(batten), alpha, clearCommand, "orch strand only"},
				{external(), orch, clearCommand, "only a program"},
				{strand(alpha), orch, clearCommand, "only a program"},
				{strand(orch2), orch, clearCommand, "only a program"},
				{strand(alpha), alpha, clearCommand, "only a program"},
				{strand(beta), alpha, remoteControl, "only a program"},
				{external(), alpha, remoteControl, "only a program"},
			} {
				_, err := e.store.InjectCommand(tt.sender, tt.receiver, tt.command, 0)
				wantErr(t, err, tt.want)
			}
			for _, receiver := range []string{orch, alpha} {
				if queued := e.store.Queued(receiver); len(queued) != 0 {
					t.Errorf("a refused command inject left %v queued for %s", queued, receiver)
				}
			}
		}},
		{"InjectCommand_RemoteControlGoesToAnyStrandFromAProgramAndToItsOwnSessionFromAStrand", func(t *testing.T, e *env) {
			remoteControl := creelengine.Command{Name: creelengine.CommandRemoteControl, Argument: "neve::ly:alpha:driver"}
			for _, sender := range []creelengine.Sender{program(batten), strand(alpha)} {
				if result, err := e.store.InjectCommand(sender, alpha, remoteControl, 0); err != nil || result.ID == 0 {
					t.Errorf("InjectCommand from %s = %+v, %v; want a queued inject", sender.Name, result, err)
				}
			}
			queued := e.store.Queued(alpha)
			if len(queued) != 2 || queued[0].Command != remoteControl || queued[1].Command != remoteControl {
				t.Fatalf("Queued = %+v; want both remote-control commands", queued)
			}
			if got := e.store.PendingCommand(alpha, creelengine.CommandRemoteControl); got != queued[0].ID {
				t.Errorf("PendingCommand(%s, remote-control) = %d; want the oldest queued, %d", alpha, got, queued[0].ID)
			}
			if got := e.store.PendingCommand(alpha, creelengine.CommandClear); got != 0 {
				t.Errorf("PendingCommand(%s, clear) = %d; want 0", alpha, got)
			}
		}},
		{"InjectCommand_RefusesAnInvalidCommand", func(t *testing.T, e *env) {
			for _, tt := range []struct {
				command creelengine.Command
				want    string
			}{
				{creelengine.Command{Name: "reboot"}, "unknown command"},
				{creelengine.Command{Name: creelengine.CommandCompact}, "compact"},
				{creelengine.Command{Name: creelengine.CommandCompact, Argument: "two\nlines"}, "compact"},
				{creelengine.Command{Name: creelengine.CommandLoadSkills}, "needs an argument"},
				{creelengine.Command{Name: creelengine.CommandClear, Argument: "x"}, "takes no argument"},
				{creelengine.Command{Name: creelengine.CommandReloadPlugins, Argument: "x"}, "takes no argument"},
				{creelengine.Command{Name: creelengine.CommandRemoteControl}, "remote-control"},
				{creelengine.Command{Name: creelengine.CommandRemoteControl, Argument: "neve::ly:orch\nx"}, "remote-control"},
			} {
				_, err := e.store.InjectCommand(program(batten), orch, tt.command, 0)
				wantErr(t, err, tt.want)
			}
			if queued := e.store.Queued(orch); len(queued) != 0 {
				t.Errorf("a refused command inject left %v queued", queued)
			}
		}},
		{"InjectCommand_AnotherOwnersHoldKeepsItQueued", func(t *testing.T, e *env) {
			if _, err := e.store.Hold(program(batten), orch, time.Minute); err != nil {
				t.Fatalf("Hold: %v", err)
			}
			if _, err := e.store.InjectCommand(program("ly:TENDER"), orch, creelengine.Command{Name: creelengine.CommandClear}, 0); err != nil {
				t.Fatalf("InjectCommand: %v", err)
			}
			if queued := e.store.Queued(orch); len(queued) != 1 {
				t.Errorf("Queued = %+v; want the command inject kept queued under another owner's hold", queued)
			}
		}},
		{"Withdraw_RemovesTheCallersQueuedInjectsAndUnreadMailAndNoOneElses", func(t *testing.T, e *env) {
			const tender = "ly:TENDER"
			e.post(t, program(batten), orch, "read already")
			wantBodies(t, e.readBodies(t, strand(orch), ""), "read already")
			firstInject, err := e.store.Inject(program(batten), orch, "first", 0, false)
			if err != nil {
				t.Fatalf("Inject: %v", err)
			}
			othersInject, err := e.store.Inject(program(tender), orch, "other's", 0, false)
			if err != nil {
				t.Fatalf("Inject: %v", err)
			}
			waitedInject, injectWaiter, err := e.store.InjectWait(program(batten), orch, "waited", 0, false)
			if err != nil {
				t.Fatalf("InjectWait: %v", err)
			}
			secondMail := e.post(t, program(batten), orch, "second\nmore")
			thirdMail, mailWaiter, err := e.store.PostWait(program(batten), orch, "third")
			if err != nil {
				t.Fatalf("PostWait: %v", err)
			}
			e.post(t, program(tender), orch, "other's mail")

			got, err := e.store.Withdraw(program(batten), orch)
			if err != nil {
				t.Fatalf("Withdraw: %v", err)
			}
			want := creelengine.WithdrawResult{
				Injects:  []int64{firstInject.ID, waitedInject.ID},
				Messages: []creelengine.WithdrawnMessage{{ID: secondMail, Subject: "second"}, {ID: thirdMail, Subject: "third"}},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Withdraw = %+v; want %+v", got, want)
			}
			if queued := e.store.Queued(orch); len(queued) != 1 || queued[0].ID != othersInject.ID {
				t.Errorf("Queued = %+v; want only the other program's inject", queued)
			}
			wantBodies(t, e.readBodies(t, strand(orch), ""), "other's mail")
			for name, waiter := range map[string]*creelengine.Waiter{"inject": injectWaiter, "message": mailWaiter} {
				wantKind := creelengine.OutcomeExpired
				if name == "message" {
					wantKind = creelengine.OutcomeReturned
				}
				select {
				case outcome := <-waiter.C:
					if outcome.Kind != wantKind {
						t.Errorf("the waiter on the withdrawn %s was answered %q; want %q", name, outcome.Kind, wantKind)
					}
				default:
					t.Errorf("the waiter on the withdrawn %s was not answered", name)
				}
			}
			withdrawn := map[string][]int64{}
			for _, entry := range e.store.Log(creelengine.LogFilter{}) {
				if entry.Reason == creelengine.WithdrawnReason {
					withdrawn[entry.Event] = append(withdrawn[entry.Event], entry.ID)
				}
			}
			wantJournal := map[string][]int64{"expired": want.Injects, "undelivered": {secondMail, thirdMail}}
			if !reflect.DeepEqual(withdrawn, wantJournal) {
				t.Errorf("records with reason %q = %v; want %v", creelengine.WithdrawnReason, withdrawn, wantJournal)
			}
		}},
		{"Withdraw_OnANameCreelNoLongerListsWithNothingQueuedAnswersEmpty", func(t *testing.T, e *env) {
			got, err := e.store.Withdraw(program(batten), "ly:ghost:driver")
			if err != nil || len(got.Injects) != 0 || len(got.Messages) != 0 {
				t.Errorf("Withdraw = %+v, %v; want an empty result", got, err)
			}
			if entries := e.store.Log(creelengine.LogFilter{}); len(entries) != 0 {
				t.Errorf("an empty Withdraw journaled %v", entries)
			}
		}},
		{"Withdraw_IsRefusedForAnythingButAProgram", func(t *testing.T, e *env) {
			if _, err := e.store.Inject(program(batten), orch, "stay", 0, false); err != nil {
				t.Fatalf("Inject: %v", err)
			}
			for _, sender := range []creelengine.Sender{strand(orch2), external()} {
				_, err := e.store.Withdraw(sender, orch)
				wantErr(t, err, "only a program")
			}
			if queued := e.store.Queued(orch); len(queued) != 1 {
				t.Errorf("a refused Withdraw left %v queued; want the inject kept", queued)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, newEnv(t))
		})
	}
}

// postTagged posts as from with the tags, optionally waiting on the reply, and returns the id and the waiter.
func (e *env) postTagged(t *testing.T, from creelengine.Sender, to, body string, tags creelengine.PostTags, wait bool) (int64, *creelengine.Waiter) {
	t.Helper()
	posted, err := e.store.PostWith(from, to, body, creelengine.PostOptions{Wait: wait, Tags: tags})
	if err != nil {
		t.Fatalf("PostWith(%s -> %s): %v", from.Name, to, err)
	}
	return posted.ID, posted.Waiter
}

// undeliveredReason returns the reason of the undelivered record of message id, and whether it has one.
func (e *env) undeliveredReason(id int64) (string, bool) {
	for _, entry := range e.store.Log(creelengine.LogFilter{ID: id}) {
		if entry.Event == "undelivered" {
			return entry.Reason, true
		}
	}
	return "", false
}

// waiterOutcome returns the outcome standing in the waiter, and whether it has been answered.
func waiterOutcome(waiter *creelengine.Waiter) (creelengine.Outcome, bool) {
	select {
	case outcome := <-waiter.C:
		return outcome, true
	default:
		return creelengine.Outcome{}, false
	}
}

func TestStore_SupersedeReturnsTheSendersUnreadMailUnderTheSameTopic(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		priorSender  creelengine.Sender
		priorTo      string
		priorTopic   string
		priorRead    bool
		newTopic     string
		wantReturned bool
	}{
		{"SameSenderReceiverAndTopic", strand(alpha), beta, "tidy", false, "tidy", true},
		{"EmptyTopicSupersedesNothing", strand(alpha), beta, "tidy", false, "", false},
		{"OtherTopic", strand(alpha), beta, "tidy", false, "sweep", false},
		{"OtherSender", strand(orch), beta, "tidy", false, "tidy", false},
		{"OtherReceiver", strand(alpha), orch, "tidy", false, "tidy", false},
		{"AMessageAlreadyRead", strand(alpha), beta, "tidy", true, "tidy", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			prior, waiter := e.postTagged(t, tt.priorSender, tt.priorTo, "old", creelengine.PostTags{Topic: tt.priorTopic}, true)
			if tt.priorRead {
				wantBodies(t, e.readBodies(t, strand(tt.priorTo), ""), "old")
			}
			fresh, _ := e.postTagged(t, strand(alpha), beta, "new", creelengine.PostTags{Topic: tt.newTopic}, false)

			reason, returned := e.undeliveredReason(prior)
			if returned != tt.wantReturned || (returned && reason != creelengine.SupersededReason) {
				t.Errorf("undelivered record of the earlier post = %q, %v; want returned %v with reason %q", reason, returned, tt.wantReturned, creelengine.SupersededReason)
			}
			outcome, answered := waiterOutcome(waiter)
			if answered != tt.wantReturned || (answered && (outcome.Kind != creelengine.OutcomeReturned || outcome.Message.ID != prior)) {
				t.Errorf("wait on the earlier post = %+v, answered %v; want OutcomeReturned for #%d exactly when superseded (%v)", outcome, answered, prior, tt.wantReturned)
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{ID: fresh})); !slices.Equal(got, []string{"posted"}) {
				t.Errorf("events of the new post = %v; want posted only", got)
			}
			if tt.wantReturned {
				wantBodies(t, e.readBodies(t, strand(beta), ""), "new")
			}
		})
	}
}

func TestStore_DropRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const run = "pay"
	tests := []struct {
		name string
		run  func(t *testing.T, e *env)
	}{
		{"ReturnsTheRunsUnreadMailFromEverySenderAndHolderInIdOrderAndLeavesTheRest", func(t *testing.T, e *env) {
			tagged := creelengine.PostTags{Run: run}
			readTagged, _ := e.postTagged(t, strand(alpha), beta, "already read", tagged, false)
			wantBodies(t, e.readBodies(t, strand(beta), ""), "already read")
			first, firstWaiter := e.postTagged(t, strand(alpha), beta, "first\nmore", tagged, true)
			second, _ := e.postTagged(t, program(batten), orch, "second", creelengine.PostTags{Topic: "tidy", Run: run}, false)
			e.post(t, strand(alpha), beta, "untagged")
			e.postTagged(t, strand(alpha), beta, "other run", creelengine.PostTags{Run: "ship"}, false)
			reservedID, _ := e.postTagged(t, strand(alpha), orch2, "reserved", tagged, false)
			reserving, err := e.store.Read(strand(orch2), "")
			if err != nil || len(reserving.Messages) != 1 {
				t.Fatalf("Read as %s = %+v, %v; want the one message reserved", orch2, reserving, err)
			}

			got, err := e.store.DropRun(program(webster), run)
			if err != nil {
				t.Fatalf("DropRun: %v", err)
			}
			want := []creelengine.WithdrawnMessage{{ID: first, Subject: "first"}, {ID: second, Subject: "second"}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("DropRun = %+v; want %+v", got, want)
			}
			for _, id := range []int64{first, second} {
				if reason, returned := e.undeliveredReason(id); !returned || reason != creelengine.RunGoneReason {
					t.Errorf("undelivered record of #%d = %q, %v; want reason %q", id, reason, returned, creelengine.RunGoneReason)
				}
			}
			for _, id := range []int64{readTagged, reservedID} {
				if _, returned := e.undeliveredReason(id); returned {
					t.Errorf("DropRun returned #%d undelivered; want a read or reserved message left", id)
				}
			}
			if outcome, answered := waiterOutcome(firstWaiter); !answered || outcome.Kind != creelengine.OutcomeReturned || outcome.Message.ID != first {
				t.Errorf("wait on the dropped #%d = %+v, answered %v; want OutcomeReturned", first, outcome, answered)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""), "untagged", "other run")
			wantBodies(t, e.readBodies(t, strand(orch), ""))
			reserving.Release()
		}},
		{"AnswersNoneWhenNoUnreadMessageCarriesTheRun", func(t *testing.T, e *env) {
			e.post(t, strand(alpha), beta, "untagged")
			got, err := e.store.DropRun(program(webster), run)
			if err != nil || len(got) != 0 {
				t.Errorf("DropRun = %+v, %v; want no messages and no error", got, err)
			}
			if entries := e.store.Log(creelengine.LogFilter{}); len(entries) != 1 {
				t.Errorf("an empty DropRun journaled %v; want only the post", eventsOf(entries))
			}
		}},
		{"IsRefusedForAnythingButAProgramAndForAnEmptyRun", func(t *testing.T, e *env) {
			id, _ := e.postTagged(t, strand(alpha), beta, "stays", creelengine.PostTags{Run: run}, false)
			for _, sender := range []creelengine.Sender{strand(orch2), external()} {
				_, err := e.store.DropRun(sender, run)
				wantErr(t, err, "only a program")
			}
			_, err := e.store.DropRun(program(webster), "")
			wantErr(t, err, "no run")
			if _, returned := e.undeliveredReason(id); returned {
				t.Errorf("a refused DropRun returned #%d undelivered; want it kept", id)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, newEnv(t))
		})
	}
}

// inboundLine renders the journal line of mail from another hub's strand id, delivered to the receiver.
// extra is more JSON members, such as `,"trusted":true`.
func inboundLine(id int, from, to, body, extra string) string {
	return fmt.Sprintf(`{"event":"inbound","at":"2026-10-01T12:00:00Z","id":%d,"from":%q,"to":%q,"body":%q,"sending_hub":"/hubs/xx","sending_id":%d,"delivered_to":%q%s}`, id, from, to, body, id+100, to, extra)
}

// withJournal writes lines as the journal of the epoch's day and replaces the env's store with one folded over them.
// The store is reopened as a restarted daemon would open it, over mail from another hub.
func (e *env) withJournal(t *testing.T, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(e.geom.JournalDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(journal): %v", err)
	}
	if err := os.WriteFile(filepath.Join(e.geom.JournalDir, "2026-10-01.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(journal): %v", err)
	}
	store, err := creelengine.OpenStore(e.geom, e.del, e.clock)
	if err != nil {
		t.Fatalf("OpenStore over the journal: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	e.store = store
}

func TestStore_ClaimAtBoundary(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// claimWith claims as the strand at boundary and returns the claimed messages' lines.
	// The reading is left unacknowledged.
	claimWith := func(t *testing.T, e *env, as string, boundary creelengine.Boundary) (*creelengine.Reading, []string) {
		t.Helper()
		reading, err := e.store.ClaimAtBoundary(strand(as), boundary)
		if err != nil {
			t.Fatalf("ClaimAtBoundary(%s): %v", as, err)
		}
		var lines []string
		for _, msg := range reading.Messages {
			lines = append(lines, creelengine.MessageLine(msg))
		}
		return reading, lines
	}
	// claimLines claims as a tool boundary.
	claimLines := func(t *testing.T, e *env, as string) (*creelengine.Reading, []string) {
		t.Helper()
		return claimWith(t, e, as, creelengine.Boundary{})
	}
	tests := []struct {
		name string
		run  func(t *testing.T, e *env)
	}{
		{"HandsOutAgentAndProgramMailOldestFirstAndAckMarksItRead", func(t *testing.T, e *env) {
			e.post(t, strand(alpha), beta, "from a strand\nsecond line")
			e.post(t, program(batten), beta, "from a program")
			reading, lines := claimLines(t, e, beta)
			want := []string{"[creel] #1 from \"" + alpha + "\": from a strand second line", "[creel] #2 from \"" + batten + "\": from a program"}
			if !slices.Equal(lines, want) {
				t.Errorf("claimed %q; want %q", lines, want)
			}
			if _, again := claimLines(t, e, beta); len(again) != 0 {
				t.Errorf("a second claim before the ack handed out %q; want nothing", again)
			}
			if err := reading.Ack(); err != nil {
				t.Fatalf("Ack: %v", err)
			}
			if got := eventsOf(e.store.Log(creelengine.LogFilter{To: beta})); !slices.Equal(got, []string{"posted", "posted", "read", "read"}) {
				t.Errorf("Log(to beta) events = %v; want two posts and two reads", got)
			}
		}},
		{"ClaimedLineOfAMarkedMessageIsTheMarkedFormAndAnUnmarkedOneThePlainForm", func(t *testing.T, e *env) {
			if _, err := e.store.PostWith(strand(alpha), beta, "marked", creelengine.PostOptions{ExpectReply: true}); err != nil {
				t.Fatalf("PostWith: %v", err)
			}
			e.post(t, strand(alpha), beta, "plain")
			_, lines := claimLines(t, e, beta)
			want := []string{
				"[creel] #1 from \"" + alpha + "\", expects a reply (lym creel post --reply 1 \"<text>\"): marked",
				"[creel] #2 from \"" + alpha + "\": plain",
			}
			if !slices.Equal(lines, want) {
				t.Errorf("claimed %q; want %q", lines, want)
			}
		}},
		{"ClaimedLineOfMailFromAnotherHubCarriesTheStampAfterTheSenderAndALocalLineIsUnchanged", func(t *testing.T, e *env) {
			e.withJournal(t,
				inboundLine(1, "xx:orch", beta, "hello", `,"trusted":true`),
				inboundLine(2, "xx:gamma:driver", beta, "plain", ""),
				inboundLine(3, "xx:gamma:driver", beta, "question", `,"expect_reply":true`),
			)
			e.post(t, strand(alpha), beta, "local")
			_, lines := claimLines(t, e, beta)
			want := []string{
				"[creel] #1 from \"xx:orch\" " + creelengine.StampTrusted + ": hello",
				"[creel] #2 from \"xx:gamma:driver\" " + creelengine.StampUntrusted + ": plain",
				"[creel] #3 from \"xx:gamma:driver\" " + creelengine.StampUntrusted + ", expects a reply (lym creel post --reply 3 \"<text>\"): question",
				"[creel] #4 from \"" + alpha + "\": local",
			}
			if !slices.Equal(lines, want) {
				t.Errorf("claimed %q; want %q", lines, want)
			}
		}},
		{"ClaimedLineOfMachineMailCarriesTheMachineStampAfterTheSenderAndALocalLineIsUnchanged", func(t *testing.T, e *env) {
			e.withBridge(creelfake.NewBridge("neve"))
			e.deliverMachine(t, machineMail(remoteOrch, 7, "hello"))
			e.deliverMachine(t, machineMail("osl::zz:driver", 8, "plain"))
			e.post(t, strand(alpha), orch, "local")
			_, lines := claimLines(t, e, orch)
			want := []string{
				"[creel] #1 from \"osl::zz:orch\" " + creelengine.StampMachineTrusted + ": hello",
				"[creel] #2 from \"osl::zz:driver\" " + creelengine.StampMachineUntrusted + ": plain",
				"[creel] #3 from \"" + alpha + "\": local",
			}
			if !slices.Equal(lines, want) {
				t.Errorf("claimed %q; want %q", lines, want)
			}
		}},
		{"AJournalFailureAtTheAckReleasesEveryIdItLeftUnjournaled", func(t *testing.T, e *env) {
			for _, body := range []string{"one", "two", "three"} {
				e.post(t, strand(alpha), beta, body)
			}
			reading, lines := claimLines(t, e, beta)
			if len(lines) != 3 {
				t.Fatalf("claimed %q; want all three", lines)
			}
			e.store.FailJournalWrites(1)
			if err := reading.Ack(); err == nil {
				t.Fatal("Ack with the second journal write failing returned nil; want an error")
			}
			e.store.FailJournalWrites(-1)
			if got := eventsOf(e.store.Log(creelengine.LogFilter{To: beta})); !slices.Equal(got, []string{"posted", "posted", "posted", "read"}) {
				t.Errorf("Log(to beta) events = %v; want three posts and the one read of #1", got)
			}
			_, again := claimLines(t, e, beta)
			if len(again) != 2 || !strings.HasPrefix(again[0], "[creel] #2 ") || !strings.HasPrefix(again[1], "[creel] #3 ") {
				t.Errorf("a claim after the failed ack handed out %q; want #2 and #3", again)
			}
		}},
		{"ReleasedClaimLeavesTheMailUnread", func(t *testing.T, e *env) {
			e.post(t, strand(alpha), beta, "kept")
			reading, _ := claimLines(t, e, beta)
			reading.Release()
			wantBodies(t, e.readBodies(t, strand(beta), ""), "kept")
		}},
		{"StopsAtTheBudgetButHandsOutAtLeastOne", func(t *testing.T, e *env) {
			big := strings.Repeat("x", 5000)
			e.post(t, strand(alpha), beta, big)
			e.post(t, strand(alpha), beta, big)
			if _, err := e.store.PostUnchecked(strand(alpha), beta, strings.Repeat("y", 9000)); err != nil {
				t.Fatalf("PostUnchecked: %v", err)
			}
			first, lines := claimLines(t, e, beta)
			if len(lines) != 1 || !strings.HasPrefix(lines[0], "[creel] #1 ") {
				t.Fatalf("first claim handed out %d lines; want only #1, since #2 takes it past the budget", len(lines))
			}
			_ = first.Ack()
			second, lines := claimLines(t, e, beta)
			if len(lines) != 1 || !strings.HasPrefix(lines[0], "[creel] #2 ") {
				t.Fatalf("second claim handed out %d lines; want only #2", len(lines))
			}
			_ = second.Ack()
			if _, lines := claimLines(t, e, beta); len(lines) != 1 || !strings.HasPrefix(lines[0], "[creel] #3 ") {
				t.Errorf("third claim handed out %d lines; want #3 whole though it is over the budget", len(lines))
			}
		}},
		{"SkipsAMessageWhoseLineIsOverTheHookFieldCap", func(t *testing.T, e *env) {
			const hookFieldCap = 10000
			// The prefix is ASCII, so its byte length is its UTF-16 length; each é is two bytes and one unit.
			prefix := len(creelengine.MessageLine(creelengine.Message{ID: 2, From: alpha}))
			e.post(t, strand(alpha), beta, "short")
			atCap, err := e.store.PostUnchecked(strand(alpha), beta, strings.Repeat("é", hookFieldCap-prefix))
			if err != nil {
				t.Fatalf("PostUnchecked(at the cap): %v", err)
			}
			overBody := strings.Repeat("é", hookFieldCap-prefix+1)
			if _, err := e.store.PostUnchecked(strand(alpha), beta, overBody); err != nil {
				t.Fatalf("PostUnchecked(over the cap): %v", err)
			}
			first, lines := claimLines(t, e, beta)
			if len(lines) != 1 || !strings.HasPrefix(lines[0], "[creel] #1 ") {
				t.Fatalf("first claim handed out %q; want only #1, since the line at the cap is far over the budget", lines)
			}
			_ = first.Ack()
			second, lines := claimLines(t, e, beta)
			if len(lines) != 1 || !strings.HasPrefix(lines[0], fmt.Sprintf("[creel] #%d ", atCap)) || len(lines[0]) <= hookFieldCap {
				t.Fatalf("second claim handed out %d lines; want the line of exactly the cap in UTF-16 units, over it in bytes", len(lines))
			}
			_ = second.Ack()
			if _, lines := claimLines(t, e, beta); len(lines) != 0 {
				t.Errorf("a claim handed out %q; want nothing, since the last line is one unit over the cap", lines)
			}
			wantBodies(t, e.readBodies(t, strand(beta), ""), overBody)
		}},
		{"StopHoldsNoBlocksAfterADaemonStartUntilAToolBoundaryClaimResetsTheCount", func(t *testing.T, e *env) {
			for range 3 {
				e.post(t, strand(alpha), beta, strings.Repeat("x", 5000))
			}
			if _, lines := claimWith(t, e, beta, creelengine.Boundary{Stop: true, StopHookActive: true}); len(lines) != 0 {
				t.Fatalf("a fresh store's Stop handed out %q; want nothing, since the count is at the cap", lines)
			}
			reading, lines := claimLines(t, e, beta)
			if len(lines) != 1 {
				t.Fatalf("tool-boundary claim handed out %d lines; want 1", len(lines))
			}
			_ = reading.Ack()
			if _, lines := claimWith(t, e, beta, creelengine.Boundary{Stop: true, StopHookActive: true}); len(lines) != 1 {
				t.Errorf("Stop after a tool-boundary claim handed out %d lines; want 1", len(lines))
			}
		}},
		{"StopBlocksAreCappedAtSixPerTurnAndANewTurnStartsTheCountOver", func(t *testing.T, e *env) {
			for range 10 {
				e.post(t, strand(alpha), beta, strings.Repeat("x", 5000))
			}
			stopHandsOutOne := func(active bool) bool {
				reading, lines := claimWith(t, e, beta, creelengine.Boundary{Stop: true, StopHookActive: active})
				_ = reading.Ack()
				return len(lines) == 1
			}
			if !stopHandsOutOne(false) {
				t.Fatal("the first Stop of a turn handed out nothing; want one message")
			}
			for i := 2; i <= 6; i++ {
				if !stopHandsOutOne(true) {
					t.Fatalf("Stop block %d of the turn handed out nothing; want one message", i)
				}
			}
			if stopHandsOutOne(true) {
				t.Error("the seventh Stop of a turn handed out a message; want none at the cap of 6")
			}
			if !stopHandsOutOne(false) {
				t.Error("a Stop that starts a new turn handed out nothing; want one message")
			}
		}},
		{"BudgetCountsTheNewlinesJoiningTheLines", func(t *testing.T, e *env) {
			const budget = 8 << 10
			firstBody := strings.Repeat("x", 4000)
			prefixes := len(creelengine.MessageLine(creelengine.Message{ID: 1, From: alpha})) + len(creelengine.MessageLine(creelengine.Message{ID: 2, From: alpha}))
			// The two lines fit the budget exactly without the newline between them, and one byte short of it with the newline.
			e.post(t, strand(alpha), beta, firstBody)
			e.post(t, strand(alpha), beta, strings.Repeat("y", budget-prefixes-len(firstBody)))
			first, lines := claimLines(t, e, beta)
			if len(lines) != 1 {
				t.Fatalf("claim of two lines that fit the budget only without their newline handed out %d lines; want only #1", len(lines))
			}
			_ = first.Ack()
			second, lines := claimLines(t, e, beta)
			if len(lines) != 1 || !strings.HasPrefix(lines[0], "[creel] #2 ") {
				t.Fatalf("second claim handed out %d lines; want only #2", len(lines))
			}
			_ = second.Ack()

			// One byte shorter, the lines and their newline fit the budget exactly, so both go out together.
			e.post(t, strand(alpha), beta, firstBody)
			e.post(t, strand(alpha), beta, strings.Repeat("y", budget-prefixes-len(firstBody)-1))
			if _, lines := claimLines(t, e, beta); len(lines) != 2 {
				t.Errorf("claim of two lines that fit the budget with their newline handed out %d lines; want both", len(lines))
			}
		}},
		{"UnderAHoldOnlyTheOwnersMail", func(t *testing.T, e *env) {
			e.post(t, strand(alpha), beta, "muted")
			e.post(t, program(batten), beta, "owner's")
			if _, err := e.store.Hold(program(batten), beta, time.Minute); err != nil {
				t.Fatalf("Hold: %v", err)
			}
			if _, lines := claimLines(t, e, beta); !slices.Equal(lines, []string{"[creel] #2 from \"" + batten + "\": owner's"}) {
				t.Errorf("claimed %q under the hold; want only the owner's mail", lines)
			}
		}},
		{"UnderAPauseNothing", func(t *testing.T, e *env) {
			e.post(t, strand(alpha), beta, "paused")
			e.del.SetPaused(beta, true)
			if _, lines := claimLines(t, e, beta); len(lines) != 0 {
				t.Errorf("claimed %q under a pause; want nothing", lines)
			}
		}},
		{"UnreadablePauseRefuses", func(t *testing.T, e *env) {
			e.post(t, strand(alpha), beta, "unknown pause")
			e.del.SetPausedError(errors.New("pause record torn"))
			_, err := e.store.ClaimAtBoundary(strand(beta), creelengine.Boundary{})
			wantErr(t, err, "pause record", "pause record torn")
		}},
		{"NonStrandSenderRefusedNamingRead", func(t *testing.T, e *env) {
			_, err := e.store.ClaimAtBoundary(program(batten), creelengine.Boundary{})
			wantErr(t, err, "no strand", "lym creel read")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, newEnv(t))
		})
	}
}
