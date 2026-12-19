// verbfamilies_test.go holds one test per verb family: the strand, window, client and server verbs.
// Each pins the family's tmux calls against the scripted tmux fake and runs the family's other subtests.
// The bodies of those subtests lie in the file of the concern they cover.

package reedengine

import (
	"errors"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The platforms a subtest can be bound to.
var (
	onPOSIX   = runtime.GOOS != "windows"
	onLinux   = runtime.GOOS == "linux"
	onWindows = runtime.GOOS == "windows"
)

// familySubtest is one named subtest of a verb family.
// A nil run marks a subtest bound to another platform.
type familySubtest struct {
	name string
	run  func(t *testing.T)
}

// boundTo returns run where platform is true and nil elsewhere.
func boundTo(platform bool, run func(t *testing.T)) func(t *testing.T) {
	if !platform {
		return nil
	}
	return run
}

// runBound runs run as the named subtest where platform is true; elsewhere it generates no subtest.
func runBound(t *testing.T, platform bool, name string, run func(t *testing.T)) {
	t.Helper()
	if platform {
		t.Run(name, run)
	}
}

// runFamilySubtests runs each subtest this platform has under its name, in order.
func runFamilySubtests(t *testing.T, subtests []familySubtest) {
	t.Helper()
	for _, sub := range subtests {
		if sub.run == nil {
			continue
		}
		t.Run(sub.name, sub.run)
	}
}

// TestStrandVerbs_TmuxCalls pins the tmux calls of the strand verbs and what those verbs do to the strand table.
// A write is one tmux invocation with no send-keys -l, an unresolvable strand fails before any invocation,
// and a failed invocation deletes its named buffer.
// Some of its subtests capture the process-global logger, so it does not run in parallel.
func TestStrandVerbs_TmuxCalls(t *testing.T) {
	tiergate.Require(t, 0)

	runFamilySubtests(t, []familySubtest{
		{"AddStrandLocked", testAddStrandLocked},
		{"UpdateStrandLocked", testUpdateStrandLocked},
		{"RemoveStrandLocked", testRemoveStrandLocked},
		{"AddStrandUnlessSkips", testAddStrandUnlessSkips},
		{"AddStrandUnlessAdds", testAddStrandUnlessAdds},
		{"AddStrandUnlessUnformableName", testAddStrandUnlessUnformableName},
		{"AddStrandFailedHolderListing", testAddStrandFailedHolderListing},
		{"AddStrandIfAbsentWithoutName", testAddStrandIfAbsentWithoutName},
		{"AddStrandColdEngine", testAddStrandColdEngine},
		{"AddStrandUnformableName", testAddStrandUnformableName},
		{"WriteOpsRefuseRetiredAnchor", testWriteOpsRefuseRetiredAnchor},
		{"StrandNames", testStrandNames},
		{"StrandNameHeld", testStrandNameHeld},
		{"StrandNameForeignPrefix", testStrandNameForeignPrefix},
		{"LogColdAddAttribution", testLogColdAddAttribution},
		{"HoldOpsRefusals", testHoldOpsRefusals},
		{"UnknownStrandRefusals", testUnknownStrandRefusals},
		{"SegmentColor", testSegmentColor},
		{"KillStrandPanes", testKillStrandPanes},
		{"KillReplacedOwnWindowPane", testKillReplacedOwnWindowPaneLocked},
		{"UpBootValidation", testUpBootValidation},
		{"DownRemovesStateAndLaunchDir", testDownRemovesStateAndLaunchDir},
		{"DownWritesDiscoverStop", testDownWritesDiscoverStop},
		{"EndSessionByNameHasSessionFailure", testEndSessionByNameHasSessionFailure},
		{"EndSessionByNameServerTeardown", testEndSessionByNameServerTeardown},
		{"BootWithNoRevivalDue", testBootWithNoRevivalDueCreatesSession},
		{"ReviveCreatesNothingWithoutPredicate", testReviveCreatesNothingWithoutPredicate},
		{"WithRevivalFirst", testWithRevivalFirst},
		{"StatusPlacementUnread", testStatusPlacementUnread},
		{"Directory", testDirectoryMapsEachStrand},
		{"LoadOrInitState", testLoadOrInitStateLocked},
		{"SaveStateThenLoadState", testSaveStateThenLoadStateRoundTrips},
		{"LoadStateRetiredDisplayKeys", testLoadStateRetiredDisplayKeys},
		{"StrandIdentityRecords", testStrandIdentityRecords},
		{"LaunchStrandScript", testLaunchStrandLaunchScript},
		{"LaunchStrandWriteFailure", testLaunchStrandWriteFailureSendsFullLine},
		{"LaunchStrandSplitWindowAndTitle", testLaunchStrandSplitWindowAndTitleCalls},
		{"LaunchStrandPaneThatCannotBeCapped", testLaunchStrandPaneThatCannotBeCapped},
		{"LaunchScriptDoesNotSurviveFailedLaunch", testLaunchScriptDoesNotSurviveFailedLaunch},
		{"LaunchScriptCleanup", testLaunchScriptCleanup},
		{"StageLaunchScript", testStageLaunchScript},
		{"StageLaunchScriptWriteFailure", testStageLaunchScriptWriteFailure},
		{"ComposePaneLaunchLine", testComposePaneLaunchLine},
		{"ComposeLinesDropPreludeForTestBinary", testComposeLinesDropPreludeForTestBinary},
		{"ComposeSwitchCommand", testComposeSwitchCommand},
		{"PaneEnvExports", testPaneEnvExports},
		{"SwitchClientVia", testSwitchClientVia},
		{"CapturePaneArgv", testCapturePaneArgv},
		{"SetWaitMark", testSetWaitMark},
		{"RepairNamesSessionName", testRepairNamesSessionName},
		{"RepairNamesUnanswerableSessionCheck", testRepairNamesUnanswerableSessionCheck},
		{"ProcessAge", testProcessAge},
	})

	tests := []struct {
		name string
		guid string
		// pasteErr is what the paste invocation fails with, nil for success.
		pasteErr error
		wantErr  string
	}{
		{name: "a live strand is pasted in one invocation", guid: "a"},
		{name: "an unknown strand fails before any invocation", guid: "missing", wantErr: `unknown strand "missing"`},
		{name: "a hidden strand fails before any invocation", guid: "hidden", wantErr: "is hidden"},
		{name: "a failed paste deletes its buffer", guid: "a", pasteErr: errors.New("can't find pane: %7"), wantErr: "paste text: can't find pane: %7"},
	}
	for _, tt := range tests {
		t.Run("PasteSubmit/"+tt.name, func(t *testing.T) {
			t.Parallel()

			e := newTestEngine(t)
			fake := installIfAbsentTmux(t, e, "%7 0 0 100 20 4321\n")
			st := &ReedState{Strands: []Strand{
				{GUID: "a", PaneID: "%7", Display: render.Display{Anchor: render.AnchorOwnWindow}},
				{GUID: "hidden", Display: render.Display{Anchor: render.AnchorHidden}},
			}}
			if err := SaveState(e.stateDir(), st); err != nil {
				t.Fatalf("SaveState: %v", err)
			}
			if tt.pasteErr != nil {
				fake.answer("load-buffer", "", tt.pasteErr)
			}

			err := e.PasteSubmit(tt.guid, "hello", true)
			pastes := fake.ArgvFor("load-buffer")
			deletes := fake.ArgvFor("delete-buffer")
			if tt.pasteErr != nil {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("PasteSubmit error = %v; want %q", err, tt.wantErr)
				}
				if len(pastes) != 1 || len(deletes) != 1 || !reflect.DeepEqual(deletes[0], []string{"delete-buffer", "-b", pastes[0][2]}) {
					t.Errorf("delete-buffer calls = %v after paste %v; want one deleting the paste's buffer", deletes, pastes)
				}
				return
			}
			if len(deletes) != 0 {
				t.Errorf("delete-buffer calls = %v; want none, the paste deletes its own buffer", deletes)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("PasteSubmit error = %v; want it to contain %q", err, tt.wantErr)
				}
				if len(pastes) != 0 {
					t.Errorf("load-buffer calls = %v; want none", pastes)
				}
				return
			}
			if err != nil {
				t.Fatalf("PasteSubmit: %v", err)
			}
			if len(pastes) != 1 {
				t.Fatalf("load-buffer invocations = %d; want 1", len(pastes))
			}
			if got := fake.StdinFor("load-buffer"); !reflect.DeepEqual(got, []string{"hello"}) {
				t.Errorf("load-buffer stdin = %q; want the text alone", got)
			}
			if !strings.HasPrefix(pastes[0][2], "lym-inject-") {
				t.Errorf("buffer name = %q; want the lym-inject- prefix", pastes[0][2])
			}
			if sends := fake.ArgvFor("send-keys"); len(sends) != 0 {
				t.Errorf("separate send-keys calls = %v; want none, the Enter rides the paste invocation", sends)
			}
		})
	}
}

