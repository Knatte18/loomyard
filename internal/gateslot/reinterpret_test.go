// reinterpret_test.go covers the gate module's reinterpretations over hub gate.yaml bytes.

package gateslot_test

import (
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRetireHardenLiveCopies pins the outcomes of the rewrite.
// An entry equal to harden-live's one tier is removed.
// A differing entry that stops the gate config loading is removed and flagged.
// Such an entry has no scope, an invalid scope, or tiers that do not decode.
// Any other differing entry is flagged and left, with the step that removes it.
// A file with no entry is unchanged.
func TestRetireHardenLiveCopies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const wayForward = "`lym config gate --set 'gates.harden-live={tiers: [<live tier>], scope: diff}'`"
	billedTierClause := fmt.Sprintf("one tier below tier%d", gateslot.BilledTier)
	const unsetStep = "`lym config gate --unset gates.harden-live-copies`"
	tests := []struct {
		name          string
		input         string
		wantUnchanged bool
		wantGates     map[string]gateslot.GateKey
		wantRewrote   []string
		wantFlagged   []string
		// wantUnsetStep says whether every flagged line names the step that removes the left entry.
		wantUnsetStep bool
	}{
		{
			name:  "EqualOneTierIsRemoved",
			input: "slots: 2\ngates:\n  harden-live: {tiers: [1], scope: diff}\n  harden-live-copies: {tiers: [1], scope: diff}\n",
			wantGates: map[string]gateslot.GateKey{
				"harden-live": {Tiers: []int{1}, Scope: "diff"},
			},
			wantRewrote: []string{"removed gates.harden-live-copies, which names the tier harden-live already names, tier 1"},
		},
		{
			name:        "AbsentLiveKeyReadsTheTemplateTierZero",
			input:       "gates:\n  harden-live-copies: {tiers: [0], scope: diff}\n",
			wantGates:   map[string]gateslot.GateKey{},
			wantRewrote: []string{"removed gates.harden-live-copies, which names the tier harden-live already names, tier 0"},
		},
		{
			name:  "ScopelessDifferingEntryIsRemovedAndFlagged",
			input: "gates:\n  harden-live:\n    tiers: [0, 1]\n  harden-live-copies:\n    tiers: [1]\n",
			wantGates: map[string]gateslot.GateKey{
				"harden-live": {Tiers: []int{0, 1}},
			},
			wantRewrote: []string{"removed gates.harden-live-copies, which stopped the gate config loading"},
			wantFlagged: []string{"the removed gates.harden-live-copies named the tiers [1] and gates.harden-live names the tiers [0 1]"},
		},
		{
			name:  "UndecodableTiersWithAScopeAreRemovedAndFlagged",
			input: "gates:\n  harden-live: {tiers: [0, 1], scope: diff}\n  harden-live-copies: {tiers: [oops], scope: diff}\n",
			wantGates: map[string]gateslot.GateKey{
				"harden-live": {Tiers: []int{0, 1}, Scope: "diff"},
			},
			wantRewrote: []string{"removed gates.harden-live-copies, which stopped the gate config loading"},
			wantFlagged: []string{"the removed gates.harden-live-copies did not decode and gates.harden-live names the tiers [0 1]"},
		},
		{
			name:        "RetiredScopeIsRemovedAndFlagged",
			input:       "gates:\n  harden-live-copies: {tiers: [1], scope: coverage}\n",
			wantGates:   map[string]gateslot.GateKey{},
			wantRewrote: []string{"removed gates.harden-live-copies, which stopped the gate config loading"},
			wantFlagged: []string{"the removed gates.harden-live-copies named the tiers [1] and gates.harden-live names the tiers [0]"},
		},
		{
			name:          "SeveralLiveTiersAreFlaggedAndLeft",
			input:         "gates:\n  harden-live: {tiers: [0, 1], scope: diff}\n  harden-live-copies: {tiers: [1], scope: diff}\n",
			wantUnchanged: true,
			wantFlagged:   []string{"gates.harden-live-copies is retired and gates.harden-live names the tiers [0 1]"},
			wantUnsetStep: true,
		},
		{
			name:          "BilledTierIsFlaggedAndLeft",
			input:         "gates:\n  harden-live: {tiers: [3], scope: diff}\n  harden-live-copies: {tiers: [3], scope: diff}\n",
			wantUnchanged: true,
			wantFlagged:   []string{"gates.harden-live-copies is retired and gates.harden-live names the tiers [3]"},
			wantUnsetStep: true,
		},
		{
			name:          "NoCopiesKeyIsUnchanged",
			input:         "gates:\n  harden-live: {tiers: [0, 1], scope: diff}\n",
			wantUnchanged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := gateslot.RetireHardenLiveCopies([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("RetireHardenLiveCopies() error = %v; want nil", err)
			}
			if tt.wantUnchanged {
				if string(got) != tt.input {
					t.Errorf("RetireHardenLiveCopies() rewrote the file to %q; want it unchanged", got)
				}
			} else {
				var decoded struct {
					Gates map[string]gateslot.GateKey `yaml:"gates"`
				}
				if err := yaml.Unmarshal(got, &decoded); err != nil {
					t.Fatalf("rewritten file does not parse: %v", err)
				}
				if diff := cmp.Diff(tt.wantGates, decoded.Gates); diff != "" {
					t.Errorf("RetireHardenLiveCopies() gates mismatch (-want +got):\n%s", diff)
				}
			}
			if diff := cmp.Diff(tt.wantRewrote, rewrote); diff != "" {
				t.Errorf("RetireHardenLiveCopies() rewrote mismatch (-want +got):\n%s", diff)
			}
			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("RetireHardenLiveCopies() flagged %d lines; want %d: %v", len(flagged), len(tt.wantFlagged), flagged)
			}
			for i, want := range tt.wantFlagged {
				if !strings.Contains(flagged[i], want) || !strings.Contains(flagged[i], wayForward) {
					t.Errorf("flagged line = %q; want it to hold %q and %q", flagged[i], want, wayForward)
				}
				if !strings.Contains(flagged[i], billedTierClause) {
					t.Errorf("flagged line = %q; want it to hold %q", flagged[i], billedTierClause)
				}
				if got := strings.Contains(flagged[i], unsetStep); got != tt.wantUnsetStep {
					t.Errorf("flagged line = %q; names the unset step = %v; want %v", flagged[i], got, tt.wantUnsetStep)
				}
			}
		})
	}
}

func TestFlagRiskProfileSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const wayForward = "drop the keys the level should not change from that profile's block with `lym config profiles` from the prime"
	tests := []struct {
		name        string
		input       string
		wantFlagged []string
	}{
		{"BothProfilesAreFlagged", "risk:\n  high_profile: wide\n  low_profile: speed\n", []string{"gate.risk.high_profile names the profile \"wide\"", "gate.risk.low_profile names the profile \"speed\""}},
		{"OneProfileIsFlagged", "risk:\n  high_profile: \"\"\n  low_profile: light\n", []string{"gate.risk.low_profile names the profile \"light\""}},
		{"EmptyProfilesAreUnflagged", "risk:\n  high_profile: \"\"\n  low_profile: \"\"\n", nil},
		{"NullProfilesAreUnflagged", "risk:\n  high_profile: null\n  low_profile: ~\n", nil},
		{"NoProfileKeysAreUnflagged", "risk:\n  high_paths: [\"a/*\"]\n", nil},
		{"NoRiskIsUnflagged", "scoper: go\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := gateslot.FlagRiskProfileSettings([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("FlagRiskProfileSettings() error = %v; want nil", err)
			}
			if string(got) != tt.input {
				t.Errorf("FlagRiskProfileSettings() rewrote the file to %q; want it unchanged", got)
			}
			if len(rewrote) != 0 {
				t.Errorf("FlagRiskProfileSettings() rewrote %q; want none", rewrote)
			}
			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("FlagRiskProfileSettings() flagged %d lines; want %d: %v", len(flagged), len(tt.wantFlagged), flagged)
			}
			for i, want := range tt.wantFlagged {
				if !strings.Contains(flagged[i], want) || !strings.Contains(flagged[i], wayForward) || !strings.Contains(flagged[i], "loom.code.reviewer_model") {
					t.Errorf("flagged line = %q; want it to hold %q, %q and loom.code.reviewer_model", flagged[i], want, wayForward)
				}
			}
		})
	}
}

func TestFlagFarmKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// flagger is one flag function under test, together with the way forward its flagged lines name.
	type flagger struct {
		flag func(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error)
		// wayForward is what every line it flags names.
		wayForward string
	}
	perTier := flagger{gateslot.FlagFarmTierParallelPerTier, ", with `lym config gate` from the prime; otherwise remove the entry"}
	everyFarm := flagger{gateslot.FlagFarmEnabledEveryFarm, "run `lym config gate --set farm.enabled=false` from the prime"}
	tests := []struct {
		name        string
		flagger     flagger
		input       string
		wantFlagged []string
	}{
		{"ATierAloneIsFlagged", perTier, "farm:\n  tier_parallel:\n    tier1: 8\n", []string{"gate.farm.tier_parallel.tier1 holds \"8\", which is no mapping of tier name to count"}},
		{"OnlyTheTierAloneIsFlaggedBesideAFarm", perTier, "farm:\n  tier_parallel:\n    septim: {tier2: 4}\n    tier1: 8\n", []string{"gate.farm.tier_parallel.tier1 holds \"8\""}},
		{"ANullEntryIsFlagged", perTier, "farm:\n  tier_parallel:\n    septim:\n", []string{"gate.farm.tier_parallel.septim holds \"\", which is no mapping of tier name to count"}},
		{"AFarmMappingIsUnflagged", perTier, "farm:\n  tier_parallel:\n    septim: {tier1: 8}\n", nil},
		{"AnEmptyMappingIsUnflagged", perTier, "farm:\n  tier_parallel: {}\n", nil},
		{"NoFarmHasNoTierToFlag", perTier, "scoper: go\n", nil},
		{"AnEnabledFarmIsFlaggedOnce", everyFarm, "farm:\n  enabled: true\n  peers: [septim]\n", []string{"gate.farm.enabled is true and now decides alone: the hub's code may go to every farm that serves this machine"}},
		{"AnEnvironmentMarkerIsFlagged", everyFarm, "farm:\n  enabled: ${env:GATE_FARM}\n", []string{"gate.farm.enabled holds \"${env:GATE_FARM}\" and now decides alone: when it resolves to true the hub's code may go to every farm that serves this machine"}},
		{"ADisabledFarmIsUnflagged", everyFarm, "farm:\n  enabled: false\n  peers: [septim]\n", nil},
		{"AFarmWithNoSwitchIsUnflagged", everyFarm, "farm:\n  peers: [septim]\n", nil},
		{"NoFarmHasNoSwitchToFlag", everyFarm, "scoper: go\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := tt.flagger.flag([]byte(tt.input), nil)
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
				if !strings.Contains(flagged[i], want) || !strings.Contains(flagged[i], tt.flagger.wayForward) {
					t.Errorf("flagged line = %q; want it to hold %q and %q", flagged[i], want, tt.flagger.wayForward)
				}
			}
		})
	}
}

func TestFlagTierRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const lowLine = "gate.risk.low_paths now also makes gate.gates.finalize run every tier over the diff"
	const highLine = "gate.risk.high_paths now also runs a tier that sets gate.tiers.<tier>.diff_only whole, and keeps the landing from narrowing"
	const dotnetLine = "gate.tiers.tier1.diff_only is true, and under the dotnet scoper a gate key of scope all now runs the tier over the tests"
	const everyLowLine = "gate.risk.low_paths now makes gate.gates.finalize narrow the tiers of every language gate.languages lists"
	const everyTierLine = "gate.tiers.tier1.diff_only is true, and a gate key of scope all now runs such a tier of any language over what the diff"
	const dropLow = "drop each pattern whose change should run the landing tiers whole"
	const unsetTier1 = "`lym config gate --unset tiers.tier1.diff_only` from the prime"
	const twoLanguages = "languages: {go: {}, python: {}}\n"
	const tmuxLine = "gate.tiers.tier2.tmux is not set, so the tier is now an ordinary one"
	const setTmux = "`lym config gate --set tiers.tier2.tmux=true` from the prime"
	first, every, tmux := gateslot.FlagDiffOnlyNarrowing, gateslot.FlagEveryLanguageNarrowing, gateslot.FlagUnnamedTmuxTier
	tests := []struct {
		name        string
		flag        func(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error)
		input       string
		wantFlagged []string
		wayForward  string
	}{
		{"LowPathsAreFlagged", first, "scoper: dotnet\nrisk:\n  low_paths: [\"docs/*\"]\n", []string{lowLine}, dropLow},
		{"HighPathsAreFlagged", first, "scoper: go\nrisk:\n  high_paths: [\"go.mod\"]\n", []string{highLine}, "drop each pattern whose change may be judged over its diff"},
		{"EmptyPathsAreUnflagged", first, "scoper: dotnet\nrisk:\n  low_paths: []\n  high_paths: []\n", nil, ""},
		{"RiskPathsUnderTheNoneScoperAreUnflagged", first, "scoper: none\nrisk:\n  low_paths: [\"docs/*\"]\n  high_paths: [\"go.mod\"]\n", nil, ""},
		{
			"ADotnetDiffOnlyTierIsFlagged", first, "scoper: dotnet\ntiers:\n  tier0: {command: x}\n  tier1: {command: x, diff_only: true}\n",
			[]string{dotnetLine}, unsetTier1,
		},
		{"AGoDiffOnlyTierIsUnflagged", first, "scoper: go\ntiers:\n  tier1: {command: x, diff_only: true}\n", nil, ""},
		{"ADotnetTierWithoutDiffOnlyIsUnflagged", first, "scoper: dotnet\ntiers:\n  tier1: {command: x, diff_only: false}\n", nil, ""},
		{"NothingToFlag", first, "slots: 2\n", nil, ""},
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

func TestFlagRustCratesNarrowing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const narrowedLine = "gate.tiers.tier0.command takes targets, and under the rust scoper a computed, --base or --card call now runs the tier over the crates the change reaches, " +
		"no longer whole; way forward: when the tier should run whole, put the value of gate.tiers.tier0.all_targets in place of its targets placeholder"
	const wholeLine = "gate.tiers.tier0.command takes no targets, so under the rust scoper the tier still runs whole " +
		"where a computed, --base or --card call now narrows to the crates the change reaches; way forward: to narrow it, " +
		"put {targets} in place of --workspace in the command and set gate.tiers.tier0.all_targets to --workspace"
	tests := []struct {
		name        string
		input       string
		wantFlagged []string
	}{
		{"ATierTakingTargetsIsFlaggedAsNarrowed", "scoper: rust\ntiers:\n  tier0: {command: \"cargo nextest run --locked {targets} {args}\", all_targets: \"--workspace\"}\n", []string{narrowedLine}},
		{"ATierTakingNoTargetsIsFlaggedAsWhole", "scoper: rust\ntiers:\n  tier0: {command: \"cargo nextest run --workspace --locked {args}\"}\n", []string{wholeLine}},
		{
			"RiskPathsAndADiffOnlyTierAreFlagged", "scoper: rust\nrisk:\n  low_paths: [\"docs/*\"]\ntiers:\n  tier0: {command: \"x {targets}\", diff_only: true}\n",
			[]string{
				"gate.risk.low_paths now also makes gate.gates.finalize run every tier over the diff",
				"gate.tiers.tier0.diff_only is true, and under the rust scoper a gate key of scope all now runs the tier over the crates",
				narrowedLine,
			},
		},
		{"AnotherScopersDiffOnlyTierIsUnflagged", "scoper: python\ntiers:\n  tier1: {command: x, diff_only: true}\n", nil},
		{"NoScoperIsUnflagged", "tiers:\n  tier0: {command: x}\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := gateslot.FlagRustCratesNarrowing([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("FlagRustCratesNarrowing() error = %v; want nil", err)
			}
			if string(got) != tt.input {
				t.Errorf("FlagRustCratesNarrowing() rewrote the file to %q; want it unchanged", got)
			}
			if len(rewrote) != 0 {
				t.Errorf("FlagRustCratesNarrowing() rewrote %q; want none", rewrote)
			}
			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("FlagRustCratesNarrowing() flagged %d lines; want %d: %v", len(flagged), len(tt.wantFlagged), flagged)
			}
			for i, want := range tt.wantFlagged {
				if !strings.Contains(flagged[i], want) {
					t.Errorf("flagged line = %q; want it to hold %q", flagged[i], want)
				}
			}
		})
	}
}

func TestMoveWriterKeysToOwnScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	darnLine := "set gates.darn-write.scope from diff to own: the key's call runs the changed packages and those whose tests name a changed embedded file's variable, and finalize runs the packages that depend on them"
	fixLine := "set gates.code-burler-fix.scope from diff to own: the key's call runs the changed packages and those whose tests name a changed embedded file's variable, and finalize runs the packages that depend on them"
	tests := []struct {
		name          string
		input         string
		wantUnchanged bool
		wantGates     map[string]gateslot.GateKey
		wantRewrote   []string
		// wantKeptReports says whether the rewritten darn-write entry still holds its reports key.
		wantKeptReports bool
	}{
		{
			name:            "DiffEntriesMoveKeepingTheirOtherValues",
			wantKeptReports: true,
			input: "scoper: go\ngates:\n    darn-write: {tiers: [0, 1], scope: diff, reports: []}\n    code-burler-fix: {tiers: [0, 1], scope: diff}\n" +
				"    pr-review: {tiers: [0], scope: diff}\n",
			wantGates: map[string]gateslot.GateKey{
				"darn-write":      {Tiers: []int{0, 1}, Scope: "own"},
				"code-burler-fix": {Tiers: []int{0, 1}, Scope: "own"},
				"pr-review":       {Tiers: []int{0}, Scope: "diff"},
			},
			wantRewrote: []string{darnLine, fixLine},
		},
		{
			name:  "AnEntryOfAnotherScopeStays",
			input: "gates:\n  darn-write: {tiers: [0], scope: all}\n  code-burler-fix: {tiers: [0], scope: diff}\n",
			wantGates: map[string]gateslot.GateKey{
				"darn-write":      {Tiers: []int{0}, Scope: "all"},
				"code-burler-fix": {Tiers: []int{0}, Scope: "own"},
			},
			wantRewrote: []string{fixLine},
		},
		{
			name:          "NoWriterEntryIsUnchanged",
			input:         "gates:\n  pr-review: {tiers: [0], scope: diff}\n",
			wantUnchanged: true,
		},
		{
			name:          "NoGatesIsUnchanged",
			input:         "scoper: go\n",
			wantUnchanged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := gateslot.MoveWriterKeysToOwnScope([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("MoveWriterKeysToOwnScope() error = %v; want nil", err)
			}
			if tt.wantUnchanged {
				if string(got) != tt.input {
					t.Errorf("MoveWriterKeysToOwnScope() rewrote the file to %q; want it unchanged", got)
				}
			} else {
				var decoded struct {
					Gates map[string]gateslot.GateKey `yaml:"gates"`
				}
				if err := yaml.Unmarshal(got, &decoded); err != nil {
					t.Fatalf("rewritten file does not parse: %v", err)
				}
				if diff := cmp.Diff(tt.wantGates, decoded.Gates); diff != "" {
					t.Errorf("MoveWriterKeysToOwnScope() gates mismatch (-want +got):\n%s", diff)
				}
				if tt.wantKeptReports {
					var raw struct {
						Gates map[string]map[string]any `yaml:"gates"`
					}
					if err := yaml.Unmarshal(got, &raw); err != nil {
						t.Fatalf("rewritten file does not parse: %v", err)
					}
					if _, kept := raw.Gates["darn-write"]["reports"]; !kept {
						t.Errorf("MoveWriterKeysToOwnScope() dropped gates.darn-write.reports: %q", got)
					}
				}
			}
			if diff := cmp.Diff(tt.wantRewrote, rewrote); diff != "" {
				t.Errorf("MoveWriterKeysToOwnScope() rewrote mismatch (-want +got):\n%s", diff)
			}
			if len(flagged) != 0 {
				t.Errorf("MoveWriterKeysToOwnScope() flagged %q; want none", flagged)
			}
		})
	}
}

