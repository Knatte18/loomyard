// spawn.go starts the board's background pusher, either as a detached, windowless process
// or inside a process that hosts its pushers.
// A detached pusher survives the parent's exit, and the parent's Ctrl-C does not reach it.

package boardengine

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pusherspawn"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// DeferrableSyncFlag is the hidden flag that marks a detached board sync as deferrable:
// under a pause, its network gate exits instead of waiting.
const DeferrableSyncFlag = "deferrable"

// SpawnSync starts the board's background pusher for the board at boardPath.
// With FABRIC_SKIP_GIT or FABRIC_SKIP_PUSH set it returns nil without spawning.
// In a process hosting its pushers, the board's pusher runs in that process and none is spawned.
// In a test binary with no host it returns nil without spawning,
// since forking the running binary would re-run the suite.
func SpawnSync(boardPath string) error {
	if options := fabricengine.EnvSyncOptions(); options.SkipGit || options.SkipPush {
		return nil
	}
	if start := hostedPusherStart.Load(); start != nil {
		return (*start)(boardPath)
	}
	if testing.Testing() && !spawnUnderTest {
		return nil
	}
	return spawnSync(boardPath)
}

// hostedPusherStart starts the board's pusher inside this process, nil while every start spawns a process.
var hostedPusherStart atomic.Pointer[func(boardPath string) error]

// InstallHostedBoardPusher makes every later start of a board's pusher call start instead of spawning a process.
// It returns uninstall, which restores the start that stood before.
func InstallHostedBoardPusher(start func(boardPath string) error) (uninstall func()) {
	previous := hostedPusherStart.Swap(&start)
	return func() { hostedPusherStart.Store(previous) }
}

// syncExecutable names the binary that runs the board pusher.
var syncExecutable = selfexec.LymBinary

// spawnUnderTest lets a test binary spawn the board pusher,
// once the test has pointed syncExecutable at a harmless binary.
var spawnUnderTest bool

// spawnSync launches the board pusher as a detached, windowless process and registers it under the hub owner.
// The process runs in the board directory, and boardPath must be that directory of the hub the process serves.
func spawnSync(boardPath string) error {
	exe, err := syncExecutable()
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(boardPath)
	if err != nil {
		return err
	}
	flags := fabriclayout.PusherFlags{Worktree: abs, Board: true, RoundWindow: true}
	return pusherspawn.Start(exe, pusherspawn.NewRequest(filepath.Dir(abs), flags, runproc.RoleSync))
}
