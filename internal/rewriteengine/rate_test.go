// rate_test.go covers the choice of a context rate from the measurements of finished blocks.

package rewriteengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/rewriteengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMeasuredRateIsTheHighestOfTheBlocksThatCount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	measured := func(round, model, effort string, bytes, peak int) rewriteengine.Measurement {
		return rewriteengine.Measurement{Round: round, Model: model, Effort: effort, Bytes: bytes, Peak: peak}
	}
	tests := []struct {
		name         string
		measurements []rewriteengine.Measurement
		wantRate     float64
		wantBlocks   int
	}{
		{"None", nil, 1.25, 0},
		{"One", []rewriteengine.Measurement{measured("short", "haiku", "medium", 20_000, 60_000)}, 2, 1},
		{"Several", []rewriteengine.Measurement{
			measured("short", "haiku", "medium", 20_000, 60_000),
			measured("short", "haiku", "medium", 20_000, 70_000),
			measured("short", "haiku", "medium", 40_000, 60_000),
		}, 2.5, 3},
		{"SmallBesideLarge", []rewriteengine.Measurement{
			measured("short", "haiku", "medium", 1_000, 40_000),
			measured("short", "haiku", "medium", 20_000, 60_000),
		}, 2, 1},
		{"SmallAlone", []rewriteengine.Measurement{measured("short", "haiku", "medium", 1_000, 40_000)}, 1.25, 0},
		{"SizeUnknown", []rewriteengine.Measurement{measured("short", "haiku", "medium", 0, 60_000)}, 1.25, 0},
		{"OtherRoundModelOrEffort", []rewriteengine.Measurement{
			measured("long", "haiku", "medium", 20_000, 60_000),
			measured("short", "sonnet", "medium", 20_000, 60_000),
			measured("short", "haiku", "high", 20_000, 60_000),
		}, 1.25, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			choice := shuttleengine.ModelChoice{Model: "haiku", Effort: "medium"}
			rate, blocks := rewriteengine.MeasuredRate(tt.measurements, rewriteengine.Round{Name: "short", Rate: 1.25}, choice)
			if rate != tt.wantRate || blocks != tt.wantBlocks {
				t.Errorf("MeasuredRate() = %v from %d blocks; want %v from %d", rate, blocks, tt.wantRate, tt.wantBlocks)
			}
		})
	}
}
