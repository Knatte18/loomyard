// recur_test.go pins how often the prime's dobby has the board file its recurring tasks, and the lines it logs.

package dobbyengine

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFileRecurringFilesAtMostOncePerInterval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	start := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	var calls []time.Time
	var lines []string
	d := &daemon{deps: Deps{
		FileRecurring: func(now time.Time) ([]string, error) {
			calls = append(calls, now)
			return []string{"upkeep-2026w51"}, nil
		},
		FileRecurringLevel: func() (AutonomyLevel, error) { return AutonomyOff, nil },
		Log:                func(_, line string, _ bool) { lines = append(lines, line) },
	}}
	for _, at := range []time.Time{start, start.Add(59 * time.Second), start.Add(time.Minute)} {
		if err := d.fileRecurring(at); err != nil {
			t.Fatalf("fileRecurring(%s) = %v; want nil", at.Format(time.TimeOnly), err)
		}
	}
	if want := []time.Time{start, start.Add(time.Minute)}; !slices.Equal(calls, want) {
		t.Errorf("FileRecurring calls = %v; want %v", calls, want)
	}
	want := []string{"2026-12-14T09:00:00Z recurring task upkeep-2026w51 filed", "2026-12-14T09:01:00Z recurring task upkeep-2026w51 filed"}
	if !slices.Equal(lines, want) {
		t.Errorf("logged lines = %q; want %q", lines, want)
	}
}
