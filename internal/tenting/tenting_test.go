// tenting_test.go covers the reading of a stored pane line that starts tenter and the filter of tenter's own lines.

package tenting_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUnwrap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		line        string
		want        string
		wantWrapped bool
	}{
		{"ALineWithNoStartIsUnchanged", "claude --resume 's1'", "claude --resume 's1'", false},
		{"ReadsTheQuotedLine", `'/opt/bin/lym' tenter run -- 'sh' -c 'A=1 claude '\''go'\'''`, "A=1 claude 'go'", true},
		{"ReadsTheShapeWithoutTheVerb", `'/opt/bin/tenter' run -- 'sh' -c 'A=1 claude '\''go'\'''`, "A=1 claude 'go'", true},
		{
			"SkipsTheConfigDirAndThePlaceholders",
			`TENTER_CONFIG_DIR='/srv/policy' '/opt/bin/lym' tenter run --set 'bolt=/h' --set 'worktree=/w/it'\''s' -- 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{
			"SkipsTheConfigDirAndThePlaceholdersWithoutTheVerb",
			`TENTER_CONFIG_DIR='/srv/policy' '/opt/bin/tenter' run --set 'bolt=/h' --set 'worktree=/w/it'\''s' -- 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{
			"ReadsPastTheVariablesSetInside",
			`'/opt/bin/lym' tenter run --set 'worktree=/w' -- 'env' 'LYM_TENTED=1' 'GOFLAGS=-mod=mod' 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{
			"ReadsPastTheVariablesRemovedInside",
			`'/opt/bin/lym' tenter run --set 'account_dir=/h/.claude' -- 'env' '-u' 'HOME_DIR' 'LYM_TENTED=1' 'QUIET=1' 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{
			"KeepsWhatRunsAfterTenter",
			`'/opt/bin/lym' tenter run -- 'sh' -c 'claude'; : > '/r/m'; 'lym' reed remove --name "$LYM_STRAND_NAME" --detach; exit`,
			`claude; : > '/r/m'; 'lym' reed remove --name "$LYM_STRAND_NAME" --detach; exit`,
			true,
		},
		{
			"ReadsPastAStoredPathThatEndsInTheOuterShells",
			`'/opt/bin/lym' tenter run -- 'env' 'LYM_TENTED=1' 'PATH=/old/bin':"$PATH" 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{"AnEnvLineWithNoInnerShellIsNoStart", `'env' 'A=1' claude`, `'env' 'A=1' claude`, false},
		{"AnUnclosedQuoteIsNoStart", `'/opt/bin/lym' tenter run -- 'sh' -c 'claude`, `'/opt/bin/lym' tenter run -- 'sh' -c 'claude`, false},
		{
			"AStartAfterAnotherCommandIsNoStart",
			`touch x; '/opt/bin/lym' tenter run -- 'sh' -c 'claude'`,
			`touch x; '/opt/bin/lym' tenter run -- 'sh' -c 'claude'`,
			false,
		},
		{
			"AnotherVerbIsNoStart",
			`'/opt/bin/lym' reed run -- 'sh' -c 'claude'`,
			`'/opt/bin/lym' reed run -- 'sh' -c 'claude'`,
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, wrapped := tenting.Unwrap(tt.line)
			if got != tt.want || wrapped != tt.wantWrapped {
				t.Errorf("Unwrap(%q) = %q, %v; want %q, %v", tt.line, got, wrapped, tt.want, tt.wantWrapped)
			}
		})
	}
}

func TestWithoutSkippedReadOnlyLines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const skipped = "lym tenter: the read-only path worktree-claude names /h/my task/.claude, which matches no existing path; it is skipped, and nothing keeps it read-only\n"
	const notEnforced = "lym tenter: not enforced: terminal (legacy_tiocsti is 1)\n"
	const refused = "lym tenter: the read-only path hub-config names /h/_lym/config, which matches no existing path; set missing: skip on the entry to start without it\n"
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{"DropsTheSkippedLine", []string{skipped}, ""},
		{"KeepsTheOtherLinesOfAWrite", []string{notEnforced + skipped + refused}, notEnforced + refused},
		{"KeepsEveryOtherWrite", []string{notEnforced, skipped, refused}, notEnforced + refused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			filter := tenting.WithoutSkippedReadOnlyLines(&out)
			for _, write := range tt.writes {
				if n, err := filter.Write([]byte(write)); n != len(write) || err != nil {
					t.Errorf("Write(%q) = %d, %v; want %d, nil", write, n, err, len(write))
				}
			}
			if got := out.String(); got != tt.want {
				t.Errorf("the writes passed on %q; want %q", got, tt.want)
			}
		})
	}
}
