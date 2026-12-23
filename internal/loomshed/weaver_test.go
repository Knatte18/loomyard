// weaver_test.go covers the lazy Weaver producer.

package loomshed

import (
	"context"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// Not parallel: one subtest captures the process-wide logger.
func TestWeaverProducer_Call(t *testing.T) {
	tiergate.Require(t, 0)

	t.Run("CorruptStateFileIsStuckAndSpawnsNothing", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		plantCorruptState(t, weaverengine.Dir(anchorPath))

		fake := &fakeWeaverRun{}
		state := weaverengine.StateDeps{AnchorRoot: anchorPath}
		p := NewWeaverProducer("Weaver", configengine.Dirs{Anchor: anchorPath}, fake.run, weaverengine.RunDeps{}, state)
		pointer := shedfake.RequireOutcome(t, p, shedengine.Stuck)
		for _, want := range []string{"way forward: ", "lym weaver reset"} {
			if !strings.Contains(pointer.Reason, want) {
				t.Errorf("Call() Reason = %q; want it to contain %q", pointer.Reason, want)
			}
		}
		if len(fake.receivedDeps) != 0 {
			t.Errorf("fake runner was called %d time(s); want 0", len(fake.receivedDeps))
		}
	})

	t.Run("ProceedingRunReachesRunnerWithTheResolvedBatcher", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()

		fake := &fakeWeaverRun{}
		state := weaverengine.StateDeps{AnchorRoot: anchorPath}
		p := NewWeaverProducer("Weaver", configengine.Dirs{Anchor: anchorPath}, fake.run, weaverengine.RunDeps{}, state)
		shedfake.RequireOutcome(t, p, shedengine.Done)
		if len(fake.receivedDeps) != 1 {
			t.Fatalf("fake runner was called %d time(s); want 1", len(fake.receivedDeps))
		}
		if fake.receivedDeps[0].Batcher == nil || fake.receivedDeps[0].Batcher.Name() != batcher.DefaultName {
			t.Errorf("run() received Batcher = %v; want the resolved %q batchifier", fake.receivedDeps[0].Batcher, batcher.DefaultName)
		}

		// The batchifier is resolved on every Call, so an edit between two Calls reaches the second.
		writeBatcherConfig(t, anchorPath, "profiles: [not valid yaml\n")
		shedfake.RequireOutcome(t, p, shedengine.Stuck)
	})

	t.Run("BrokenBatcherConfigIsStuckAndSpawnsNothing", func(t *testing.T) {
		anchorPath := t.TempDir()

		fake := &fakeWeaverRun{}
		state := weaverengine.StateDeps{AnchorRoot: anchorPath}
		deps := weaverengine.RunDeps{Config: weaverengine.Config{BatchProfile: "no-such-batcher"}}
		p := NewWeaverProducer("Weaver", configengine.Dirs{Anchor: anchorPath}, fake.run, deps, state)
		buf := logcapture.Capture(t)
		pointer := shedfake.RequireOutcome(t, p, shedengine.Stuck)
		if !strings.HasPrefix(pointer.Reason, batchifierReasonPrefix) {
			t.Errorf("Call() Reason = %q; want the batchifier prefix", pointer.Reason)
		}
		const wayForward = "way forward: fix weaver.batch_profile or the batcher.yaml profile it names, then re-step"
		if !strings.Contains(pointer.Reason, wayForward) {
			t.Errorf("Call() Reason = %q; want it to contain %q", pointer.Reason, wayForward)
		}
		// The warn line names the row and the batcher's error, which alone tells the failure causes apart.
		for _, want := range []string{"Weaver", "batcher.yaml"} {
			if !strings.Contains(buf.String(), want) {
				t.Errorf("warning log = %q; want it to contain %q", buf.String(), want)
			}
		}
		if len(fake.receivedDeps) != 0 {
			t.Errorf("fake runner was called %d time(s); want 0", len(fake.receivedDeps))
		}
	})

	t.Run("StuckRunReasonArrivesAsTheReason", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()

		fake := &fakeWeaverRun{stuckReason: "batch 03 exhausted its attempts"}
		state := weaverengine.StateDeps{AnchorRoot: anchorPath}
		deps := weaverengine.RunDeps{Geom: weaverengine.Geometry{AnchorRoot: anchorPath}}
		p := NewWeaverProducer("Weaver", configengine.Dirs{Anchor: anchorPath}, fake.run, deps, state)
		pointer := shedfake.RequireOutcome(t, p, shedengine.Stuck)
		if pointer.Reason != fake.stuckReason {
			t.Errorf("Call() Reason = %q; want the run's StuckReason", pointer.Reason)
		}
	})

	t.Run("CancelledContextReturnsErrorNotVerdict", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		anchorPath := t.TempDir()
		p := NewWeaverProducer("Weaver", configengine.Dirs{Anchor: anchorPath}, (&fakeWeaverRun{}).run, weaverengine.RunDeps{}, weaverengine.StateDeps{AnchorRoot: anchorPath})
		outcome, _, err := p.Call(ctx)
		if err == nil || outcome == shedengine.Done || outcome == shedengine.Stuck {
			t.Errorf("Call(cancelled) = (%q, %v); want an error and no verdict", outcome, err)
		}
	})
}
