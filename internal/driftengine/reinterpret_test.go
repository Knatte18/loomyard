// reinterpret_test.go covers DropSkipFileArguments over hub drift.yaml bytes.

package driftengine_test

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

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
