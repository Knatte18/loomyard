// triagesetting_test.go pins what LookupTriage adds over the per-key lookup of the triage settings.

package dobbyengine

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLookupTriage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// document is the prime's beam.yaml, empty for a prime that sets nothing.
		document string
		// runSettings is the head entry's beam run_settings, as JSON decodes them.
		runSettings map[string]any
		want        TriageSetting
	}{
		{
			name:     "EveryValueFillsTheStructAndTheTypesParse",
			document: "triage_cadence: immediate\ntriage_types: \"bug, enhancement,\"\ntriage_quiet_min: 3\ntriage_batch_min: 15\ntriage_batch_count: 0\n",
			want:     TriageSetting{Cadence: "immediate", Types: []string{"bug", "enhancement"}, QuietMin: 3, BatchMin: 15, BatchCount: 0},
		},
		{
			name:        "AnEntrysJSONNumberReadsAsAWholeNumber",
			runSettings: map[string]any{"triage_batch_min": float64(30)},
			want:        TriageSetting{Cadence: "batch", Types: []string{"bug"}, QuietMin: 5, BatchMin: 30, BatchCount: 10},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := t.TempDir()
			if tt.document != "" {
				writeBeamLayer(t, prime, tt.document)
			}
			head := TaskSettingPlace{Name: "t", Entry: true, RunSettings: map[string]any{"beam": tt.runSettings}}
			got, err := LookupTriage(TaskSettingChain{Places: []TaskSettingPlace{head, {Anchor: prime}}})
			if err != nil {
				t.Fatalf("LookupTriage() = _, %v; want nil", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("LookupTriage() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
