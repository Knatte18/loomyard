// windowsize_test.go covers windowsize.go's geometry pins.
// Every case is driven through TmuxCmd's execHook seam, with no live server, no external process spawn and no sleep.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// bindKeyArgvCount counts the bind-key calls one pinBindingsLocked run issues.
// With no session-switch command and no follow jump, that is every binding argv.
func bindKeyArgvCount() int {
	count := 0
	for _, argv := range bindingArgvs("", "", false, false, false, false, false) {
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

// TestPinGeometryOptionsLocked drives pinGeometryOptionsLocked against the fake tmux.
// It records every set-option argv issued.
// It asserts the three-line bar's pins plus the window-size pin are all issued with the expected target and value:
// all three status formats global, status 3 and status-position on the session, and no pane-border pin.
// It asserts that no call's failure stops the calls after it,
// and that no window-resized hook is set or unset, whatever the watchdog value.
//
//testtiming:keep pins the set-option calls issued to pin the geometry: the three global status formats, status 3 and the position on the session, the prime mark on the prime's session alone, window-size and no pane-border pin, no failure stopping the calls after it, and no window-resized hook call on every watchdog value; its covering tests run this code without asserting it
func TestPinGeometryOptionsLocked(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("AllOptionsIssued", func(t *testing.T) {
		e := newTestEngine(t)
		fake := installFakeTmux(t, e)

		target := exactSessionWindowTarget(e.SessionName())
		e.pinGeometryOptionsLocked(target, "")
		calls := fake.ArgvFor("set-option")

		wantOptions := [][]string{
			{"set-option", "-g", "status-format[0]", statusFormatButtons},
			{"set-option", "-g", "status-format[1]", statusFormatSessions},
			{"set-option", "-g", "status-format[2]", statusFormatActions},
			{"set-option", "-g", "status-style", statusBarStyle},
			{"set-option", "-g", "status-interval", "5"},
			{"set-option", "-t", target, "status", "3"},
			{"set-option", "-t", target, "status-position", "bottom"},
			// The fixture's geometry tells no button context, so the row renders empty.
			wantButtonRowArgv(target, "", "", "", "", ""),
			{"set-option", "-w", "-t", target, "window-size", "latest"},
			// The fixture's tmux binary does not resolve, so the follow jump line is unset.
			{"set-option", "-gu", "@lym_follow_command"},
			{"set-option", "-gu", "@lym_button_command"},
			{"set-option", "-gu", "@lym_slack_toggle_command"},
			{"set-option", "-gu", "@lym_slack_state_command"},
			{"set-option", "-gu", "@lym_rc_click_command"},
			{"set-option", "-gu", "@lym_autonomy_click_command"},
			{"set-option", "-gu", "@lym_autonomy_state_command"},
			{"set-option", "-gu", "@lym_sync_status_command"},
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
			{"set-option", "-gu", "@lym_slack_state_command"},
			{"set-option", "-gu", "@lym_rc_click_command"},
			{"set-option", "-gu", "@lym_autonomy_click_command"},
			{"set-option", "-gu", "@lym_autonomy_state_command"},
			{"set-option", "-gu", "@lym_sync_status_command"},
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

		fake = installFakeTmux(t, e)
		e.pinGeometryOptionsLocked(target, "")
		for _, call := range fake.ArgvFor("set-option") {
			if slices.Contains(call, "default-shell") || slices.Contains(call, "default-command") {
				t.Errorf("pinGeometryOptionsLocked with an empty shell path issued %v, want no shell pin", call)
			}
		}
	})

	t.Run("AnAreaSessionStartsItsShellWithNoHostStartupFile", func(t *testing.T) {
		tests := []struct {
			name        string
			shell       string
			inArea      bool
			rcFile      string
			wantCommand string
		}{
			{"BashInAnAreaWithItsRCFile", "/usr/bin/bash", true, "/h/.lym/area/shell/bashrc", "/usr/bin/bash --rcfile '/h/.lym/area/shell/bashrc'"},
			{"BashInAnAreaWithNoRCFile", "/usr/bin/bash", true, "", "/usr/bin/bash --norc"},
			{"ZshInAnAreaWithAnRCFile", "/usr/bin/zsh", true, "/h/.lym/area/shell/bashrc", "/usr/bin/zsh --no-rcs"},
			{"FishInAnArea", "/usr/bin/fish", true, "", "/usr/bin/fish --no-config"},
			{"AShellWithNoSuchFlagInAnArea", "/bin/sh", true, "", "/bin/sh"},
			{"BashOutsideAnAreaWithAnRCFile", "/usr/bin/bash", false, "/h/.lym/area/shell/bashrc", "/usr/bin/bash"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Setenv(AreaShellRCEnv, tt.rcFile)
				e := newTestEngine(t)
				if tt.inArea {
					e.geom.BootArea = func() error { return nil }
				}
				fake := installFakeTmux(t, e)

				e.pinGeometryOptionsLocked(exactSessionWindowTarget(e.SessionName()), tt.shell)
				var got []string
				for _, call := range fake.ArgvFor("set-option") {
					if slices.Contains(call, "default-command") {
						got = append(got, call[len(call)-1])
					}
				}
				if want := []string{tt.wantCommand}; !slices.Equal(got, want) {
					t.Errorf("pinGeometryOptionsLocked default-command pins = %q, want %q", got, want)
				}
			})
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
		for _, argv := range bindingArgvs("", "", false, false, false, false, false) {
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
}
