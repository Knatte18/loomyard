// passgate_integration_test.go drives the network gate a pass run in process carries, over a real hub fixture.

package battencli

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPassNetworkGate drives every pass over one hub, so its subtests run in order over the hub's one pause record.
// Each subtest leaves no call in flight; the cancelled calls run last, since they leave a live pause of the slug.
func TestPassNetworkGate(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const slug = "some-slug"

	h := copyHub(t, hubforge.Shape{Anchor: "."})
	geometry, err := hubgeom.PauseGeometry(h.Location)
	if err != nil {
		t.Fatalf("PauseGeometry() = %v; want nil", err)
	}
	pausedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setLive := func(t *testing.T, live ...pauserecord.Entry) {
		t.Helper()
		if _, err := pauserecord.Update(geometry.RecordPath, pausedAt, func(record *pauserecord.Record) error {
			record.Live = live
			return nil
		}); err != nil {
			t.Errorf("pauserecord.Update() = %v; want nil", err)
		}
	}

	tests := []struct {
		name string
		// inProcess makes the receiver that of a pass run inside its caller's process.
		inProcess bool
		wantSlugs []string
	}{
		{"A_pass_run_in_process_marks_its_calls_in_flight_under_its_runs_slug", true, []string{slug}},
		{"A_pass_in_a_process_of_its_own_carries_no_gate", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &battenCLI{}
			if tt.inProcess {
				pass, stop := context.WithCancel(context.Background())
				t.Cleanup(stop)
				c.inProcess = &inProcessPass{ctx: pass, stop: stop}
			}

			c.gateNetworkCalls(h.Location, slug)
			_, done, err := pauserecord.NetworkContext(c.networkContext(), "fetch")
			if err != nil {
				t.Fatalf("NetworkContext() = %v; want nil", err)
			}
			defer done()

			ops, err := pauserecord.ListNetOps(geometry.RecordPath, func(int, string) bool { return true })
			if err != nil {
				t.Fatalf("ListNetOps() = %v; want nil", err)
			}
			var slugs []string
			for _, op := range ops {
				slugs = append(slugs, op.Slug)
			}
			if len(slugs) != len(tt.wantSlugs) || (len(slugs) == 1 && slugs[0] != tt.wantSlugs[0]) {
				t.Errorf("slugs of the calls in flight = %q; want %q", slugs, tt.wantSlugs)
			}
		})
	}

	t.Run("A_passs_hand_over_is_marked_in_flight_under_its_runs_slug", func(t *testing.T) {
		pass, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		c := &battenCLI{}
		c.inProcess = &inProcessPass{ctx: pass, stop: stop}
		c.gateNetworkCalls(h.Location, slug)

		// The notice goes out once the hand-over's git steps are done, inside the hand-over.
		var slugs []string
		err := pairteardown.HandOver(h.Location, "ghost", fabriclayout.TakeoverEntry{Machine: "oslo"}, pairteardown.RunPush{
			Context: c.networkContext(),
			Notifier: func(string, fabriclayout.PushNotice) (bool, error) {
				ops, err := pauserecord.ListNetOps(geometry.RecordPath, func(int, string) bool { return true })
				for _, op := range ops {
					slugs = append(slugs, op.Slug)
				}
				return true, err
			},
		})

		if !errors.Is(err, fabricengine.ErrHandedOver) {
			t.Fatalf("HandOver() = %v; want an error wrapping ErrHandedOver", err)
		}
		if !slices.Equal(slugs, []string{slug}) {
			t.Errorf("slugs of the calls in flight during the hand-over = %q; want %q", slugs, []string{slug})
		}
	})

	t.Run("A_cancel_of_a_held_catch_up_fetch_reads_as_a_cancel", func(t *testing.T) {
		setLive(t, pauserecord.Entry{Scope: slug, PausedAt: pausedAt})
		gate, ok := tendercli.PassGate(h.Location, slug)
		if !ok {
			t.Fatal("PassGate() reported false; want the gate of a hub with a board")
		}
		pass, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		gate.Notify = func(string) {}
		// The pause lifts as the cancel ends the wait, so a probe of origin after the cancel would succeed.
		gate.Sleep = func(ctx context.Context, _ time.Duration) error {
			setLive(t)
			stop()
			return ctx.Err()
		}

		err := fetchRunForCatchUp(pauserecord.WithGate(pass, gate), h.Location, "ghost")

		if !errors.Is(err, context.Canceled) {
			t.Errorf("fetchRunForCatchUp() = %v; want an error wrapping context.Canceled", err)
		}
		if errors.Is(err, dobbyengine.ErrOriginUnreachable) || errors.Is(err, fabricengine.ErrFetchFailedLocally) {
			t.Errorf("fetchRunForCatchUp() = %v; want a cancel blamed on neither origin nor the local repository", err)
		}
	})

	// A pass cancelled before its calls go out stops each at the gate, so a call that drops the pass's context succeeds.
	cancelledCalls := []struct {
		name string
		call func(c *battenCLI) error
	}{
		// The start's owner check pulls the board and claims the prime ahead of the wiring.
		{"A_cancelled_passs_start_claim_stops_at_the_gate", func(c *battenCLI) error {
			_, err := c.armAt(h.Location, slug, true, "run")
			return err
		}},
		{"A_cancelled_passs_catch_up_stops_at_the_gate", func(c *battenCLI) error {
			c.gateNetworkCalls(h.Location, slug)
			if err := c.wire(h.Location, slug); err != nil {
				return err
			}
			_, err := c.catchUp()
			return err
		}},
		{"A_cancelled_passs_machine_registration_stops_at_the_gate", func(c *battenCLI) error {
			c.gateNetworkCalls(h.Location, slug)
			return HubCatchUp(c.networkContext(), h.Location, nil).Register()
		}},
		{"A_cancelled_passs_board_sync_stops_at_the_gate", func(c *battenCLI) error {
			c.gateNetworkCalls(h.Location, slug)
			if err := c.wire(h.Location, slug); err != nil {
				return err
			}
			c.location, c.slug = h.Location, slug
			deps, err := c.driverDepsFor()
			if err != nil {
				return err
			}
			return deps.BoardSync()
		}},
		{"A_cancelled_passs_records_push_stops_at_the_gate", func(c *battenCLI) error {
			c.gateNetworkCalls(h.Location, slug)
			return battenCommitStatusDeps(h.Location, slug, c.networkContext()).Push()
		}},
		{"A_cancelled_passs_hand_over_stops_at_the_gate", func(c *battenCLI) error {
			c.gateNetworkCalls(h.Location, slug)
			return pairteardown.HandOver(h.Location, "ghost", fabriclayout.TakeoverEntry{Machine: "oslo"}, pairteardown.RunPush{Context: c.networkContext()})
		}},
		{"A_cancelled_passs_land_pull_stops_at_the_gate", func(c *battenCLI) error {
			c.gateNetworkCalls(h.Location, slug)
			_, err := landDeps(h.Location, slug, nil, c.networkContext).Pull(context.Background())
			return err
		}},
		{"A_cancelled_passs_review_default_branch_fetch_stops_at_the_gate", func(c *battenCLI) error {
			c.gateNetworkCalls(h.Location, slug)
			return fabricengine.FetchDefaultBranch(c.networkContext(), h.Location)
		}},
		{"A_cancelled_passs_gone_pair_reconcile_stops_at_the_gate", func(c *battenCLI) error {
			c.gateNetworkCalls(h.Location, slug)
			_, err := hubReadoptSeams(h.Location, fabricengine.ReconcileOptions{}, c.networkContext).Reconcile("ghost")
			return err
		}},
	}
	for _, tt := range cancelledCalls {
		t.Run(tt.name, func(t *testing.T) {
			setLive(t, pauserecord.Entry{Scope: slug, PausedAt: pausedAt})
			pass, stop := context.WithCancel(context.Background())
			stop()
			c := &battenCLI{}
			c.inProcess = &inProcessPass{ctx: pass, stop: stop}

			if err := tt.call(c); !errors.Is(err, context.Canceled) {
				t.Errorf("the call = %v; want an error wrapping context.Canceled", err)
			}
		})
	}
}
