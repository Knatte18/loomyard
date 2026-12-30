// memoryparts_test.go covers when the packages of one command run apart for the memory they held in earlier runs.

package gatecore_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMemoryPartsKeepsTheHeaviestPackagesApart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	packages := []string{"./a", "./b", "./c", "./d", "./new"}
	heavy := map[string]int64{"./a": 10, "./b": 60, "./c": 50, "./d": 5}
	tests := []struct {
		name  string
		facts gatecore.MemoryFacts
		want  [][]string
	}{
		{
			"TheHeaviestFitTogether",
			gatecore.MemoryFacts{Packages: packages, Peaks: heavy, Parallel: 2, Room: 110},
			[][]string{packages},
		},
		{
			"NoPackageHasAnEarlierValue",
			gatecore.MemoryFacts{Packages: packages, Parallel: 2, Room: 1},
			[][]string{packages},
		},
		{
			"NoLimitIsKnown",
			gatecore.MemoryFacts{Packages: packages, Peaks: heavy, Parallel: 2},
			[][]string{packages},
		},
		{
			"OnePackageRunsAtATime",
			gatecore.MemoryFacts{Packages: packages, Peaks: heavy, Parallel: 1, Room: 20},
			[][]string{packages},
		},
		{
			"TheHeaviestPassTheRoomTogether",
			gatecore.MemoryFacts{Packages: packages, Peaks: heavy, Parallel: 2, Room: 100},
			[][]string{{"./a", "./b", "./d"}, {"./c", "./new"}},
		},
		{
			"APackageOverTheRoomRunsAlone",
			gatecore.MemoryFacts{Packages: packages, Peaks: heavy, Parallel: 4, Room: 20},
			[][]string{{"./b"}, {"./c"}, {"./a", "./d", "./new"}},
		},
		{
			"MorePackagesThanPartsShareTheLeastFilled",
			gatecore.MemoryFacts{
				Packages: []string{"./a", "./b", "./c", "./d", "./e"}, Parallel: 2, Room: 1,
				Peaks: map[string]int64{"./a": 9, "./b": 9, "./c": 9, "./d": 9, "./e": 8},
			},
			[][]string{{"./a", "./e"}, {"./b"}, {"./c"}, {"./d"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, gatecore.MemoryParts(tt.facts)); diff != "" {
				t.Errorf("MemoryParts() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
