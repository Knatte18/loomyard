// serverkeeper_integration_linux_test.go covers an operator's retry of the farm server while its start is failing.

package farmserve

import (
	"context"
	"os/exec"
	"testing"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestServerKeeper_TriesAgainAfterARetryAskedForDuringTheFailingStart(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	dirs := peerengine.Dirs{State: t.TempDir()}
	keeper := newServerKeeper(ServerSteps{Dirs: dirs, Login: func(ctx context.Context, _ string) *exec.Cmd {
		// `lym peer start` lifts the failed release to have the server tried once more.
		if err := peerengine.LiftFailedRelease(dirs); err != nil {
			t.Errorf("LiftFailedRelease() error = %v; want nil", err)
		}
		return exec.CommandContext(ctx, "sh", "-c", "echo the server did not come up; exit 1")
	}})
	keeper.putIn, keeper.unproven = 7, true

	if err := keeper.start(t.Context(), peerengine.ModeFarmUser); err == nil {
		t.Fatal("start() error = nil; want the failed start")
	}

	failed, found, err := peerengine.ReadFailedRelease(dirs)
	if err != nil {
		t.Fatalf("ReadFailedRelease() error = %v; want nil", err)
	}
	facts := serverFacts{farms: true, offered: 7, putIn: keeper.putIn, failed: failed.Serial}
	if step := decideServerStep(facts); step == stepLeave {
		t.Errorf("the next step is to leave the farm down, with a failed release on record: %v %+v; want the server tried again", found, failed)
	}
}
