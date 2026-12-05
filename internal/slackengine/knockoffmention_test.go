// knockoffmention_test.go pins which outbound posts mention the configured operator, over the outbound harness.

package slackengine_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOutboundRead_KnockOffPostMentionsTheOperator(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		program = "ly:DOBBY"
		window  = 30 * time.Minute
		keyed   = "[operator] knock-off task Plan-Write/1: halted"
		keyedB  = "[operator] knock-off task Plan-Write/2: halted again"
		keyless = "[operator] knock-off task: a scope change"
		// noColon is a keyless first line with nothing after the slug, so only the line's end closes its header.
		noColon = "[operator] knock-off task"
	)
	mentioned := func(text string) string { return "<@" + testOperator + "> " + text }

	// step is one message posted in a read of its own, after the clock moved by after.
	// A step with the id of an earlier one redelivers that message; one with no id takes its place in the row.
	type step struct {
		from, body string
		after      time.Duration
		id         int64
		failPost   bool
	}
	tests := []struct {
		name  string
		steps []step
		// noOperator configures no operator, and windowErr fails the window's read.
		noOperator, windowErr bool
		want                  []string
	}{
		{
			name:  "AMultiLineBodyIsReadByItsFirstLine",
			steps: []step{{from: program, body: noColon + "\nmore"}, {from: program, body: noColon + "\nother", after: time.Minute}},
			want:  []string{mentioned(noColon + "\nmore"), noColon + "\nother"},
		},
		{
			name:       "NoConfiguredOperatorMentionsNoOne",
			steps:      []step{{from: program, body: keyed}},
			noOperator: true,
			want:       []string{keyed},
		},
		{
			name:      "AnUnreadableWindowMentionsOnEveryPost",
			steps:     []step{{from: program, body: keyed}, {from: program, body: keyed, after: time.Minute}},
			windowErr: true,
			want:      []string{mentioned(keyed), mentioned(keyed)},
		},
		{
			name:  "AFailedPostRecordsNoMentionSoItsRetryMentions",
			steps: []step{{from: program, body: keyed, id: 1, failPost: true}, {from: program, body: keyed, id: 1, after: time.Minute}},
			want:  []string{mentioned(keyed)},
		},
		{
			name:  "FromAnOrchAndFromAProgram",
			steps: []step{{from: primeOrch, body: keyed}, {from: program, body: keyedB}},
			want:  []string{mentioned(keyed), mentioned(keyedB)},
		},
		{
			name:  "ASecondPostOfTheSameSlugAndKeyWithinTheWindowMentionsNoOne",
			steps: []step{{from: program, body: keyed}, {from: primeOrch, body: keyed, after: 10 * time.Minute}},
			want:  []string{mentioned(keyed), keyed},
		},
		{
			name:  "TheSameKeyPastTheWindowMentionsAgain",
			steps: []step{{from: program, body: keyed}, {from: primeOrch, body: keyed, after: window}},
			want:  []string{mentioned(keyed), mentioned(keyed)},
		},
		{
			name:  "AKeylessPostDedupsAgainstAnEarlierKeylessOne",
			steps: []step{{from: primeOrch, body: keyless}, {from: primeOrch, body: keyless, after: time.Minute}},
			want:  []string{mentioned(keyless), keyless},
		},
		{
			name:  "AKeylessPostAfterAKeyedOneOfTheSlugMentions",
			steps: []step{{from: program, body: keyed}, {from: primeOrch, body: keyless, after: time.Minute}},
			want:  []string{mentioned(keyed), mentioned(keyless)},
		},
		{
			name:  "ADistinctSecondHaltOfTheSlugWithinTheWindowMentions",
			steps: []step{{from: program, body: keyed}, {from: program, body: keyedB, after: time.Minute}},
			want:  []string{mentioned(keyed), mentioned(keyedB)},
		},
		{
			name:  "AnEarlierSevereHaltPostMentionsTheOperator",
			steps: []step{{from: primeOrch, body: "[operator] severe halt task Plan-Write/9: halted"}},
			want:  []string{mentioned("[operator] severe halt task Plan-Write/9: halted")},
		},
		{
			name: "OtherOperatorLinesAndRemindersMentionNoOne",
			steps: []step{
				{from: primeOrch, body: "[operator] split ready task: attach"},
				{from: primeOrch, body: "[operator] merge ready beam: url"},
				{from: primeOrch, body: "[operator] held task: findings open"},
				{from: program, body: "task: knock-off Plan-Write/1 open for 30 minutes"},
			},
			want: []string{
				"[operator] split ready task: attach", "[operator] merge ready beam: url",
				"[operator] held task: findings open", "task: knock-off Plan-Write/1 open for 30 minutes",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newOutboundHarness(t)
			h.hub.set(func(h *fakeHub) {
				h.mentionWindow = window
				if tt.windowErr {
					h.mentionWindowErr = errors.New("unread")
				}
			})
			if tt.noOperator {
				if err := slackengine.WriteSetup(h.geom.SetupPath, slackengine.Setup{}); err != nil {
					t.Fatalf("WriteSetup = %v", err)
				}
			}
			for i, s := range tt.steps {
				h.clock.Advance(s.after)
				id := s.id
				if id == 0 {
					id = int64(i + 1)
				}
				h.mailbox.scriptReadWait(readStep{messages: []creelengine.Message{h.mailFrom(id, s.from, s.body)}})
				if s.failPost {
					h.slack.failures["PostAs"] = []error{errors.New("slack down")}
					if _, err := h.read(); err == nil {
						t.Fatal("Read() = nil; want the failed post's error")
					}
					continue
				}
				h.mustRead()
			}
			var got []string
			for _, posted := range h.slack.postedTexts() {
				got = append(got, posted.Text)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("posted texts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
