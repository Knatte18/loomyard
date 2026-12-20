// choices_test.go tables the pure decisions of the own-hold walk and the hub notifiers, and the halt notice's stamp.

package orchcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOrchChoices(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ownHoldStep", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			facts holdStepFacts
			want  holdStep
		}{
			{holdStepFacts{listed: true}, holdCovered},
			{holdStepFacts{root: true, listed: true}, holdCovered},
			{holdStepFacts{listed: true, ownOwner: true}, holdCovered},
			{holdStepFacts{root: true}, holdNotCovered},
			{holdStepFacts{ownOwner: true}, holdNotCovered},
			{holdStepFacts{}, holdUp},
		}
		for _, tt := range tests {
			if got := ownHoldStep(tt.facts); got != tt.want {
				t.Errorf("ownHoldStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		}
	})

	t.Run("noticeForHub", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			facts noticeHubFacts
			want  bool
		}{
			{noticeHubFacts{own: "/hubs/one", named: "/hubs/one"}, true},
			{noticeHubFacts{own: "/hubs/one", named: "/hubs/two"}, false},
		}
		for _, tt := range tests {
			if got := noticeForHub(tt.facts); got != tt.want {
				t.Errorf("noticeForHub(%+v) = %v; want %v", tt.facts, got, tt.want)
			}
		}
	})

	t.Run("drivableEntry", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			facts hubEntryFacts
			want  bool
		}{
			{hubEntryFacts{name: "main", isDir: true}, true},
			{hubEntryFacts{name: ".bare", isDir: true}, false},
			{hubEntryFacts{name: "_board", isDir: true}, false},
			{hubEntryFacts{name: "main"}, false},
		}
		for _, tt := range tests {
			if got := drivableEntry(tt.facts); got != tt.want {
				t.Errorf("drivableEntry(%+v) = %v; want %v", tt.facts, got, tt.want)
			}
		}
	})

	t.Run("StampAutonomy", func(t *testing.T) {
		t.Parallel()
		const want = "the run halted; autonomy: full"
		if got := StampAutonomy("the run halted", dobbyengine.AutonomyLevel("full")); got != want {
			t.Errorf("StampAutonomy() = %q; want %q", got, want)
		}
	})
}
