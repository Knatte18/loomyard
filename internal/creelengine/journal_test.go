// journal_test.go pins how the journal folds into the pool and how retention carries live state out of old day files.

package creelengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	alpha = "ly:alpha:driver"
	beta  = "ly:beta:driver"
	gamma = "ly:gamma:driver"
	delta = "ly:delta:driver"
	orch  = "ly:orch"
	// remoteHub and remoteOrch are a hub of another shortname and its orch, the far side of mail across hubs.
	remoteHub  = "/hubs/xx"
	remoteOrch = "xx:orch"
	// remoteMachine and remoteMachineOrch are another machine and its orch's address, the far side of mail across machines.
	remoteMachine     = "osl"
	remoteMachineOrch = "osl::zz:orch"
)

// testClock is a clock that stands still until a test moves it.
type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

// After returns a channel that is ready at once, whatever the duration, and delivers the time the clock stands at.
func (c *testClock) After(time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

var journalEpoch = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// recordLine renders rec as one journal line.
// A rec with a zero At is rendered at the tests' epoch.
func recordLine(t *testing.T, rec record) string {
	t.Helper()
	if rec.At.IsZero() {
		rec.At = journalEpoch
	}
	line, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal %+v: %v", rec, err)
	}
	return string(line)
}

// messageShape holds the fields of a message that a test row compares.
type messageShape struct {
	Holder        string
	Path          []string
	Status        Status
	EndedUnreadBy string
}

// shapesOf returns the shape of every message in p, keyed by message id.
func shapesOf(p *pool) map[int64]messageShape {
	shapes := map[int64]messageShape{}
	for id, msg := range p.messages {
		shapes[id] = messageShape{msg.Holder, msg.Path, msg.Status, msg.EndedUnreadBy}
	}
	return shapes
}

