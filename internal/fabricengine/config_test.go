// config_test.go tests the reading of fabric's configuration values.

package fabricengine_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOriginArchiveTagRetention(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	day := 24 * time.Hour
	tests := []struct {
		name   string
		days   int
		want   time.Duration
		wantOn bool
	}{
		{"Unset", 0, 0, false},
		{"Negative", -5, 0, false},
		{"OneDay", 1, day, true},
		{"NinetyDays", 90, 90 * day, true},
		{"AtTheCeiling", 36500, 36500 * day, true},
		{"AboveTheCeiling", 36501, 36500 * day, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, on := fabricengine.Config{OriginArchiveTagRetentionDays: tt.days}.OriginArchiveTagRetention()
			if got != tt.want || on != tt.wantOn {
				t.Errorf("Config{OriginArchiveTagRetentionDays: %d}.OriginArchiveTagRetention() = (%v, %v); want (%v, %v)",
					tt.days, got, on, tt.want, tt.wantOn)
			}
		})
	}
}
