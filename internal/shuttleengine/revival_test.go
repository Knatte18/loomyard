// revival_test.go tables Revival's rewrite of a stored pane line, with and without a tenter wrap.

package shuttleengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRevival(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "AWrappedLineIsUnwrappedBeforeTheFilterReadsIt",
			line: `'/opt/bin/lym' tenter run -- 'sh' -c 'claude --resume '\''s1'\'' --remote-control '\''orch-x'\'''`,
			want: `claude --resume 's1'`,
		},
		{
			name: "AnUnwrappedLineIsOnlyFiltered",
			line: `claude --resume 's1' --remote-control 'orch-x'`,
			want: `claude --resume 's1'`,
		},
	}
	rewrite := Revival(func(line string) string {
		return strings.Replace(line, ` --remote-control 'orch-x'`, "", 1)
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := rewrite(tt.line); got != tt.want {
				t.Errorf("Revival(filter)(%q) = %q; want %q", tt.line, got, tt.want)
			}
		})
	}
}