// TestJournal_Fold mutates the process-global logger output, so it does not run in parallel.
func TestJournal_Fold(t *testing.T) {
	tiergate.Require(t, 0)
	line := func(rec record) string { return recordLine(t, rec) }
	posted := func(id int64, from, to, body string) string {
		return line(record{Event: eventPosted, ID: id, From: from, To: to, Body: body})
	}
	injectPosted := func(id int64, to, text string) string {
		return line(record{Event: eventPosted, Kind: kindInject, ID: id, From: alpha, To: to, Body: text, TTLSeconds: 600})
	}
	const torn = `{"event":"posted","id":2,"fr`
	kept := posted(1, alpha, beta, "kept") + "\n"
	keptAndSecond := kept + posted(2, alpha, beta, "second") + "\n"
	keptAndBlanks := kept + "\n\n"
	empty, blanks := "", "\n\n"
	onlyMessageOne := func(t *testing.T, p *pool) {
		if len(p.messages) != 1 || p.messages[1] == nil {
			t.Errorf("messages = %+v, want only message 1", shapesOf(p))
		}
	}
	tests := []struct {
		name string
		// files maps a day file name to its raw content;
		// a nil map leaves the journal directory missing.
		files    map[string]string
		wantErr  []string
		wantWarn int
		check    func(t *testing.T, p *pool)
		// wantNewest, when set, is the newest day file's content after the journal opens over the folded pool.
		// wantCutBytes is the byte count the repair's warning names;
		// it is zero for a repair that cuts nothing.
		wantNewest   *string
		wantCutBytes int
	}{
		{
			name: "a missing journal directory folds to an empty pool",
			check: func(t *testing.T, p *pool) {
				if len(p.messages)+len(p.injects)+len(p.holds)+len(p.events) != 0 || p.maxID != 0 {
					t.Errorf("pool = %+v, want empty", p)
				}
			},
		},
		{
			name:  "an empty journal directory folds to an empty pool",
			files: map[string]string{},
			check: func(t *testing.T, p *pool) {
				if len(p.messages)+len(p.injects)+len(p.holds)+len(p.events) != 0 || p.maxID != 0 {
					t.Errorf("pool = %+v, want empty", p)
				}
			},
		},
		{
			name: "posted, forwarded, read, and returned fold to holder, path, status and ended-unread receiver",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				posted(1, alpha, beta, "first line\nsecond line"),
				line(record{Event: eventForwarded, ID: 1, By: beta, To: gamma}),
				posted(2, alpha, beta, "other"),
				line(record{Event: eventRead, ID: 2, By: beta}),
				posted(3, alpha, gamma, "third"),
				line(record{Event: eventForwarded, ID: 3, By: gamma, To: delta}),
				line(record{Event: eventReturned, ID: 3, To: gamma, Receiver: delta}),
				posted(4, "ly:BATTEN", orch, "from a program"),
				posted(5, "ly:EXTERNAL", beta, "from outside"),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				want := map[int64]messageShape{
					1: {Holder: gamma, Path: []string{beta}, Status: StatusUnread},
					2: {Holder: beta, Status: StatusRead},
					3: {Holder: gamma, Status: StatusUnread, EndedUnreadBy: delta},
					4: {Holder: orch, Status: StatusUnread},
					5: {Holder: beta, Status: StatusUnread},
				}
				if got := shapesOf(p); !reflect.DeepEqual(got, want) {
					t.Errorf("messages = %+v, want %+v", got, want)
				}
				if got := p.messages[1].Subject; got != "first line" {
					t.Errorf("subject = %q, want the first line of the body", got)
				}
				if !p.messages[3].EndedUnreadAt.Equal(journalEpoch) {
					t.Errorf("ended-unread time = %v, want the returned record's time", p.messages[3].EndedUnreadAt)
				}
				if !reflect.DeepEqual(p.programs, map[string]bool{"ly:BATTEN": true}) {
					t.Errorf("program mailboxes = %v, want only ly:BATTEN (EXTERNAL has none)", p.programs)
				}
			},
		},
		{
			name: "a marked post folds with its mark, and a reply by the holder, also after a forward, sets Replied",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventPosted, ID: 1, From: alpha, To: beta, Body: "question", ExpectReply: true}),
				line(record{Event: eventRead, ID: 1, By: beta}),
				line(record{Event: eventPosted, Kind: kindReply, ID: 2, From: beta, To: alpha, Body: "answer", ReplyTo: 1}),
				line(record{Event: eventPosted, ID: 3, From: alpha, To: beta, Body: "second", ExpectReply: true}),
				line(record{Event: eventForwarded, ID: 3, By: beta, To: gamma}),
				line(record{Event: eventPosted, Kind: kindReply, ID: 4, From: gamma, To: alpha, Body: "answer", ReplyTo: 3}),
				posted(5, alpha, beta, "plain"),
				line(record{Event: eventPosted, Kind: kindReply, ID: 6, From: beta, To: alpha, Body: "answer", ReplyTo: 5}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				type marks struct{ ExpectReply, Replied bool }
				want := map[int64]marks{1: {true, true}, 2: {}, 3: {true, true}, 4: {}, 5: {}, 6: {}}
				got := map[int64]marks{}
				for id, msg := range p.messages {
					got[id] = marks{msg.ExpectReply, msg.Replied}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("marks = %+v, want %+v", got, want)
				}
			},
		},
		{
			name: "chase records fold into the message's chase count, mark, clock and reason, and a program's post stays out of readers while its read puts it in",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventPosted, ID: 1, From: alpha, To: beta, Body: "question", ExpectReply: true}),
				line(record{Event: eventRead, ID: 1, By: beta}),
				line(record{Event: eventChaseAged, ID: 1, ConsumedSeconds: 900}),
				line(record{Event: eventPosted, ID: 2, From: "ly:CREEL", To: beta, Body: "chase", Chase: 1, Chased: 1, ConsumedSeconds: 900}),
				line(record{Event: eventChased, ID: 1, To: beta, Chase: 1}),
				line(record{Event: eventPosted, ID: 3, From: "ly:CREEL", To: "ly:BATTEN", Body: "sender notice"}),
				line(record{Event: eventPosted, ID: 4, From: "ly:BATTEN", To: alpha, Body: "post only"}),
				line(record{Event: eventRead, By: "ly:WEAVER"}),
				line(record{Event: eventUnanswered, ID: 1, To: beta, Reason: UnansweredNoReply}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				msg := p.messages[1]
				if msg.Chases != 1 || msg.ChaseMark != 15*time.Minute || msg.ChaseConsumed != 15*time.Minute || msg.Unanswered != UnansweredNoReply || !msg.ReadAt.Equal(journalEpoch) {
					t.Errorf("message 1 = chases %d, mark %v, clock %v, unanswered %q, read at %v; want 1, 15m, 15m, no-reply, the read time", msg.Chases, msg.ChaseMark, msg.ChaseConsumed, msg.Unanswered, msg.ReadAt)
				}
				if p.messages[2].ChaseOf != 1 || p.chased[1] != 1 {
					t.Errorf("chase of = %d and highest chased = %d; want 1 and 1", p.messages[2].ChaseOf, p.chased[1])
				}
				if want := map[string]bool{"ly:BATTEN": true, "ly:WEAVER": true}; !reflect.DeepEqual(p.programs, want) {
					t.Errorf("program mailboxes = %v; want %v, with no CREEL since a chase and a sender notice make no mailbox", p.programs, want)
				}
				if want := map[string]string{"ly:WEAVER": "2026-10-01"}; !reflect.DeepEqual(p.readers, want) {
					t.Errorf("readers = %v; want %v, since ly:BATTEN only posted", p.readers, want)
				}
				var chased, unanswered LogEntry
				for _, entry := range p.events {
					switch entry.Event {
					case eventChased:
						chased = entry
					case eventUnanswered:
						unanswered = entry
					}
				}
				if chased.Chase != 1 || chased.ID != 1 || unanswered.Reason != UnansweredNoReply {
					t.Errorf("log entries = chased %+v, unanswered %+v; want chase 1 of message 1 and the no-reply reason", chased, unanswered)
				}
			},
		},
		{
			name: "outbound records fold into the outbound map and no message, delivered and returned settle them, and their log entries carry the parties, subject and receiving hub",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventOutbound, ID: 1, From: alpha, To: remoteOrch, ReceivingHub: remoteHub, Body: "first line\nmore", ExpectReply: true}),
				line(record{Event: eventRemoteDelivered, ID: 1, RemoteID: 40}),
				line(record{Event: eventOutbound, ID: 2, From: alpha, To: remoteOrch, ReceivingHub: remoteHub, Body: "second"}),
				line(record{Event: eventOutboundReturned, ID: 2, Reason: "no-hub"}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				if len(p.messages) != 0 {
					t.Errorf("messages = %+v, want none: an outbound message is held by no local strand", shapesOf(p))
				}
				first, second := p.outbound[1], p.outbound[2]
				if first == nil || first.State != outboundDelivered || first.RemoteID != 40 || second == nil || second.State != outboundReturned || second.Reason != "no-hub" {
					t.Fatalf("outbound = %+v, want 1 delivered as remote 40 and 2 returned for no-hub", p.outbound)
				}
				if got := second.message(); got.Holder != remoteOrch || got.Status != StatusUndelivered || got.Subject != "second" {
					t.Errorf("returned outbound message = %+v, want holder %s, status undelivered and subject second", got, remoteOrch)
				}
				logged := map[string]LogEntry{}
				for _, entry := range p.events {
					logged[entry.Event+fmt.Sprint(entry.ID)] = entry
				}
				delivered, returned := logged[eventRemoteDelivered+"1"], logged[eventOutboundReturned+"2"]
				if delivered.From != alpha || delivered.To != remoteOrch || delivered.Subject != "first line" || delivered.ReceivingHub != remoteHub || delivered.RemoteID != 40 {
					t.Errorf("remote-delivered entry = %+v, want the parties, subject, receiving hub and remote id of message 1", delivered)
				}
				if returned.From != alpha || returned.To != remoteOrch || returned.Subject != "second" || returned.ReceivingHub != remoteHub || returned.Reason != "no-hub" {
					t.Errorf("outbound-returned entry = %+v, want the parties, subject, receiving hub and reason of message 2", returned)
				}
			},
		},
		{
			name: "an outbound reply marks the local message replied, an inbound record folds as unread mail with its hub fields and a forward leaves DeliveredTo, and an inbound reply marks its outbound message replied",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventPosted, ID: 1, From: alpha, To: beta, Body: "question", ExpectReply: true}),
				line(record{Event: eventRead, ID: 1, By: beta}),
				line(record{Event: eventOutbound, ID: 2, From: beta, To: remoteOrch, ReceivingHub: remoteHub, Kind: kindReply, Body: "answer", ReplyTo: 9, Answers: 1}),
				line(record{Event: eventInbound, ID: 3, From: remoteOrch, To: beta, Body: "ask", SendingHub: remoteHub, SendingShortname: "xx", SendingRepository: "Owner/xx-repo", SendingID: 31, Trusted: true, ExpectReply: true,
					RemotePosted: journalEpoch.Add(-time.Hour), DeliveredTo: beta}),
				line(record{Event: eventForwarded, ID: 3, By: beta, To: gamma}),
				line(record{Event: eventOutbound, ID: 4, From: gamma, To: remoteOrch, ReceivingHub: remoteHub, Body: "q", ExpectReply: true}),
				line(record{Event: eventInbound, ID: 5, From: remoteOrch, To: gamma, Kind: kindReply, ReplyTo: 4, Body: "re", SendingHub: remoteHub, SendingID: 32}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				if !p.messages[1].Replied {
					t.Errorf("message 1 Replied = false, want true after the outbound reply that answers it")
				}
				inbound := p.messages[3]
				if inbound.Holder != gamma || inbound.DeliveredTo != beta || inbound.Status != StatusUnread || inbound.SendingHub != remoteHub || inbound.SendingID != 31 ||
					!inbound.Trusted || !inbound.RemotePosted.Equal(journalEpoch.Add(-time.Hour)) || !inbound.ExpectReply || inbound.SendingRepository != "Owner/xx-repo" || inbound.HubStamp() != "Owner/xx-repo "+StampTrusted {
					t.Errorf("inbound message = %+v, want unread mail held by %s, delivered to %s, trusted, from %s as id 31", inbound, gamma, beta, remoteHub)
				}
				if reply := p.messages[5]; reply.Kind != kindReply || reply.ReplyTo != 4 || reply.HubStamp() != StampUntrusted || reply.DeliveredTo != gamma {
					t.Errorf("inbound reply = %+v, want an untrusted reply to 4 delivered to %s", reply, gamma)
				}
				if !p.outbound[4].Replied || p.outbound[2].Replied {
					t.Errorf("outbound replied marks = %v and %v for 4 and 2, want true and false", p.outbound[4].Replied, p.outbound[2].Replied)
				}
				if len(p.programs) != 0 {
					t.Errorf("program mailboxes = %v, want none: another hub's sender makes no mailbox here", p.programs)
				}
				logged := map[int64]LogEntry{}
				for _, entry := range p.events {
					if entry.Event == eventInbound || entry.Event == eventOutbound {
						logged[entry.ID] = entry
					}
				}
				if entry := logged[3]; entry.Kind != kindMail || !entry.ExpectReply || entry.SendingHub != remoteHub || entry.SendingShortname != "xx" || entry.SendingID != 31 {
					t.Errorf("inbound entry = %+v, want kind mail, the mark and the sending hub's path, shortname and id", entry)
				}
				if entry := logged[5]; entry.Kind != kindReply || entry.ReplyTo != 4 {
					t.Errorf("inbound reply entry = %+v, want kind reply answering 4", entry)
				}
				if entry := logged[2]; entry.Kind != kindReply || entry.ReplyTo != 9 || entry.Answers != 1 || entry.ReceivingHub != remoteHub {
					t.Errorf("outbound reply entry = %+v, want kind reply to 9 answering 1 for %s", entry, remoteHub)
				}
			},
		},
		{
			name:  "a dropped record joins the log with the claimed strand as sender and folds no entry",
			files: map[string]string{"2026-10-01.jsonl": line(record{Event: eventDropped, From: "xx:gamma:driver", To: beta, SendingHub: remoteHub, SendingShortname: "xx", Reason: "unconfirmed"}) + "\n"},
			check: func(t *testing.T, p *pool) {
				if len(p.messages)+len(p.outbound) != 0 || len(p.events) != 1 {
					t.Fatalf("pool = %d messages, %d outbound, %d events; want only the one log entry", len(p.messages), len(p.outbound), len(p.events))
				}
				if entry := p.events[0]; entry.Event != eventDropped || entry.From != "xx:gamma:driver" || entry.To != beta || entry.SendingHub != remoteHub || entry.SendingShortname != "xx" || entry.Reason != "unconfirmed" {
					t.Errorf("dropped entry = %+v, want the claimed strand as sender, the receiver, the sending hub, its shortname and the reason", entry)
				}
			},
		},
		{
			name: "an unknown key and an unknown event name are ignored",
			files: map[string]string{"2026-10-01.jsonl": `{"event":"posted","id":1,"from":"` + alpha + `","to":"` + beta + `","body":"hi","at":"2026-10-01T12:00:00Z","zzz":{"a":1}}` + "\n" +
				`{"event":"from-the-future","id":9,"at":"2026-10-01T12:00:00Z"}` + "\n" +
				`{"event":"carried","of":"from-the-future","id":8,"at":"2026-10-01T12:00:00Z"}` + "\n"},
			check: func(t *testing.T, p *pool) {
				if got := shapesOf(p); !reflect.DeepEqual(got, map[int64]messageShape{1: {Holder: beta, Status: StatusUnread}}) {
					t.Errorf("messages = %+v, want only message 1", got)
				}
				if len(p.events) != 1 || p.maxID != 9 {
					t.Errorf("events = %d and maxID = %d, want 1 event and an id counted past the unknown record", len(p.events), p.maxID)
				}
			},
		},
		{
			name:         "a torn last line with no newline is skipped with one warning and cut",
			files:        map[string]string{"2026-10-01.jsonl": kept + torn},
			wantWarn:     1,
			wantNewest:   &kept,
			wantCutBytes: len(torn),
			check:        onlyMessageOne,
		},
		{
			name:         "a torn last line that ends in a newline is skipped and cut",
			files:        map[string]string{"2026-10-01.jsonl": kept + torn + "\n"},
			wantWarn:     1,
			wantNewest:   &kept,
			wantCutBytes: len(torn) + 1,
			check:        onlyMessageOne,
		},
		{
			name:         "a torn last line followed by blank lines is cut with them",
			files:        map[string]string{"2026-10-01.jsonl": kept + torn + "\n\n  \n"},
			wantWarn:     1,
			wantNewest:   &kept,
			wantCutBytes: len(torn) + len("\n\n  \n"),
			check:        onlyMessageOne,
		},
		{
			name:         "a newest file whose only line is torn is cut to empty",
			files:        map[string]string{"2026-10-01.jsonl": torn},
			wantWarn:     1,
			wantNewest:   &empty,
			wantCutBytes: len(torn),
		},
		{
			name:         "a last line that is valid JSON but no record is skipped and cut",
			files:        map[string]string{"2026-10-01.jsonl": kept + "[1]\n"},
			wantWarn:     1,
			wantNewest:   &kept,
			wantCutBytes: len("[1]\n"),
			check:        onlyMessageOne,
		},
		{
			name:       "a complete last line missing its newline gets one and keeps its record",
			files:      map[string]string{"2026-10-01.jsonl": kept + posted(2, alpha, beta, "second")},
			wantNewest: &keptAndSecond,
			check: func(t *testing.T, p *pool) {
				if len(p.messages) != 2 {
					t.Errorf("messages = %+v, want messages 1 and 2", shapesOf(p))
				}
			},
		},
		{
			name:       "a complete last line followed by blank lines is left as it was",
			files:      map[string]string{"2026-10-01.jsonl": kept + "\n\n"},
			wantNewest: &keptAndBlanks,
			check:      onlyMessageOne,
		},
		{
			name:       "a newest file holding only blank lines is left as it was",
			files:      map[string]string{"2026-10-01.jsonl": "\n\n"},
			wantNewest: &blanks,
		},
		{
			name:    "a malformed middle line fails naming the file and line",
			files:   map[string]string{"2026-10-01.jsonl": posted(1, alpha, beta, "a") + "\nnot json\n" + posted(2, alpha, beta, "b") + "\n"},
			wantErr: []string{"2026-10-01.jsonl", "line 2", "repair or remove that line by hand"},
		},
		{
			name: "a torn last line of an older file fails, since only the newest file's tail can be a crash's",
			files: map[string]string{
				"2026-10-01.jsonl": posted(1, alpha, beta, "a") + "\n" + `{"event":"posted","id":2,"fr`,
				"2026-10-02.jsonl": posted(3, alpha, beta, "c") + "\n",
			},
			wantErr: []string{"2026-10-01.jsonl", "line 2"},
		},
		{
			name: "a sending without an outcome folds as unconfirmed",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				injectPosted(1, beta, "/clear"),
				line(record{Event: eventSending, ID: 1}),
				injectPosted(2, beta, "/compact"),
				line(record{Event: eventSending, ID: 2}),
				line(record{Event: eventInjected, ID: 2}),
				injectPosted(3, beta, "/status"),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				got := map[int64]string{}
				for id, entry := range p.injects {
					got[id] = entry.Outcome
				}
				want := map[int64]string{1: injectUnconfirmed, 2: injectInjected, 3: injectQueued}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("inject outcomes = %v, want %v", got, want)
				}
			},
		},
		{
			name: "a command inject folds with its command, a record without the fields as a text inject, and a carried command inject keeps it",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventPosted, Kind: kindInject, ID: 1, From: "ly:BATTEN", To: orch, Command: CommandCompact, Argument: "keep the plan", TTLSeconds: 600}),
				injectPosted(2, beta, "/clear"),
				line(record{Event: eventCarried, Of: eventPosted, Kind: kindInject, ID: 3, From: "ly:BATTEN", To: orch, Command: CommandLoadSkills, Argument: "scribe:prose", TTLSeconds: 600}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				got := map[int64]Command{}
				for id, entry := range p.injects {
					got[id] = entry.Command
				}
				want := map[int64]Command{
					1: {Name: CommandCompact, Argument: "keep the plan"},
					2: {},
					3: {Name: CommandLoadSkills, Argument: "scribe:prose"},
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("inject commands = %v, want %v", got, want)
				}
				if p.injects[2].Text != "/clear" {
					t.Errorf("text inject text = %q, want /clear", p.injects[2].Text)
				}
			},
		},
		{
			name: "the last aged event sets the consumed TTL",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				injectPosted(1, beta, "/clear"),
				line(record{Event: eventAged, ID: 1, ConsumedSeconds: 30}),
				line(record{Event: eventAged, ID: 1, ConsumedSeconds: 90}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				if got := p.injects[1].Consumed; got != 90*time.Second {
					t.Errorf("consumed TTL = %v, want 1m30s", got)
				}
			},
		},
		{
			name: "a machine-outbound line folds into the outbound map with its receiving machine and no receiving hub, and marks the local message it answers replied",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventPosted, ID: 1, From: beta, To: alpha, Body: "question", ExpectReply: true}),
				line(record{Event: eventMachineOutbound, ID: 2, From: alpha, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "answer", Answers: 1}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				entry := p.outbound[2]
				if len(p.outbound) != 1 || entry == nil || entry.ReceivingMachine != remoteMachine || entry.ReceivingHub != "" || entry.To != remoteMachineOrch ||
					entry.State != outboundPending || entry.Kind != kindMail {
					t.Errorf("outbound = %+v, want only message 2 pending for %s and for no hub", p.outbound, remoteMachine)
				}
				if hubs := (&Store{state: p}).outboundHubs(); len(hubs) != 0 {
					t.Errorf("outboundHubs() = %q, want none: a pending message to another machine names no hub to deliver to", hubs)
				}
				if len(p.messages) != 1 || !p.messages[1].Replied {
					t.Errorf("messages = %+v; want only the answered message 1, marked replied", shapesOf(p))
				}
			},
		},
		{
			name: "machine-held lines set the hold reason and the later one stands",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventMachineOutbound, ID: 1, From: alpha, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "held"}),
				line(record{Event: eventMachineHeld, ID: 1, Reason: "no-token"}),
				line(record{Event: eventMachineHeld, ID: 1, Reason: "not-approved"}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				if entry := p.outbound[1]; entry == nil || entry.HoldReason != "not-approved" || entry.State != outboundPending {
					t.Errorf("outbound[1] = %+v, want it pending with the hold reason not-approved", entry)
				}
			},
		},
		{
			name: "machine-delivered after machine-returned leaves the entry delivered, and a later machine-returned changes nothing",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventMachineOutbound, ID: 1, From: alpha, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "late"}),
				line(record{Event: eventMachineReturned, ID: 1, Reason: "hour-ended"}),
				line(record{Event: eventMachineDelivered, ID: 1, SlackTS: "1700000000.000100"}),
				line(record{Event: eventMachineOutbound, ID: 2, From: alpha, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "sent"}),
				line(record{Event: eventMachineDelivered, ID: 2, SlackTS: "1700000001.000200"}),
				line(record{Event: eventMachineReturned, ID: 2, Reason: "hour-ended"}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				for id, ts := range map[int64]string{1: "1700000000.000100", 2: "1700000001.000200"} {
					if entry := p.outbound[id]; entry == nil || entry.State != outboundDelivered || entry.SlackTS != ts {
						t.Errorf("outbound[%d] = %+v, want it delivered with Slack timestamp %s", id, entry, ts)
					}
				}
			},
		},
		{
			name: "a machine-inbound line folds as unread mail with its sending machine, and its reply marks the machine-outbound message replied",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventMachineOutbound, ID: 1, From: alpha, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "ask", ExpectReply: true}),
				line(record{Event: eventMachineInbound, ID: 2, From: remoteMachineOrch, To: alpha, Body: "hello", SendingMachine: remoteMachine, SendingID: 40, Trusted: true, DeliveredTo: alpha}),
				line(record{Event: eventMachineInbound, ID: 3, From: remoteMachineOrch, To: alpha, Kind: kindReply, ReplyTo: 1, Body: "answer", SendingMachine: remoteMachine, SendingID: 41}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				hello := p.messages[2]
				if hello == nil || hello.Status != StatusUnread || hello.SendingMachine != remoteMachine || hello.SendingID != 40 || !hello.Trusted ||
					hello.Holder != alpha || hello.SendingHub != "" {
					t.Errorf("message 2 = %+v, want unread mail to %s from machine %s with its sending id and trust", hello, alpha, remoteMachine)
				}
				if reply := p.messages[3]; reply == nil || reply.Kind != kindReply || reply.SendingMachine != remoteMachine || reply.Trusted {
					t.Errorf("message 3 = %+v, want an untrusted reply from machine %s", reply, remoteMachine)
				}
				if entry := p.outbound[1]; entry == nil || !entry.Replied {
					t.Errorf("outbound[1] = %+v, want it marked replied", entry)
				}
			},
		},
		{
			name: "an original line and a carried line of each kind fold to exactly these fields",
			files: map[string]string{"2026-10-01.jsonl": strings.Join([]string{
				line(record{Event: eventPosted, ID: 1, From: "ly:EXTERNAL", Envelope: "a shell", To: beta, Body: "ask\nmore", ExpectReply: true, Topic: "tidy", Run: "pay", Fallback: delta, TurnReply: true}),
				line(record{Event: eventPosted, ID: 2, From: "ly:CREEL", To: beta, Kind: kindMail, Body: "chase", Chase: 2, Chased: 1, ConsumedSeconds: 900}),
				line(record{Event: eventInbound, ID: 3, From: remoteOrch, To: beta, Body: "in", SendingHub: remoteHub, SendingRepository: "Owner/xx-repo", SendingID: 31, Trusted: true, RemotePosted: journalEpoch.Add(-time.Hour)}),
				line(record{Event: eventMachineInbound, ID: 4, From: remoteMachineOrch, To: orch, Kind: kindReply, Body: "over", ReplyTo: 90, SendingMachine: remoteMachine, SendingID: 41}),
				line(record{Event: eventCarried, Of: eventInbound, ID: 5, From: remoteOrch, To: beta, Body: "in", SendingHub: remoteHub, OrigAt: journalEpoch.Add(-time.Hour), Chase: 3, ConsumedSeconds: 60, MarkSeconds: 60}),
				line(record{Event: eventCarried, Of: eventPosted, ID: 6, From: alpha, To: beta, Kind: kindMail, Body: "read", ExpectReply: true, OrigAt: journalEpoch.Add(-time.Hour), ReadAt: journalEpoch, Chase: 3, ConsumedSeconds: 120, MarkSeconds: 60}),
				line(record{Event: eventOutbound, ID: 7, From: alpha, To: remoteOrch, ReceivingHub: remoteHub, Kind: kindReply, Body: "out", ReplyTo: 91, Answers: 92, DeliveredTo: beta}),
				line(record{Event: eventCarried, Of: eventMachineOutbound, ID: 8, From: orch, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "held", OrigAt: journalEpoch.Add(-time.Hour), Reason: "no-token"}),
				line(record{Event: eventPosted, Kind: kindInject, ID: 9, From: alpha, To: beta, Body: "/clear", TTLSeconds: 600, Head: true}),
				line(record{Event: eventCarried, Of: eventPosted, Kind: kindInject, ID: 10, From: alpha, To: beta, Body: "/compact", TTLSeconds: 600, ConsumedSeconds: 30, OrigAt: journalEpoch.Add(-time.Hour)}),
			}, "\n") + "\n"},
			check: func(t *testing.T, p *pool) {
				const day = "2026-10-01"
				earlier := journalEpoch.Add(-time.Hour)
				checkEntries(t, "messages", p.messages, map[int64]*Message{
					1: {ID: 1, From: "ly:EXTERNAL", Envelope: "a shell", Holder: beta, Kind: kindMail, Subject: "ask", Body: "ask\nmore", Posted: journalEpoch, Status: StatusUnread, ExpectReply: true,
						Topic: "tidy", Run: "pay", Fallback: delta, TurnReply: true, Chases: 2, ChaseMark: 15 * time.Minute, ChaseConsumed: 15 * time.Minute, origin: day},
					2: {ID: 2, From: "ly:CREEL", Holder: beta, Kind: kindMail, Subject: "chase", Body: "chase", Posted: journalEpoch, Status: StatusUnread, ChaseOf: 1, origin: day},
					3: {ID: 3, From: remoteOrch, Holder: beta, Kind: kindMail, Subject: "in", Body: "in", Posted: journalEpoch, Status: StatusUnread,
						SendingHub: remoteHub, SendingRepository: "Owner/xx-repo", SendingID: 31, Trusted: true, RemotePosted: earlier, DeliveredTo: beta, origin: day},
					4: {ID: 4, From: remoteMachineOrch, Holder: orch, Kind: kindReply, Subject: "over", Body: "over", ReplyTo: 90, Posted: journalEpoch, Status: StatusUnread,
						SendingMachine: remoteMachine, SendingID: 41, DeliveredTo: orch, origin: day},
					5: {ID: 5, From: remoteOrch, Holder: beta, Kind: kindMail, Subject: "in", Body: "in", Posted: earlier, Status: StatusUnread, SendingHub: remoteHub, origin: day},
					6: {ID: 6, From: alpha, Holder: beta, Kind: kindMail, Subject: "read", Body: "read", Posted: earlier, Status: StatusRead, ReadAt: journalEpoch, ExpectReply: true,
						Chases: 3, ChaseConsumed: 2 * time.Minute, ChaseMark: time.Minute, origin: day},
				})
				checkEntries(t, "outbound", p.outbound, map[int64]*outboundEntry{
					7: {ID: 7, From: alpha, To: remoteOrch, ReceivingHub: remoteHub, Kind: kindReply, Body: "out", ReplyTo: 91, Answers: 92, Posted: journalEpoch, State: outboundPending, DeliveredTo: beta, origin: day},
					8: {ID: 8, From: orch, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Kind: kindMail, Body: "held", Posted: earlier, State: outboundPending, HoldReason: "no-token", origin: day},
				})
				checkEntries(t, "injects", p.injects, map[int64]*injectEntry{
					9:  {ID: 9, From: alpha, Receiver: beta, Text: "/clear", TTL: 10 * time.Minute, Head: true, Posted: journalEpoch, origin: day},
					10: {ID: 10, From: alpha, Receiver: beta, Text: "/compact", TTL: 10 * time.Minute, Consumed: 30 * time.Second, Posted: earlier, origin: day},
				})
				if want := map[int64]int{6: 3}; !reflect.DeepEqual(p.chased, want) {
					t.Errorf("highest chased = %v, want %v", p.chased, want)
				}
			},
		},
		{
			name: "ids continue past a high-water record whose file held the largest id",
			files: map[string]string{
				"2026-10-01.jsonl": posted(5, alpha, beta, "kept") + "\n",
				"2026-10-02.jsonl": line(record{Event: eventHighWater, ID: 99}) + "\n",
			},
			check: func(t *testing.T, p *pool) {
				if first, second := p.newID(), p.newID(); first != 100 || second != 101 {
					t.Errorf("new ids = %d, %d; want 100, 101", first, second)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.Capture(t)
			dir := filepath.Join(t.TempDir(), "journal")
			if tt.files != nil {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			}
			for name, content := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", name, err)
				}
			}

			p, err := foldJournal(dir)
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("foldJournal() = nil error, want one naming %q", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("foldJournal() error = %q, want it to contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("foldJournal() error: %v", err)
			}
			if got := strings.Count(buf.String(), "level=WARN"); got != tt.wantWarn {
				t.Errorf("WARN lines = %d, want %d; log:\n%s", got, tt.wantWarn, buf.String())
			}
			if tt.check != nil {
				tt.check(t, p)
			}
			if tt.wantNewest != nil {
				checkRepairedTail(t, dir, p, buf, tt.files, *tt.wantNewest, tt.wantCutBytes, line)
			}
		})
	}
}