// shellWindowCalls names, in order, the calls among calls that the shell window check makes:
// its pane and window listings, its rename, pin and move, and its writes of the failure episode option.
func shellWindowCalls(calls [][]string) []string {
	var names []string
	for _, argv := range calls {
		switch {
		case argv[0] == "list-panes" && argv[len(argv)-1] == sessionPaneWindowFormat:
			names = append(names, "list-panes")
		case argv[0] == "list-windows" && argv[len(argv)-1] == sessionWindowFormat:
			names = append(names, "list-windows")
		case argv[0] == "rename-window" || argv[0] == "move-window":
			names = append(names, argv[0])
		case argv[0] == "set-option" && slices.Contains(argv, "automatic-rename"):
			names = append(names, "pin-name")
		case argv[0] == "set-option" && slices.Contains(argv, shellCheckFailedOption) && slices.Contains(argv, "-u"):
			names = append(names, "unset-episode")
		case argv[0] == "set-option" && slices.Contains(argv, shellCheckFailedOption):
			names = append(names, "set-episode")
		}
	}
	return names
}

// TestWindowVerbs_TmuxCalls pins the tmux calls of the window verbs.
// They are the shell window check, the geometry pins and the choice of the window that holds the strands.
// Its other subtests cover the own windows, the follow verbs, the console pane and the session reap.
// It captures the process-global logger, so it does not run in parallel.
//
//testtiming:keep pins the set-option calls issued to pin the geometry: the global status formats, the status line count and the position on the session, the prime mark on the prime's session alone, window-size and no pane-border pin, no failure stopping the calls after it, and no window-resized hook call on every watchdog value; its covering tests run this code without asserting it
func TestWindowVerbs_TmuxCalls(t *testing.T) {
	tiergate.Require(t, 0)

	runFamilySubtests(t, []familySubtest{
		{"OpenWindow", testOpenWindow},
		{"OpenOwnWindow", testOpenOwnWindowLocked},
		{"SelectStrandWindow", testSelectStrandWindowLocked},
		{"NewAgentWindowSelected", testNewAgentWindowSelected},
		{"JoinGroupWindow", testJoinGroupWindowLocked},
		{"CreateOwnWindowPaneSizeMismatch", testCreateOwnWindowPaneSizeMismatch},
		{"RelayoutSharedWindows", testRelayoutSharedWindowsLocked},
		{"FindWindowAdoptsOnlyHidden", testFindWindowAdoptsOnlyHidden},
		{"FollowRun", testFollowRun},
		{"FollowSessionVia", testFollowSessionVia},
		{"EnsureSelvagePaneRejectsSilentSplit", testEnsureSelvagePaneRejectsSilentSplit},
		{"ListSessions", testListSessions},
		{"ReapSessionKill", testReapSessionKill},
	})

	// The check acts only on the window of the recorded console pane, through its callers OpenWindow and AttachArgv.
	// It acts only when that window is misnamed or sits before a visible window.
	// A failed repair warns once and sets the episode option,
	// and a repair that succeeds with the episode open logs the recovery and unsets the option.
	// The fake derives its session pane listing from list-panes, placing every pane in window @0.
	const selvageInSession = "%1"
	tests := []struct {
		name string
		// selvage is the recorded console pane id; empty records none.
		selvage   string
		windows   string
		renameErr error

		wantRename bool
		// wantMoveBehind is the window the console window is moved behind; empty expects no move.
		wantMoveBehind string
		wantWarn       int
		wantInfo       int
		wantSet        bool
		wantUnset      bool
		// wantCalls is the check's own calls, as shellWindowCalls names them.
		wantCalls []string
	}{
		{
			name: "a correct shell after every visible window and before hidden ones issues neither", selvage: selvageInSession,
			windows:   "@1 0 0 0 explore\n@0 1 0 0 shell\n@5 2 1 0 batten:other\n",
			wantCalls: []string{"list-panes", "list-windows"},
		},
		{
			name: "a misnamed shell window is renamed and pinned", selvage: selvageInSession, windows: "@0 0 0 0 tmux\n", wantRename: true,
			wantCalls: []string{"list-panes", "list-windows", "rename-window", "pin-name"},
		},
		{
			name: "a shell window before a visible window is moved behind it", selvage: selvageInSession,
			windows: "@0 0 0 0 shell\n@1 1 0 0 explore\n@5 2 1 0 batten:other\n", wantMoveBehind: "@1",
			wantCalls: []string{"list-panes", "list-windows", "move-window"},
		},
		{
			name: "a misnamed shell window before a visible window is renamed and moved", selvage: selvageInSession,
			windows: "@0 0 0 0 tmux\n@1 1 0 0 explore\n", wantRename: true, wantMoveBehind: "@1",
			wantCalls: []string{"list-panes", "list-windows", "rename-window", "pin-name", "move-window"},
		},
		{
			name: "a failed rename logs one Warn and sets the episode option", selvage: selvageInSession, windows: "@0 0 0 0 tmux\n",
			renameErr: errors.New("boom"), wantRename: true, wantWarn: 1, wantSet: true,
			wantCalls: []string{"list-panes", "list-windows", "rename-window", "set-episode"},
		},
		{
			name: "a repair that succeeds with the episode open logs the recovery and unsets the option", selvage: selvageInSession,
			windows: "@0 0 0 1 tmux\n", wantRename: true, wantInfo: 1, wantUnset: true,
			wantCalls: []string{"list-panes", "list-windows", "rename-window", "pin-name", "unset-episode"},
		},
	}
	for _, tt := range tests {
		for _, via := range []string{"OpenWindow", "AttachArgv"} {
			t.Run("ShellWindow/"+tt.name+"/"+via, func(t *testing.T) {
				buf := logcapture.CaptureVerbose(t)
				e := newTestEngine(t)
				e.executablePath = func() (string, error) { return "/opt/lym/bin/lym", nil }
				if err := SaveState(e.stateDir(), &ReedState{SelvagePaneID: tt.selvage}); err != nil {
					t.Fatalf("SaveState: %v", err)
				}
				fake := installFakeTmux(t, e)
				fake.answer("list-panes", goodAttachListPanes, nil)
				fake.answer("list-windows", tt.windows, nil)
				if tt.renameErr != nil {
					fake.answer("rename-window", "", tt.renameErr)
				}
				fake.answer("-V", fakeVersionOutput, nil)
				fake.answer("list-commands", fakeFullCommandsOutput(), nil)
				fake.answer("display-message", "$0|4321|1700000000", nil)
				fake.answerFormat(windowReadBackFormat, "@9 off\n", nil)
				fake.answer("new-window", "@9\n", nil)

				if via == "OpenWindow" {
					if _, err := e.OpenWindow("batten:one", []string{"300"}); err != nil {
						t.Fatalf("OpenWindow: %v", err)
					}
					// OpenWindow's chained rename-window rides inside its one new-window call, so the verb count below is the check's alone.
				} else {
					e.AttachArgv(80, 24)
				}

				// Both callers list the session's windows right after the check, to place or to select a window.
				wantCalls := append(slices.Clone(tt.wantCalls), "list-windows")
				got := shellWindowCalls(fake.Calls())
				if via == "AttachArgv" && len(got) > len(wantCalls) {
					got = got[:len(wantCalls)]
				}
				if !slices.Equal(got, wantCalls) {
					t.Errorf("shell window calls = %v, want %v", got, wantCalls)
				}
				if got := fake.Count("rename-window") > 0; got != tt.wantRename {
					t.Errorf("rename-window issued = %v, want %v: %v", got, tt.wantRename, fake.Sequence())
				}
				pins := 0
				for _, argv := range fake.ArgvFor("set-option") {
					if slices.Contains(argv, "automatic-rename") && slices.Contains(argv, "off") {
						pins++
					}
				}
				if (pins > 0) != (tt.wantRename && tt.renameErr == nil) {
					t.Errorf("automatic-rename pins = %d, want one exactly when the rename succeeds", pins)
				}
				var wantMoves [][]string
				if tt.wantMoveBehind != "" {
					wantMoves = [][]string{{"move-window", "-a", "-s", "@0", "-t", tt.wantMoveBehind}}
				}
				if moves := fake.ArgvFor("move-window"); !slices.EqualFunc(moves, wantMoves, slices.Equal[[]string]) {
					t.Errorf("move-window calls = %v, want %v", moves, wantMoves)
				}
				if got := countLogLines(buf.String(), "WARN", "could not repair the shell window"); got != tt.wantWarn {
					t.Errorf("repair Warn lines = %d, want %d; log:\n%s", got, tt.wantWarn, buf.String())
				}
				if got := countLogLines(buf.String(), "INFO", "the shell window is in place again"); got != tt.wantInfo {
					t.Errorf("recovery Info lines = %d, want %d; log:\n%s", got, tt.wantInfo, buf.String())
				}
				var set, unset bool
				for _, argv := range fake.ArgvFor("set-option") {
					if !strings.Contains(strings.Join(argv, " "), shellCheckFailedOption) {
						continue
					}
					if at := slices.Index(argv, "-t"); at < 0 || at+1 >= len(argv) || argv[at+1] != exactSessionWindowTarget(e.SessionName()) {
						t.Errorf("episode option argv = %v, want -t %s", argv, exactSessionWindowTarget(e.SessionName()))
					}
					if slices.Contains(argv, "-u") {
						unset = true
						continue
					}
					set = true
				}
				if set != tt.wantSet || unset != tt.wantUnset {
					t.Errorf("episode option set = %v, unset = %v, want %v and %v", set, unset, tt.wantSet, tt.wantUnset)
				}
			})
		}
	}

	// The bar's pins and the window-size pin are all issued with the expected target and value.
	// Every status format is global, the status line count, one per format, and status-position are on the session.
	// No pane-border pin is issued, no call's failure stops the calls after it,
	// and no window-resized hook is set or unset, whatever the watchdog value.
	t.Run("Geometry", func(t *testing.T) {
		t.Run("AllOptionsIssued", func(t *testing.T) {
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)

			target := exactSessionWindowTarget(e.SessionName())
			e.pinGeometryOptionsLocked(target, "")
			calls := fake.ArgvFor("set-option")

			wantOptions := [][]string{
				{"set-option", "-g", "status-format[0]", statusFormatButtons},
				{"set-option", "-g", "status-format[1]", statusFormatSessions},
				{"set-option", "-g", "status-format[2]", statusFormatToggles},
				{"set-option", "-g", "status-format[3]", statusFormatActions},
				{"set-option", "-g", "status-style", statusBarStyle},
				{"set-option", "-g", "status-interval", "5"},
				{"set-option", "-t", target, "status", "4"},
				{"set-option", "-t", target, "status-position", "bottom"},
				// The fixture's geometry tells no button context, so the row renders empty.
				wantButtonRowArgv(target, "", "", "", "", ""),
				{"set-option", "-w", "-t", target, "window-size", "latest"},
				// The fixture's tmux binary does not resolve, so the follow jump line is unset.
				{"set-option", "-gu", "@lym_follow_command"},
				{"set-option", "-gu", "@lym_button_command"},
				{"set-option", "-gu", "@lym_slack_toggle_command"},
				{"set-option", "-gu", "@lym_rc_click_command"},
				{"set-option", "-gu", "@lym_autonomy_click_command"},
				{"set-option", "-gu", "@lym_farm_click_command"},
				{"set-option", "-gu", "@lym_tenting_click_command"},
				// The test binary carries no VCS stamp, so the bindings' build stamp is unset.
				{"set-option", "-gu", "@lym_bindings_build"},
			}
			if !slices.EqualFunc(calls, wantOptions, slices.Equal[[]string]) {
				t.Errorf("pinGeometryOptionsLocked set-option calls = %v, want %v", calls, wantOptions)
			}
		})

		t.Run("ShellPinsFollowTheOptionPins", func(t *testing.T) {
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			target := exactSessionWindowTarget(e.SessionName())

			e.pinGeometryOptionsLocked(target, "/bin/sh")
			calls := fake.ArgvFor("set-option")

			wantTail := [][]string{
				{"set-option", "-w", "-t", target, "window-size", "latest"},
				{"set-option", "-t", target, "default-shell", "/bin/sh"},
				{"set-option", "-t", target, "default-command", "/bin/sh"},
			}
			wantLast := [][]string{
				{"set-option", "-gu", "@lym_follow_command"},
				{"set-option", "-gu", "@lym_button_command"},
				{"set-option", "-gu", "@lym_slack_toggle_command"},
				{"set-option", "-gu", "@lym_rc_click_command"},
				{"set-option", "-gu", "@lym_autonomy_click_command"},
				{"set-option", "-gu", "@lym_farm_click_command"},
				{"set-option", "-gu", "@lym_tenting_click_command"},
				{"set-option", "-gu", "@lym_bindings_build"},
			}
			if len(calls) < len(wantTail)+len(wantLast) {
				t.Fatalf("pinGeometryOptionsLocked set-option calls = %v, want at least the window-size pin, the two shell pins and the global-line and build-stamp unsets", calls)
			}
			if got := calls[len(calls)-len(wantLast):]; !slices.EqualFunc(got, wantLast, slices.Equal[[]string]) {
				t.Errorf("last set-option calls = %v, want the global-line and build-stamp unsets %v", got, wantLast)
			}
			if got := calls[len(calls)-len(wantLast)-len(wantTail) : len(calls)-len(wantLast)]; !slices.EqualFunc(got, wantTail, slices.Equal[[]string]) {
				t.Errorf("pinGeometryOptionsLocked set-option calls = %v, want them to end, before the global-line and build-stamp unsets, with the window-size pin and the two session-scoped shell pins %v", calls, wantTail)
			}
		})

		t.Run("BindingsAreIssuedAfterTheOptionPins", func(t *testing.T) {
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)

			e.pinGeometryOptionsLocked(exactSessionWindowTarget(e.SessionName()), "")

			lastOption, firstBinding, followUnset, bindings := -1, -1, -1, 0
			var click []string
			for i, call := range fake.Calls() {
				switch call[0] {
				case "set-option":
					lastOption = i
					if slices.Equal(call, []string{"set-option", "-gu", "@lym_follow_command"}) {
						followUnset = i
					}
				case "bind-key":
					bindings++
					if firstBinding == -1 {
						firstBinding = i
					}
					if call[2] == "MouseDown1Status" {
						click = call
					}
				}
			}
			// The fixture's tmux binary does not exist, so the two session-switch keys stay unbound and the follow jump is unpinned.
			if want := bindKeyArgvCount(); bindings != want {
				t.Errorf("pinGeometryOptionsLocked issued %d bind-key calls, want %d", bindings, want)
			}
			if firstBinding < lastOption {
				t.Errorf("first bind-key call at %d precedes the last set-option call at %d, want the bindings after the option pins", firstBinding, lastOption)
			}
			if followUnset == -1 || followUnset > firstBinding {
				t.Errorf("follow-command unset at %d, first bind-key call at %d, want the unset issued before any binding", followUnset, firstBinding)
			}
			// The follow branch lives inside the one click argv, so only the argv itself shows that no jump is bound.
			var wantClick []string
			for _, argv := range bindingArgvs("", "", false, false, false, false, false, false, false) {
				if argv[2] == "MouseDown1Status" {
					wantClick = argv
				}
			}
			if !slices.Equal(click, wantClick) {
				t.Errorf("MouseDown1Status binding = %q, want the one without a follow jump %q", click, wantClick)
			}
		})

		t.Run("FailedFollowCommandWriteIsNonFatal", func(t *testing.T) {
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answerFunc("set-option", func(args []string) (string, error) {
				if slices.Contains(args, followCommandOption) {
					return "", errors.New("boom")
				}
				return "", nil
			})
			logs := logcapture.CaptureVerbose(t)

			e.pinGeometryOptionsLocked(exactSessionWindowTarget(e.SessionName()), "")

			if got, want := fake.Count("bind-key"), bindKeyArgvCount(); got != want {
				t.Errorf("bind-key calls = %d after a failed follow-command write, want all %d still issued", got, want)
			}
			if !strings.Contains(logs.String(), "failed to unset the follow jump line") {
				t.Errorf("log = %q, want the failed follow-command write logged at Warn", logs.String())
			}
		})

		t.Run("PrimeSessionIsMarked", func(t *testing.T) {
			tests := []struct {
				name         string
				discoverPath string
				nameSlug     string
				wantMark     bool
			}{
				{"Prime", "discover-signal", "", true},
				{"Pair", "discover-signal", "tslug", false},
				{"Standalone", "", "", false},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					e := newTestEngine(t)
					e.geom.DiscoverSignalPath = tt.discoverPath
					e.geom.NameSlug = tt.nameSlug
					fake := installFakeTmux(t, e)
					target := exactSessionWindowTarget(e.SessionName())

					e.pinGeometryOptionsLocked(target, "")

					wantMark := []string{"set-option", "-t", target, primeSessionOption, "1"}
					got := 0
					for _, call := range fake.ArgvFor("set-option") {
						if slices.Contains(call, primeSessionOption) {
							got++
							if !slices.Equal(call, wantMark) {
								t.Errorf("prime mark call = %v, want %v", call, wantMark)
							}
						}
					}
					want := 0
					if tt.wantMark {
						want = 1
					}
					if got != want {
						t.Errorf("prime mark set-option calls = %d, want %d", got, want)
					}
				})
			}

			t.Run("ABootMarksThePrime", func(t *testing.T) {
				e := newTestEngine(t)
				e.geom.DiscoverSignalPath = "discover-signal"
				e.geom.NameSlug = ""
				fake := installFakeTmux(t, e)

				if err := e.pinBootOptionsLocked("off", ""); err != nil {
					t.Fatalf("pinBootOptionsLocked() = %v, want nil", err)
				}

				wantMark := []string{"set-option", "-t", exactSessionWindowTarget(e.SessionName()), primeSessionOption, "1"}
				if !slices.ContainsFunc(fake.ArgvFor("set-option"), func(call []string) bool { return slices.Equal(call, wantMark) }) {
					t.Errorf("boot set-option calls = %v, want the prime mark %v", fake.ArgvFor("set-option"), wantMark)
				}
			})
		})

		t.Run("OneOptionFailureDoesNotStopTheRest", func(t *testing.T) {
			tests := []struct {
				name      string
				prime     bool
				fails     func(call int, args []string) bool
				wantCalls int
				wantWarn  string
			}{
				{"Pair", false, func(call int, _ []string) bool { return call == 1 }, 18, ""},
				{"PrimeMark", true, func(_ int, args []string) bool { return slices.Contains(args, primeSessionOption) }, 19, primeSessionOption},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					e := newTestEngine(t)
					if tt.prime {
						e.geom.DiscoverSignalPath = "discover-signal"
						e.geom.NameSlug = ""
					}
					fake := installFakeTmux(t, e)
					fake.answerFunc("set-option", func(args []string) (string, error) {
						if tt.fails(fake.Count("set-option"), args) {
							return "", errors.New("boom")
						}
						return "", nil
					})
					logs := logcapture.CaptureVerbose(t)

					e.pinGeometryOptionsLocked(exactSessionWindowTarget(e.SessionName()), "")
					calls := fake.ArgvFor("set-option")

					if len(calls) != tt.wantCalls {
						t.Fatalf("pinGeometryOptionsLocked issued %d set-option calls despite one erroring, want all %d still attempted: %v", len(calls), tt.wantCalls, calls)
					}
					if tt.wantWarn != "" && !strings.Contains(logs.String(), tt.wantWarn) {
						t.Errorf("log = %q, want a Warn naming %s", logs.String(), tt.wantWarn)
					}
				})
			}
		})

		t.Run("LeavesWindowResizedAloneOnEveryWatchdogValue", func(t *testing.T) {
			for _, watchdog := range []string{"on", "off", "bogus"} {
				e := newTestEngine(t)
				e.cfg.Watchdog = watchdog
				fake := installFakeTmux(t, e)
				target := exactSessionWindowTarget(e.SessionName())

				e.pinGeometryOptionsLocked(target, "")

				if got := fake.SetHookCalls(windowResizedHookName); len(got) != 0 {
					t.Errorf("watchdog %q: set-hook calls naming %s = %v, want none", watchdog, windowResizedHookName, got)
				}
				assertUnseenClearHookPinned(t, e, fake)
			}
		})

		t.Run("FailedHookPinIsNonFatal", func(t *testing.T) {
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answer("set-hook", "", errors.New("boom"))

			e.pinGeometryOptionsLocked(exactSessionWindowTarget(e.SessionName()), "")

			if got := fake.Count("set-option"); got != 18 {
				t.Errorf("set-option calls = %d, want 18 (every pin still attempted)", got)
			}
			if got, want := fake.Count("bind-key"), bindKeyArgvCount(); got != want {
				t.Errorf("bind-key calls = %d, want all %d still issued", got, want)
			}
			if got, want := fake.Count("set-hook"), unseenClearPinCount(); got != want {
				t.Errorf("set-hook calls = %d, want %d", got, want)
			}
		})
	})

	t.Run("WindowTarget", func(t *testing.T) {
		// A nil state is the current window without a round trip.
		const session = "worktree"
		e := newTestEngine(t)
		fake := installFakeTmux(t, e)

		got, err := e.tmux.strandWindowTarget(session, nil)

		if err != nil {
			t.Fatalf("strandWindowTarget() error = %v, want nil", err)
		}
		if want := exactSessionWindowTarget(session); got != want {
			t.Errorf("strandWindowTarget() = %q, want %q", got, want)
		}
		if calls := fake.Calls(); len(calls) != 0 {
			t.Errorf("tmux calls = %v, want none", calls)
		}

		// An add reads the strands marker when the recorded console pane is not listed.
		e = newTestEngine(t)
		fake = installIfAbsentTmux(t, e, "%1 0 0 100 20 4321\n")
		if err := SaveState(e.stateDir(), &ReedState{SelvagePaneID: "%9"}); err != nil {
			t.Fatalf("SaveState: %v", err)
		}

		// The add fails or succeeds past the target choice on answers the fake does not script, so its error is not asserted.
		_, _ = e.AddStrand(AddSpec{NameOverride: "claude", Display: render.Display{Anchor: render.AnchorOwnWindow}})

		calls := fake.Calls()
		adjacent := false
		for i := 1; i < len(calls); i++ {
			before := calls[i-1]
			if callVerb(before) == sessionListVerb && before[len(before)-1] == sessionPaneWindowFormat && callVerb(calls[i]) == markerListVerb {
				adjacent = true
			}
		}
		if !adjacent {
			t.Errorf("tmux calls = %v, want the session's pane listing followed at once by the strands marker listing", calls)
		}
	})
}

