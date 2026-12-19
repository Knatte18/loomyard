// windowsize_test.go tables windowsize.go's two pin argv choices.
// It also holds the expectations of the geometry pins that more than one test file asserts.

package reedengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPinArgvs pins the session shell pins and the global status pins.
// No pinned status value runs a #() job: tmux would start its process at each redraw of each client.
func TestPinArgvs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"an empty shell path pins no shell", shellOptionArgvs("=svc:", ""), nil},
		{
			"a shell path is pinned on the session, never globally", shellOptionArgvs("=svc:", "/bin/sh"),
			[][]string{
				{"set-option", "-t", "=svc:", "default-shell", "/bin/sh"},
				{"set-option", "-t", "=svc:", "default-command", "/bin/sh"},
			},
		},
		{
			"the status pins are global, in line order", statusFormatPinArgvs(),
			[][]string{
				{"set-option", "-g", "status-format[0]", statusFormatButtons},
				{"set-option", "-g", "status-format[1]", statusFormatSessions},
				{"set-option", "-g", "status-format[2]", statusFormatToggles},
				{"set-option", "-g", "status-format[3]", statusFormatActions},
				{"set-option", "-g", "status-style", statusBarStyle},
				{"set-option", "-g", "status-interval", "5"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !slices.EqualFunc(tt.got, tt.want, slices.Equal[[]string]) {
				t.Errorf("pin argvs = %q, want %q", tt.got, tt.want)
			}
		})
	}

	for _, argv := range statusFormatPinArgvs() {
		if option, value := argv[2], argv[3]; strings.Contains(value, "#(") {
			t.Errorf("%s = %q; want no #() job in it", option, value)
		}
	}
}

// bindKeyArgvCount counts the bind-key calls one pinBindingsLocked run issues.
// With no session-switch command and no follow jump, that is every binding argv.
func bindKeyArgvCount() int {
	count := 0
	for _, argv := range bindingArgvs("", "", false, false, false, false, false, false, false) {
		if argv[0] == "bind-key" {
			count++
		}
	}
	return count
}

// wantButtonRowArgv is the single invocation pinButtonRowLocked issues for target:
// five set-option commands joined by ";" separators.
func wantButtonRowArgv(target, plain, agent, specJSON, dirWord, orchDirWord string) []string {
	return []string{
		"set-option", "-t", target, buttonRowPlainOption, plain, ";",
		"set-option", "-t", target, buttonRowAgentOption, agent, ";",
		"set-option", "-t", target, buttonSpecOption, specJSON, ";",
		"set-option", "-t", target, buttonDirOption, dirWord, ";",
		"set-option", "-t", target, orchDirOption, orchDirWord,
	}
}