// checkRepairedTail opens the journal in dir over p, the pool folded from files, and checks the repair.
// The newest day file must then hold wantNewest,
// and the repair's warning must name wantCutBytes, where zero means no cut.
// A record appended afterwards must end that file, behind a high-water record only when the file was empty,
// and the directory must then fold again cleanly.
// line renders a record as one journal line.
func checkRepairedTail(t *testing.T, dir string, p *pool, buf *logcapture.Buffer, files map[string]string, wantNewest string, wantCutBytes int, line func(record) string) {
	t.Helper()
	newest := ""
	for name := range files {
		newest = max(newest, name)
	}
	logBefore := len(buf.String())
	writer, err := openJournal(dir, &testClock{now: journalEpoch}, p)
	if err != nil {
		t.Fatalf("openJournal() error: %v", err)
	}
	repairLog := buf.String()[logBefore:]
	if wantCutBytes == 0 && strings.Contains(repairLog, "cutting a torn last line") {
		t.Errorf("repair log = %q, want no cut", repairLog)
	}
	if wantCutBytes > 0 && !strings.Contains(repairLog, fmt.Sprintf("bytes=%d", wantCutBytes)) {
		t.Errorf("repair log = %q, want a cut of %d bytes", repairLog, wantCutBytes)
	}
	read := func() string {
		data, err := os.ReadFile(filepath.Join(dir, newest))
		if err != nil {
			t.Fatalf("read %s: %v", newest, err)
		}
		return string(data)
	}
	if got := read(); got != wantNewest {
		t.Errorf("newest file after open = %q, want %q", got, wantNewest)
	}

	wantAfter := wantNewest
	if wantNewest == "" {
		wantAfter += line(record{Event: eventHighWater, ID: p.maxID}) + "\n"
	}
	next := record{Event: eventPosted, ID: 100, From: alpha, To: beta, Body: "after the repair"}
	if err := writer.append(next); err != nil {
		t.Fatalf("append() error: %v", err)
	}
	if err := writer.close(); err != nil {
		t.Fatalf("close() error: %v", err)
	}
	wantAfter += line(next) + "\n"
	if got := read(); got != wantAfter {
		t.Errorf("newest file after the append = %q, want %q", got, wantAfter)
	}
	refolded, err := foldJournal(dir)
	if err != nil {
		t.Fatalf("foldJournal() after the append error: %v", err)
	}
	if refolded.messages[100] == nil {
		t.Errorf("refolded messages = %+v, want the appended message 100", shapesOf(refolded))
	}
}

