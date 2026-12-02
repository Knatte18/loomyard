// stops_test.go covers what a run's stops add up to and the line of a kill at a tier's memory cap.

package gaterun

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// A run's stops are slice pressure alone only when every one is a slice-pressure kill of the memory guard.
func TestStops(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pressure := GuardKill{Line: "pressure kill", Killed: gateslot.GuardKill{SlicePressure: true}}
	overCap := GuardKill{Line: "over-cap kill"}
	tests := []struct {
		name  string
		stops Stops
		want  bool
	}{
		{"NoStop", Stops{}, false},
		{"SlicePressureKills", Stops{GuardKills: []GuardKill{pressure, pressure}}, true},
		{"BesideAnOverCapKill", Stops{GuardKills: []GuardKill{pressure, overCap}}, false},
		{"BesideTheMemoryCap", Stops{GuardKills: []GuardKill{pressure}, MemoryCap: "memory cap"}, false},
		{"BesideTheProcessCap", Stops{GuardKills: []GuardKill{pressure}, ProcessCap: "process cap"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.stops.SlicePressureOnly(); got != tt.want {
				t.Errorf("SlicePressureOnly() = %v; want %v", got, tt.want)
			}
		})
	}
}

// The kill line names the tier's memory cap in full, as the key to raise.
func TestMemoryCapLines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := TierMemoryCapLine("tier1", 64)

	for _, want := range []string{"gate test: tier1 held more than its gate.tiers.tier1.memory_mb of 64 MB", `or raise gate.tiers.tier1.memory_mb with "lym config gate" from the prime`} {
		if !strings.Contains(got, want) {
			t.Errorf("TierMemoryCapLine(tier1, 64) = %q; want it to hold %q", got, want)
		}
	}
}
