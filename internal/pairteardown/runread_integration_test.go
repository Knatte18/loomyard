//go:build !windows

// runread_integration_test.go pins on a real hub pair that a run read behind a pull sees what another clone wrote.

package pairteardown_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReadRunPulled drives ReadRunPulled over a hub pair, in a flow whose steps share one hold another clone wrote.
// The step that dirties the board runs first and restores it, since the pull that reads the hold must still be unspent.
// The step that points origin nowhere runs last.
func TestReadRunPulled(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = hubforge.TemplatePairSlug
	h := hubforge.CopyHub(t, plainPairShape)
	boardkit.InstallReplay(t)
	writeStatus(t, h.Location, slug, shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Run-Shed"})
	second := hubforge.CloneSecond(t, h)
	oslo := machinename.Identity{ID: "id-oslo", Name: "oslo"}
	adopt := boardengine.AdoptRequest{Machine: oslo.Name, Identity: oslo, Prime: true, Now: time.Now().UTC()}
	if _, err := boardengine.WriteAdopt(second.BoardDir(), adopt); err != nil {
		t.Fatalf("WriteAdopt(second clone) = %v; want nil", err)
	}

	t.Run("ADirtyBoltReturnsTheWayForwardAndReadsNothing", func(t *testing.T) {
		// The pull commits the uncommitted files a board replayer claims, so only a file none claims keeps it dirty.
		// It skips as dirty only when origin moved that file too.
		const unclaimedRel = "notes.md"
		gitkit.CommitFile(t, second.BoardDir(), unclaimedRel, "origin\n", "origin "+unclaimedRel)
		gitkit.Git(t, second.BoardDir(), "push", "origin", "HEAD")
		unclaimed := filepath.Join(h.BoardDir(), unclaimedRel)
		if err := os.WriteFile(unclaimed, []byte("uncommitted\n"), 0o644); err != nil {
			t.Fatalf("dirty %s: %v", unclaimed, err)
		}
		t.Cleanup(func() {
			if err := os.Remove(unclaimed); err != nil {
				t.Errorf("restore %s: %v", unclaimed, err)
			}
		})

		records, inputs, err := pairteardown.ReadRunPulled(h.Location, slug)
		if err == nil || !strings.Contains(err.Error(), "way forward: bring the board level") {
			t.Fatalf("ReadRunPulled() error = %v; want one naming the way forward", err)
		}
		if !reflect.DeepEqual(records, runfsm.Records{}) || inputs != (runfsm.Inputs{}) {
			t.Errorf("ReadRunPulled() = %+v, %+v; want nothing read", records, inputs)
		}
	})

	t.Run("AHoldAnotherCloneWroteAfterTheLastPullReadsHeldWithThatMachine", func(t *testing.T) {
		if _, before, err := pairteardown.ReadRun(h.Location, slug); err != nil || before.Held {
			t.Fatalf("ReadRun before the pull = Held %v, %v; want not held, as this hub has not pulled", before.Held, err)
		}
		_, inputs, err := pairteardown.ReadRunPulled(h.Location, slug)
		if err != nil || !inputs.Held || inputs.HoldMachine != "oslo" {
			t.Errorf("ReadRunPulled() = Held %v, HoldMachine %q, %v; want held by oslo", inputs.Held, inputs.HoldMachine, err)
		}
	})

	t.Run("AnUnreachableOriginReadsTheLocalBolt", func(t *testing.T) {
		gitkit.Git(t, h.BoardDir(), "remote", "set-url", "origin", filepath.Join(t.TempDir(), "nowhere"))

		records, _, err := pairteardown.ReadRunPulled(h.Location, slug)
		if err != nil || runfsm.Derive(records).State != runfsm.Running {
			t.Errorf("ReadRunPulled() = state %q, %v; want the run read as running over the local Bolt", runfsm.Derive(records).State, err)
		}
	})
}