func TestLines_OpenWithThePrefixAndReadBackToTheirSender(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const program = "ly:AUTONOMY"
	body := "[autonomy] tidy: see the report: /tmp/a.md"
	tests := []struct {
		name string
		line string
		// want is the zero value for a line that names no sender.
		want SentLine
	}{
		{"MessageLine", MessageLine(Message{ID: 1, From: program, Body: body}), SentLine{program, body}},
		{"MessageLine with a reply expected", MessageLine(Message{ID: 1, From: program, Body: body, ExpectReply: true}), SentLine{program, body}},
		{"MessageLine of another hub", MessageLine(Message{ID: 1, From: alpha, Body: body, SendingHub: "hub", SendingRepository: "o/r"}), SentLine{alpha, body}},
		{"injectLine", injectLine(QueuedInject{ID: 3, From: alpha, Text: "go on: now"}), SentLine{alpha, "go on: now"}},
		{"composeReminder", composeReminder([]Message{{ID: 1, From: alpha}, {ID: 2, From: program}}, ""), SentLine{alpha, ""}},
		{"BellLine", BellLine, SentLine{}},
		{"EchoHeading", EchoHeading, SentLine{}},
	}
	for _, tt := range tests {
		if !strings.HasPrefix(tt.line, LinePrefix) {
			t.Errorf("%s = %q; want it to open with %q", tt.name, tt.line, LinePrefix)
		}
		got, found := FindSentLine("a line before it\n" + tt.line + "\na line after it")
		if got != tt.want || found != (tt.want != SentLine{}) {
			t.Errorf("FindSentLine of %s = %+v, %t; want %+v", tt.name, got, found, tt.want)
		}
	}
}

