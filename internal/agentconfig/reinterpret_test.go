// reinterpret_test.go covers RenameBoardPolicySkill over hub config bytes.

package agentconfig_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRenameBoardPolicySkill pins the rename in a skill list and in a command line.
// It also pins that a file naming no such skill is left alone.
func TestRenameBoardPolicySkill(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		input       string
		want        string
		wantRewrote string
	}{
		{
			name:        "SkillList",
			input:       "skills:\n  orch: [scribe:prose, ly:board, ly:board-policy]\n",
			want:        "skills:\n  orch: [scribe:prose, ly:board, board-policy]\n",
			wantRewrote: "occurrences: 1",
		},
		{
			name:        "CommandLine",
			input:       "run: \"lym shuttle open --skill ly:board-policy --skill ly:board\"\nother: \"--skill ly:board-policy\"\n",
			want:        "run: \"lym shuttle open --skill board-policy --skill ly:board\"\nother: \"--skill board-policy\"\n",
			wantRewrote: "occurrences: 2",
		},
		{
			name:  "LongerNameWithTheRetiredPrefix",
			input: "skills:\n  orch: [ly:board-policy-extra]\n",
			want:  "skills:\n  orch: [ly:board-policy-extra]\n",
		},
		{
			name:  "LongerNameEndingWithTheRetiredName",
			input: "skills:\n  orch: [xly:board-policy]\n",
			want:  "skills:\n  orch: [xly:board-policy]\n",
		},
		{
			name:        "NameAtEndOfFile",
			input:       "skill: ly:board-policy",
			want:        "skill: board-policy",
			wantRewrote: "occurrences: 1",
		},
		{name: "NoRetiredSkill", input: "skills:\n  orch: [ly:board, board-policy]\n", want: "skills:\n  orch: [ly:board, board-policy]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rewritten, rewrote, flagged, err := agentconfig.RenameBoardPolicySkill([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("RenameBoardPolicySkill(%q): %v", tt.input, err)
			}
			if string(rewritten) != tt.want {
				t.Errorf("RenameBoardPolicySkill(%q) rewritten = %q; want %q", tt.input, rewritten, tt.want)
			}
			if tt.wantRewrote == "" && len(rewrote) != 0 {
				t.Errorf("RenameBoardPolicySkill(%q) rewrote = %v; want none", tt.input, rewrote)
			}
			if tt.wantRewrote != "" && (len(rewrote) != 1 || !strings.Contains(rewrote[0], tt.wantRewrote)) {
				t.Errorf("RenameBoardPolicySkill(%q) rewrote = %v; want one line naming %q", tt.input, rewrote, tt.wantRewrote)
			}
			if len(flagged) != 0 {
				t.Errorf("RenameBoardPolicySkill(%q) flagged = %v; want none", tt.input, flagged)
			}
		})
	}
}
