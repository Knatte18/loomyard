//go:build linux

// deploygit_test.go pins which entries of the host's environment the deploy command keeps.

package areacli_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/areacli"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEnvironmentWithoutHubPaths(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const hub = "/work/hub"
	tests := []struct {
		name        string
		environment []string
		want        []string
	}{
		{"KeepsHostEntries", []string{"HOME=/home/operator", "LANG=C", "EMPTY="}, []string{"HOME=/home/operator", "LANG=C", "EMPTY="}},
		{"DropsAPathUnderTheHub", []string{"CACHE=/work/hub/cache", "HOME=/home/operator"}, []string{"HOME=/home/operator"}},
		{"DropsTheHubRootItself", []string{"ROOT=/work/hub/", "HOME=/home/operator"}, []string{"HOME=/home/operator"}},
		{"KeepsTheHubRootsSibling", []string{"CACHE=/work/hub-other/cache"}, []string{"CACHE=/work/hub-other/cache"}},
		{"DropsTheHubElementAfterAHostElement", []string{"PATH=/usr/bin:/work/hub/bin"}, []string{"PATH=/usr/bin"}},
		{"KeepsTheHostElementsAfterAHubElement", []string{"PATH=/work/hub/bin:/usr/bin"}, []string{"PATH=/usr/bin"}},
		{"DropsTheHubElementBetweenHostElements", []string{"PATH=/usr/bin:/work/hub/bin:/usr/local/bin"}, []string{"PATH=/usr/bin:/usr/local/bin"}},
		{"DropsAListOfHubElementsAlone", []string{"PATH=/work/hub/a:/work/hub/b"}, nil},
		{"KeepsARelativeElement", []string{"PATH=bin:/usr/bin"}, []string{"PATH=bin:/usr/bin"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := areacli.EnvironmentWithoutHubPaths(tt.environment, hub)
			if !slices.Equal(got, tt.want) {
				t.Errorf("EnvironmentWithoutHubPaths(%q) = %q; want %q", tt.environment, got, tt.want)
			}
		})
	}
}
