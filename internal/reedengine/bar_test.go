// bar_test.go pins the status bar's format strings against shapes a live tmux of this host cannot catch.
// The unexported test function is a subtest of a verb-family test in verbfamilies_test.go.

package reedengine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sessionLoopTwoFormats returns the offset of the first top-level comma in the body of the #{S:} loop at loopStart.
// It returns -1 when the body holds one format.
// A comma inside a nested #{…} or #[…] group does not count.
func sessionLoopTwoFormats(format string, loopStart int) int {
	closers := []byte{'}'}
	for i := loopStart + len("#{S:"); i < len(format); i++ {
		switch {
		case strings.HasPrefix(format[i:], "#{"):
			closers = append(closers, '}')
			i++
		case strings.HasPrefix(format[i:], "#["):
			closers = append(closers, ']')
			i++
		case format[i] == closers[len(closers)-1]:
			closers = closers[:len(closers)-1]
			if len(closers) == 0 {
				return -1
			}
		case format[i] == ',' && len(closers) == 1:
			return i
		}
	}
	return -1
}

// TestStatusFormatToggles_TogglesFollowTheFollowButton pins line 3's toggles RC, slack, auto and away, in that order.
// They come after the follow button, and the action row is line 4 alone.
// Each is one user range with its own label, drawn only while its shown condition holds.
// The slack, auto and away toggles are shown only while their session's pushed state line holds one of their two words.
// So a session with empty state lines draws none of them.
// Only auto lights red, while the level is full; the others light green.
func TestStatusFormatToggles_TogglesFollowTheFollowButton(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	slackHolds := func(word string) string { return "#{m:*" + word + "*,#{@lym_slack_state}}" }
	autonomyHolds := func(word string) string { return "#{m:*" + word + "*,#{@lym_autonomy_state}}" }
	either := func(a, b string) string { return "#{||:" + a + "," + b + "}" }
	const green, red = "bg=green fg=black bold", "bg=red fg=white bold"
	want := ""
	for _, toggle := range []struct{ shownWhen, rangeName, litWhen, litStyle, label string }{
		{"#{&&:#{@lym_strand_name},#{&&:#{@lym_rc_click_command},#{@lym_button_dir}}}", "rc", "#{@lym_rc}", green, "RC"},
		{either(slackHolds("slack-on"), slackHolds("slack-off")), "slack", slackHolds("slack-on"), green, "slack"},
		{either(autonomyHolds("autonomy-halts"), autonomyHolds("autonomy-full")), "auto", autonomyHolds("autonomy-full"), red, "auto"},
		{either(slackHolds("away-on"), slackHolds("away-off")), "away", slackHolds("away-on"), green, "away"},
	} {
		want += "#{?" + toggle.shownWhen + ",#[range=user|" + toggle.rangeName + " #{?" + toggle.litWhen + "," + toggle.litStyle +
			",bg=colour236 fg=white}] " + toggle.label + " #[norange list=on default] ,}"
	}
	if _, got, _ := strings.Cut(statusFormatToggles, "] follow #[norange list=on default] "); got != want {
		t.Errorf("toggles after the follow button = %q; want %q", got, want)
	}

	const wantActions = "#[list=on align=left]#[list=left-marker]<#[list=right-marker]>#[list=on]#{?#{@strand},#{E:@lym_buttons_agent},#{E:@lym_buttons_plain}}"
	if statusFormatActions != wantActions {
		t.Errorf("statusFormatActions = %q; want the action row alone, %q", statusFormatActions, wantActions)
	}
}

// testStatusFormatSessionLoops fails on a #{S:} loop with a second, current-item format.
// tmux 3.4 does not accept such a loop.
// Rendering on a newer tmux cannot catch one, so this untagged check scans the bar's format strings.
// It also scans every Go string literal of the package outside bar.go,
// so a session loop declared elsewhere cannot escape it.
func testStatusFormatSessionLoops(t *testing.T) {
	loops := 0
	for name, format := range map[string]string{"statusFormatButtons": statusFormatButtons, "statusFormatSessions": statusFormatSessions, "statusFormatToggles": statusFormatToggles, "statusFormatActions": statusFormatActions} {
		for from := 0; ; {
			at := strings.Index(format[from:], "#{S:")
			if at < 0 {
				break
			}
			at += from
			loops++
			if comma := sessionLoopTwoFormats(format, at); comma >= 0 {
				t.Errorf("%s: the #{S:} loop at %d has a second format after the comma at %d", name, at, comma)
			}
			from = at + len("#{S:")
		}
	}
	if loops == 0 {
		t.Error("found no #{S:} loop in the bar's formats, want the scan to see statusFormatSessions' loops")
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "bar.go" {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.Contains(lit.Value, "#{S:") {
				t.Errorf("%s declares a #{S:} loop in a string literal; session loops belong in bar.go", fset.Position(lit.Pos()))
			}
			return true
		})
	}
}
