// toggle_test.go covers the Slack state line and the hidden toggle verb behind the status bar's slack and away toggles.

package slackcli

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBarLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		slackOn  = reedengine.SlackToggleLit
		slackOff = reedengine.SlackToggleUnlit
		awayOn   = reedengine.AwayToggleLit
		awayOff  = reedengine.AwayToggleUnlit
	)
	tests := []struct {
		name            string
		dir             string
		locationUnknown bool
		wireErr         error
		orch            string
		orchErr         error
		onOrch          string
		awayOrch        string
		// follows puts the orch of the beam b below the hub's own.
		follows     bool
		corruptAway bool
		want        string
	}{
		{name: "ABeamThatFollowsThePrimeDrawsItsAwayAsInherited", dir: "/wt", orch: "hub:b:orch", onOrch: "hub:b:orch", awayOrch: "hub:orch", follows: true,
			want: slackOn + " " + awayOn + " " + reedengine.AwayInheritedWord},
		{name: "ABeamThatFollowsAPresentPrimeDrawsItsAwayAsInherited", dir: "/wt", orch: "hub:b:orch", follows: true,
			want: slackOff + " " + awayOff + " " + reedengine.AwayInheritedWord},
		{name: "BothLitForAnAwayOrchWhoseButtonIsOn", dir: "/wt", orch: "hub:orch", onOrch: "hub:orch", awayOrch: "hub:orch",
			want: slackOn + " " + awayOn},
		{name: "OnlyAwayLitForAnAwayOrchWhoseButtonIsOff", dir: "/wt", orch: "hub:orch", onOrch: "hub:b:orch", awayOrch: "hub:orch",
			want: slackOff + " " + awayOn},
		{name: "NeitherLitWithNoRecord", dir: "/wt", orch: "hub:orch", want: slackOff + " " + awayOff},
		{name: "ABeamOrchReadsItsOwnButtonAndAway", dir: "/wt", orch: "hub:b:orch", onOrch: "hub:b:orch", awayOrch: "hub:orch",
			want: slackOn + " " + awayOff},
		{name: "AWorktreeWithNoOrchTogglesDrawsNeither", dir: "/wt", orch: "", onOrch: "hub:orch", awayOrch: "hub:orch"},
		{name: "NoDirDrawsNeither", orch: "hub:orch", onOrch: "hub:orch", awayOrch: "hub:orch"},
		{name: "ADirThatIsNoWorktreeDrawsNeither", dir: "/wt", locationUnknown: true, orch: "hub:orch", onOrch: "hub:orch"},
		{name: "AFailedWiringDrawsNeither", dir: "/wt", wireErr: errors.New("no hub"), orch: "hub:orch", onOrch: "hub:orch"},
		{name: "AFailedOrchLookupDrawsNeither", dir: "/wt", orchErr: errors.New("beams unreadable"), onOrch: "hub:orch"},
		{name: "AnUnreadableAwayFileReadsAsOff", dir: "/wt", orch: "hub:orch", onOrch: "hub:orch", corruptAway: true,
			want: slackOn + " " + awayOff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, nil)
			h.locationOK = !tt.locationUnknown
			h.orch, h.orchErr, h.wireErr = tt.orch, tt.orchErr, tt.wireErr
			if tt.follows {
				h.above = map[string]string{"hub:b:orch": "hub:orch"}
			}
			if tt.onOrch != "" {
				h.storeForwarding(tt.onOrch)
			}
			if tt.awayOrch != "" {
				h.storeAway(tt.awayOrch)
			}
			if tt.corruptAway {
				if err := os.WriteFile(h.geom.Away.Path, []byte("{"), 0o600); err != nil {
					t.Fatalf("WriteFile = %v", err)
				}
			}

			if got := h.cli.barLine(tt.dir); got != tt.want {
				t.Errorf("barLine(%q) = %q; want %q", tt.dir, got, tt.want)
			}
		})
	}
}

