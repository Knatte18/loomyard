// reinterpret_test.go covers AddTemplateExcludePaths over hub fabric.yaml bytes.

package fabricengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAddTemplateExcludePaths pins that a hub's own list gains the template's paths it lacks, after its own.
// It also pins that a file setting no list, or one holding every path, is left unchanged.
func TestAddTemplateExcludePaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		input       string
		want        string
		wantRewrote string
	}{
		{
			name:        "OwnListLacksPaths",
			input:       "# hub fabric config\npathspec: _lym-extra\nwarp_exclude: CLAUDE.local.md mine.txt # keep mine\npush_interval_s: 30\n",
			want:        "# hub fabric config\npathspec: _lym-extra\nwarp_exclude: CLAUDE.local.md mine.txt AGENTS.override.md .heddle .claude/settings.local.json .claude/skills/board-policy/SKILL.md PATTERN.local.md # keep mine\npush_interval_s: 30\n",
			wantRewrote: "AGENTS.override.md .heddle .claude/settings.local.json .claude/skills/board-policy/SKILL.md PATTERN.local.md",
		},
		{
			name:        "OwnListIsNull",
			input:       "warp_exclude:\n",
			want:        "warp_exclude: CLAUDE.local.md AGENTS.override.md .heddle .claude/settings.local.json .claude/skills/board-policy/SKILL.md PATTERN.local.md\n",
			wantRewrote: "CLAUDE.local.md AGENTS.override.md .heddle .claude/settings.local.json .claude/skills/board-policy/SKILL.md PATTERN.local.md",
		},
		{
			name:        "OwnListIsTilde",
			input:       "warp_exclude: ~\n",
			want:        "warp_exclude: CLAUDE.local.md AGENTS.override.md .heddle .claude/settings.local.json .claude/skills/board-policy/SKILL.md PATTERN.local.md\n",
			wantRewrote: "CLAUDE.local.md AGENTS.override.md .heddle .claude/settings.local.json .claude/skills/board-policy/SKILL.md PATTERN.local.md",
		},
		{
			name:  "OwnListHoldsEveryPath",
			input: "warp_exclude: CLAUDE.local.md AGENTS.override.md .heddle .claude/settings.local.json .claude/skills/board-policy/SKILL.md PATTERN.local.md\n",
			want:  "warp_exclude: CLAUDE.local.md AGENTS.override.md .heddle .claude/settings.local.json .claude/skills/board-policy/SKILL.md PATTERN.local.md\n",
		},
		{name: "NoOwnList", input: "pathspec: _lym\n", want: "pathspec: _lym\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rewritten, rewrote, flagged, err := fabricengine.AddTemplateExcludePaths([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("AddTemplateExcludePaths(%q): %v", tt.input, err)
			}
			if string(rewritten) != tt.want {
				t.Errorf("AddTemplateExcludePaths(%q) rewritten = %q; want %q", tt.input, rewritten, tt.want)
			}
			if tt.wantRewrote == "" && len(rewrote) != 0 {
				t.Errorf("AddTemplateExcludePaths(%q) rewrote = %v; want none", tt.input, rewrote)
			}
			if tt.wantRewrote != "" && (len(rewrote) != 1 || !strings.Contains(rewrote[0], tt.wantRewrote)) {
				t.Errorf("AddTemplateExcludePaths(%q) rewrote = %v; want one line naming %q", tt.input, rewrote, tt.wantRewrote)
			}
			if len(flagged) != 0 {
				t.Errorf("AddTemplateExcludePaths(%q) flagged = %v; want none", tt.input, flagged)
			}
		})
	}
}