func TestJournal_Retention(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "journal")
	clock := &testClock{now: journalEpoch}
	state := newPool()
	writer, err := openJournal(dir, clock, state)
	if err != nil {
		t.Fatalf("openJournal: %v", err)
	}
	t.Cleanup(func() { _ = writer.close() })
	appendRecord := func(rec record) {
		t.Helper()
		if err := writer.append(rec); err != nil {
			t.Fatalf("append %s: %v", rec.Event, err)
		}
	}
	livePast := journalEpoch.AddDate(0, 0, 30)
	renewedPast := livePast.AddDate(0, 0, 1)

	// Day one: the messages (one read), the injects (one finished), and the holds.
	// The holds are one live hold renewed to a later expiry, one expiring before the carry, and one released.
	appendRecord(record{Event: eventPosted, ID: 1, From: alpha, To: beta, Body: "unread", ExpectReply: true, Topic: "tidy", Run: "pay", Fallback: delta})
	appendRecord(record{Event: eventForwarded, ID: 1, By: beta, To: gamma})
	appendRecord(record{Event: eventMarked, ID: 1, By: beta})
	appendRecord(record{Event: eventPosted, ID: 2, From: alpha, To: beta, Body: "read"})
	appendRecord(record{Event: eventRead, ID: 2, By: beta})
	appendRecord(record{Event: eventPosted, Kind: kindInject, ID: 3, From: alpha, To: beta, Body: "/clear", TTLSeconds: 600})
	appendRecord(record{Event: eventAged, ID: 3, ConsumedSeconds: 30})
	appendRecord(record{Event: eventPosted, Kind: kindInject, ID: 4, From: alpha, To: beta, Body: "/compact", TTLSeconds: 600})
	appendRecord(record{Event: eventSending, ID: 4})
	appendRecord(record{Event: eventInjected, ID: 4})
	appendRecord(record{Event: eventHeld, To: beta, By: alpha, ExpiresAt: livePast})
	appendRecord(record{Event: eventRenewed, To: beta, By: alpha, ExpiresAt: renewedPast})
	appendRecord(record{Event: eventHeld, To: gamma, By: alpha, ExpiresAt: journalEpoch.AddDate(0, 0, 1)})
	appendRecord(record{Event: eventHeld, To: delta, By: alpha, ExpiresAt: livePast})
	appendRecord(record{Event: eventReleased, To: delta, By: alpha})
	appendRecord(record{Event: eventHeld, To: alpha, By: beta, ExpiresAt: livePast})

	// Day five is inside the retention and keeps its file.
	clock.now = journalEpoch.AddDate(0, 0, 4)
	appendRecord(record{Event: eventPosted, ID: 5, From: alpha, To: beta, Body: "mid"})
	appendRecord(record{Event: eventRenewed, To: alpha, By: beta, ExpiresAt: renewedPast})
	dayOne, err := os.ReadFile(filepath.Join(dir, "2026-10-01.jsonl"))
	if err != nil {
		t.Fatalf("read day one: %v", err)
	}

	// Day eleven puts day one past seven days: day five stays.
	clock.now = journalEpoch.AddDate(0, 0, 10)
	appendRecord(record{Event: eventPosted, ID: 6, From: "ly:BATTEN", To: beta, Body: "new"})

	names, err := listJournalFiles(dir)
	if err != nil {
		t.Fatalf("listJournalFiles: %v", err)
	}
	if want := []string{"2026-10-05.jsonl", "2026-10-11.jsonl"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("journal files = %v, want %v", names, want)
	}

	check := func(label string, p *pool) {
		t.Helper()
		wantShapes := map[int64]messageShape{
			1: {Holder: gamma, Path: []string{beta}, Status: StatusUnread},
			5: {Holder: beta, Status: StatusUnread},
			6: {Holder: beta, Status: StatusUnread},
		}
		if got := shapesOf(p); !reflect.DeepEqual(got, wantShapes) {
			t.Errorf("%s: messages = %+v, want %+v", label, got, wantShapes)
		}
		if len(p.injects) != 1 || p.injects[3] == nil || p.injects[3].Consumed != 30*time.Second || p.injects[3].Outcome != injectQueued || p.injects[3].TTL != 10*time.Minute {
			t.Errorf("%s: injects = %+v, want only inject 3 queued with its 30s consumed TTL kept", label, p.injects)
		}
		var holds []string
		for receiver := range p.holds {
			holds = append(holds, receiver)
		}
		slices.Sort(holds)
		if !reflect.DeepEqual(holds, []string{alpha, beta}) {
			t.Errorf("%s: holds on %v, want only the live holds on %s and %s", label, holds, alpha, beta)
		}
		// The renewal on day five sits inside the retention, so that hold stays in its file and is not carried.
		if hold := p.holds[alpha]; hold == nil || hold.Owner != beta || !hold.Expires.Equal(renewedPast) {
			t.Errorf("%s: hold on %s = %+v, want owner %s with the renewed expiry %v", label, alpha, hold, beta, renewedPast)
		}
		if got := p.messages[1].Posted; !got.Equal(journalEpoch) {
			t.Errorf("%s: message 1 posted at %v, want its original time", label, got)
		}
		if !p.messages[1].ExpectReply || p.messages[5].ExpectReply {
			t.Errorf("%s: ExpectReply of messages 1 and 5 = %v and %v, want the carried unread message to keep its mark and the unmarked one none", label, p.messages[1].ExpectReply, p.messages[5].ExpectReply)
		}
		if got, want := [2]string{p.messages[1].Topic, p.messages[1].Run}, [2]string{"tidy", "pay"}; got != want {
			t.Errorf("%s: topic and run of the carried message 1 = %q, want %q", label, got, want)
		}
		if p.messages[1].Fallback != delta || !p.messages[1].Marked.Equal(journalEpoch) {
			t.Errorf("%s: fallback and mark of the carried message 1 = %q and %v, want %q and %v", label, p.messages[1].Fallback, p.messages[1].Marked, delta, journalEpoch)
		}
		if p.messages[5].Topic != "" || p.messages[5].Run != "" {
			t.Errorf("%s: topic and run of the untagged message 5 = %q and %q, want none", label, p.messages[5].Topic, p.messages[5].Run)
		}
		if !p.programs["ly:BATTEN"] || p.maxID != 6 {
			t.Errorf("%s: programs = %v and maxID = %d, want ly:BATTEN known and 6", label, p.programs, p.maxID)
		}
		dayEleven := journalEpoch.AddDate(0, 0, 10)
		wantMail := []LogEntry{{Day: "2026-10-11", Event: eventCarried, At: dayEleven, ID: 1, From: alpha, To: gamma, Kind: kindMail, Subject: "unread", ExpectReply: true}}
		if got := carriedEntries(p, 1); !reflect.DeepEqual(got, wantMail) {
			t.Errorf("%s: carried entries of message 1 = %+v, want %+v", label, got, wantMail)
		}
		wantInject := []LogEntry{{Day: "2026-10-11", Event: eventCarried, At: dayEleven, ID: 3, From: alpha, To: beta, Kind: kindInject, Subject: "/clear"}}
		if got := carriedEntries(p, 3); !reflect.DeepEqual(got, wantInject) {
			t.Errorf("%s: carried entries of inject 3 = %+v, want %+v", label, got, wantInject)
		}
		if hold := p.holds[beta]; hold == nil || hold.Owner != alpha || !hold.Expires.Equal(renewedPast) {
			t.Errorf("%s: hold on %s = %+v, want owner %s with the renewed expiry %v", label, beta, hold, alpha, renewedPast)
		}
		wantHold := []LogEntry{{Day: "2026-10-11", Event: eventCarried, At: dayEleven, To: beta, By: alpha}}
		if got := carriedEntries(p, 0); !reflect.DeepEqual(got, wantHold) {
			t.Errorf("%s: carried entries of the live hold = %+v, want %+v", label, got, wantHold)
		}
	}
	check("the writer's pool", state)
	refolded, err := foldJournal(dir)
	if err != nil {
		t.Fatalf("foldJournal after retention: %v", err)
	}
	check("the refolded journal", refolded)

	// A crash between the carry and the deletion leaves the old file beside the carried records: the entries fold once.
	if err := os.WriteFile(filepath.Join(dir, "2026-10-01.jsonl"), dayOne, 0o644); err != nil {
		t.Fatalf("restore day one: %v", err)
	}
	crashed, err := foldJournal(dir)
	if err != nil {
		t.Fatalf("foldJournal after a crash between carry and delete: %v", err)
	}
	wantCrashed := map[int64]messageShape{
		1: {Holder: gamma, Path: []string{beta}, Status: StatusUnread},
		2: {Holder: beta, Status: StatusRead},
		5: {Holder: beta, Status: StatusUnread},
		6: {Holder: beta, Status: StatusUnread},
	}
	if got := shapesOf(crashed); !reflect.DeepEqual(got, wantCrashed) {
		t.Errorf("after a crash between carry and delete: messages = %+v, want %+v", got, wantCrashed)
	}
	if crashed.injects[3] == nil || crashed.injects[3].Consumed != 30*time.Second {
		t.Errorf("after a crash between carry and delete: inject 3 = %+v, want one entry with its consumed TTL", crashed.injects[3])
	}

	// Message 1, still unread and carried in day eleven's file, is carried again once that file is past retention.
	// The earlier carry's entry goes with its deleted file, so the carry of the day just opened is the one the log shows.
	dayNineteen := journalEpoch.AddDate(0, 0, 18)
	clock.now = dayNineteen
	appendRecord(record{Event: eventPosted, ID: 7, From: alpha, To: beta, Body: "later"})
	wantLater := []LogEntry{{Day: "2026-10-19", Event: eventCarried, At: dayNineteen, ID: 1, From: alpha, To: gamma, Kind: kindMail, Subject: "unread", ExpectReply: true}}
	if got := carriedEntries(state, 1); !reflect.DeepEqual(got, wantLater) {
		t.Errorf("the writer's pool after a second carry: carried entries of message 1 = %+v, want %+v", got, wantLater)
	}
	refoldedLater, err := foldJournal(dir)
	if err != nil {
		t.Fatalf("foldJournal after the second retention: %v", err)
	}
	if got := carriedEntries(refoldedLater, 1); !reflect.DeepEqual(got, wantLater) {
		t.Errorf("the refolded journal after a second carry: carried entries of message 1 = %+v, want %+v", got, wantLater)
	}

	t.Run("a chaseable message, an unread chase and a program's read are carried, and no carry makes CREEL a mailbox", func(t *testing.T) {
		chaseDir := filepath.Join(t.TempDir(), "journal")
		chaseClock := &testClock{now: journalEpoch}
		chasePool := newPool()
		chaseWriter, err := openJournal(chaseDir, chaseClock, chasePool)
		if err != nil {
			t.Fatalf("openJournal: %v", err)
		}
		t.Cleanup(func() { _ = chaseWriter.close() })
		for _, rec := range []record{
			{Event: eventPosted, ID: 1, From: alpha, To: beta, Body: "question", ExpectReply: true},
			{Event: eventRead, ID: 1, By: beta},
			{Event: eventChaseAged, ID: 1, ConsumedSeconds: 600},
			{Event: eventPosted, ID: 2, From: "ly:CREEL", To: beta, Body: "chase", Chase: 1, Chased: 1, ConsumedSeconds: 600},
			{Event: eventChased, ID: 1, To: beta, Chase: 1},
			{Event: eventPosted, ID: 3, From: "ly:CREEL", To: "ly:BATTEN", Body: "sender notice"},
			{Event: eventRead, By: "ly:WEAVER"},
			// Messages 5 and 7 stay unread: beta answers one without reading it, and the asker of the other goes.
			{Event: eventPosted, ID: 5, From: alpha, To: beta, Body: "answered unread", ExpectReply: true},
			{Event: eventPosted, Kind: kindReply, ID: 6, From: beta, To: alpha, Body: "answer", ReplyTo: 5},
			{Event: eventPosted, ID: 7, From: gamma, To: beta, Body: "settled unread", ExpectReply: true},
			{Event: eventUnanswered, ID: 7, To: beta, Reason: UnansweredAskerGone},
		} {
			if err := chaseWriter.append(rec); err != nil {
				t.Fatalf("append %s: %v", rec.Event, err)
			}
		}
		// Day eleven puts day one past seven days.
		chaseClock.now = journalEpoch.AddDate(0, 0, 10)
		if err := chaseWriter.append(record{Event: eventPosted, ID: 8, From: alpha, To: beta, Body: "new"}); err != nil {
			t.Fatalf("append: %v", err)
		}
		refolded, err := foldJournal(chaseDir)
		if err != nil {
			t.Fatalf("foldJournal after retention: %v", err)
		}
		for label, p := range map[string]*pool{"the writer's pool": chasePool, "the refolded journal": refolded} {
			msg := p.messages[1]
			if msg == nil || msg.Holder != beta || msg.Status != StatusRead || !msg.ReadAt.Equal(journalEpoch) || !isChaseable(msg) {
				t.Fatalf("%s: message 1 = %+v; want it carried read and still chaseable with beta", label, msg)
			}
			if msg.ChaseConsumed != 10*time.Minute || msg.ChaseMark != 10*time.Minute || msg.Chases != 1 || p.chased[1] != 1 {
				t.Errorf("%s: message 1 clock %v, mark %v, chases %d, highest chased %d; want 10m, 10m, 1, 1", label, msg.ChaseConsumed, msg.ChaseMark, msg.Chases, p.chased[1])
			}
			if chase := p.messages[2]; chase == nil || chase.Holder != beta || chase.Status != StatusUnread || chase.ChaseOf != 1 {
				t.Errorf("%s: chase = %+v; want it carried unread with beta, chasing message 1", label, chase)
			}
			if notice := p.messages[3]; notice == nil || notice.Holder != "ly:BATTEN" || notice.Status != StatusUnread {
				t.Errorf("%s: sender notice = %+v; want it carried unread with ly:BATTEN", label, notice)
			}
			if answered := p.messages[5]; answered == nil || answered.Status != StatusUnread || !answered.Replied || isOpenQuestion(answered) {
				t.Errorf("%s: message 5 = %+v; want it carried unread, replied and no open question", label, answered)
			}
			if settled := p.messages[7]; settled == nil || settled.Status != StatusUnread || settled.Unanswered != UnansweredAskerGone || isOpenQuestion(settled) {
				t.Errorf("%s: message 7 = %+v; want it carried unread, settled %s and no open question", label, settled, UnansweredAskerGone)
			}
			if _, read := p.readers["ly:WEAVER"]; !read || !p.programs["ly:WEAVER"] {
				t.Errorf("%s: readers = %v and programs = %v; want the program whose only read is past retention still in both", label, p.readers, p.programs)
			}
			if p.programs["ly:CREEL"] {
				t.Errorf("%s: programs = %v; want no ly:CREEL, the condition a post to it is refused as an unknown receiver on", label, p.programs)
			}
		}
	})

	// Retention carries a pending outbound message and an inbound message, and no settled outbound message.
	// A carried line beside its original folds to one entry.
	t.Run("mail across hubs", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "journal")
		clock := &testClock{now: journalEpoch}
		state := newPool()
		writer, err := openJournal(dir, clock, state)
		if err != nil {
			t.Fatalf("openJournal: %v", err)
		}
		t.Cleanup(func() { _ = writer.close() })
		postedAt := journalEpoch.Add(123456789 * time.Nanosecond)
		remotePosted := journalEpoch.Add(-time.Hour)
		for _, rec := range []record{
			{Event: eventOutbound, At: postedAt, ID: 1, From: alpha, To: remoteOrch, ReceivingHub: remoteHub, Kind: kindReply, Body: "pending", ReplyTo: 9, Answers: 8, ExpectReply: true},
			{Event: eventOutbound, ID: 2, From: alpha, To: remoteOrch, ReceivingHub: remoteHub, Body: "delivered"},
			{Event: eventRemoteDelivered, ID: 2, RemoteID: 40},
			{Event: eventOutbound, ID: 3, From: alpha, To: remoteOrch, ReceivingHub: remoteHub, Body: "returned"},
			{Event: eventOutboundReturned, ID: 3, Reason: "no-hub"},
			{Event: eventInbound, ID: 4, From: remoteOrch, To: beta, Body: "unread", SendingHub: remoteHub, SendingRepository: "Owner/xx-repo", SendingID: 12, Trusted: true, RemotePosted: remotePosted, DeliveredTo: beta},
			{Event: eventInbound, ID: 5, From: remoteOrch, To: beta, Body: "read", SendingHub: remoteHub, SendingID: 13, RemotePosted: remotePosted, DeliveredTo: beta, ExpectReply: true},
			{Event: eventRead, ID: 5, By: beta},
			{Event: eventChaseAged, ID: 5, ConsumedSeconds: 600},
			{Event: eventMachineOutbound, ID: 11, From: alpha, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "pending machine mail"},
			{Event: eventMachineHeld, ID: 11, Reason: "no-token"},
			{Event: eventMachineHeld, ID: 11, Reason: "not-approved"},
			{Event: eventMachineOutbound, ID: 12, From: alpha, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "delivered machine mail"},
			{Event: eventMachineDelivered, ID: 12, SlackTS: "1700000000.000100"},
			{Event: eventMachineOutbound, ID: 13, From: alpha, To: remoteMachineOrch, ReceivingMachine: remoteMachine, Body: "returned machine mail"},
			{Event: eventMachineReturned, ID: 13, Reason: "hour-ended"},
			{Event: eventMachineInbound, ID: 14, From: remoteMachineOrch, To: beta, Body: "machine unread", SendingMachine: remoteMachine, SendingID: 41, Trusted: true, RemotePosted: remotePosted, DeliveredTo: beta},
		} {
			if err := writer.append(rec); err != nil {
				t.Fatalf("append %s: %v", rec.Event, err)
			}
		}
		dayOne, err := os.ReadFile(filepath.Join(dir, "2026-10-01.jsonl"))
		if err != nil {
			t.Fatalf("read day one: %v", err)
		}
		// Day eleven puts day one past seven days.
		clock.now = journalEpoch.AddDate(0, 0, 10)
		if err := writer.append(record{Event: eventPosted, ID: 6, From: alpha, To: beta, Body: "new"}); err != nil {
			t.Fatalf("append: %v", err)
		}

		check := func(label string, p *pool, wantHubOutbound, wantMachineOutbound int) {
			t.Helper()
			hubOutbound, machineOutbound := 0, 0
			for _, entry := range p.outbound {
				if entry.ReceivingHub == remoteHub && entry.ReceivingMachine == "" {
					hubOutbound++
				}
				if entry.ReceivingMachine == remoteMachine && entry.ReceivingHub == "" {
					machineOutbound++
				}
			}
			if hubOutbound != wantHubOutbound || machineOutbound != wantMachineOutbound || len(p.outbound) != wantHubOutbound+wantMachineOutbound {
				t.Errorf("%s: outbound = %+v, want %d entries for %s and %d for %s", label, p.outbound, wantHubOutbound, remoteHub, wantMachineOutbound, remoteMachine)
			}
			machinePending := p.outbound[11]
			if machinePending == nil || machinePending.State != outboundPending || machinePending.ReceivingMachine != remoteMachine ||
				machinePending.HoldReason != "not-approved" || !machinePending.Posted.Equal(journalEpoch) || machinePending.To != remoteMachineOrch {
				t.Errorf("%s: outbound message 11 = %+v, want it pending for %s, holding for not-approved", label, machinePending, remoteMachine)
			}
			machineUnread := p.messages[14]
			if machineUnread == nil || machineUnread.Status != StatusUnread || machineUnread.SendingMachine != remoteMachine || machineUnread.SendingID != 41 || !machineUnread.Trusted ||
				!machineUnread.RemotePosted.Equal(remotePosted) || machineUnread.DeliveredTo != beta || machineUnread.SendingHub != "" {
				t.Errorf("%s: machine-inbound message = %+v, want it back unread with its sending machine and id", label, machineUnread)
			}
			pending := p.outbound[1]
			if pending == nil || pending.State != outboundPending || !pending.Posted.Equal(postedAt) || pending.ReceivingHub != remoteHub ||
				pending.ReplyTo != 9 || pending.Answers != 8 || pending.Kind != kindReply || !pending.ExpectReply || pending.To != remoteOrch {
				t.Errorf("%s: outbound message 1 = %+v, want it pending, posted at %v, for %s, replying to 9 and answering 8", label, pending, postedAt, remoteHub)
			}
			unread, read := p.messages[4], p.messages[5]
			if unread == nil || unread.Status != StatusUnread || unread.SendingHub != remoteHub || unread.SendingID != 12 || unread.SendingRepository != "Owner/xx-repo" || !unread.Trusted || !unread.RemotePosted.Equal(remotePosted) || unread.DeliveredTo != beta || !unread.Posted.Equal(journalEpoch) {
				t.Errorf("%s: unread inbound message = %+v, want it back with its hub fields and its original time", label, unread)
			}
			if read == nil || read.Status != StatusRead || !read.ReadAt.Equal(journalEpoch) || read.ChaseConsumed != 10*time.Minute || read.SendingID != 13 || read.SendingRepository != "" || read.Trusted || !isChaseable(read) {
				t.Errorf("%s: read inbound message = %+v, want it back read, chaseable, with its read time, chase clock and hub fields", label, read)
			}
			if len(p.messages) != 4 {
				t.Errorf("%s: messages = %+v, want only 4, 5, 6 and 14", label, shapesOf(p))
			}
		}
		check("the writer's pool", state, 1, 1)
		dayElevenFile, err := os.ReadFile(filepath.Join(dir, "2026-10-11.jsonl"))
		if err != nil {
			t.Fatalf("read day eleven: %v", err)
		}
		carriedOf := map[int64]string{}
		for _, raw := range strings.Split(string(dayElevenFile), "\n") {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			rec, err := parseRecord([]byte(raw))
			if err != nil {
				t.Fatalf("parse %q: %v", raw, err)
			}
			if rec.Event == eventCarried {
				carriedOf[rec.ID] = rec.Of
			}
		}
		if carriedOf[1] != eventOutbound || carriedOf[11] != eventMachineOutbound {
			t.Errorf("carried messages 1 and 11 are of %q and %q, want %q and %q", carriedOf[1], carriedOf[11], eventOutbound, eventMachineOutbound)
		}
		if got := carriedEntries(state, 11); len(got) != 1 || got[0].ReceivingMachine != remoteMachine || got[0].Kind != kindMail || got[0].Reason != "not-approved" {
			t.Errorf("carried entries of machine-outbound message 11 = %+v, want one showing its receiving machine and last hold reason", got)
		}
		if got := carriedEntries(state, 14); len(got) != 1 || got[0].SendingMachine != remoteMachine || got[0].SendingID != 41 || got[0].Kind != kindMail {
			t.Errorf("carried entries of machine-inbound message 14 = %+v, want one showing its sending machine and id", got)
		}
		if got := carriedEntries(state, 4); len(got) != 1 || got[0].SendingHub != remoteHub || got[0].SendingID != 12 || got[0].Kind != kindMail {
			t.Errorf("carried entries of inbound message 4 = %+v, want one showing its sending hub and id", got)
		}
		if got := carriedEntries(state, 1); len(got) != 1 || got[0].ReceivingHub != remoteHub || got[0].Kind != kindReply || got[0].Answers != 8 {
			t.Errorf("carried entries of outbound message 1 = %+v, want one showing its receiving hub and the id it answers", got)
		}
		refolded, err := foldJournal(dir)
		if err != nil {
			t.Fatalf("foldJournal after retention: %v", err)
		}
		check("the refolded journal", refolded, 1, 1)

		// A crash between the carry and the deletion leaves the old file beside the carried lines:
		// each entry folds once, and the settled outbound messages return with it.
		if err := os.WriteFile(filepath.Join(dir, "2026-10-01.jsonl"), dayOne, 0o644); err != nil {
			t.Fatalf("restore day one: %v", err)
		}
		crashed, err := foldJournal(dir)
		if err != nil {
			t.Fatalf("foldJournal after a crash between carry and delete: %v", err)
		}
		check("after a crash between carry and delete", crashed, 3, 3)
	})
}