// toggleArgs returns the argument list of a click on the named toggle, with a fixed redraw target.
func toggleArgs(name string) []string {
	return []string{"toggle", name, "--tmux", "/bin/tmux", "--socket", "/tmp/reed.sock", "--client", "client-1"}
}

// wantRedraw returns the redraw a toggle run asks for, showing message.
func wantRedraw(message string) []toggleRedraw {
	return []toggleRedraw{{tmuxPath: "/bin/tmux", socketPath: "/tmp/reed.sock", client: "client-1", message: message}}
}

func TestToggle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	started := string(slackengine.OutcomeStarted)
	const (
		awayNotice    = "[slack relay] operator is away since 2026-11-05 12:00 +00:00: ask nothing you may settle yourself"
		presentNotice = "[slack relay] operator is present since 2026-11-05 12:00 +00:00"
	)
	tests := []struct {
		name   string
		toggle string
		orch   string
		// noSetup leaves the hub without tokens and an operator.
		noSetup bool
		on      []string
		away    []string
		// present holds the orchs whose own value is off.
		present []string
		// follows puts the orch of the beam b below the hub's own.
		follows     bool
		wantCalls   []string
		wantOn      []string
		wantAway    []string
		wantNotices []sentNotice
		wantFields  map[string]any
	}{
		{name: "SlackWithTheButtonOffSwitchesItOnAndStartsTheRelay", toggle: toggleSlack, orch: "hub:orch",
			wantCalls: []string{"ensure"}, wantOn: []string{"hub:orch"},
			wantFields: map[string]any{"orch": "hub:orch", "forwarding": "on", "relay": started}},
		{name: "SlackOnForABeamLeavesEveryAwayStateAndAnotherOrchsButton", toggle: toggleSlack, orch: "hub:b:orch",
			on: []string{"hub:orch"}, away: []string{"hub:b:orch"},
			wantCalls: []string{"ensure"}, wantOn: []string{"hub:b:orch", "hub:orch"}, wantAway: []string{"hub:b:orch"},
			wantFields: map[string]any{"orch": "hub:b:orch", "forwarding": "on", "relay": started}},
		{name: "SlackWithTheLastButtonOnSwitchesOffAndEndsTheRelay", toggle: toggleSlack, orch: "hub:orch",
			on: []string{"hub:orch"}, away: []string{"hub:orch"},
			wantCalls: []string{"stop"}, wantAway: []string{"hub:orch"},
			wantFields: map[string]any{"orch": "hub:orch", "forwarding": "off", "relay_ended": float64(1)}},
		{name: "SlackOffLeavesTheRelayWhileAnotherOrchsButtonIsOn", toggle: toggleSlack, orch: "hub:orch",
			on: []string{"hub:orch", "hub:b:orch"}, wantOn: []string{"hub:b:orch"},
			wantFields: map[string]any{"orch": "hub:orch", "forwarding": "off"}},
		{name: "AwayWithNoSlackSetupTellsThatOrchAlone", toggle: toggleAway, orch: "hub:orch", noSetup: true,
			wantAway: []string{"hub:orch"}, wantNotices: []sentNotice{{"hub:orch", awayNotice}},
			wantFields: map[string]any{"orch": "hub:orch", "away": true, "changed": true}},
		{name: "AwayWhileAwayComesBackAndLeavesTheOtherOrchAway", toggle: toggleAway, orch: "hub:orch", noSetup: true,
			away: []string{"hub:orch", "hub:b:orch"}, wantAway: []string{"hub:b:orch"}, wantNotices: []sentNotice{{"hub:orch", presentNotice}},
			wantFields: map[string]any{"orch": "hub:orch", "away": false, "changed": true}},
		{name: "AwayWithTheButtonOnStartsTheRelayFirst", toggle: toggleAway, orch: "hub:b:orch", on: []string{"hub:b:orch"}, away: []string{"hub:orch"},
			wantCalls: []string{"ensure", "await"}, wantOn: []string{"hub:b:orch"}, wantAway: []string{"hub:b:orch", "hub:orch"},
			wantNotices: []sentNotice{{"hub:b:orch", awayNotice}},
			wantFields:  map[string]any{"orch": "hub:b:orch", "away": true, "changed": true, "relay": started}},
		{name: "AwayOfThePrimeTellsTheBeamThatFollowsIt", toggle: toggleAway, orch: "hub:orch", noSetup: true, follows: true,
			wantAway: []string{"hub:b:orch", "hub:orch"}, wantNotices: []sentNotice{{"hub:b:orch", awayNotice}, {"hub:orch", awayNotice}},
			wantFields: map[string]any{"orch": "hub:orch", "away": true, "changed": true}},
		{name: "AnInheritedAwayStepsToOff", toggle: toggleAway, orch: "hub:b:orch", noSetup: true, follows: true, away: []string{"hub:orch"},
			wantAway: []string{"hub:orch"}, wantNotices: []sentNotice{{"hub:b:orch", presentNotice}},
			wantFields: map[string]any{"orch": "hub:b:orch", "away": false, "changed": true}},
		{name: "ABeamsOwnOffStepsToOn", toggle: toggleAway, orch: "hub:b:orch", noSetup: true, follows: true, present: []string{"hub:b:orch"},
			wantAway: []string{"hub:b:orch"}, wantNotices: []sentNotice{{"hub:b:orch", awayNotice}},
			wantFields: map[string]any{"orch": "hub:b:orch", "away": true, "changed": true}},
		{name: "ABeamsOwnAwayStepsToInherited", toggle: toggleAway, orch: "hub:b:orch", noSetup: true, follows: true, away: []string{"hub:b:orch"},
			wantNotices: []sentNotice{{"hub:b:orch", "[slack relay] operator is present"}},
			wantFields:  map[string]any{"orch": "hub:b:orch", "away": false, "changed": true, "inherited": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, otherHub := newHarness(t, nil), newHarness(t, nil)
			if !tt.noSetup {
				h.configure()
			}
			h.endedPerStop = 1
			h.orch = tt.orch
			if tt.follows {
				h.above = map[string]string{"hub:b:orch": "hub:orch"}
			}
			h.storeAway(tt.away...)
			h.storeSetting(slackengine.AwayOff, tt.present...)
			h.storeForwarding(tt.on...)

			code, env := h.run("", toggleArgs(tt.toggle)...)

			wantOK(t, code, env)
			h.wantCalls(tt.wantCalls...)
			if diff := cmp.Diff(tt.wantOn, h.forwarding(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("buttons on mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantAway, h.awayOrchs(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("orchs the operator is away from mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantNotices, h.notices, cmp.AllowUnexported(sentNotice{}), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("notices mismatch (-want +got):\n%s", diff)
			}
			if orchs := otherHub.awayOrchs(); len(orchs) != 0 || len(otherHub.notices) != 0 {
				t.Errorf("another hub has away orchs %v and notices %v; want none", orchs, otherHub.notices)
			}
			if diff := cmp.Diff(tt.wantFields, env.Raw); diff != "" {
				t.Errorf("toggle fields mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(wantRedraw(""), h.redraws, cmp.AllowUnexported(toggleRedraw{})); diff != "" {
				t.Errorf("redraws mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{h.geom.HubPath}, h.refreshRequests); diff != "" {
				t.Errorf("bar refresh requests mismatch (-want +got):\n%s", diff)
			}
		})
	}

	// Not parallel: logcapture.Capture redirects the process-global logger output.
	t.Run("AFailedClickLogsOneWarnRecordNamingTheToggleAndTheRefusal", func(t *testing.T) {
		buf := logcapture.Capture(t)
		h := newHarness(t, nil)
		h.configure()
		h.installPreRun = true

		h.run("", toggleArgs(toggleSlack)...)

		// Other parallel tests may log the same message, so the three parts are checked on one record's line.
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.Contains(line, "slack: a click on a Slack toggle failed") &&
				strings.Contains(line, "toggle=slack") &&
				strings.Contains(line, "this directory is no worktree") {
				return
			}
		}
		t.Errorf("no single log line holds the Warn message, toggle=slack and the refusal; log:\n%s", buf.String())
	})

	t.Run("TheProductionCLIHasTheBarSeamBeforeAnyWiring", func(t *testing.T) {
		t.Parallel()
		if productionCLI().showToggle == nil {
			t.Error("productionCLI().showToggle = nil; want set, since a toggle whose wiring failed must still reach the bar")
		}
	})

	t.Run("ARefusalBeforeTheToggleStartsIsShownOnTheBar", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, nil)
		h.configure()
		h.installPreRun = true

		code, env := h.run("", toggleArgs(toggleSlack)...)

		wantRefused(t, code, env, "this directory is no worktree")
		h.wantCalls()
		if diff := cmp.Diff(wantRedraw("lym: slack-test: this directory is no worktree"), h.redraws, cmp.AllowUnexported(toggleRedraw{})); diff != "" {
			t.Errorf("redraws mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AnUnknownToggleIsRefusedAndTheRedrawShowsTheRefusal", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, nil)
		h.configure()

		code, env := h.run("", toggleArgs("bogus")...)

		wantRefused(t, code, env, `no toggle "bogus"`, "way forward")
		h.wantCalls()
		if diff := cmp.Diff(wantRedraw("lym: "+env.Error), h.redraws, cmp.AllowUnexported(toggleRedraw{})); diff != "" {
			t.Errorf("redraws mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestToggleSlackRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		unconfigured bool
		orch         string
		orchErr      error
		on           []string
		ensureErr    error
		stopErr      error
		wantRefusal  []string
		wantOn       []string
		wantCalls    []string
	}{
		{name: "APairsWorktreeHasNoButton", orch: "",
			wantRefusal: []string{"a pair's orch has none", "way forward"}},
		{name: "AFailedOrchLookupIsRefused", orch: "hub:orch", orchErr: errors.New("beams unreadable"),
			wantRefusal: []string{"beams unreadable"}},
		{name: "SwitchingOnNeedsLoginAndSetup", unconfigured: true, orch: "hub:orch",
			wantRefusal: []string{"lym slack login"}},
		{name: "ARelayThatWillNotStartKeepsTheButtonOnAndNamesStart", orch: "hub:orch", ensureErr: errors.New("lock held"),
			wantRefusal: []string{"button of hub:orch is on", "relay did not start", "lock held", "lym slack start"},
			wantOn:      []string{"hub:orch"}, wantCalls: []string{"ensure"}},
		{name: "ARelayThatWillNotEndKeepsTheButtonOffAndNamesStop", orch: "hub:orch", on: []string{"hub:orch"},
			stopErr:     errors.New("a process would not end"),
			wantRefusal: []string{"button of hub:orch is off", "relay was not ended", "a process would not end", "lym slack stop"},
			wantCalls:   []string{"stop"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, nil)
			if !tt.unconfigured {
				h.configure()
			}
			h.orch, h.orchErr, h.ensureErr, h.stopErr = tt.orch, tt.orchErr, tt.ensureErr, tt.stopErr
			h.storeForwarding(tt.on...)

			code, env := h.run("", toggleArgs(toggleSlack)...)

			wantRefused(t, code, env, tt.wantRefusal...)
			h.wantCalls(tt.wantCalls...)
			if diff := cmp.Diff(tt.wantOn, h.forwarding(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("buttons on mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(wantRedraw("lym: "+env.Error), h.redraws, cmp.AllowUnexported(toggleRedraw{})); diff != "" {
				t.Errorf("redraws mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
