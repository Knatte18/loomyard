// seedchoice_test.go covers what a run's bootstrap records in its seed and the pathspec its commit names.

package loomcore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSeedChoice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A recorded value must win, so that `lym loom start` never writes a recipe or driver over an existing seed.
	tests := []struct {
		name     string
		recorded string
		found    bool
		unseeded string
		want     string
	}{
		{"UnseededTakesTheDefault", "", false, "llm", "llm"},
		{"ARecordedValueWinsOverTheDefault", "go", true, "llm", "go"},
		{"ARecordedRecipeIsKept", "darn", true, "tapestry", "darn"},
		{"AnEmptyRecordedValueIsKept", "", true, "llm", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.SeedChoice(tt.recorded, tt.found, tt.unseeded); got != tt.want {
				t.Errorf("SeedChoice(%q, %v, %q) = %q; want %q", tt.recorded, tt.found, tt.unseeded, got, tt.want)
			}
		})
	}
}

func TestBootstrapCommitPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// The status file, the seed and the origin record are always committed, so a crashed bootstrap's seed self-heals.
	base := loomcore.BootstrapPaths{Status: "status.json", Seed: "seed.json", Origin: "origin.json", Friction: "friction", StencilPins: "pins.json"}
	tests := []struct {
		name               string
		frictionHasContent bool
		pinsOnDisk         bool
		want               []string
	}{
		{"NoFrictionContentAndNoPins", false, false, []string{"status.json", "seed.json", "origin.json"}},
		{"FrictionDirectoryHasContent", true, false, []string{"status.json", "seed.json", "origin.json", "friction"}},
		{"StencilPinsRecordOnDisk", false, true, []string{"status.json", "seed.json", "origin.json", "pins.json"}},
		{"FrictionDirectoryAndStencilPins", true, true, []string{"status.json", "seed.json", "origin.json", "friction", "pins.json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			paths := base
			paths.FrictionHasContent = tt.frictionHasContent
			paths.StencilPinsOnDisk = tt.pinsOnDisk
			if got := loomcore.BootstrapCommitPaths(paths); !slices.Equal(got, tt.want) {
				t.Errorf("BootstrapCommitPaths(%+v) = %q; want %q", paths, got, tt.want)
			}
		})
	}
}
