// spawn.go starts the board's background pusher, either as a detached, windowless process
// or inside a process that hosts its pushers.
// It also starts a detached re-render of the board files.
// A detached process survives the parent's exit, and the parent's Ctrl-C does not reach it.

package boardengine

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pusherspawn"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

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

// RerenderTarget holds the absolute paths of the hub whose board files are rendered again.
type RerenderTarget struct {
	// Dir is the prime worktree's anchored directory, where the render starts.
	Dir string
	// RunProcDir is the directory of the hub's process owner records.
	RunProcDir string
}

// SpawnRerender starts a detached re-render of the board files of the hub target names.
// It returns once the process has started and never waits for the board's write lock.
// The process is registered under the hub owner, and a render that fails while the caller still runs is logged.
// In a test binary it returns nil without spawning, since forking the running binary would re-run the suite.
func SpawnRerender(target RerenderTarget) error {
	if testing.Testing() {
		return nil
	}
	exe, err := selfexec.LymBinary()
	if err != nil {
		return fmt.Errorf("boardengine: locate the lym executable to render the board: %w", err)
	}
	cmd := exec.Command(exe, "board", "rerender")
	cmd.Dir = target.Dir
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("boardengine: start the board's re-render: %w", err)
	}
	pid := cmd.Process.Pid
	logger.Info("boardengine: spawned the board's re-render", "exe", exe, "dir", cmd.Dir, "pid", pid)
	// The record reads the child's start time, so it is built before the child can be reaped.
	record := runproc.ChildRecord(pid, runproc.RoleSync, cmd.Args)
	go func() {
		if err := cmd.Wait(); err != nil {
			logger.Warn("boardengine: the board's re-render failed; `lym board rerender` writes the board files again", "pid", pid, "error", err)
			return
		}
		logger.Info("boardengine: the board's re-render ended", "pid", pid)
	}()
	if err := runproc.Register(target.RunProcDir, runproc.HubOwner, record); err != nil {
		logger.Warn("boardengine: the board's re-render is not registered", "pid", pid, "error", err)
	}
	return nil
}
