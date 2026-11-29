// teardownlock_test.go covers DetachedPush's exit under a pause, which needs no git and no real hub:
// the worktree paths it is given do not exist.

package fabricengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDetachedPush_CoveredChildExitsBeforeItsFlags covers a covered child not spawned under its pair's parent lock:
// it logs the deferral and returns before it takes the teardown lock, and records no failed push and no mutation.
// Serial: HoldHubPauseForTest installs the process's network gate.
func TestDetachedPush_CoveredChildExitsBeforeItsFlags(t *testing.T) {
	tiergate.Require(t, 0)
	const slug = "pair"

	hub := t.TempDir()
	HoldHubPauseForTest(t, slug)
	logged := logcapture.CaptureVerbose(t)

	res, err := DetachedPush(hub, fabriclayout.PushSpawn{
		WarpPath:     filepath.Join(hub, slug),
		WeftPath:     filepath.Join(hub, slug+"-weft"),
		PauseSlug:    slug,
		TeardownSlug: slug,
	}, fabriclayout.MachineNames{})
	if err != nil {
		t.Fatalf("DetachedPush() error = %v; want nil", err)
	}

	if res.Mutations.Len() != 0 {
		t.Errorf("DetachedPush() mutations = %+v; want none", res.Mutations.Entries())
	}
	if _, err := os.Stat(fabriclayout.TeardownLockPath(hub, slug)); err == nil {
		t.Errorf("teardown lock file present; want none")
	}
	failed, err := ListFailedPushes(hub)
	if err != nil || len(failed) != 0 {
		t.Errorf("ListFailedPushes() = (%+v, %v); want none", failed, err)
	}
	if !strings.Contains(logged.String(), "a pause covers the push") {
		t.Errorf("deferral not logged")
	}
}
