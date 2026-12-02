// weftpathspec_test.go tests which pathspec entries a records commit stages.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFilterWeftPathspec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pathspec := []string{"_lym", ":(exclude)_lym/tmp", "notes", "gone"}
	if got, want := fabriccore.PlainPathspecEntries(pathspec), []string{"_lym", "notes", "gone"}; !slices.Equal(got, want) {
		t.Errorf("PlainPathspecEntries() = %q; want %q", got, want)
	}

	tests := []struct {
		name         string
		matched      map[string]bool
		want         []string
		wantPositive bool
	}{
		{"MatchedEntriesAndMagicOnesAreKept", map[string]bool{"_lym": true, "notes": true}, []string{"_lym", ":(exclude)_lym/tmp", "notes"}, true},
		{"MagicEntriesAloneAreNotPositive", nil, []string{":(exclude)_lym/tmp"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, positive := fabriccore.FilterWeftPathspec(pathspec, tt.matched)
			if !slices.Equal(got, tt.want) || positive != tt.wantPositive {
				t.Errorf("FilterWeftPathspec() = (%q, %v); want (%q, %v)", got, positive, tt.want, tt.wantPositive)
			}
		})
	}
}