// TestClientVerbs_TmuxCalls pins the tmux calls of the client verbs.
// A server stamped by an older build has its navigation bindings re-pinned before the op's step;
// the running build's own stamp and a binary with no VCS stamp leave the bindings alone.
// Its other subtests cover attach, the bar, the buttons and the remote-control marks.
// Some of them capture the process-global logger, so it does not run in parallel.
func TestClientVerbs_TmuxCalls(t *testing.T) {
	tiergate.Require(t, 0)

	runFamilySubtests(t, []familySubtest{
		{"ClientAttachedFailedListing", testClientAttachedFailedListing},
		{"AttachArgvDegradedPaths", testAttachArgvDegradedPaths},
		{"AttachArgvPreflight", testAttachArgvPreflight},
		{"AttachArgvSelectsRelevantWindow", testAttachArgvSelectsRelevantWindow},
		{"AttachArgvByOtherClients", testAttachArgvByOtherClients},
		{"AttachArgvMultiClientWarning", testAttachArgvMultiClientWarning},
		{"StatusFormatSessionLoops", testStatusFormatSessionLoops},
		{"PinGlobalLine", testPinGlobalLineLocked},
		{"PinBindingsToggleLines", boundTo(onPOSIX, testPinBindingsLockedToggleLines)},
		{"BindingsBuildStamp", testBindingsBuildStamp},
		{"RunButtonVia", testRunButtonVia},
		{"PinButtonRow", boundTo(onPOSIX, testPinButtonRowLocked)},
		{"PlaceButtons", testPlaceButtons},
		{"SetCheckMark", testSetCheckMark},
		{"ClientAgentPaneVia", testClientAgentPaneVia},
		{"StrandRemoteControlVia", testStrandRemoteControlVia},
		{"MarkRemoteControlOnUnknownGUID", testMarkRemoteControlOnUnknownGUID},
	})

	running := buildvcs.Identity{Revision: "474fb6680aaaabbbbccccddddeeeeffff0000111", Time: time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)}
	const ownStamp = "2026-10-15T12:00:00Z 474fb6680aaa"
	tests := []struct {
		name      string
		build     buildvcs.Identity
		pinned    string
		wantReads int
		wantRepin bool
	}{
		{"OlderBuildStamp", running, "2026-10-15T11:00:00Z 675728800aaa", 1, true},
		{"OwnStamp", running, ownStamp, 1, false},
		{"BinaryWithNoVCSStamp", buildvcs.Identity{}, "2026-10-15T11:00:00Z 675728800aaa", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			e.build = tt.build
			fake := installFakeTmux(t, e)
			fake.answerFormat("#{"+bindingsBuildOption+"}", tt.pinned, nil)

			bindsBeforeStep := -1
			if err := e.withOpLock(func() error {
				bindsBeforeStep = fake.Count("bind-key")
				return nil
			}); err != nil {
				t.Fatalf("withOpLock() = %v; want nil", err)
			}

			reads := 0
			for _, call := range fake.ArgvFor("display-message") {
				if call[len(call)-1] == "#{"+bindingsBuildOption+"}" {
					reads++
				}
			}
			var stampWrites [][]string
			for _, call := range fake.ArgvFor("set-option") {
				if slices.Contains(call, bindingsBuildOption) {
					stampWrites = append(stampWrites, call)
				}
			}
			binds := fake.Count("bind-key")
			if reads != tt.wantReads {
				t.Errorf("build stamp reads = %d; want %d", reads, tt.wantReads)
			}
			if !tt.wantRepin {
				if binds != 0 || len(stampWrites) != 0 {
					t.Errorf("withOpLock issued %d bind-key calls and wrote the stamp %q; want neither", binds, stampWrites)
				}
				return
			}

			if binds == 0 || bindsBeforeStep != binds {
				t.Errorf("withOpLock issued %d bind-key calls, %d before its step; want a re-pin wholly before it", binds, bindsBeforeStep)
			}
			wantWrite := []string{"set-option", "-g", bindingsBuildOption, ownStamp}
			if len(stampWrites) != 1 || !slices.Equal(stampWrites[0], wantWrite) {
				t.Errorf("build stamp writes = %q; want exactly %q", stampWrites, wantWrite)
			}
			var formatPins [][]string
			stampBeforeBinds := false
			for _, call := range fake.Calls() {
				if call[0] == "bind-key" {
					break
				}
				if slices.Equal(call, wantWrite) {
					stampBeforeBinds = true
				}
				if call[0] == "set-option" && slices.ContainsFunc(statusFormatPinArgvs(), func(pin []string) bool { return slices.Equal(pin, call) }) {
					formatPins = append(formatPins, call)
				}
			}
			if want := statusFormatPinArgvs(); !slices.EqualFunc(formatPins, want, slices.Equal[[]string]) {
				t.Errorf("withOpLock issued the status format pins %q before the first bind-key; want %q", formatPins, want)
			}
			if !stampBeforeBinds {
				t.Errorf("withOpLock wrote the build stamp after its first bind-key; want it ahead of the bindings")
			}
		})
	}
}