//lym:seam internal/creelengine#Message
//lym:seam internal/creelengine#outboundEntry
//lym:seam internal/creelengine#injectEntry
//lym:seam internal/creelengine#Command
func TestRetention_KeepsEveryFieldOfACarriedEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const oldDay, carryDay = "2026-10-01", "2026-10-11"
	number := int64(100)

	var unread, read Message
	for _, msg := range []*Message{&unread, &read} {
		fillFields(t, reflect.ValueOf(msg).Elem(), &number)
		// The subject is no field of the journal: it is read off the body.
		msg.Subject = msg.Body
		// Only an ended message has this mark, and neither of these has ended.
		msg.EndTold = false
	}
	// Only a read message has a read time and a chase clock, and the message read below keeps them.
	unread.Status = StatusUnread
	unread.ReadAt, unread.ChaseConsumed, unread.ChaseMark, unread.Chases = time.Time{}, 0, 0, 0
	// A read message is carried only while it is neither answered nor settled; the unread one keeps both marks.
	read.Status, read.Holder = StatusRead, beta
	read.Replied, read.Unanswered = false, ""

	var sent outboundEntry
	fillFields(t, reflect.ValueOf(&sent).Elem(), &number)
	// Only a settled message has these five.
	sent.State = outboundPending
	sent.RemoteID, sent.Reason, sent.SlackTS, sent.WaitNoticed, sent.RemoteEnd = 0, "", "", false, ""

	// A delivered question to another hub is carried until a reply or an end comes.
	var asked outboundEntry
	fillFields(t, reflect.ValueOf(&asked).Elem(), &number)
	asked.State = outboundDelivered
	asked.ReceivingMachine, asked.HoldReason, asked.Reason, asked.SlackTS, asked.Replied, asked.RemoteEnd = "", "", "", "", false, ""

	// An ended message from another hub is carried until that hub took the word.
	var undelivered, unanswered Message
	for _, msg := range []*Message{&undelivered, &unanswered} {
		fillFields(t, reflect.ValueOf(msg).Elem(), &number)
		msg.Subject = msg.Body
		msg.EndTold, msg.Replied, msg.SendingMachine = false, false, ""
	}
	undelivered.Status, undelivered.Unanswered = StatusUndelivered, ""
	undelivered.ReadAt, undelivered.ChaseConsumed, undelivered.ChaseMark, undelivered.Chases = time.Time{}, 0, 0, 0
	unanswered.Status = StatusRead

	var inject injectEntry
	fillFields(t, reflect.ValueOf(&inject).Elem(), &number)
	// An inject with an outcome is finished and is not carried.
	inject.Outcome = injectQueued

	entriesFrom := func(day string) (map[int64]*Message, map[int64]*outboundEntry, map[int64]*injectEntry) {
		unread, read, undelivered, unanswered := unread, read, undelivered, unanswered
		sent, asked, inject := sent, asked, inject
		unread.origin, read.origin, undelivered.origin, unanswered.origin = day, day, day, day
		sent.origin, asked.origin, inject.origin = day, day, day
		return map[int64]*Message{unread.ID: &unread, read.ID: &read, undelivered.ID: &undelivered, unanswered.ID: &unanswered},
			map[int64]*outboundEntry{sent.ID: &sent, asked.ID: &asked}, map[int64]*injectEntry{inject.ID: &inject}
	}
	state := newPool()
	state.messages, state.outbound, state.injects = entriesFrom(oldDay)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, oldDay+journalSuffix), []byte(recordLine(t, record{Event: eventHighWater, ID: number})+"\n"), 0o644); err != nil {
		t.Fatalf("write day one: %v", err)
	}
	writer, err := openJournal(dir, &testClock{now: journalEpoch.AddDate(0, 0, 10)}, state)
	if err != nil {
		t.Fatalf("openJournal: %v", err)
	}
	t.Cleanup(func() { _ = writer.close() })
	if err := writer.append(record{Event: eventInterrupted, By: alpha, To: beta}); err != nil {
		t.Fatalf("append: %v", err)
	}
	refolded, err := foldJournal(dir)
	if err != nil {
		t.Fatalf("foldJournal after retention: %v", err)
	}

	wantMessages, wantOutbound, wantInjects := entriesFrom(carryDay)
	for label, p := range map[string]*pool{"the writer's pool": state, "the refolded journal": refolded} {
		checkEntries(t, label+": messages", p.messages, wantMessages)
		checkEntries(t, label+": outbound", p.outbound, wantOutbound)
		checkEntries(t, label+": injects", p.injects, wantInjects)
	}
}

