// spawn_test.go pins that a test binary forks no detached pusher.

package fabricengine_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSpawnDetachedPush_RefusesToForkUnderTest pins that a push request reaching the fork in a test binary is refused.
// It is not parallel: it sets the process's push skip variables.
func TestSpawnDetachedPush_RefusesToForkUnderTest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("FABRIC_SKIP_GIT", "")
	t.Setenv("FABRIC_SKIP_PUSH", "")
	req := fabriclayout.PushSpawn{WarpPath: filepath.Join(t.TempDir(), "pair"), WorkDir: t.TempDir()}
	if err := fabricengine.SpawnDetachedPush(req); !errors.Is(err, fabricengine.ErrSpawnUnderTest) {
		t.Errorf("SpawnDetachedPush() = %v; want %v", err, fabricengine.ErrSpawnUnderTest)
	}
}
