// spawn_test.go pins when a push request forks the detached pusher: never inside a tent.

package fabricengine_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSpawnDetachedPush_StartsNoPusherInsideATent pins that a push request made inside a tent forks no pusher.
// Outside a tent the same request reaches the fork, which a test binary refuses with ErrSpawnUnderTest.
// It is not parallel: it sets the process's tent mark and push skip variables.
func TestSpawnDetachedPush_StartsNoPusherInsideATent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("FABRIC_SKIP_GIT", "")
	t.Setenv("FABRIC_SKIP_PUSH", "")
	req := fabriclayout.PushSpawn{WarpPath: filepath.Join(t.TempDir(), "pair"), WorkDir: t.TempDir()}
	tests := []struct {
		name string
		mark string
		want error
	}{
		{"InsideATentForksNothing", "1", nil},
		{"OutsideATentReachesTheFork", "", fabricengine.ErrSpawnUnderTest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tenting.InsideEnv, tt.mark)
			if err := fabricengine.SpawnDetachedPush(req); !errors.Is(err, tt.want) {
				t.Errorf("SpawnDetachedPush() with %s=%q = %v; want %v", tenting.InsideEnv, tt.mark, err, tt.want)
			}
		})
	}
}
