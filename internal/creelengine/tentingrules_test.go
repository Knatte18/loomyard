// tentingrules_test.go tables the judgements of a tented sender's mail, its Slack budget and whether a sender is tented.

package creelengine

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTentingRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Send", func(t *testing.T) {
		t.Parallel()
		const refused = "creel: ly:impl runs inside a tent and ly:review does not, " +
			"and creel carries no mail from a tented sender to an untented strand; nothing was posted; way forward: relaunch ly:review"
		tests := []struct {
			name     string
			facts    tentedSendFacts
			wantRead bool
			wantErr  string
		}{
			{name: "UntentedSender", facts: tentedSendFacts{}},
			{name: "TentedSenderAsksForTheReceiver", facts: tentedSendFacts{senderTented: true}, wantRead: true},
			{name: "ReceiverIsNoStrand", facts: tentedSendFacts{senderTented: true, receiverRead: true}},
			{name: "ReceiverTented", facts: tentedSendFacts{senderTented: true, receiverRead: true, isStrand: true, tented: true}},
			{name: "ReceiverUntented", facts: tentedSendFacts{senderTented: true, receiverRead: true, isStrand: true}, wantErr: refused},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				wayForward := func(receiver string) string { return "relaunch " + receiver }
				read, err := judgeTentedSend(tt.facts, "ly:impl", "ly:review", wayForward)
				got := ""
				if err != nil {
					got = err.Error()
				}
				if read != tt.wantRead || got != tt.wantErr {
					t.Errorf("judgeTentedSend(%+v) = %v, %q; want %v, %q", tt.facts, read, got, tt.wantRead, tt.wantErr)
				}
			})
		}
	})

	t.Run("SlackBudget", func(t *testing.T) {
		t.Parallel()
		const refused = "creel: this post's 30 bytes would bring the hub's tented senders past the 100 bytes " +
			"creel.tented_slack_daily_bytes lets them post to Slack on 2026-01-02, of which 80 are spent; nothing was posted; " +
			"way forward: the operator raises creel.tented_slack_daily_bytes, or the hub waits for the next UTC day"
		tests := []struct {
			name         string
			budget       slackBudget
			want         slackBudget
			wantSentinel error
			wantRepeat   bool
		}{
			{
				name:   "ACountOfAnotherDayStartsAfresh",
				budget: slackBudget{Day: "2026-01-01", Bytes: 90, Refused: true},
				want:   slackBudget{Day: "2026-01-02", Bytes: 30},
			},
			{
				name:   "APostThatFitsExactlyIsCounted",
				budget: slackBudget{Day: "2026-01-02", Bytes: 70},
				want:   slackBudget{Day: "2026-01-02", Bytes: 100},
			},
			{
				name:         "TheFirstRefusalOfADay",
				budget:       slackBudget{Day: "2026-01-02", Bytes: 80},
				want:         slackBudget{Day: "2026-01-02", Bytes: 80, Refused: true},
				wantSentinel: ErrTentedSlackBudget,
			},
			{
				name:         "ALaterRefusalOfADay",
				budget:       slackBudget{Day: "2026-01-02", Bytes: 80, Refused: true},
				want:         slackBudget{Day: "2026-01-02", Bytes: 80, Refused: true},
				wantSentinel: ErrTentedSlackBudgetRepeat,
				wantRepeat:   true,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := judgeSlackBudget(tt.budget, "2026-01-02", 30, 100, "creel.tented_slack_daily_bytes")
				if got != tt.want {
					t.Errorf("judgeSlackBudget(%+v) = %+v; want %+v", tt.budget, got, tt.want)
				}
				if tt.wantSentinel == nil {
					if err != nil {
						t.Errorf("judgeSlackBudget(%+v) error = %v; want none", tt.budget, err)
					}
					return
				}
				if err == nil || err.Error() != refused {
					t.Errorf("judgeSlackBudget(%+v) error = %v; want %q", tt.budget, err, refused)
				}
				if !errors.Is(err, tt.wantSentinel) || errors.Is(err, ErrTentedSlackBudgetRepeat) != tt.wantRepeat {
					t.Errorf("judgeSlackBudget(%+v) error = %v; want sentinel %v", tt.budget, err, tt.wantSentinel)
				}
			})
		}
	})

	t.Run("Sender", func(t *testing.T) {
		t.Parallel()
		namespaced := senderTentFacts{linux: true, tentingSeam: true, namespaceRead: true}
		inNoPane := func(unreadable string) senderTentFacts {
			facts := namespaced
			facts.paneRead, facts.unreadable = true, unreadable
			return facts
		}
		inPane := namespaced
		inPane.paneRead, inPane.paneFound = true, true
		noSeam := inPane
		noSeam.tentingSeam = false
		unreadableRecord := inPane
		unreadableRecord.recordRead, unreadableRecord.recordUnreadable = true, true
		tentedRecord := inPane
		tentedRecord.recordRead, tentedRecord.recordTented = true, true
		untentedRecord := inPane
		untentedRecord.recordRead = true

		tests := []struct {
			name       string
			facts      senderTentFacts
			wantNext   senderTentRead
			wantTented bool
		}{
			{name: "OffLinux", facts: senderTentFacts{}},
			{name: "NamespaceDue", facts: senderTentFacts{linux: true}, wantNext: senderTentReadNamespace},
			{name: "UnreadableNamespace", facts: senderTentFacts{linux: true, namespaceRead: true, namespaceUnreadable: true}, wantTented: true},
			{name: "OtherNamespace", facts: senderTentFacts{linux: true, namespaceRead: true, otherNamespace: true}, wantTented: true},
			{name: "PaneDue", facts: namespaced, wantNext: senderTentReadPane},
			{name: "InNoPane", facts: inNoPane("")},
			{name: "FailedStrandListing", facts: inNoPane("the hub's strands could not be read (boom)"), wantTented: true},
			{name: "LiveStrandWithNoPanePID", facts: inNoPane("the pane process of ly:impl is unknown"), wantTented: true},
			{name: "NoTentingSeam", facts: noSeam},
			{name: "RecordDue", facts: inPane, wantNext: senderTentReadRecord},
			{name: "UnreadableRecord", facts: unreadableRecord, wantTented: true},
			{name: "TentedRecord", facts: tentedRecord, wantTented: true},
			{name: "UntentedRecord", facts: untentedRecord},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				next, tented := judgeSenderTented(tt.facts)
				if next != tt.wantNext || tented != tt.wantTented {
					t.Errorf("judgeSenderTented(%+v) = %v, %v; want %v, %v", tt.facts, next, tented, tt.wantNext, tt.wantTented)
				}
			})
		}
	})
}
