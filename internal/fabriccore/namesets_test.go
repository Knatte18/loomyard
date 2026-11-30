// namesets_test.go tests the wired and pathspec name sets built from configured directory names.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJunctionNameSets(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		dirs         []string
		wantPathspec []string
		wantWired    []string
	}{
		{
			name:         "ConfigNamingNeitherStructuralDirectory",
			dirs:         []string{"_extra"},
			wantPathspec: []string{"_lym", "_extra"},
			wantWired:    []string{"_lym", ".lym", "_extra"},
		},
		{
			name:         "ConfigRepeatingAStructuralDirectory",
			dirs:         []string{"_lym", "_pattern"},
			wantPathspec: []string{"_lym", "_pattern"},
			wantWired:    []string{"_lym", ".lym", "_pattern"},
		},
		{
			name:         "HubReservedNamesFiltered",
			dirs:         append(slices.Clone(fabriclayout.HubReservedNames()), "_extra"),
			wantPathspec: []string{"_lym", "_extra"},
			wantWired:    []string{"_lym", ".lym", "_extra"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := fabriccore.PathspecNames(tt.dirs); !slices.Equal(got, tt.wantPathspec) {
				t.Errorf("PathspecNames(%q) = %q; want %q", tt.dirs, got, tt.wantPathspec)
			}
			if got := fabriccore.JunctionNames(tt.dirs); !slices.Equal(got, tt.wantWired) {
				t.Errorf("JunctionNames(%q) = %q; want %q", tt.dirs, got, tt.wantWired)
			}
		})
	}
}
