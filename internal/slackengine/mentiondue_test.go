// mentiondue_test.go covers which knock-off posts mention the operator, and what the memory of mentions forgets.

package slackengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOperatorMentionsDue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	start := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	const window = 10 * time.Minute

	// mention is a knock-off recorded as having mentioned the operator, after start.
	type mention struct {
		slug, key string
		after     time.Duration
	}
	tests := []struct {
		name        string
		recorded    []mention
		operator    string
		slug, key   string
		after       time.Duration
		queryWindow time.Duration
		want        bool
	}{
		{name: "NoOperatorMentionsNoOne", slug: "task", key: "stop", queryWindow: window},
		{name: "AFirstKnockOffIsDue", operator: "U1", slug: "task", key: "stop", queryWindow: window, want: true},
		{
			name:     "ARepeatInsideTheWindowIsNotDue",
			recorded: []mention{{slug: "task", key: "stop"}},
			operator: "U1", slug: "task", key: "stop", after: window - time.Second, queryWindow: window,
		},
		{
			name:     "ARepeatAtTheWindowsEndIsDue",
			recorded: []mention{{slug: "task", key: "stop"}},
			operator: "U1", slug: "task", key: "stop", after: window, queryWindow: window, want: true,
		},
		{
			name:     "AnotherKeyIsDue",
			recorded: []mention{{slug: "task", key: "stop"}},
			operator: "U1", slug: "task", key: "other", queryWindow: window, want: true,
		},
		{
			name:     "AKeylessPostIsDue",
			recorded: []mention{{slug: "task", key: "stop"}},
			operator: "U1", slug: "task", queryWindow: window, want: true,
		},
		{
			name:     "ARecordForgetsMentionsOlderThanTheWindow",
			recorded: []mention{{slug: "task", key: "stop"}, {slug: "later", after: window}},
			operator: "U1", slug: "task", key: "stop", after: window, queryWindow: time.Hour, want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mentions operatorMentions
			for _, m := range tt.recorded {
				mentions.record(m.slug, m.key, start.Add(m.after), window)
			}
			got := mentions.due(tt.operator, tt.slug, tt.key, start.Add(tt.after), tt.queryWindow)
			if got != tt.want {
				t.Errorf("due(%q, %q, %q, +%s, %s) = %v; want %v", tt.operator, tt.slug, tt.key, tt.after, tt.queryWindow, got, tt.want)
			}
		})
	}
}
