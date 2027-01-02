// farmthreads_test.go pins when the dobby tells of a farm's changed thread count, and where the line goes.

package dobbyengine

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFarmThreads_ToldOncePerChange(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newPassHarness(t)
	var reading FarmThreads
	away := false
	var slacked []string
	h.d.deps.FarmThreads = func() ([]FarmThreads, error) { return []FarmThreads{reading}, nil }
	h.d.deps.WaitReminders.Away = func() (bool, error) { return away, nil }
	h.d.deps.KnockOff.Reach = func() (SlackReach, error) { return SlackReach{ButtonOn: true}, nil }
	h.d.deps.KnockOff.Slack = func(_ context.Context, line string) error {
		slacked = append(slacked, line)
		return nil
	}
	check := func(threads int) {
		reading = FarmThreads{Farm: "forge", Threads: threads, At: h.clock.now()}
		h.advance(time.Minute)
		h.tick(true)
	}

	check(32)
	check(32)
	if len(h.fake.notices) != 0 {
		t.Fatalf("notices over an unchanged count = %q; want none", h.fake.notices)
	}
	check(8)
	check(8)
	want := []string{"[dobby farm] farm forge now lets gate runs use 8 threads; the runs before could use 32"}
	if !slices.Equal(h.fake.notices, want) {
		t.Errorf("notices after a fall = %q; want %q", h.fake.notices, want)
	}

	away = true
	check(32)
	wantSlack := []string{"[dobby farm] farm forge now lets gate runs use 32 threads; the runs before could use 8"}
	if !slices.Equal(slacked, wantSlack) || !slices.Equal(h.fake.notices, want) {
		t.Errorf("Slack lines, notices after a rise while away = %q, %q; want %q and no new notice", slacked, h.fake.notices, wantSlack)
	}
}
