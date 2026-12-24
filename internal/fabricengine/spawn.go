// spawn.go starts the background pusher of a PushSpawn request's worktree.
// It is a detached process, or a pusher run inside a process that hosts its pushers.

package fabricengine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// ErrSpawnUnderTest marks a detached push not spawned in a test binary, where forking the binary would re-run the suite.
var ErrSpawnUnderTest = errors.New("fabricengine: detached push not spawned under test")

// SpawnDetachedPush launches the detached, windowless pusher of the worktree req names.
// A pusher already running takes the worktree's commits, and the new one exits.
// It returns nil, forking no child, when FABRIC_SKIP_GIT or FABRIC_SKIP_PUSH is set or both paths are empty.
// In a process hosting its pushers, the pusher runs in that process and no child is forked.
// It returns ErrSpawnUnderTest, forking no child, in a test binary with no host.
func SpawnDetachedPush(req fabriclayout.PushSpawn) error {
	if os.Getenv("FABRIC_SKIP_GIT") == "1" || os.Getenv("FABRIC_SKIP_PUSH") == "1" {
		return nil
	}
	if req.WarpPath == "" && req.WeftPath == "" {
		return nil
	}
	if start := hostedPusherStart.Load(); start != nil {
		return (*start)(pushSpawnFlags(req))
	}
	if testing.Testing() {
		return ErrSpawnUnderTest
	}

	exe, err := selfexec.LymBinary()
	if err != nil {
		return err
	}

	return startDetachedPush(exe, req)
}

// hostedPusherStart starts a worktree's pusher inside this process, nil while every start spawns a process.
var hostedPusherStart atomic.Pointer[func(flags fabriclayout.PusherFlags) error]

// InstallHostedPusher makes every later start of a worktree's pusher call start instead of spawning a process.
// The flags start receives are the ones the spawned pusher would have been given.
// It returns the function that restores what stood before.
func InstallHostedPusher(start func(flags fabriclayout.PusherFlags) error) (uninstall func()) {
	previous := hostedPusherStart.Swap(&start)
	return func() { hostedPusherStart.Store(previous) }
}

// startDetachedPush starts the pusher of req from exe and registers it in the hub's owner record.
// A registration failure is logged and never fails the spawn, since the pusher is already running.
func startDetachedPush(exe string, req fabriclayout.PushSpawn) error {
	args, dir, owner := pushSpawnCommand(req)
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		logger.Warn("fabricengine: spawn detached push failed", "exe", exe, "args", args, "dir", dir, "error", err)
		return err
	}
	proc.Reap(cmd)
	pid := cmd.Process.Pid
	logger.Info("fabricengine: spawned detached push", "exe", exe, "args", args, "dir", dir, "pid", pid)
	if err := runproc.Register(fabriclayout.RunProcDir(filepath.Dir(dir)), owner, runproc.ChildRecord(pid, runproc.RolePush, args)); err != nil {
		logger.Warn("fabricengine: detached push not registered", "owner", owner, "pid", pid, "error", err)
	}
	return nil
}

// pushSpawnCommand returns the arguments, working directory and owner of the pusher req describes.
// The owner is the hub, so no run's teardown, cancel or hand-over ends a pusher.
func pushSpawnCommand(req fabriclayout.PushSpawn) (args []string, dir, owner string) {
	return fabriclayout.PusherCommand(pushSpawnFlags(req)), req.WorkDir, runproc.HubOwner
}

// pushSpawnFlags returns the flags of the pusher req describes.
// A request without a code path is the prime's, and names no slug.
func pushSpawnFlags(req fabriclayout.PushSpawn) fabriclayout.PusherFlags {
	flags := fabriclayout.PusherFlags{Worktree: req.WarpPath, RoundWindow: true}
	if req.WarpPath != "" {
		flags.Slug = filepath.Base(req.WarpPath)
	} else {
		name, _ := fabriclayout.WeftWarpSlug(filepath.Base(req.WeftPath))
		flags.Worktree = filepath.Join(filepath.Dir(req.WeftPath), name)
	}
	flags.Worktree = absoluteOrAsGiven(flags.Worktree)
	return flags
}

// absoluteOrAsGiven returns the absolute form of path, or path as given when that form cannot be resolved.
func absoluteOrAsGiven(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// SpawnStatusPush starts the pusher of the status records at l and reports what it requested.
// In the hub's prime the request names the records side only; in a task pair it names both sides.
// gateSlug is not read: the pusher judges its own pause.
// A failed or never-run push leaves the commits local; the pusher's next start carries them.
func SpawnStatusPush(l *lymcwd.Location, gateSlug string) (fabriclayout.SpawnResult, error) {
	req, err := statusPushRequest(l)
	if err != nil {
		return fabriclayout.SpawnResult{}, err
	}
	return fabriclayout.SpawnResult{Request: req, Spawned: true}, spawnDetachedPushFn(req)
}

// statusPushRequest returns the request of the pusher of the status records at l.
func statusPushRequest(l *lymcwd.Location) (fabriclayout.PushSpawn, error) {
	isPrime, err := IsPrimeWorktree(l)
	if err != nil {
		return fabriclayout.PushSpawn{}, err
	}
	req := fabriclayout.PushSpawn{WeftPath: RecordsWorktree(l), WorkDir: fabriclayout.BoltDir(l.HubPath)}
	if !isPrime {
		req.WarpPath = l.WorktreePath()
	}
	return req, nil
}

// SpawnPairPush starts the pusher of the task pair at l: its code worktree and its paired records worktree.
func SpawnPairPush(l *lymcwd.Location) error {
	_, err := SpawnStatusPush(l, "")
	return err
}
