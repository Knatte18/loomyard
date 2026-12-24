// configchange_test.go covers the wording of config-change events,
// and that an untracked layer's values stay out of it.

package hubevents_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestConfigChangeDraftsWithholdUntrackedLayerValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		layer  string
		before string
		after  string
		want   string
	}{
		{"WorktreeLayerShowsValues", "worktree", "token: old-secret\n", "token: new-secret\n", "slack.token old-secret → new-secret in the worktree layer"},
		{"LocalLayerWithholdsValues", "local", "token: old-secret\n", "token: new-secret\n", "slack.token changed in the local layer; its value is not recorded"},
		{"MachineLayerWithholdsValues", "machine", "", "token: new-secret\n", "slack.token changed in the machine layer; its value is not recorded"},
		{"LocalLayerUnreadableWithholdsParseError", "local", "token: old-secret\n", "token: [new-secret\n", "rewrote the slack config in the local layer (keys unreadable)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			drafts := hubevents.ConfigChangeDrafts("operator", "slack", tt.layer, []byte(tt.before), []byte(tt.after), "rotate")
			if len(drafts) != 1 {
				t.Fatalf("ConfigChangeDrafts(%q) = %d drafts; want 1", tt.layer, len(drafts))
			}
			want := hubevents.Draft{Actor: "operator", Kind: hubevents.KindConfigChange, What: tt.want, Why: "rotate"}
			if drafts[0] != want {
				t.Errorf("ConfigChangeDrafts(%q) = %+v; want %+v", tt.layer, drafts[0], want)
			}
		})
	}
}
