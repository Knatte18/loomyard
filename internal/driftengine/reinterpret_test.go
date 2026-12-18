// reinterpret_test.go covers DropSkipFileArguments over hub drift.yaml bytes.
// It also covers the carries across the change of drift.judge_ask_parent's default:
// the drops over the hub file, the profiles' blocks and an entry's run settings, and the carry of the local layers.

package driftengine_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stepCommands is the part of drift.yaml the rewrite touches, and the timeout it must keep.
type stepCommands struct {
	Capture struct {
		Command    string `yaml:"command"`
		TimeoutMin int    `yaml:"timeout_min"`
	} `yaml:"capture"`
	Compare struct {
		Command string `yaml:"command"`
	} `yaml:"compare"`
}

// TestDropSkipFileArguments pins which uses of {skip_file} the rewrite removes and which it flags.
// An argument handing the placeholder over as a variable or a long option's value is removed, the rest kept whole;
// a command with any other use is left whole and is flagged naming the command's key.
func TestDropSkipFileArguments(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		captureKey = "drift.capture.command"
		compareKey = "drift.compare.command"
	)
	tests := []struct {
		name        string
		capture     string
		compare     string
		wantCapture string
		wantCompare string
		wantRewrote []string
		wantFlagged []string
	}{
		{
			name:        "TheLongOptionInBothCommands",
			capture:     "dotnet run --project src/R -- capture {baseline_dir} --skip-file {skip_file}",
			compare:     "dotnet run --project src/R -- compare {baseline_dir} --skip-file {skip_file}",
			wantCapture: "dotnet run --project src/R -- capture {baseline_dir}",
			wantCompare: "dotnet run --project src/R -- compare {baseline_dir}",
			wantRewrote: []string{captureKey, compareKey},
		},
		{name: "TheLongOptionWithAnEqualsSign", capture: "run --skip-file={skip_file} {baseline_dir}",
			wantCapture: "run {baseline_dir}", wantRewrote: []string{captureKey}},
		{name: "TheLongOptionQuoted", capture: `run --skip-file "{skip_file}" {baseline_dir}`,
			wantCapture: "run {baseline_dir}", wantRewrote: []string{captureKey}},
		{name: "AVariableBetweenOtherArguments", capture: "run --rm -e NORCE_BASELINE_SKIP_FILE={skip_file} -v {baseline_dir}:/out img",
			wantCapture: "run --rm -v {baseline_dir}:/out img", wantRewrote: []string{captureKey}},
		{name: "TwoVariablesSideBySide", capture: "run -e A={skip_file} --env 'B={skip_file}' --env=C={skip_file} {baseline_dir}",
			wantCapture: "run {baseline_dir}", wantRewrote: []string{captureKey}},
		{name: "OnItsOwnContinuedLine", capture: "run \\\n  --skip-file {skip_file} \\\n  {baseline_dir}",
			wantCapture: "run \\\n  \\\n  {baseline_dir}", wantRewrote: []string{captureKey}},
		{name: "APositionalUseIsFlaggedAndTheOtherStepStillRewritten",
			capture: "cat {skip_file} {baseline_dir}", compare: "run --skip-file {skip_file}",
			wantCapture: "cat {skip_file} {baseline_dir}", wantCompare: "run",
			wantRewrote: []string{compareKey}, wantFlagged: []string{captureKey}},
		{name: "AnArgumentEndingAShellStringIsFlagged", capture: "sh -c 'run -e A={skip_file}' {baseline_dir}",
			wantCapture: "sh -c 'run -e A={skip_file}' {baseline_dir}", wantFlagged: []string{captureKey}},
		{name: "ASwitchBeforeAPositionalUseIsFlagged", capture: "run --verbose {skip_file} {baseline_dir}",
			wantCapture: "run --verbose {skip_file} {baseline_dir}", wantFlagged: []string{captureKey}},
		{name: "AMixedCommandIsFlaggedAndLeftWhole", capture: "run --skip-file {skip_file} {baseline_dir} {skip_file}",
			wantCapture: "run --skip-file {skip_file} {baseline_dir} {skip_file}", wantFlagged: []string{captureKey}},
		{name: "NoPlaceholder", capture: "run --skip-file x {baseline_dir}", wantCapture: "run --skip-file x {baseline_dir}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			document := map[string]any{"enabled": true, "capture": map[string]any{"command": tt.capture, "timeout_min": 30}}
			if tt.compare != "" {
				document["compare"] = map[string]any{"command": tt.compare, "timeout_min": 30}
			}
			existing, err := yaml.Marshal(document)
			if err != nil {
				t.Fatalf("yaml.Marshal: %v", err)
			}

			rewritten, rewrote, flagged, err := driftengine.DropSkipFileArguments(existing, nil)
			if err != nil {
				t.Fatalf("DropSkipFileArguments(%q): %v", existing, err)
			}

			if len(tt.wantRewrote) == 0 && string(rewritten) != string(existing) {
				t.Errorf("DropSkipFileArguments(%q) rewritten = %q; want the input unchanged", existing, rewritten)
			}
			var got stepCommands
			if err := yaml.Unmarshal(rewritten, &got); err != nil {
				t.Fatalf("yaml.Unmarshal(%q): %v", rewritten, err)
			}
			if got.Capture.Command != tt.wantCapture || got.Compare.Command != tt.wantCompare || got.Capture.TimeoutMin != 30 {
				t.Errorf("DropSkipFileArguments() commands = (%q, %q), capture timeout %d; want (%q, %q), 30",
					got.Capture.Command, got.Compare.Command, got.Capture.TimeoutMin, tt.wantCapture, tt.wantCompare)
			}
			if keys := linesKeys(rewrote, captureKey, compareKey); !slices.Equal(keys, tt.wantRewrote) {
				t.Errorf("DropSkipFileArguments() rewrote = %q; want one line naming each of %q", rewrote, tt.wantRewrote)
			}
			if keys := linesKeys(flagged, captureKey, compareKey); !slices.Equal(keys, tt.wantFlagged) {
				t.Errorf("DropSkipFileArguments() flagged = %q; want one line naming each of %q", flagged, tt.wantFlagged)
			}
		})
	}
}

