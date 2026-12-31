// check_test.go covers the rule text an entry line yields.

package pattern

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEntryRuleText(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		line string
		want string
	}{
		{"BareText", "- `PATTERN-a` — When: the rule.", "When: the rule."},
		{"TestMarker", "- `PATTERN-a` — When: the rule. (test)", "When: the rule."},
		{"Link", "- `PATTERN-a` — When: the rule. — [background](pattern/PATTERN-a.md)", "When: the rule."},
		{"TestMarkerAndLink", "- `PATTERN-a` — When: the rule. (test) — [background](pattern/PATTERN-a.md)", "When: the rule."},
		{"MarkerInsideTextKept", "- `PATTERN-a` — A (test) mid-text stays.", "A (test) mid-text stays."},
		{"NoBacktickedName", "- loose text (test)", "loose text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := EntryRuleText(tt.line); got != tt.want {
				t.Errorf("EntryRuleText(%q) = %q; want %q", tt.line, got, tt.want)
			}
		})
	}
}