// TestServerVerbs_TmuxCalls pins the tmux calls of the server verbs.
// A recorded session that is listed but does not answer the identity probe refuses rather than being assumed gone:
// reading that as gone would fail open, and one transient round trip could re-open a double launch.
// The pre-boot and post-boot call sites run this same check,
// so a misread would leave a bare session on the shared per-hub server as a refusal's residue.
// Its other subtests cover the server, its lock and socket, the reconcile, and reed's config.
// It does not run in parallel, since it sets process-global state.
// That state is the logger and its output, two LYM_REED_TMUX* variables, and the tmux version probe.
func TestServerVerbs_TmuxCalls(t *testing.T) {
	tiergate.Require(t, 0)

	runFamilySubtests(t, []familySubtest{
		{"LoadConfigTemplateDefaults", testLoadConfigTemplateDefaultsResolve},
		{"LoadConfigMissingSegmentColors", testLoadConfigMissingSegmentColors},
		{"LoadConfigEnvOverride", testLoadConfigEnvOverride},
		{"LoadConfigModuleArg", testLoadConfigModuleArgIsThreadedThrough},
		{"LoadConfigUninitialized", testLoadConfigUninitializedFallsBack},
		{"LoadConfigUnknownKeys", testLoadConfigUnknownKeysAreIgnored},
		{"RenameBoardPolicySkill", testRenameBoardPolicySkill},
		{"WatchdogTemplateDefault", testWatchdogTemplateDefault},
		{"SpawnWatchdogReturnsWithoutSpawning", testSpawnWatchdogReturnsWithoutSpawning},
		{"LoadStateUnreadableFile", testLoadStateUnreadableFile},
		{"LoadStateWarnsOnceForUnsavedClear", testLoadStateWarnsOnceForUnsavedClear},
		{"WithOpLockPathIsUnderDotLym", testWithOpLockPathIsUnderDotLym},
		{"WithOpLockSerializes", testWithOpLockSerializes},
		{"WithOpLockReportsRemovedLockFile", testWithOpLockReportsRemovedLockFile},
		{"WithOpLockReportsBothFailures", testWithOpLockReportsBothFailures},
		{"WithOpLockRefusesUnusableAnchorPath", testWithOpLockRefusesUnusableAnchorPath},
		{"WithOpLockToldGeometry", testWithOpLockToldGeometry},
		{"WithTryOpLock", testWithTryOpLock},
		{"WithTryOpLockToldGeometryFailure", testWithTryOpLockToldGeometryFailure},
		{"ValidateToldWorktreeRootLive", testValidateToldWorktreeRootLive},
		{"UnreadableParentIsNotTheSentinel", boundTo(onPOSIX, testUnreadableParentIsNotTheSentinel)},
		{"TmuxFloor", boundTo(onPOSIX, testTmuxFloor)},
		{"CheckTmuxFloorNoProbeOnWindows", boundTo(onWindows, testCheckTmuxFloorNoProbeOnWindows)},
		{"TmuxExecRetriesEAGAIN", testTmuxExecRetriesEAGAIN},
		{"ProbeCapability", testProbeCapability},
		{"ProbeCapabilityRunsThroughTmuxCmd", testProbeCapabilityRunsThroughTmuxCmd},
		{"TmuxConfPath", testTmuxConfPath},
		{"TmuxConfBootGuard", testTmuxConfBootGuard},
		{"ServerIdentity", testServerIdentityLocked},
		{"ServerBootEnvExcludesTraceID", testServerBootEnvExcludesTraceID},
		{"PinBootOptionsLeavesResizedHook", boundTo(onPOSIX, testPinBootOptionsLeavesResizedHook)},
		{"LogBootWindow", testLogBootWindow},
		{"PruneServerLogsByPrefix", testPruneServerLogsByPrefix},
		{"BootHoldsServerLock", testBootHoldsServerLock},
		{"BootSocketPath", testBootSocketPath},
		{"RemoveSocketFileOnceGone", boundTo(onPOSIX, testRemoveSocketFileOnceGone)},
		{"RemoveStaleSocket", boundTo(onPOSIX, testRemoveStaleSocket)},
		{"ListServerPanesEmptyServer", testListServerPanesEmptyServer},
		{"ListReconcileMovesShellWindowStrands", testListReconcileMovesShellWindowStrands},
		{"ReconcileLogsReapedPanes", testReconcileLogsReapedPanes},
		{"ReconcileNoDeadPanes", testReconcileNoDeadPanes},
		{"CalleeFailuresLogOncePerEpisode", testCalleeFailuresLogOncePerEpisode},
	})

	e := newTestEngine(t)
	fake := installFakeTmux(t, e)
	answerGenerations(fake, map[string]string{
		"worktree": "$4|900|1787043918",
		"svc-orig": unprobeableSession,
	})
	st := &ReedState{
		SelvagePaneID:  "%1",
		Strands:        []Strand{{GUID: "a", PaneID: "%2"}},
		PaneGeneration: PaneGeneration{SessionName: "svc-orig", TmuxSessionID: "$0", ServerPID: "900", Created: "1787000000"},
	}

	err := e.adoptPaneGenerationLocked(st)

	if err == nil {
		t.Fatal("adoptPaneGenerationLocked() = nil; want an error naming the unidentifiable recorded session")
	}
	for _, want := range []string{"did not answer reed's identity probe", "kill-session"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("adoptPaneGenerationLocked() error = %v; want it to contain %q", err, want)
		}
	}
	// The live session's probe, then the classification's listing and its probe of the recorded one.
	if got, want := fake.Sequence("display-message", "list-sessions"), []string{"display-message", "list-sessions", "display-message"}; !slices.Equal(got, want) {
		t.Errorf("classification calls = %v; want %v", got, want)
	}
}
