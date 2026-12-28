// spawn_test.go pins that a test binary forks no detached pusher, and where a forked one writes its standard error.

package fabricengine_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// It is not parallel: it sets the process's push skip variables and installs a process-wide start.
func TestSpawnDetachedPush_ForksNoPusherUnderTestAndKeepsAForkedOnesStderr(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("FABRIC_SKIP_GIT", "")
	t.Setenv("FABRIC_SKIP_PUSH", "")
	hub := t.TempDir()
	req := fabriclayout.PushSpawn{WarpPath: filepath.Join(hub, "pair"), WorkDir: fabriclayout.BoltDir(hub)}
	if err := os.MkdirAll(req.WorkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stderrPath := filepath.Join(fabriclayout.HubScratchDir(hub), "pusher", "pair-weft.stderr")
	// ls refuses the pusher's flags on its standard error and exits.
	forkRefusing := func(req fabriclayout.PushSpawn) error {
		return fabricengine.StartDetachedPushForTest("ls", req)
	}
	tests := []struct {
		name  string
		spawn func(req fabriclayout.PushSpawn) error
		// hosted installs a hosted start for the call.
		hosted bool
		want   error
		// wantStderr is whether the target's stderr file holds what the forked process wrote.
		wantStderr bool
	}{
		{name: "RefusesTheFork", spawn: fabricengine.SpawnDetachedPush, want: fabricengine.ErrSpawnUnderTest},
		{name: "HostedStartReplacesTheFork", spawn: fabricengine.SpawnDetachedPush, hosted: true},
		{name: "AForkedPusherWritesToItsTargetsStderrFile", spawn: forkRefusing, wantStderr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.wantStderr {
				if _, err := exec.LookPath("ls"); err != nil {
					t.Skip("no ls binary on PATH")
				}
			}
			var started []fabriclayout.PusherFlags
			if tt.hosted {
				t.Cleanup(fabricengine.InstallHostedPusher(func(flags fabriclayout.PusherFlags) error {
					started = append(started, flags)
					return nil
				}))
			}
			if err := tt.spawn(req); !errors.Is(err, tt.want) {
				t.Errorf("spawn() = %v; want %v", err, tt.want)
			}
			wantStarted := []fabriclayout.PusherFlags(nil)
			if tt.hosted {
				wantStarted = []fabriclayout.PusherFlags{{Worktree: req.WarpPath, Slug: "pair", RoundWindow: true}}
			}
			if !slices.Equal(started, wantStarted) {
				t.Errorf("hosted starts = %+v; want %+v", started, wantStarted)
			}
			if !tt.wantStderr {
				return
			}
			var content []byte
			var readErr error
			written := pollkit.Until(10*time.Second, 5*time.Millisecond, func() bool {
				content, readErr = os.ReadFile(stderrPath)
				return strings.Contains(string(content), fabriclayout.PusherWorktreeFlag)
			})
			if !written {
				t.Errorf("stderr file = %q, %v; want the forked process's refusal of the pusher's flags", content, readErr)
			}
		})
	}
}