func TestAddCommentsLintToBurlerFix(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const addedLine = "added comments to gate.gates.code-burler-fix.lints: the key's call now lints the comment lines the fix row's verify gate checks once the fixer hands off"
	const sharedLine = "gate.gates.code-burler-fix.lints lacks comments and is written through a YAML anchor or alias that another key may share, so the file is left as it is; " +
		"way forward: add comments to that key alone with `lym config gate` from the prime"
	tests := []struct {
		name          string
		input         string
		wantUnchanged bool
		wantGates     map[string]gateslot.GateKey
		wantRewrote   []string
		wantFlagged   []string
	}{
		{
			name: "ATunedListGainsCommentsAndOtherKeysStay",
			input: "gates:\n    darn-write: {tiers: [0, 1], scope: own, lints: [tiers]}\n" +
				"    code-burler-fix: {tiers: [0, 1], scope: own, reports: [], lints: [tiers]}\n",
			wantGates: map[string]gateslot.GateKey{
				"darn-write":      {Tiers: []int{0, 1}, Scope: "own", Lints: []string{"tiers"}},
				"code-burler-fix": {Tiers: []int{0, 1}, Scope: "own", Lints: []string{"tiers", "comments"}},
			},
			wantRewrote: []string{addedLine},
		},
		{
			name:        "AnEmptyListGainsComments",
			input:       "gates:\n  code-burler-fix: {tiers: [0], scope: own, lints: []}\n",
			wantGates:   map[string]gateslot.GateKey{"code-burler-fix": {Tiers: []int{0}, Scope: "own", Lints: []string{"comments"}}},
			wantRewrote: []string{addedLine},
		},
		{
			name:        "ANullListGainsComments",
			input:       "gates:\n  code-burler-fix: {tiers: [0], scope: own, lints: ~}\n",
			wantGates:   map[string]gateslot.GateKey{"code-burler-fix": {Tiers: []int{0}, Scope: "own", Lints: []string{"comments"}}},
			wantRewrote: []string{addedLine},
		},
		{
			name: "AnAnchoredListAnotherKeyAliasesIsFlagged",
			input: "gates:\n  code-burler-fix: {tiers: [0], scope: own, lints: &own [tiers]}\n" +
				"  darn-write: {tiers: [0], scope: own, lints: *own}\n",
			wantUnchanged: true,
			wantFlagged:   []string{sharedLine},
		},
		{
			name:          "AListHoldingCommentsIsUnchanged",
			input:         "gates:\n  code-burler-fix: {tiers: [0], scope: own, lints: [tiers, comments]}\n",
			wantUnchanged: true,
		},
		{
			name:          "AnEntryWithoutLintsIsUnchanged",
			input:         "gates:\n  code-burler-fix: {tiers: [0, 1], scope: own}\n",
			wantUnchanged: true,
		},
		{
			name:          "NoGatesIsUnchanged",
			input:         "scoper: go\n",
			wantUnchanged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := gateslot.AddCommentsLintToBurlerFix([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("AddCommentsLintToBurlerFix() error = %v; want nil", err)
			}
			if tt.wantUnchanged {
				if string(got) != tt.input {
					t.Errorf("AddCommentsLintToBurlerFix() rewrote the file to %q; want it unchanged", got)
				}
			} else {
				var decoded struct {
					Gates map[string]gateslot.GateKey `yaml:"gates"`
				}
				if err := yaml.Unmarshal(got, &decoded); err != nil {
					t.Fatalf("rewritten file does not parse: %v", err)
				}
				if diff := cmp.Diff(tt.wantGates, decoded.Gates); diff != "" {
					t.Errorf("AddCommentsLintToBurlerFix() gates mismatch (-want +got):\n%s", diff)
				}
			}
			if diff := cmp.Diff(tt.wantRewrote, rewrote); diff != "" {
				t.Errorf("AddCommentsLintToBurlerFix() rewrote mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantFlagged, flagged); diff != "" {
				t.Errorf("AddCommentsLintToBurlerFix() flagged mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
