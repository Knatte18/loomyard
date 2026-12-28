// reinterpret_test.go covers the gate module's reinterpretations over hub gate.yaml bytes.

package gateslot_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFlagFarmKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// wayForward is what every flagged line names.
	const wayForward = "run `lym config gate --set farm.enabled=false` from the prime"
	tests := []struct {
		name        string
		input       string
		wantFlagged []string
	}{
		{"AnEnabledFarmIsFlaggedOnce", "farm:\n  enabled: true\n  peers: [septim]\n", []string{"gate.farm.enabled is true and now decides alone: the hub's code may go to every farm that serves this machine"}},
		{"AnEnvironmentMarkerIsFlagged", "farm:\n  enabled: ${env:GATE_FARM}\n", []string{"gate.farm.enabled holds \"${env:GATE_FARM}\" and now decides alone: when it resolves to true the hub's code may go to every farm that serves this machine"}},
		{"ADisabledFarmIsUnflagged", "farm:\n  enabled: false\n  peers: [septim]\n", nil},
		{"AFarmWithNoSwitchIsUnflagged", "farm:\n  peers: [septim]\n", nil},
		{"NoFarmHasNoSwitchToFlag", "scoper: go\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := gateslot.FlagFarmEnabledEveryFarm([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("flag error = %v; want nil", err)
			}
			if string(got) != tt.input {
				t.Errorf("flag rewrote the file to %q; want it unchanged", got)
			}
			if len(rewrote) != 0 {
				t.Errorf("flag rewrote %q; want none", rewrote)
			}
			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("flagged %d lines; want %d: %v", len(flagged), len(tt.wantFlagged), flagged)
			}
			for i, want := range tt.wantFlagged {
				if !strings.Contains(flagged[i], want) || !strings.Contains(flagged[i], wayForward) {
					t.Errorf("flagged line = %q; want it to hold %q and %q", flagged[i], want, wayForward)
				}
			}
		})
	}
}

func TestFlagTierRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const everyLowLine = "gate.risk.low_paths now makes gate.gates.finalize narrow the tiers of every language gate.languages lists"
	const everyTierLine = "gate.tiers.tier1.diff_only is true, and a gate key of scope all now runs such a tier of any language over what the diff"
	const dropLow = "drop each pattern whose change should run the landing tiers whole"
	const unsetTier1 = "`lym config gate --unset tiers.tier1.diff_only` from the prime"
	const twoLanguages = "languages: {go: {}, python: {}}\n"
	const tmuxLine = "gate.tiers.tier2.tmux is not set, so the tier is now an ordinary one"
	const setTmux = "`lym config gate --set tiers.tier2.tmux=true` from the prime"
	every, tmux := gateslot.FlagEveryLanguageNarrowing, gateslot.FlagUnnamedTmuxTier
	tests := []struct {
		name        string
		flag        func(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error)
		input       string
		wantFlagged []string
		wayForward  string
	}{
		{"EmptyPathsAndADiffOnlySetFalseAreUnflagged", every, twoLanguages + "risk:\n  low_paths: []\ntiers:\n  tier1: {command: x, diff_only: false}\n", nil, ""},
		{"NothingToFlag", every, "slots: 2\n", nil, ""},
		{"LowPathsOfSeveralLanguagesAreFlagged", every, twoLanguages + "risk:\n  low_paths: [\"docs/*\"]\n", []string{everyLowLine}, dropLow},
		{
			"ADiffOnlyTierOfAFileNotYetRewrittenIsFlagged", every,
			"scoper: go\ntiers:\n  tier0: {command: x}\n  tier1: {command: x, scoper: python, diff_only: true}\n", []string{everyTierLine}, unsetTier1,
		},
		{"ADiffOnlyTierThatRunsWholeIsUnflagged", every, "languages: {go: {}, none: {}}\ntiers:\n  tier1: {command: x, scoper: none, diff_only: true}\n", nil, ""},
		{"HighPathsOfSeveralLanguagesAreUnflagged", every, twoLanguages + "risk:\n  high_paths: [\"go.mod\"]\n", nil, ""},
		{"AHubOfOneLanguageIsUnflagged", every, "languages: {go: {}}\nrisk:\n  low_paths: [\"docs/*\"]\ntiers:\n  tier1: {command: x, diff_only: true}\n", nil, ""},
		{"AGoTier2ThatSaysNothingOfTmuxIsFlagged", tmux, "languages: {go: {}}\ntiers:\n  tier2: {command: \"go test {targets}\", counter: go-json}\n", []string{tmuxLine}, setTmux},
		{"AGoTier2ThatSetsTmuxIsUnflagged", tmux, "languages: {go: {}}\ntiers:\n  tier2: {command: \"go test {targets}\", counter: go-json, tmux: false}\n", nil, ""},
		{"ATier2OfAnotherLanguageIsUnflagged", tmux, "languages: {go: {}, dotnet: {}}\ntiers:\n  tier2: {command: \"dotnet test {targets}\", counter: vstest, scoper: dotnet}\n", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := tt.flag([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("flag error = %v; want nil", err)
			}
			if string(got) != tt.input {
				t.Errorf("flag rewrote the file to %q; want it unchanged", got)
			}
			if len(rewrote) != 0 {
				t.Errorf("flag rewrote %q; want none", rewrote)
			}
			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("flagged %d lines; want %d: %v", len(flagged), len(tt.wantFlagged), flagged)
			}
			for i, want := range tt.wantFlagged {
				if !strings.Contains(flagged[i], want) || !strings.Contains(flagged[i], tt.wayForward) {
					t.Errorf("flagged line = %q; want it to hold %q and %q", flagged[i], want, tt.wayForward)
				}
			}
		})
	}
}
