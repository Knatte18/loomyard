// bar_test.go pins the status bar's format strings against shapes a live tmux of this host cannot catch.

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

// TestStatusFormatToggles_TogglesFollowTheFollowButton pins line 3's toggles, autonomy buttons and tenting switch.
// They are the slack toggle, the RC button, the away toggle, the autonomy buttons and the tenting switch.
// They come after the follow button, and the action row is line 4 alone.
// Each is a user range with its own label.
// The slack and away toggles light green only on their own word of the session's pushed Slack state line.
// The slack toggle is drawn only while the Slack state line holds slack-on or slack-off.
// A line with neither word, such as a bare away-on, draws no slack toggle.
// The RC button reads no state line.
// It is drawn while the active pane carries a strand name and the click line is pinned.
// It also needs the session to carry the button directory.
// It lights green while the active pane carries the RC pane option.
// The away toggle is always drawn.
// The autonomy buttons read their own pushed state line.
// They are drawn only while that line holds an autonomy word, after the label auto, one button per level.
// Only the current level's button is lit: off white, halts green and full red.
// The tenting switch ends the line and reads the server-global tenting state line.
// While that line holds tenting-on, tenting-shim or tenting-off it draws the on, shim and off buttons.
// The button that matches the line is lit.
// While it holds tenting-n/a it draws a plain n/a with no range, and while it is empty nothing.
func TestStatusFormatToggles_TogglesFollowTheFollowButton(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slackJob = "#{@lym_slack_state}"
	const autonomyJob = "#{@lym_autonomy_state}"
	const litStyle = "bg=green fg=black bold,"
	const rcShownWhen = "#{?#{&&:#{@lym_strand_name},#{&&:#{@lym_rc_click_command},#{@lym_button_dir}}},"
	const autonomyOff = "#{m:*autonomy-off*," + autonomyJob + "}"
	const autonomyHalts = "#{m:*autonomy-halts*," + autonomyJob + "}"
	const autonomyFull = "#{m:*autonomy-full*," + autonomyJob + "}"
	const autonomyShownWhen = "#{?#{||:" + autonomyOff + ",#{||:" + autonomyHalts + "," + autonomyFull + "}},"
	const tentingJob = "#{@lym_tenting_state}"
	const tentingOn = "#{m:*tenting-on*," + tentingJob + "}"
	const tentingShim = "#{m:*tenting-shim*," + tentingJob + "}"
	const tentingOff = "#{m:*tenting-off*," + tentingJob + "}"
	const tentingNotApplicable = "#{m:*tenting-n/a*," + tentingJob + "}"
	const tentingShownWhen = "#{?#{||:" + tentingOn + ",#{||:" + tentingShim + "," + tentingOff + "}},"
	markers := []string{"#[range=user|follow ", "#[range=user|slack ", rcShownWhen, "#[range=user|rc ", "#[range=user|away ", autonomyShownWhen, tentingShownWhen}
	at := make([]int, len(markers))
	for i, marker := range markers {
		at[i] = strings.Index(statusFormatToggles, marker)
		if at[i] < 0 {
			t.Fatalf("statusFormatToggles = %q, want it to hold %q", statusFormatToggles, marker)
		}
		if i > 0 && at[i] <= at[i-1] {
			t.Fatalf("%q at %d, %q at %d, want line 3 in the order follow, slack, RC, away, autonomy, tenting", markers[i-1], at[i-1], marker, at[i])
		}
	}

	wantAutonomy := autonomyShownWhen + "auto " +
		"#[range=user|autonomy-off #{?" + autonomyOff + ",bg=white fg=black bold,bg=colour236 fg=white}] off #[norange list=on default] " +
		"#[range=user|autonomy-halts #{?" + autonomyHalts + ",bg=green fg=black bold,bg=colour236 fg=white}] halts #[norange list=on default] " +
		"#[range=user|autonomy-full #{?" + autonomyFull + ",bg=red fg=white bold,bg=colour236 fg=white}] full #[norange list=on default] ,}"
	if got := statusFormatToggles[at[5]:at[6]]; got != wantAutonomy {
		t.Errorf("autonomy buttons = %q; want %q", got, wantAutonomy)
	}

	wantTenting := tentingShownWhen + "tenting " +
		"#[range=user|tenting-on #{?" + tentingOn + ",bg=green fg=black bold,bg=colour236 fg=white}] on #[norange list=on default] " +
		"#[range=user|tenting-shim #{?" + tentingShim + ",bg=yellow fg=black bold,bg=colour236 fg=white}] shim #[norange list=on default] " +
		"#[range=user|tenting-off #{?" + tentingOff + ",bg=white fg=black bold,bg=colour236 fg=white}] off #[norange list=on default] " +
		",#{?" + tentingNotApplicable + ",tenting n/a ,}}"
	if got := statusFormatToggles[at[6]:]; got != wantTenting {
		t.Errorf("tenting switch = %q; want %q", got, wantTenting)
	}
	// Each word of the tenting state line draws its own part of the switch.
	tentingWords := []struct {
		name, condition, wantDrawn string
	}{
		{"On", tentingOn, "#[range=user|tenting-on #{?" + tentingOn + ",bg=green"},
		{"Shim", tentingShim, "#[range=user|tenting-shim #{?" + tentingShim + ",bg=yellow"},
		{"Off", tentingOff, "#[range=user|tenting-off #{?" + tentingOff + ",bg=white"},
		{"NotApplicable", tentingNotApplicable, ",tenting n/a ,}}"},
	}
	for _, word := range tentingWords {
		if !strings.Contains(statusFormatToggles[at[6]:], word.condition) || !strings.Contains(statusFormatToggles[at[6]:], word.wantDrawn) {
			t.Errorf("tenting switch = %q; want the %s word to match %q and draw %q", statusFormatToggles[at[6]:], word.name, word.condition, word.wantDrawn)
		}
	}
	if strings.Contains(statusFormatToggles[at[6]:], "range=user|tenting-n/a") {
		t.Errorf("tenting switch = %q; want no range for the n/a word", statusFormatToggles[at[6]:])
	}
	const wantActions = "#[list=on align=left]#[list=left-marker]<#[list=right-marker]>#[list=on]#{?#{@strand},#{E:@lym_buttons_agent},#{E:@lym_buttons_plain}}"
	if statusFormatActions != wantActions {
		t.Errorf("statusFormatActions = %q; want the action row alone, %q", statusFormatActions, wantActions)
	}

	tests := []struct {
		name      string
		segment   string
		label     string
		lit       string
		unlitWord string
		shownWhen string
		tail      string
	}{
		{
			"Slack", statusFormatToggles[at[1]:at[2]], "slack", "#{?#{m:*slack-on*," + slackJob + "}," + litStyle, "away-on",
			"#{?#{||:#{m:*slack-on*," + slackJob + "},#{m:*slack-off*," + slackJob + "}},", ",}",
		},
		{"RC", statusFormatToggles[at[3]:at[4]], "RC", "#{?#{@lym_rc}," + litStyle, "slack-", rcShownWhen, ",}"},
		{"Away", statusFormatToggles[at[4]:at[5]], "away", "#{?#{m:*away-on*," + slackJob + "}," + litStyle, "slack-on", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(statusFormatToggles, tt.shownWhen+tt.segment) {
				t.Errorf("%s toggle = %q, want it directly after the condition %q", tt.name, tt.segment, tt.shownWhen)
			}
			if !strings.Contains(tt.segment, tt.lit) {
				t.Errorf("%s toggle = %q, want it lit by %q", tt.name, tt.segment, tt.lit)
			}
			if strings.Contains(tt.segment, tt.unlitWord) {
				t.Errorf("%s toggle = %q, want it free of the other toggle's word %q", tt.name, tt.segment, tt.unlitWord)
			}
			if wantLabel := "] " + tt.label + " #[norange list=on default] " + tt.tail; !strings.HasSuffix(tt.segment, wantLabel) {
				t.Errorf("%s toggle = %q, want it to end with the label %q", tt.name, tt.segment, wantLabel)
			}
		})
	}
}

// TestStatusFormats_RunNoJob pins that no line of the status bar runs a #() job.
// tmux starts a job's process at each redraw of each client, so the bar draws only options the watchdog pushes.
func TestStatusFormats_RunNoJob(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, argv := range statusFormatPinArgvs() {
		if option, value := argv[2], argv[3]; strings.Contains(value, "#(") {
			t.Errorf("%s = %q; want no #() job in it", option, value)
		}
	}
}

// TestStatusFormats_SessionLoopsTakeOneFormat fails on a #{S:} loop with a second, current-item format.
// tmux 3.4 does not accept such a loop.
// Rendering on a newer tmux cannot catch one, so this untagged check scans the bar's format strings.
// It also scans every Go string literal of the package outside bar.go,
// so a session loop declared elsewhere cannot escape it.
func TestStatusFormats_SessionLoopsTakeOneFormat(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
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
