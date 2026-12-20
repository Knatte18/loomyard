// step_test.go tests battenPreStep's seeding of an absent status.
// Every fixture is a fake receiver, so no real I/O goes beyond t.TempDir(), no git spawn, and no process spawn.

package battencli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// battenPreStep seeds a fresh status file, with producer Worktree-Create and state running, when none is persisted yet.
// It runs before shed.Step reads the status.
// Without the seed, stepLocked's read gate hits an absent status and hard-errors.
// shedverbs/step.go reports that as kind: "producer".
// A driver would then repair round after round, so an unseeded first step must not surface as a producer failure.
//
//testtiming:keep pins the seeded status's current producer and state, which the end-to-end step test never reads
func TestBattenPreStep_SeedsAbsentStatus(t *testing.T) {
	tiergate.Require(t, 0)
	c := newFakeReceiver(t, nil)

	if _, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath); err != nil || found {
		t.Fatalf("precondition: status read = (found=%v, err=%v); want (false, nil)", found, err)
	}

	rowNoticePath := filepath.Join(c.env.ScratchDir, battenrecipe.NameWorktreeTeardown+"-row-notice")
	if err := os.WriteFile(rowNoticePath, []byte("failure 3\n"), 0o644); err != nil {
		t.Fatalf("plant row-notice marker: %v", err)
	}

	kind, err := c.battenPreStep(context.Background())
	if err != nil {
		t.Fatalf("battenPreStep() = (%q, %v); want (\"\", nil)", kind, err)
	}
	if kind != "" {
		t.Errorf("battenPreStep() kind = %q; want empty on success", kind)
	}
	if _, err := os.Stat(rowNoticePath); !os.IsNotExist(err) {
		t.Errorf("row-notice marker stat error = %v; want it cleared by the fresh seed", err)
	}

	st, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil || !found {
		t.Fatalf("status after battenPreStep = (found=%v, err=%v); want (true, nil)", found, err)
	}
	if st.CurrentProducer != battenrecipe.NameWorktreeCreate {
		t.Errorf("st.CurrentProducer = %q; want %q", st.CurrentProducer, battenrecipe.NameWorktreeCreate)
	}
	if st.State != shedengine.StateRunning {
		t.Errorf("st.State = %q; want %q", st.State, shedengine.StateRunning)
	}
}