// fillFields sets every field of the struct value to a value that is not zero,
// and that no other field has unless it is a bool.
// Each number set comes from counting number up.
// The one field it leaves alone is an entry's origin, the day of the file the entry stands in.
func fillFields(t *testing.T, value reflect.Value, number *int64) {
	t.Helper()
	for i := range value.NumField() {
		name, field := value.Type().Field(i).Name, value.Field(i)
		if name == "origin" {
			continue
		}
		if !field.CanSet() {
			t.Fatalf("%s.%s is unexported, so the test cannot fill it", value.Type(), name)
		}
		*number++
		switch target := field.Addr().Interface().(type) {
		case *time.Time:
			*target = journalEpoch.Add(time.Duration(*number) * time.Hour)
			continue
		case *time.Duration:
			*target = time.Duration(*number) * time.Minute
			continue
		case *[]string:
			*target = []string{fmt.Sprintf("%s %d", name, *number)}
			continue
		}
		switch field.Kind() {
		case reflect.String:
			field.SetString(fmt.Sprintf("%s %d", name, *number))
		case reflect.Int, reflect.Int64:
			field.SetInt(*number)
		case reflect.Bool:
			field.SetBool(true)
		case reflect.Struct:
			fillFields(t, field, number)
		default:
			t.Fatalf("%s.%s has type %s, which the test cannot fill", value.Type(), name, field.Type())
		}
	}
}

// checkEntries reports each entry of got that differs from the one want has under its id.
// It also reports each id only one of them has.
func checkEntries[E any](t *testing.T, label string, got, want map[int64]*E) {
	t.Helper()
	for id, entry := range want {
		if got[id] == nil {
			t.Errorf("%s: no entry %d, want %+v", label, id, *entry)
		} else if !reflect.DeepEqual(got[id], entry) {
			t.Errorf("%s: entry %d =\n%+v, want\n%+v", label, id, *got[id], *entry)
		}
	}
	for id, entry := range got {
		if want[id] == nil {
			t.Errorf("%s: entry %d = %+v, want none", label, id, *entry)
		}
	}
}

// carriedEntries returns the carried entries of the log for id, oldest first;
// id 0 selects the entries of holds.
func carriedEntries(p *pool, id int64) []LogEntry {
	var carried []LogEntry
	for _, entry := range p.events {
		if entry.Event == eventCarried && entry.ID == id {
			carried = append(carried, entry)
		}
	}
	return carried
}