// writeLocalDrift writes content as the local drift.yaml of the worktree anchored at anchor and returns its path.
func writeLocalDrift(t *testing.T, anchor, content string) string {
	t.Helper()
	path := configengine.LocalFile(anchor, driftengine.ConfigModule)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
	return path
}

// yamlDocument parses data into out, failing the test when it does not parse.
func yamlDocument(t *testing.T, data []byte, out any) {
	t.Helper()
	if err := yaml.Unmarshal(data, out); err != nil {
		t.Fatalf("yaml.Unmarshal(%q) = %v; want nil", data, err)
	}
}

// TestDropJudgeAskParentFalse pins what the carry of the hub drift.yaml does with judge_ask_parent and judge_interactive.
// A top-level false is removed and reported, and a true is kept.
// A true judge_interactive is flagged and kept, in the hub file and in a told worktree's local file alike.
func TestDropJudgeAskParentFalse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// hub is the hub file's content; absent passes nil bytes instead.
		hub    string
		absent bool
		// local is the content of the local drift.yaml of one told worktree, none when empty.
		local       string
		wantHub     map[string]any
		wantRewrote int
		// wantFlagged holds, per flagged line, the text it must hold.
		wantFlagged []string
		// wantFlaggedNamesLocal says the flagged lines each name the worktree's local file.
		wantFlaggedNamesLocal bool
	}{
		{name: "FalseIsDropped", hub: "judge_ask_parent: false\nenabled: true\n",
			wantHub: map[string]any{"enabled": true}, wantRewrote: 1},
		{name: "TrueIsKept", hub: "judge_ask_parent: true\n", wantHub: map[string]any{"judge_ask_parent": true}},
		{name: "InteractiveTrueIsFlaggedAndKept", hub: "judge_interactive: true\n",
			wantHub: map[string]any{"judge_interactive": true}, wantFlagged: []string{"judge_interactive"}},
		{name: "InteractiveFalseIsNotFlagged", hub: "judge_interactive: false\n", wantHub: map[string]any{"judge_interactive": false}},
		{name: "FalseDroppedBesideInteractiveTrue", hub: "judge_ask_parent: false\njudge_interactive: true\n",
			wantHub: map[string]any{"judge_interactive": true}, wantRewrote: 1, wantFlagged: []string{"judge_interactive"}},
		{name: "AbsentFileHoldsNeitherKey", absent: true},
		{name: "InteractiveTrueInALocalFileIsFlagged", hub: "enabled: true\n", local: "judge_interactive: true\n",
			wantHub: map[string]any{"enabled": true}, wantFlagged: []string{"judge_interactive"}, wantFlaggedNamesLocal: true},
		{name: "InteractiveFalseInALocalFileIsNotFlagged", hub: "enabled: true\n", local: "judge_interactive: false\n",
			wantHub: map[string]any{"enabled": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var existing []byte
			if !tt.absent {
				existing = []byte(tt.hub)
			}
			var worktrees []configengine.HubWorktree
			var localPath string
			if tt.local != "" {
				anchor := t.TempDir()
				localPath = writeLocalDrift(t, anchor, tt.local)
				worktrees = []configengine.HubWorktree{{Name: "task-a", Anchor: anchor}}
			}

			rewritten, rewrote, flagged, err := driftengine.DropJudgeAskParentFalse(existing, worktrees)
			if err != nil {
				t.Fatalf("DropJudgeAskParentFalse(%q): %v", tt.hub, err)
			}

			if tt.wantRewrote == 0 && string(rewritten) != string(existing) {
				t.Errorf("DropJudgeAskParentFalse(%q) rewritten = %q; want the input unchanged", tt.hub, rewritten)
			}
			var got map[string]any
			yamlDocument(t, rewritten, &got)
			if !reflect.DeepEqual(got, tt.wantHub) {
				t.Errorf("DropJudgeAskParentFalse(%q) rewritten values = %v; want %v", tt.hub, got, tt.wantHub)
			}
			if len(rewrote) != tt.wantRewrote || tt.wantRewrote > 0 && !strings.Contains(rewrote[0], "judge_ask_parent") {
				t.Errorf("DropJudgeAskParentFalse(%q) rewrote = %q; want %d line naming judge_ask_parent", tt.hub, rewrote, tt.wantRewrote)
			}
			if len(flagged) != len(tt.wantFlagged) {
				t.Fatalf("DropJudgeAskParentFalse(%q) flagged = %q; want %d lines", tt.hub, flagged, len(tt.wantFlagged))
			}
			for i, want := range tt.wantFlagged {
				if !strings.Contains(flagged[i], want) || tt.wantFlaggedNamesLocal && !strings.Contains(flagged[i], localPath) {
					t.Errorf("DropJudgeAskParentFalse(%q) flagged[%d] = %q; want it to name %q and, for a local file, %q", tt.hub, i, flagged[i], want, localPath)
				}
			}
		})
	}
}

