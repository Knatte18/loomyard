// spawn_test.go pins that a test binary forks no detached pusher.

package fabricengine_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// It is not parallel: it sets the process's push skip variables and installs a process-wide start.
func TestSpawnDetachedPush_ForksNoPusherUnderTest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("FABRIC_SKIP_GIT", "")
	t.Setenv("FABRIC_SKIP_PUSH", "")
	req := fabriclayout.PushSpawn{WarpPath: filepath.Join(t.TempDir(), "pair"), WorkDir: t.TempDir()}
	tests := []struct {
		name string
		// hosted installs a hosted start for the call.
		hosted bool
		want   error
	}{
		{"RefusesTheFork", false, fabricengine.ErrSpawnUnderTest},
		{"HostedStartReplacesTheFork", true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var started []fabriclayout.PusherFlags
			if tt.hosted {
				t.Cleanup(fabricengine.InstallHostedPusher(func(flags fabriclayout.PusherFlags) error {
					started = append(started, flags)
					return nil
				}))
			}
			if err := fabricengine.SpawnDetachedPush(req); !errors.Is(err, tt.want) {
				t.Errorf("SpawnDetachedPush() = %v; want %v", err, tt.want)
			}
			wantStarted := []fabriclayout.PusherFlags(nil)
			if tt.hosted {
				wantStarted = []fabriclayout.PusherFlags{{Worktree: req.WarpPath, Slug: "pair", RoundWindow: true}}
			}
			if !slices.Equal(started, wantStarted) {
				t.Errorf("hosted starts = %+v; want %+v", started, wantStarted)
			}
		})
	}
}
