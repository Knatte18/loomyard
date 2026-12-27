// keynames_test.go covers the full name of the gate.yaml key that bounds a tier or a build.

package gateslot_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTimeoutKeyName(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		run  string
		want string
	}{
		{"Tier", "tier2", "gate.tiers.tier2.timeout_min"},
		{"Build", "build", "gate.languages.<language>.build.timeout_min"},
		{"ALanguagesBuild", "build of python", "gate.languages.python.build.timeout_min"},
		{"ATiersOwnBuild", "build of tier3", "gate.tiers.tier3.build.timeout_min"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gateslot.TimeoutKeyName(tt.run); got != tt.want {
				t.Errorf("TimeoutKeyName(%q) = %q; want %q", tt.run, got, tt.want)
			}
		})
	}
}