// TestDropProfileJudgeAskParentFalse pins which blocks of a hub profiles.yaml lose drift.judge_ask_parent.
// A false is removed from its block and reported by the block's name, and a true is kept.
func TestDropProfileJudgeAskParentFalse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type profileBlocks = map[string]map[string]map[string]map[string]any
	tests := []struct {
		name        string
		input       string
		want        profileBlocks
		wantRewrote []string
	}{
		{
			name:  "FalseIsDroppedAndAnotherBlocksTrueKept",
			input: "light:\n  darn:\n    drift: {judge_ask_parent: false, scope: full}\nsolid:\n  darn:\n    drift: {judge_ask_parent: true}\n",
			want: profileBlocks{
				"light": {"darn": {"drift": {"scope": "full"}}},
				"solid": {"darn": {"drift": {"judge_ask_parent": true}}},
			},
			wantRewrote: []string{"light.darn"},
		},
		{
			name:  "EveryBlockHoldingAFalseIsReported",
			input: "mine:\n  darn:\n    drift: {judge_ask_parent: false, scope: full}\n  loom:\n    drift: {judge_ask_parent: false, scope: full}\n",
			want: profileBlocks{
				"mine": {"darn": {"drift": {"scope": "full"}}, "loom": {"drift": {"scope": "full"}}},
			},
			wantRewrote: []string{"mine.darn", "mine.loom"},
		},
		{
			name:  "TrueAloneLeavesTheFileAsItWas",
			input: "solid:\n  darn:\n    drift: {judge_ask_parent: true}\n",
			want:  profileBlocks{"solid": {"darn": {"drift": {"judge_ask_parent": true}}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rewritten, rewrote, flagged, err := driftengine.DropProfileJudgeAskParentFalse([]byte(tt.input), nil)
			if err != nil {
				t.Fatalf("DropProfileJudgeAskParentFalse(%q): %v", tt.input, err)
			}

			if len(tt.wantRewrote) == 0 && string(rewritten) != tt.input {
				t.Errorf("DropProfileJudgeAskParentFalse(%q) rewritten = %q; want the input unchanged", tt.input, rewritten)
			}
			var got profileBlocks
			yamlDocument(t, rewritten, &got)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DropProfileJudgeAskParentFalse(%q) rewritten values = %v; want %v", tt.input, got, tt.want)
			}
			if keys := linesKeys(rewrote, tt.wantRewrote...); !slices.Equal(keys, tt.wantRewrote) {
				t.Errorf("DropProfileJudgeAskParentFalse(%q) rewrote = %q; want one line naming each of %q", tt.input, rewrote, tt.wantRewrote)
			}
			if len(flagged) != 0 {
				t.Errorf("DropProfileJudgeAskParentFalse(%q) flagged = %q; want none", tt.input, flagged)
			}
		})
	}
}

