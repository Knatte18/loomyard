// dobbyrunwatch_test.go pins, over a hubforge hub, when the run watch reads a child's halted stop as held by its arbiter.

package beamcli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestArbiterHoldsChildStop(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "task"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, slug)
	prime := h.Location
	pair, err := pairLocation(prime, slug)
	if err != nil {
		t.Fatalf("pairLocation(%s) = _, %v; want nil", slug, err)
	}
	statusPath := shedrun.StatusFile(pair, shedrun.SelfRunID)
	parkPath := shedrun.ParkMarker(pair, shedrun.SelfRunID)
	// The memory record of the run's batten, as its Run-Shed row writes it.
	memoryPath := filepath.Join(shedrun.ScratchDir(prime, slug), battenrecipe.NameRunShed+"-memory.json")
	base := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	holds := arbiterHoldsChildStop(prime)

	write := func(t *testing.T, path, content string, at time.Time) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatalf("set the times of %s: %v", path, err)
		}
	}
	episode := func(state string) string {
		return fmt.Sprintf(`{"episode":{"known":true,"state":%q,"since":%q}}`, state, base.Format(time.RFC3339))
	}

	tests := []struct {
		name  string
		state string
		// statusAt and parkAt are offsets from base, and a zero parkAt writes no park marker.
		statusAt, parkAt time.Duration
		memory           string
		// verdictAt is the offset of the status's one history entry, and zero writes none.
		verdictAt time.Duration
		want      bool
	}{
		{name: "NoParkMarkerHolds", state: "blocked", want: true},
		{name: "AParkMarkerAfterTheStatusEndsTheHold", state: "blocked", parkAt: time.Second},
		{name: "AParkMarkerOlderThanTheStatusStillHolds", state: "blocked", statusAt: 2 * time.Second, parkAt: time.Second, want: true},
		{name: "ARewriteInTheRecordedEpisodeKeepsTheParkMarker", state: "blocked", statusAt: 2 * time.Second, parkAt: time.Second, memory: episode("blocked")},
		{name: "AVerdictAfterTheRecordedEpisodeStartsANewStop", state: "blocked", statusAt: 2 * time.Second, parkAt: time.Second, memory: episode("blocked"), verdictAt: 2 * time.Second, want: true},
		{name: "AnEpisodeOfAnotherStateIsNotRead", state: "blocked", statusAt: 2 * time.Second, parkAt: time.Second, memory: episode("running"), want: true},
		{name: "ARunningChildIsNotHeld", state: "running"},
	}
	// The cases share one hub pair's files, so they run in sequence.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, path := range []string{parkPath, memoryPath} {
				if err := os.RemoveAll(path); err != nil {
					t.Fatalf("remove %s: %v", path, err)
				}
			}
			history := ""
			if tt.verdictAt != 0 {
				history = fmt.Sprintf(`{"producer":"Plan-Write","outcome":"stuck","at":%q}`, base.Add(tt.verdictAt).Format(time.RFC3339))
			}
			status := fmt.Sprintf(`{"state":%q,"current_producer":"Plan-Write","history":[%s]}`, tt.state, history)
			write(t, statusPath, status, base.Add(tt.statusAt))
			if tt.parkAt != 0 {
				write(t, parkPath, "", base.Add(tt.parkAt))
			}
			if tt.memory != "" {
				write(t, memoryPath, tt.memory, base)
			}

			got, err := holds(slug, base.Add(time.Minute))
			if err != nil || got != tt.want {
				t.Errorf("arbiterHoldsChildStop(%s) = %v, %v; want %v, nil", slug, got, err, tt.want)
			}
		})
	}
}