// TestDropRunSettingsJudgeAskParentFalse pins what the carry of an entry's run settings does with judge_ask_parent.
// A false is removed, and a drift map it empties goes with it.
// A true, and settings with no drift map, come back as they were.
func TestDropRunSettingsJudgeAskParentFalse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		settings  map[string]any
		want      map[string]any
		wantLines int
	}{
		{
			name:      "FalseIsDroppedAndTheOtherDriftKeysKept",
			settings:  map[string]any{"drift": map[string]any{"judge_ask_parent": false, "scope": "full"}},
			want:      map[string]any{"drift": map[string]any{"scope": "full"}},
			wantLines: 1,
		},
		{
			name:      "FalseAloneDropsTheEmptiedDriftMap",
			settings:  map[string]any{"beam": map[string]any{"autonomy": "halts"}, "drift": map[string]any{"judge_ask_parent": false}},
			want:      map[string]any{"beam": map[string]any{"autonomy": "halts"}},
			wantLines: 1,
		},
		{
			name:     "TrueIsLeft",
			settings: map[string]any{"drift": map[string]any{"judge_ask_parent": true}},
			want:     map[string]any{"drift": map[string]any{"judge_ask_parent": true}},
		},
		{
			name:     "SettingsWithNoDriftMapAreLeft",
			settings: map[string]any{"beam": map[string]any{"autonomy": "halts"}},
			want:     map[string]any{"beam": map[string]any{"autonomy": "halts"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, lines := driftengine.DropRunSettingsJudgeAskParentFalse(tt.settings)

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DropRunSettingsJudgeAskParentFalse() settings = %v; want %v", got, tt.want)
			}
			if len(lines) != tt.wantLines || tt.wantLines > 0 && !strings.Contains(lines[0], "judge_ask_parent") {
				t.Errorf("DropRunSettingsJudgeAskParentFalse() lines = %q; want %d naming judge_ask_parent", lines, tt.wantLines)
			}
		})
	}
}

// TestCarryJudgeAskParentDefault pins what the carry of the local layers does with a local drift.yaml's judge_ask_parent.
// A false in a worktree other than the prime is removed and reported by the file's path.
// A false in the prime stays and is flagged with the command that removes it, and a true is left alone.
func TestCarryJudgeAskParentDefault(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		local string
		prime bool
		// wantValue is the judge_ask_parent the local file holds afterwards; nil means the key is absent.
		wantValue   any
		wantCarried bool
		wantFlagged bool
	}{
		{name: "FalseInAWorktreeIsDropped", local: "judge_ask_parent: false\n", wantCarried: true},
		{name: "FalseInThePrimeIsFlaggedAndKept", local: "judge_ask_parent: false\n", prime: true, wantValue: false, wantFlagged: true},
		{name: "TrueInAWorktreeIsKept", local: "judge_ask_parent: true\n", wantValue: true},
		{name: "NoLocalFileIsLeftAbsent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			// A worktree's anchor holds its config directory, which a local-layer write looks for.
			if err := os.MkdirAll(configengine.ConfigDir(anchor), 0o755); err != nil {
				t.Fatal(err)
			}
			path := configengine.LocalFile(anchor, driftengine.ConfigModule)
			if tt.local != "" {
				writeLocalDrift(t, anchor, tt.local)
			}

			carried, flagged := driftengine.CarryJudgeAskParentDefault([]configengine.HubWorktree{{Name: "task-a", Anchor: anchor, Main: tt.prime}})

			if (len(carried) == 1) != tt.wantCarried || len(carried) > 1 || tt.wantCarried && !strings.Contains(carried[0], path) {
				t.Errorf("CarryJudgeAskParentDefault() carried = %q; want one line naming %q: %v", carried, path, tt.wantCarried)
			}
			if (len(flagged) == 1) != tt.wantFlagged || len(flagged) > 1 ||
				tt.wantFlagged && !strings.Contains(flagged[0], "lym config drift --layer local --unset judge_ask_parent") {
				t.Errorf("CarryJudgeAskParentDefault() flagged = %q; want one line with the unset command: %v", flagged, tt.wantFlagged)
			}
			var values map[string]any
			if data, err := os.ReadFile(path); err == nil {
				yamlDocument(t, data, &values)
			}
			if got := values["judge_ask_parent"]; got != tt.wantValue {
				t.Errorf("local drift.yaml judge_ask_parent = %v after the carry; want %v", got, tt.wantValue)
			}
		})
	}
}

// linesKeys returns, per line, the one of keys the line names, or the line itself when it names none.
func linesKeys(lines []string, keys ...string) []string {
	var named []string
	for _, line := range lines {
		match := line
		for _, key := range keys {
			if strings.Contains(line, key) {
				match = key
			}
		}
		named = append(named, match)
	}
	return named
}
